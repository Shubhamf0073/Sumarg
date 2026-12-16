package trips

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/locks"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/audit"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/perms"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

var (
	errNotFound     = httpx.NewError(http.StatusNotFound, "not_found", "No such trip.")
	errNotToday     = httpx.NewError(http.StatusConflict, "trip_not_today", "Only today's trip can be started.")
	errNotScheduled = httpx.NewError(http.StatusConflict, "trip_not_scheduled",
		"This trip has already started, ended or been cancelled.")
	errNotStarted = httpx.NewError(http.StatusConflict, "trip_not_started", "This trip isn't running.")
	errInspection = httpx.NewError(http.StatusConflict, "inspection_required",
		"Complete the safety inspection before starting the trip.")
	errInspectionFailed = httpx.NewError(http.StatusConflict, "inspection_failed",
		"The inspection failed. The school must allow this trip to start, or fix the bus and inspect again.")
	errNoTx = errors.New("driver trips: no request transaction")
)

// driver checks the session may write as crew and takes the request transaction.
func driver(ctx context.Context) (*auth.Principal, *tenantq.Queries, error) {
	p, err := auth.RequireWrite(ctx, perms.CrewTrips)
	if err != nil {
		return nil, nil, err
	}
	tx, ok := db.TxFrom(ctx)
	if !ok {
		return nil, nil, errNoTx
	}
	return p, tenantq.New(tx), nil
}

// own is the trip, locked, if the caller is its driver (the attendant, or anyone else → 404).
func own(ctx context.Context, q *tenantq.Queries, p *auth.Principal, id int64) (tenantq.DriverTripRow, error) {
	t, err := q.DriverTrip(ctx, id, p.UserID)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, errNotFound
	}
	if err != nil {
		return t, fmt.Errorf("driver trips: load: %w", err)
	}
	return t, nil
}

func state(ctx context.Context, q *tenantq.Queries, id int64) (*TripState, error) {
	r, err := q.CrewTripState(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("driver trips: state: %w", err)
	}
	return &TripState{ID: r.ID, Status: r.Status, StartedAt: r.StartedAt, StartedBy: r.StartedBy,
		EndedAt: r.EndedAt, EndedBy: r.EndedBy, InspectionOK: r.InspectionOk, Overridden: r.Overridden}, nil
}

// failedItems lists the checks marked fail, in the form's order.
func failedItems(in Inspection) []string {
	var out []string
	for _, c := range []struct {
		k, v string
	}{{"tyres", in.Items.Tyres}, {"brakes", in.Items.Brakes}, {"lights", in.Items.Lights},
		{"emkit", in.Items.EmKit}, {"fire", in.Items.Fire}, {"firstaid", in.Items.FirstAid},
		{"other", in.Items.Other}} {
		if c.v != "ok" {
			out = append(out, c.k)
		}
	}
	return out
}

// inspect stores the driver's checklist (the latest counts) and moves the trip's gate. A failure raises the trip's
// inspection_failed alert once (staff pushed when it is raised or reopened); a passing re-check resolves it.
func inspect(ctx context.Context, id int64, in Inspection) (*TripState, error) {
	p, q, err := driver(ctx)
	if err != nil {
		return nil, err
	}
	t, err := own(ctx, q, p, id)
	if err != nil {
		return nil, err
	}
	if t.Status != "scheduled" {
		return nil, errNotScheduled
	}
	if !t.IsToday {
		return nil, errNotToday
	}
	failed := failedItems(in)
	passed := len(failed) == 0
	items, err := json.Marshal(in.Items)
	if err != nil {
		return nil, err
	}
	notes := strings.TrimSpace(in.Notes)
	if err := q.SaveInspection(ctx, items, passed, notes, id); err != nil {
		return nil, fmt.Errorf("driver trips: save inspection: %w", err)
	}
	if err := q.SetTripInspection(ctx, passed, id); err != nil {
		return nil, fmt.Errorf("driver trips: set inspection: %w", err)
	}
	if passed {
		if _, err := q.ResolveInspectionAlert(ctx, p.UserID, "Passed on a re-check", id); err != nil {
			return nil, fmt.Errorf("driver trips: resolve alert: %w", err)
		}
	} else {
		details, err := json.Marshal(map[string]any{"failed": failed})
		if err != nil {
			return nil, err
		}
		a, err := q.RaiseInspectionAlert(ctx, details, id)
		if err != nil {
			return nil, fmt.Errorf("driver trips: alert: %w", err)
		}
		if a.Fresh { // raised or reopened: the staff are told (M4.3b)
			if _, err := q.QueueInspectionStaffPush(ctx, a.ID); err != nil {
				return nil, fmt.Errorf("driver trips: alert push: %w", err)
			}
		}
	}
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "trip.inspected", Entity: "trip", EntityID: id,
		Summary: inspectionSummary(failed), Changes: map[string]any{"passed": passed, "failed": failed}}); err != nil {
		return nil, err
	}
	return state(ctx, q, id)
}

func inspectionSummary(failed []string) string {
	if len(failed) == 0 {
		return "Inspection passed"
	}
	return "Inspection failed: " + strings.Join(failed, ", ")
}

// start runs today's scheduled trip from now (docs/05 §1): a passed inspection or the school's override first. The
// bus runs one trip at a time: another trip still running ends first, but only once the driver confirmed it
// (endRunning) — otherwise 409 trip_running naming it. A trip the driver already started → its state (a retry).
func start(ctx context.Context, id int64, endRunning bool) (*TripState, error) {
	p, q, err := driver(ctx)
	if err != nil {
		return nil, err
	}
	t, err := own(ctx, q, p, id)
	if err != nil {
		return nil, err
	}
	switch {
	case t.Status == "started" && t.StartedBy != nil && *t.StartedBy == "driver_app":
		return state(ctx, q, id) // the app retried after a lost answer
	case t.Status != "scheduled":
		return nil, errNotScheduled
	case !t.IsToday:
		return nil, errNotToday
	case t.InspectionOk == nil && !t.Overridden:
		return nil, errInspection
	case t.InspectionOk != nil && !*t.InspectionOk && !t.Overridden:
		return nil, errInspectionFailed
	}
	if err := q.LockBusTrips(ctx, locks.BusTrips(t.VehicleID)); err != nil {
		return nil, fmt.Errorf("driver trips: lock bus: %w", err)
	}
	run, err := q.RunningTripOnBus(ctx, t.VehicleID, id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return nil, fmt.Errorf("driver trips: running: %w", err)
	case !endRunning:
		return nil, runningErr(run)
	default:
		_, err = q.AutoEndTrip(ctx, run.ID)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			// its own driver ended it meanwhile: the bus is free
		case err != nil:
			return nil, fmt.Errorf("driver trips: end running: %w", err)
		default:
			if _, err := q.QueueArrivedSchool(ctx, run.ID); err != nil {
				return nil, fmt.Errorf("driver trips: arrived push: %w", err)
			}
			err = audit.Record(ctx, q, p, audit.Entry{Action: "trip.ended", Entity: "trip", EntityID: run.ID,
				Summary: fmt.Sprintf("Ended trip %s: the driver started another trip on the bus", run.RouteCode),
				Changes: map[string]any{"ended_by": "auto", "for_trip": id}})
			if err != nil {
				return nil, err
			}
		}
	}
	if _, err := q.StartTripByDriver(ctx, id); errors.Is(err, pgx.ErrNoRows) {
		return nil, errNotScheduled // locked above: can't happen
	} else if err != nil {
		return nil, fmt.Errorf("driver trips: start: %w", err)
	}
	if _, err := q.QueueTripStarted(ctx, id); err != nil {
		return nil, fmt.Errorf("driver trips: started push: %w", err)
	}
	if err := q.NotifyTrips(ctx); err != nil {
		return nil, fmt.Errorf("driver trips: notify: %w", err)
	}
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "trip.started", Entity: "trip", EntityID: id,
		Summary: "Started the trip", Changes: map[string]any{"started_by": "driver_app",
			"override": t.Overridden}}); err != nil {
		return nil, err
	}
	return state(ctx, q, id)
}

// runningErr is the 409 that asks the driver to confirm ending the bus's running trip.
func runningErr(r tenantq.RunningTripOnBusRow) *httpx.Error {
	since := ""
	if r.StartedAt != nil {
		since = " (started " + r.StartedAt.In(clock.IST).Format("3:04 PM") + ")"
	}
	return httpx.NewError(http.StatusConflict, "trip_running",
		fmt.Sprintf("This bus is still running %s%s. Start anyway to end it.", r.RouteCode, since))
}

// end completes the driver's running trip now. A trip the driver already ended → its state (a retry).
func end(ctx context.Context, id int64) (*TripState, error) {
	p, q, err := driver(ctx)
	if err != nil {
		return nil, err
	}
	t, err := own(ctx, q, p, id)
	if err != nil {
		return nil, err
	}
	switch {
	case t.Status == "completed" && t.EndedBy != nil && *t.EndedBy == "driver_app":
		return state(ctx, q, id)
	case t.Status != "started":
		return nil, errNotStarted
	}
	if _, err := q.EndTripByDriver(ctx, id); errors.Is(err, pgx.ErrNoRows) {
		return nil, errNotStarted // locked above: can't happen
	} else if err != nil {
		return nil, fmt.Errorf("driver trips: end: %w", err)
	}
	if _, err := q.QueueArrivedSchool(ctx, id); err != nil {
		return nil, fmt.Errorf("driver trips: arrived push: %w", err)
	}
	if err := q.NotifyTrips(ctx); err != nil {
		return nil, fmt.Errorf("driver trips: notify: %w", err)
	}
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "trip.ended", Entity: "trip", EntityID: id,
		Summary: "Ended the trip", Changes: map[string]any{"ended_by": "driver_app"}}); err != nil {
		return nil, err
	}
	return state(ctx, q, id)
}
