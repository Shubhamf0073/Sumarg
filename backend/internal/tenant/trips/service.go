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
