package routes

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/audit"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/perms"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/maps"
)

var (
	errNotFound          = httpx.NewError(http.StatusNotFound, "not_found", "No such route.")
	errCampusNotFound    = httpx.NewError(http.StatusNotFound, "not_found", "No such campus.")
	errVehicleNotFound   = httpx.NewError(http.StatusNotFound, "not_found", "No such vehicle.")
	errCrewNotFound      = httpx.NewError(http.StatusNotFound, "not_found", "No such crew member.")
	errChanged           = httpx.NewError(http.StatusConflict, "route_changed", "Someone changed this route meanwhile. Reload and try again.")
	errCampusInactive    = httpx.NewError(http.StatusConflict, "campus_inactive", "That campus is deactivated. Choose an active campus.")
	errDuplicate         = httpx.NewError(http.StatusConflict, "duplicate", "Another route already has this code, direction and shift.")
	errAssignmentCampus  = httpx.NewError(http.StatusConflict, "assignment_campus", "That vehicle or crew member belongs to another campus than the route.")
	errAssignmentInvalid = httpx.NewError(http.StatusConflict, "assignment_invalid",
		"That vehicle or crew member can't be assigned: check it is active, and a driver in the driver slot, an attendant in the attendant slot.")
	errStopInUse  = httpx.NewError(http.StatusConflict, "stop_in_use", "Students are still assigned to a stop you removed. Move them to another stop first.")
	errRouteInUse = httpx.NewError(http.StatusConflict, "route_in_use",
		"Students are still assigned to this route. Move them to another route before changing its campus or direction or switching it off.")
	errValue = httpx.NewError(http.StatusUnprocessableEntity, "value_invalid", "One of the values isn't accepted. Check the form and try again.")
	errNoTx  = errors.New("routes: no request transaction")
)

func queries(ctx context.Context) (*tenantq.Queries, error) {
	tx, ok := db.TxFrom(ctx)
	if !ok {
		return nil, errNoTx
	}
	return tenantq.New(tx), nil
}

func listRoutes(ctx context.Context, after int64, limit int32) ([]Route, *int64, error) {
	p, err := auth.Require(ctx, perms.Transport)
	if err != nil {
		return nil, nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, nil, err
	}
	rows, err := q.ListRoutes(ctx, after, p.Scope(), limit+1)
	if err != nil {
		return nil, nil, fmt.Errorf("routes: list: %w", err)
	}
	var next *int64
	if len(rows) > int(limit) {
		rows = rows[:limit]
		n := rows[limit-1].ID
		next = &n
	}
	out := make([]Route, 0, len(rows))
	for _, r := range rows {
		out = append(out, from(tenantq.GetRouteRow{ID: r.ID, CampusID: r.CampusID, Code: r.Code, Name: r.Name,
			Direction: r.Direction, Shift: r.Shift, VehicleID: r.VehicleID, DriverCrewID: r.DriverCrewID,
			AttendantCrewID: r.AttendantCrewID, PlannedStart: r.PlannedStart, DistanceM: r.DistanceM,
			HasPath: r.HasPath, IsActive: r.IsActive, Version: r.Version, CreatedAt: r.CreatedAt, StopCount: r.StopCount}))
	}
	return out, next, nil
}

func load(ctx context.Context, q *tenantq.Queries, p *auth.Principal, id int64) (tenantq.GetRouteRow, error) {
	r, err := q.GetRoute(ctx, id, p.Scope())
	if errors.Is(err, pgx.ErrNoRows) {
		return r, errNotFound
	}
	if err != nil {
		return r, fmt.Errorf("routes: get: %w", err)
	}
	return r, nil
}

func getRoute(ctx context.Context, id int64) (*Route, error) {
	p, err := auth.Require(ctx, perms.Transport)
	if err != nil {
		return nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	r, err := load(ctx, q, p, id)
	if err != nil {
		return nil, err
	}
	out := from(r)
	return &out, nil
}

// onCampus checks the route may be put on campusID: inside the user's scope (else 404) and active.
// LockCampusActive's FOR SHARE serialises this with a deactivation of the campus (docs/05 §2).
func onCampus(ctx context.Context, q *tenantq.Queries, p *auth.Principal, campusID int64) error {
	if s := p.Scope(); s != nil && *s != campusID {
		return errCampusNotFound
	}
	active, err := q.LockCampusActive(ctx, campusID)
	if errors.Is(err, pgx.ErrNoRows) {
		return errCampusNotFound
	}
	if err != nil {
		return fmt.Errorf("routes: lock campus: %w", err)
	}
	if !active {
		return errCampusInactive
	}
	return nil
}

// assignment is the vehicle/crew ids a route form sets (nil = none).
type assignment struct {
	vehicle, driver, attendant *int64
}

// checkAssignments checks the ids the form sets against what the route had (was; zero for a new route). A changed id
// is checked in full: in the user's scope (else 404), on the route's campus (crew with no campus serve any), active,
// the right kind. An unchanged one only for the campus, and only when the route moves, so an off-road bus or a
// driver on leave doesn't block renaming the route. A driver's licence is only flagged in the portal (docs/09 V15).
func checkAssignments(ctx context.Context, q *tenantq.Queries, p *auth.Principal, campusID int64,
	now, was assignment, moved bool,
) error {
	changed := func(n, o *int64) bool { return n != nil && (o == nil || *n != *o) }
	if v := now.vehicle; v != nil && (moved || changed(v, was.vehicle)) {
		r, err := q.LockRouteVehicle(ctx, *v, p.Scope())
		if errors.Is(err, pgx.ErrNoRows) {
			return errVehicleNotFound
		}
		if err != nil {
			return fmt.Errorf("routes: lock vehicle: %w", err)
		}
		if r.CampusID != campusID {
			return errAssignmentCampus
		}
		if changed(v, was.vehicle) && r.Status != "active" {
			return errAssignmentInvalid
		}
	}
	for _, slot := range []struct {
		kind     string
		now, was *int64
	}{{"driver", now.driver, was.driver}, {"attendant", now.attendant, was.attendant}} {
		if slot.now == nil || (!moved && !changed(slot.now, slot.was)) {
			continue
		}
		r, err := q.LockRouteCrew(ctx, *slot.now, p.Scope())
		if errors.Is(err, pgx.ErrNoRows) {
			return errCrewNotFound
		}
		if err != nil {
			return fmt.Errorf("routes: lock crew: %w", err)
		}
		if r.CampusID != nil && *r.CampusID != campusID {
			return errAssignmentCampus
		}
		if changed(slot.now, slot.was) && (r.Kind != slot.kind || r.Status != "active" || !r.UserActive) {
			return errAssignmentInvalid
		}
	}
	return nil
}

func createRoute(ctx context.Context, f RouteFields) (*Route, error) {
	p, err := auth.RequireWrite(ctx, perms.Transport)
	if err != nil {
		return nil, err
	}
	start, err := clockTime(f.PlannedStart)
	if err != nil {
		return nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	if err := onCampus(ctx, q, p, f.CampusID); err != nil {
		return nil, err
	}
	if err := checkAssignments(ctx, q, p, f.CampusID, assignmentOf(f), assignment{}, false); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(f.Name)
	id, err := q.CreateRoute(ctx, tenantq.CreateRouteParams{CampusID: f.CampusID, Code: f.Code, Name: name,
		Direction: f.Direction, Shift: f.Shift, VehicleID: f.VehicleID, DriverCrewID: f.DriverCrewID,
		AttendantCrewID: f.AttendantCrewID, PlannedStart: start, IsActive: f.IsActive})
	if err != nil {
		return nil, dbError(err)
	}
	r, err := load(ctx, q, p, id)
	if err != nil {
		return nil, err
	}
	out := from(r)
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "route.created", Entity: "route", EntityID: id,
		Summary: "Added route " + out.Code + " (" + out.Name + ")", Changes: map[string]any{"after": out.RouteFields}}); err != nil {
		return nil, err
	}
	return &out, nil
}

// updateRoute saves the form if the route is still at the version it was loaded with.
func updateRoute(ctx context.Context, id int64, b RouteUpdate) (*Route, error) {
	p, err := auth.RequireWrite(ctx, perms.Transport)
	if err != nil {
		return nil, err
	}
	start, err := clockTime(b.PlannedStart)
	if err != nil {
		return nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	old, err := load(ctx, q, p, id)
	if err != nil {
		return nil, err
	}
	moved := b.CampusID != old.CampusID
	if moved || b.IsActive {
		if err := onCampus(ctx, q, p, b.CampusID); err != nil {
			return nil, err
		}
	}
	was := assignment{vehicle: old.VehicleID, driver: old.DriverCrewID, attendant: old.AttendantCrewID}
	if err := checkAssignments(ctx, q, p, b.CampusID, assignmentOf(b.RouteFields), was, moved); err != nil {
		return nil, err
	}
	_, err = q.UpdateRoute(ctx, tenantq.UpdateRouteParams{CampusID: b.CampusID, Code: b.Code,
		Name: strings.TrimSpace(b.Name), Direction: b.Direction, Shift: b.Shift, VehicleID: b.VehicleID,
		DriverCrewID: b.DriverCrewID, AttendantCrewID: b.AttendantCrewID, PlannedStart: start, IsActive: b.IsActive,
		ID: id, Version: b.Version})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errChanged
	}
	if err != nil {
		return nil, dbError(err)
	}
	// After the route row is locked by the update above: a student assignment (M2.2) locks the route FOR SHARE and
	// checks campus, direction and is_active, so it either committed before this reads, or waits and is refused.
	if moved || b.Direction != old.Direction || (old.IsActive && !b.IsActive) {
		inUse, err := q.RouteInUse(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("routes: route in use: %w", err)
		}
		if inUse {
			return nil, errRouteInUse
		}
	}
	if err := bumpRosters(ctx, q, old.VehicleID, b.VehicleID, old.IsActive != b.IsActive); err != nil {
		return nil, err
	}
	r, err := load(ctx, q, p, id)
	if err != nil {
		return nil, err
	}
	before, after := from(old), from(r)
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "route.updated", Entity: "route", EntityID: id,
		Summary: summary(before, after), Changes: map[string]any{
			"before": before.RouteFields, "after": after.RouteFields,
		}}); err != nil {
		return nil, err
	}
	return &after, nil
}

// bumpRosters gives the buses that gain or lose this route's students (docs/13 §6 roster.ver) a new roster version:
// the old and the new vehicle when the vehicle changes, the route's vehicle when the route is switched on or off.
// The route row is already locked by the update, so a student or card save on this route (which locks the route or
// student first and bumps last) can't interleave in the other order.
func bumpRosters(ctx context.Context, q *tenantq.Queries, was, now *int64, toggled bool) error {
	var ids []int64
	switch {
	case !sameID(was, now):
		for _, v := range []*int64{was, now} {
			if v != nil {
				ids = append(ids, *v)
			}
		}
	case toggled && now != nil:
		ids = append(ids, *now)
	}
	if len(ids) == 0 {
		return nil
	}
	if err := q.BumpRosters(ctx, []int64{}, ids); err != nil {
		return fmt.Errorf("routes: bump rosters: %w", err)
	}
	return nil
}

func sameID(a, b *int64) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

func summary(before, after Route) string {
	switch {
	case before.IsActive != after.IsActive && !after.IsActive:
		return "Deactivated route " + after.Code
	case before.IsActive != after.IsActive:
		return "Reactivated route " + after.Code
	case before.CampusID != after.CampusID:
		return "Moved route " + after.Code + " to another campus"
	case before.Code != after.Code:
		return "Edited route " + before.Code + " (code now " + after.Code + ")"
	}
	return "Edited route " + after.Code
}

func assignmentOf(f RouteFields) assignment {
	return assignment{vehicle: f.VehicleID, driver: f.DriverCrewID, attendant: f.AttendantCrewID}
}

// ── stops ──

func stopsOf(ctx context.Context, id int64) (*StopsBody, error) {
	p, err := auth.Require(ctx, perms.Transport)
	if err != nil {
		return nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	r, err := load(ctx, q, p, id)
	if err != nil {
		return nil, err
	}
	return editorView(ctx, q, r)
}

func editorView(ctx context.Context, q *tenantq.Queries, r tenantq.GetRouteRow) (*StopsBody, error) {
	rows, err := q.ListRouteStops(ctx, r.ID)
	if err != nil {
		return nil, fmt.Errorf("routes: stops: %w", err)
	}
	out := &StopsBody{RouteID: r.ID, Version: r.Version, Direction: r.Direction,
		Campus: LatLon{Lat: r.CampusLat, Lon: r.CampusLon}, Polyline: r.Polyline, DistanceM: r.DistanceM,
		Stops: make([]Stop, 0, len(rows)), MapsKey: depsFrom(ctx).BrowserKey}
	for _, s := range rows {
		out.Stops = append(out.Stops, Stop{ID: s.ID, Seq: s.Seq, Name: s.Name, LatLon: LatLon{Lat: s.Lat, Lon: s.Lon},
			RadiusM: s.RadiusM, PlannedOffsetS: s.PlannedOffsetS})
	}
	return out, nil
}

// saveStops replaces the route's active stops with b.Stops (docs/04, docs/05 §14). When the ordered positions
// changed, or no path is stored, Google Routes is called once — before any row is locked (the route row's version is
// checked first, and again by the conditional update) — for the path and every stop's planned offset.
func saveStops(ctx context.Context, id int64, b StopsUpdate) (*StopsBody, error) {
	p, err := auth.RequireWrite(ctx, perms.Transport)
	if err != nil {
		return nil, err
	}
	if len(b.Stops) > MaxStops {
		return nil, errValue
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	r, err := load(ctx, q, p, id)
	if err != nil {
		return nil, err
	}
	if r.Version != b.Version {
		return nil, errChanged // don't spend a Routes call on a save that will be refused
	}
	cur, err := q.ListRouteStops(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("routes: stops: %w", err)
	}
	stored := make(map[int64]tenantq.ListRouteStopsRow, len(cur))
	for _, s := range cur {
		stored[s.ID] = s
	}
	kept := map[int64]bool{}
	for _, s := range b.Stops {
		if s.ID == nil {
			continue
		}
		if _, ok := stored[*s.ID]; !ok || kept[*s.ID] {
			return nil, errValue // another route's, inactive, unknown or repeated
		}
		kept[*s.ID] = true
	}
	var removed []int64
	for _, s := range cur {
		if !kept[s.ID] {
			removed = append(removed, s.ID)
		}
	}
	// Early, so a refused save doesn't spend a Routes call; checked again under the route lock below.
	if err := checkStopsFree(ctx, q, removed); err != nil {
		return nil, err
	}

	before := make([]maps.Point, len(cur))
	for i, s := range cur {
		before[i] = maps.Point{Lat: s.Lat, Lon: s.Lon}
	}
	after := make([]maps.Point, len(b.Stops))
	for i, s := range b.Stops {
		after[i] = maps.Point{Lat: s.Lat, Lon: s.Lon}
	}
	keepPath := samePositions(before, after) && (r.Polyline != nil || len(after) == 0)
	head := tenantq.SaveRouteStopsHeadParams{KeepPath: keepPath, ID: id, Version: b.Version}
	var computed []int32
	routingFailed := false
	if !keepPath && len(after) > 0 {
		path, err := computePath(ctx, r, after)
		if err != nil {
			routingFailed = true
			httpx.Logger(ctx).WarnContext(ctx, "routes api call failed; stops saved without a path",
				slog.Int64("route_id", id), slog.Int("stops", len(after)), slog.String("error", err.Error()))
		} else {
			head.Polyline, head.DistanceM = &path.Polyline, &path.DistanceM
			computed = plannedOffsets(r.Direction, len(after), path)
		}
	}

	if _, err := q.SaveRouteStopsHead(ctx, head); errors.Is(err, pgx.ErrNoRows) {
		return nil, errChanged
	} else if err != nil {
		return nil, fmt.Errorf("routes: save head: %w", err)
	}
	// After the route row is locked: a student assignment (M2.2) locks the stop FOR SHARE and checks is_active, so it
	// either commits before this sees it, or waits for the retire below and then finds the stop inactive.
	if err := checkStopsFree(ctx, q, removed); err != nil {
		return nil, err
	}
	if err := q.ParkRouteStops(ctx, id); err != nil {
		return nil, fmt.Errorf("routes: park stops: %w", err)
	}
	if err := q.RetireRouteStops(ctx, id, removed); err != nil {
		return nil, fmt.Errorf("routes: retire stops: %w", err)
	}
	upd := tenantq.UpdateRouteStopsParams{RouteID: id}
	ins := tenantq.InsertRouteStopsParams{RouteID: id}
	for i, s := range b.Stops {
		offset := int32(0)
		switch {
		case computed != nil:
			offset = computed[i]
		case s.PlannedOffsetS != nil:
			offset = *s.PlannedOffsetS
		case s.ID != nil:
			offset = stored[*s.ID].PlannedOffsetS
		}
		seq, name := int16(i+1), strings.TrimSpace(s.Name)
		if s.ID != nil {
			upd.Ids, upd.Seqs, upd.Names = append(upd.Ids, *s.ID), append(upd.Seqs, seq), append(upd.Names, name)
			upd.Lats, upd.Lons = append(upd.Lats, s.Lat), append(upd.Lons, s.Lon)
			upd.Radii, upd.Offsets = append(upd.Radii, s.RadiusM), append(upd.Offsets, offset)
			continue
		}
		ins.Seqs, ins.Names = append(ins.Seqs, seq), append(ins.Names, name)
		ins.Lats, ins.Lons = append(ins.Lats, s.Lat), append(ins.Lons, s.Lon)
		ins.Radii, ins.Offsets = append(ins.Radii, s.RadiusM), append(ins.Offsets, offset)
	}
	if len(upd.Ids) > 0 {
		if err := q.UpdateRouteStops(ctx, upd); err != nil {
			return nil, dbError(err)
		}
	}
	if len(ins.Seqs) > 0 {
		if err := q.InsertRouteStops(ctx, ins); err != nil {
			return nil, dbError(err)
		}
	}

	r, err = load(ctx, q, p, id)
	if err != nil {
		return nil, err
	}
	out, err := editorView(ctx, q, r)
	if err != nil {
		return nil, err
	}
	out.RoutingFailed = routingFailed
	pathState := "kept"
	switch {
	case routingFailed:
		pathState = "failed"
	case computed != nil:
		pathState = "computed"
	case !keepPath:
		pathState = "cleared"
	}
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "route.stops_saved", Entity: "route", EntityID: id,
		Summary: fmt.Sprintf("Saved %d stops on route %s (%d removed, path %s)", len(out.Stops), r.Code, len(removed), pathState),
		Changes: map[string]any{"before": stopsAudit(cur), "after": out.Stops, "removed": removed, "path": pathState}}); err != nil {
		return nil, err
	}
	return out, nil
}

// checkStopsFree refuses removing a stop an active student is still assigned to (409 stop_in_use).
func checkStopsFree(ctx context.Context, q *tenantq.Queries, removed []int64) error {
	if len(removed) == 0 {
		return nil
	}
	inUse, err := q.StopsInUse(ctx, removed)
	if err != nil {
		return fmt.Errorf("routes: stops in use: %w", err)
	}
	if inUse {
		return errStopInUse
	}
	return nil
}

// computePath is the one Routes API call of a stops save. A nil router (no server key) counts as a failure, so the
// portal says the path is missing.
func computePath(ctx context.Context, r tenantq.GetRouteRow, stops []maps.Point) (maps.Path, error) {
	router := depsFrom(ctx).Router
	if router == nil {
		return maps.Path{}, errors.New("routes api not configured")
	}
	pts := routePoints(r.Direction, maps.Point{Lat: r.CampusLat, Lon: r.CampusLon}, stops)
	path, err := router.Route(ctx, pts)
	if err != nil {
		return path, err
	}
	if len(path.Legs) != len(pts)-1 {
		return path, fmt.Errorf("routes api: %d legs for %d points", len(path.Legs), len(pts))
	}
	return path, nil
}

func stopsAudit(rows []tenantq.ListRouteStopsRow) []Stop {
	out := make([]Stop, 0, len(rows))
	for _, s := range rows {
		out = append(out, Stop{ID: s.ID, Seq: s.Seq, Name: s.Name, LatLon: LatLon{Lat: s.Lat, Lon: s.Lon},
			RadiusM: s.RadiusM, PlannedOffsetS: s.PlannedOffsetS})
	}
	return out
}

// ── conversions ──

// clockTime parses "HH:MM" (the request pattern already checked the shape).
func clockTime(s string) (pgtype.Time, error) {
	t, err := time.Parse("15:04", s)
	if err != nil {
		return pgtype.Time{}, errValue
	}
	return pgtype.Time{Microseconds: int64(t.Hour()*3600+t.Minute()*60) * 1e6, Valid: true}, nil
}

func clockString(t pgtype.Time) string {
	m := t.Microseconds / 6e7
	return fmt.Sprintf("%02d:%02d", m/60, m%60)
}

func from(r tenantq.GetRouteRow) Route {
	return Route{ID: r.ID, RouteFields: RouteFields{CampusID: r.CampusID, Code: r.Code, Name: r.Name,
		Direction: r.Direction, Shift: r.Shift, PlannedStart: clockString(r.PlannedStart), VehicleID: r.VehicleID,
		DriverCrewID: r.DriverCrewID, AttendantCrewID: r.AttendantCrewID, IsActive: r.IsActive},
		StopCount: r.StopCount, DistanceM: r.DistanceM, HasPath: r.HasPath, Version: r.Version, CreatedAt: r.CreatedAt}
}

// dbError maps constraint violations to 4xx (request validation catches most first; Postgres is the backstop).
// Responses never carry PgError.Detail or constraint names.
func dbError(err error) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return fmt.Errorf("routes: %w", err)
	}
	switch pg.Code {
	case "23505":
		return errDuplicate
	case "23514":
		return errValue
	}
	return fmt.Errorf("routes: sqlstate %s constraint %q", pg.Code, pg.ConstraintName)
}
