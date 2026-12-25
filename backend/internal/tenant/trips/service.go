package trips

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/audit"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/perms"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/tripbus"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

var (
	errNotFound      = httpx.NewError(http.StatusNotFound, "not_found", "No such trip.")
	errRouteNotFound = httpx.NewError(http.StatusNotFound, "not_found", "No such route.")
	errChanged       = httpx.NewError(http.StatusConflict, "trip_changed", "Someone changed this trip meanwhile. Reload and try again.")
	errRouteChanged  = httpx.NewError(http.StatusConflict, "route_changed", "Someone changed this route meanwhile. Try again.")
	errNotScheduled  = httpx.NewError(http.StatusConflict, "trip_not_scheduled",
		"Only a trip that hasn't started can be cancelled.")
	errExists         = httpx.NewError(http.StatusConflict, "trip_exists", "This route already has a trip that day.")
	errRouteInactive  = httpx.NewError(http.StatusConflict, "route_inactive", "That route is switched off.")
	errNoVehicle      = httpx.NewError(http.StatusConflict, "route_no_vehicle", "That route has no bus. Assign one first.")
	errCampusInactive = httpx.NewError(http.StatusConflict, "campus_inactive", "That route's campus is deactivated.")
	errNotInspectable = httpx.NewError(http.StatusConflict, "trip_not_scheduled",
		"Only a trip that hasn't started can be allowed to start.")
	errNotFailed = httpx.NewError(http.StatusConflict, "inspection_not_failed",
		"Only a trip whose latest inspection failed needs this (or it is already allowed).")
	errDate = httpx.NewError(http.StatusUnprocessableEntity, "date_invalid",
		"A trip can be added for today or up to 30 days ahead.")
	errValue = httpx.NewError(http.StatusUnprocessableEntity, "value_invalid",
		"One of the values isn't accepted. Check the form and try again.")
	errNotToday     = httpx.NewError(http.StatusConflict, "trip_not_today", "Only today's trip can be started.")
	errNotStartable = httpx.NewError(http.StatusConflict, "trip_not_scheduled",
		"This trip has already started, ended or been cancelled.")
	errNotStarted       = httpx.NewError(http.StatusConflict, "trip_not_started", "This trip isn't running.")
	errInspectionFailed = httpx.NewError(http.StatusConflict, "inspection_failed",
		"The inspection failed. Allow the trip to start (with a reason) first, or fix the bus and inspect again.")
	errNoTx = errors.New("trips: no request transaction")
)

// readers: the transport staff and the live-board users see trips.
var readers = []string{perms.Transport, perms.Live}

func queries(ctx context.Context) (*tenantq.Queries, error) {
	tx, ok := db.TxFrom(ctx)
	if !ok {
		return nil, errNoTx
	}
	return tenantq.New(tx), nil
}

func reader(ctx context.Context) (*auth.Principal, *tenantq.Queries, error) {
	p, err := auth.Require(ctx, readers...)
	if err != nil {
		return nil, nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, nil, err
	}
	return p, q, nil
}

func writer(ctx context.Context) (*auth.Principal, *tenantq.Queries, error) {
	p, err := auth.RequireWrite(ctx, perms.Transport)
	if err != nil {
		return nil, nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, nil, err
	}
	return p, q, nil
}

// dateIn parses a YYYY-MM-DD date; empty = invalid when required.
func dateIn(s string) (pgtype.Date, bool) {
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return pgtype.Date{}, false
	}
	return pgtype.Date{Time: d, Valid: true}, true
}

func listTrips(ctx context.Context, date, status string, after int64, limit int32) ([]Trip, *int64, error) {
	p, q, err := reader(ctx)
	if err != nil {
		return nil, nil, err
	}
	var day pgtype.Date // invalid = today (IST), in SQL
	if date != "" {
		var ok bool
		if day, ok = dateIn(date); !ok {
			return nil, nil, errValue
		}
	}
	var st *string
	if status != "" {
		st = &status
	}
	rows, err := q.ListTrips(ctx, tenantq.ListTripsParams{ServiceDate: day, Status: st, After: after,
		Scope: p.Scope(), Lim: limit + 1})
	if err != nil {
		return nil, nil, fmt.Errorf("trips: list: %w", err)
	}
	var next *int64
	if len(rows) > int(limit) {
		rows = rows[:limit]
		n := rows[limit-1].ID
		next = &n
	}
	out := make([]Trip, 0, len(rows))
	for _, r := range rows {
		out = append(out, from(tenantq.GetTripRow(r)))
	}
	return out, next, nil
}

func load(ctx context.Context, q *tenantq.Queries, p *auth.Principal, id int64) (tenantq.GetTripRow, error) {
	r, err := q.GetTrip(ctx, id, p.Scope())
	if errors.Is(err, pgx.ErrNoRows) {
		return r, errNotFound
	}
	if err != nil {
		return r, fmt.Errorf("trips: get: %w", err)
	}
	return r, nil
}

func getTrip(ctx context.Context, id int64) (*Trip, error) {
	p, q, err := reader(ctx)
	if err != nil {
		return nil, err
	}
	r, err := load(ctx, q, p, id)
	if err != nil {
		return nil, err
	}
	t := from(r)
	return &t, nil
}

// tripScans is the trip's cabin-scan lists (M8R.13, docs/05 §3) with the students' names, and the route's students
// so the portal can show who a scan didn't read. Two queries after the trip's scope check.
func tripScans(ctx context.Context, id int64) (*TripScans, error) {
	p, q, err := reader(ctx)
	if err != nil {
		return nil, err
	}
	r, err := load(ctx, q, p, id)
	if err != nil {
		return nil, err
	}
	lists, err := q.TripScanLists(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("trips: scan lists: %w", err)
	}
	var ids []int64
	for _, l := range lists {
		ids = append(ids, l.StudentIds...)
	}
	if ids == nil {
		ids = []int64{}
	}
	studs, err := q.TripScanStudents(ctx, r.RouteID, ids)
	if err != nil {
		return nil, fmt.Errorf("trips: scan students: %w", err)
	}
	byID := make(map[int64]tenantq.TripScanStudentsRow, len(studs))
	out := &TripScans{Departure: []ScanList{}, RouteStudents: []RouteStudent{}, NotBoarded: []TripNotBoardedItem{}}
	for _, s := range studs {
		byID[s.ID] = s
		if s.OnRoute {
			out.RouteStudents = append(out.RouteStudents, RouteStudent{ID: s.ID, Name: s.Name})
		}
	}
	for _, l := range lists {
		sl := ScanList{Why: l.Kind, At: l.At, Known: l.Known, UnknownCards: l.UnknownCards, Students: []ScanStudent{}}
		for _, sid := range l.StudentIds {
			if s, ok := byID[sid]; ok {
				sl.Students = append(sl.Students, ScanStudent{ID: s.ID, Name: s.Name, OnRoute: s.OnRoute})
			}
		}
		if l.Kind == "arrived" {
			out.Arrived = &sl
		} else {
			out.Departure = append(out.Departure, sl)
		}
	}
	notBoarded, err := q.TripNotBoarded(ctx, p.Scope(), id)
	if err != nil {
		return nil, fmt.Errorf("trips: not boarded: %w", err)
	}
	for _, nb := range notBoarded {
		out.NotBoarded = append(out.NotBoarded, TripNotBoardedItem{
			StudentID:        nb.StudentID,
			StudentName:      nb.StudentName,
			At:               nb.At,
			ClearedAt:        nb.ClearedAt,
			ClearedVehicleID: nb.ClearedVehicleID,
			ClearedBusLabel:  nb.ClearedBusLabel,
			ClearedTripID:    nb.ClearedTripID,
		})
	}
	return out, nil
}

// addTrip makes a scheduled trip for the route and day, or brings back that day's cancelled one (docs/05 §1). Locks
// campus → route, the order a campus edit takes (it updates the campus, then its routes).
func addTrip(ctx context.Context, in TripAdd) (*Trip, bool, error) {
	p, q, err := writer(ctx)
	if err != nil {
		return nil, false, err
	}
	day, ok := dateIn(in.ServiceDate)
	if !ok {
		return nil, false, errDate
	}
	campus, err := q.TripRouteCampus(ctx, in.RouteID, p.Scope())
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, errRouteNotFound
	}
	if err != nil {
		return nil, false, fmt.Errorf("trips: route: %w", err)
	}
	active, err := q.LockCampusActive(ctx, campus)
	if err != nil {
		return nil, false, fmt.Errorf("trips: lock campus: %w", err)
	}
	if !active {
		return nil, false, errCampusInactive
	}
	lr, err := q.LockTripRoute(ctx, day, in.RouteID)
	if err != nil {
		return nil, false, fmt.Errorf("trips: lock route: %w", err)
	}
	switch {
	case lr.CampusID != campus:
		return nil, false, errRouteChanged // moved between the two reads; the form retries
	case !lr.InRange:
		return nil, false, errDate
	case !lr.IsActive:
		return nil, false, errRouteInactive
	case lr.VehicleID == nil:
		return nil, false, errNoVehicle
	}
	row, err := q.AddTrip(ctx, day, in.RouteID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, errExists
	}
	if err != nil {
		return nil, false, fmt.Errorf("trips: add: %w", err)
	}
	r, err := load(ctx, q, p, row.ID)
	if err != nil {
		return nil, false, err
	}
	t := from(r)
	action, verb := "trip.added", "Added"
	if row.Restored {
		action, verb = "trip.restored", "Brought back"
	}
	if err := audit.Record(ctx, q, p, audit.Entry{Action: action, Entity: "trip", EntityID: t.ID,
		Summary: fmt.Sprintf("%s trip %s (%s, %s) on %s", verb, t.Route.Code, t.Route.Direction, t.Route.Shift,
			t.ServiceDate),
		Changes: map[string]any{"after": t}}); err != nil {
		return nil, false, err
	}
	return &t, row.Restored, nil
}

func cancelTrip(ctx context.Context, id int64, in TripCancel) (*Trip, error) {
	p, q, err := writer(ctx)
	if err != nil {
		return nil, err
	}
	reason := strings.Join(strings.Fields(in.Reason), " ")
	if reason == "" {
		return nil, errValue
	}
	before, err := load(ctx, q, p, id)
	if err != nil {
		return nil, err
	}
	if before.Status != "scheduled" {
		return nil, errNotScheduled
	}
	if _, err := q.CancelTrip(ctx, reason, id, in.Version); errors.Is(err, pgx.ErrNoRows) {
		if now, err := load(ctx, q, p, id); err == nil && now.Status != "scheduled" {
			return nil, errNotScheduled
		}
		return nil, errChanged
	} else if err != nil {
		return nil, fmt.Errorf("trips: cancel: %w", err)
	}
	var notified int64
	if !in.Replaced { // the riders' guardians, in this tx (docs/05 §6); a replaced trip's children still get a bus
		if notified, err = q.QueueTripCancelled(ctx, []int64{id}); err != nil {
			return nil, fmt.Errorf("trips: notify: %w", err)
		}
	}
	r, err := load(ctx, q, p, id)
	if err != nil {
		return nil, err
	}
	t := from(r)
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "trip.cancelled", Entity: "trip", EntityID: t.ID,
		Summary: fmt.Sprintf("Cancelled trip %s (%s) on %s: %s", t.Route.Code, t.Route.Direction, t.ServiceDate, reason),
		Changes: map[string]any{"reason": reason, "replaced": in.Replaced, "guardians_notified": notified}}); err != nil {
		return nil, err
	}
	return &t, nil
}

// overrideInspection lets a scheduled trip whose latest inspection failed start (docs/05 §1), resolving its
// inspection_failed alert. The driver still starts it from the app.
func overrideInspection(ctx context.Context, id int64, in InspectionOverride) (*Trip, error) {
	p, q, err := writer(ctx)
	if err != nil {
		return nil, err
	}
	reason := strings.Join(strings.Fields(in.Reason), " ")
	if reason == "" {
		return nil, errValue
	}
	before, err := load(ctx, q, p, id)
	if err != nil {
		return nil, err
	}
	if err := overrideAllowed(before); err != nil {
		return nil, err
	}
	if _, err := q.OverrideInspection(ctx, p.UserID, reason, id, in.Version); errors.Is(err, pgx.ErrNoRows) {
		if now, err := load(ctx, q, p, id); err == nil {
			if err := overrideAllowed(now); err != nil {
				return nil, err
			}
		}
		return nil, errChanged
	} else if err != nil {
		return nil, fmt.Errorf("trips: override: %w", err)
	}
	if _, err := q.ResolveInspectionAlert(ctx, p.UserID, "Allowed to start: "+reason, id); err != nil {
		return nil, fmt.Errorf("trips: resolve alert: %w", err)
	}
	r, err := load(ctx, q, p, id)
	if err != nil {
		return nil, err
	}
	t := from(r)
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "trip.inspection_overridden", Entity: "trip", EntityID: t.ID,
		Summary: fmt.Sprintf("Allowed trip %s on %s to start after a failed inspection: %s", t.Route.Code,
			t.ServiceDate, reason),
		Changes: map[string]any{"reason": reason}}); err != nil {
		return nil, err
	}
	return &t, nil
}

func overrideAllowed(r tenantq.GetTripRow) error {
	switch {
	case r.Status != "scheduled":
		return errNotInspectable
	case r.InspectionOk == nil || *r.InspectionOk || r.InspectionOverrideAt != nil:
		return errNotFailed
	}
	return nil
}

// lockTrip is the trip in the caller's scope, locked (out of scope → 404).
func lockTrip(ctx context.Context, q *tenantq.Queries, p *auth.Principal, id int64) (tenantq.LockSchoolTripRow, error) {
	t, err := q.LockSchoolTrip(ctx, id, p.Scope())
	if errors.Is(err, pgx.ErrNoRows) {
		return t, errNotFound
	}
	if err != nil {
		return t, fmt.Errorf("trips: lock: %w", err)
	}
	return t, nil
}

// startTrip runs today's scheduled trip from now for the school (started_by admin; docs/05 §1, M8R.16), under the
// driver's start rules: the bus runs one trip at a time (another running → 409 trip_running unless endRunning, which
// completes it, ended_by auto), the riders' guardians get trip_started, ingest queues TRIP_START. No inspection yet
// is fine (the driver may not use the app); a failed one must be allowed first (human decision 2026-12-21).
func startTrip(ctx context.Context, id int64, in TripStart) (*Trip, error) {
	p, q, err := writer(ctx)
	if err != nil {
		return nil, err
	}
	t, err := lockTrip(ctx, q, p, id)
	if err != nil {
		return nil, err
	}
	switch {
	case t.Status != "scheduled":
		return nil, errNotStartable
	case !t.IsToday:
		return nil, errNotToday
	case t.InspectionOk != nil && !*t.InspectionOk && !t.Overridden:
		return nil, errInspectionFailed
	case t.Version != in.Version:
		return nil, errChanged
	}
	if err := tripbus.Free(ctx, q, p, t.VehicleID, id, p.Scope(), in.EndRunning,
		"another trip was started on the bus from the portal"); err != nil {
		return nil, err
	}
	if _, err := q.StartTripByAdmin(ctx, id, in.Version); errors.Is(err, pgx.ErrNoRows) {
		return nil, errChanged // locked and checked above: can't happen
	} else if err != nil {
		return nil, fmt.Errorf("trips: start: %w", err)
	}
	if _, err := q.QueueTripStarted(ctx, id); err != nil {
		return nil, fmt.Errorf("trips: started push: %w", err)
	}
	if err := q.NotifyTrips(ctx); err != nil {
		return nil, fmt.Errorf("trips: notify: %w", err)
	}
	r, err := load(ctx, q, p, id)
	if err != nil {
		return nil, err
	}
	out := from(r)
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "trip.started", Entity: "trip", EntityID: id,
		Summary: fmt.Sprintf("Started trip %s on %s from the portal", out.Route.Code, out.ServiceDate),
		Changes: map[string]any{"started_by": "admin", "inspection_ok": t.InspectionOk,
			"override": t.Overridden}}); err != nil {
		return nil, err
	}
	return &out, nil
}

// endTrip completes a running trip now for the school (ended_by admin; M8R.16), any day's (one left running too):
// the arrived_school push as the driver's end, ingest queues TRIP_END.
func endTrip(ctx context.Context, id int64, in TripEnd) (*Trip, error) {
	p, q, err := writer(ctx)
	if err != nil {
		return nil, err
	}
	t, err := lockTrip(ctx, q, p, id)
	if err != nil {
		return nil, err
	}
	switch {
	case t.Status != "started":
		return nil, errNotStarted
	case t.Version != in.Version:
		return nil, errChanged
	}
	if _, err := q.EndTripByAdmin(ctx, id, in.Version); errors.Is(err, pgx.ErrNoRows) {
		return nil, errChanged // locked and checked above: can't happen
	} else if err != nil {
		return nil, fmt.Errorf("trips: end: %w", err)
	}
	if _, err := q.QueueArrivedSchool(ctx, id); err != nil {
		return nil, fmt.Errorf("trips: arrived push: %w", err)
	}
	if err := q.NotifyTrips(ctx); err != nil {
		return nil, fmt.Errorf("trips: notify: %w", err)
	}
	r, err := load(ctx, q, p, id)
	if err != nil {
		return nil, err
	}
	out := from(r)
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "trip.ended", Entity: "trip", EntityID: id,
		Summary: fmt.Sprintf("Ended trip %s on %s from the portal", out.Route.Code, out.ServiceDate),
		Changes: map[string]any{"ended_by": "admin"}}); err != nil {
		return nil, err
	}
	return &out, nil
}

func clockString(t pgtype.Time) string {
	m := t.Microseconds / 6e7
	return fmt.Sprintf("%02d:%02d", m/60, m%60)
}

func crewRef(id *int64, name *string) *CrewRef {
	if id == nil {
		return nil
	}
	c := &CrewRef{ID: *id}
	if name != nil {
		c.Name = *name
	}
	return c
}

func from(r tenantq.GetTripRow) Trip {
	return Trip{ID: r.ID, ServiceDate: r.ServiceDate.Time.Format(time.DateOnly), Status: r.Status,
		Route: TripRoute{ID: r.RouteID, Code: r.RouteCode, Name: r.RouteName, Direction: r.Direction, Shift: r.Shift,
			PlannedStart: clockString(r.PlannedStart)},
		Vehicle: TripVehicle{ID: r.VehicleID, Label: r.VehicleLabel, RegNo: r.RegNo}, UnitUID: r.UnitUid,
		Driver: crewRef(r.DriverCrewID, r.DriverName), Attendant: crewRef(r.AttendantCrewID, r.AttendantName),
		StartedAt: r.StartedAt, StartedBy: r.StartedBy, EndedAt: r.EndedAt, EndedBy: r.EndedBy,
		CancelReason: r.CancelReason, InspectionOK: r.InspectionOk, OverrideAt: r.InspectionOverrideAt,
		OverrideReason: r.InspectionOverrideReason, DistanceM: r.DistanceM, Version: r.Version, CreatedAt: r.CreatedAt}
}
