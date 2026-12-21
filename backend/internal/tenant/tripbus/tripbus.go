// Package tripbus holds the bus's one-running-trip rule (docs/05 §1) shared by the driver app's and the portal's trip
// start: lock the bus's trips, find another running trip, ask (409 trip_running) or end it (ended_by auto).
package tripbus

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/locks"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/audit"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

// Free makes the bus ready to start trip forTrip: it takes the bus's trip lock (after the trip row's, as everywhere),
// and if another trip is still running on it, either refuses with RunningErr or, once the caller confirmed
// (endRunning), completes that trip (ended_by auto), queues its arrived_school push and audits it with why
// ("the driver started another trip on the bus"). scope is a campus-scoped portal user's campus (nil: the driver,
// or an all-campus user): another campus's running trip is neither named nor ended for them (M8R.16a).
func Free(ctx context.Context, q *tenantq.Queries, p *auth.Principal, vehicleID, forTrip int64, scope *int64,
	endRunning bool, why string) error {
	if err := q.LockBusTrips(ctx, locks.BusTrips(vehicleID)); err != nil {
		return fmt.Errorf("tripbus: lock bus: %w", err)
	}
	run, err := q.RunningTripOnBus(ctx, vehicleID, forTrip)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil
	case err != nil:
		return fmt.Errorf("tripbus: running: %w", err)
	case scope != nil && run.CampusID != *scope:
		return errElsewhere
	case !endRunning:
		return RunningErr(run)
	}
	_, err = q.AutoEndTrip(ctx, run.ID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil // ended meanwhile: the bus is free
	case err != nil:
		return fmt.Errorf("tripbus: end running: %w", err)
	}
	if _, err := q.QueueArrivedSchool(ctx, run.ID); err != nil {
		return fmt.Errorf("tripbus: arrived push: %w", err)
	}
	return audit.Record(ctx, q, p, audit.Entry{Action: "trip.ended", Entity: "trip", EntityID: run.ID,
		Summary: fmt.Sprintf("Ended trip %s: %s", run.RouteCode, why),
		Changes: map[string]any{"ended_by": "auto", "for_trip": forTrip}})
}

var errElsewhere = httpx.NewError(http.StatusConflict, "trip_running_elsewhere",
	"This bus is running a trip of another campus. Ask a school-wide user or its driver to end it.")

// RunningErr is the 409 that asks the user to confirm ending the bus's running trip.
func RunningErr(r tenantq.RunningTripOnBusRow) *httpx.Error {
	since := ""
	if r.StartedAt != nil {
		since = " (started " + r.StartedAt.In(clock.IST).Format("3:04 PM") + ")"
	}
	return httpx.NewError(http.StatusConflict, "trip_running",
		fmt.Sprintf("This bus is still running %s%s. Start anyway to end it.", r.RouteCode, since))
}
