package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/locks"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/platformq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/protocol"
)

// Event results of TRIP_START / TRIP_END (unit_events.result).
const (
	resultTripStart = "trip_start"
	resultTripEnd   = "trip_end"
	resultIgnored   = "ignored"
)

// tripEvent applies a unit's TRIP_START / TRIP_END (docs/05 §1) in the batch's transaction. The server decides: only
// this bus's trip of the event's IST day (or the day before) is acted on, at the event's time. TRIP_START starts a
// scheduled trip — no inspection gate, the bus is already moving — after ending the bus's other running trip
// (ended_by auto) if that one started before the event; TRIP_END ends the running trip. Anything else (another
// bus's or a stale id, a trip already started or ended, a time before the trip's start) is stored as ignored.
// A change sends NOTIFY sf_trips: the follow-up re-checks the bus's no_trip taps.
func tripEvent(ctx context.Context, q *platformq.Queries, ev storedEvent, res *EventResult) error {
	var d protocol.TripDetail
	if err := json.Unmarshal(ev.D, &d); err != nil {
		return fmt.Errorf("trip event d: %w", err) // schema-validated; can't happen
	}
	day := serviceDate(ev.At)
	t, err := q.UnitTrip(ctx, platformq.UnitTripParams{TenantID: ev.tenant, ID: d.Trip, VehicleID: ev.bus,
		DayBefore: pgtype.Date{Time: day.AddDate(0, 0, -1), Valid: true}, Day: pgtype.Date{Time: day, Valid: true}})
	if errors.Is(err, pgx.ErrNoRows) {
		return ignoreTripEvent(ctx, q, ev, nil, res)
	}
	if err != nil {
		return err
	}
	if ev.Kind == protocol.KindTripEnd {
		if t.Status != "started" {
			return ignoreTripEvent(ctx, q, ev, &t.ID, res)
		}
		if _, err := q.EndTripAt(ctx, ev.At, "unit", ev.tenant, t.ID); errors.Is(err, pgx.ErrNoRows) {
			return ignoreTripEvent(ctx, q, ev, &t.ID, res) // before the trip started
		} else if err != nil {
			return err
		}
		if _, err := q.QueueArrivedSchoolPlatform(ctx, ev.Lat, ev.Lon, ev.tenant, t.ID); err != nil {
			return err
		}
		res.TripsEnded++
		return tripChanged(ctx, q, ev, resultTripEnd, t.ID)
	}

	if t.Status != "scheduled" {
		return ignoreTripEvent(ctx, q, ev, &t.ID, res) // the app (or an earlier event) started it already
	}
	if err := q.LockBusTripsPlatform(ctx, locks.BusTrips(ev.bus)); err != nil { // after the trip row, as the app
		return err
	}
	run, err := q.RunningTripOnBusPlatform(ctx, ev.tenant, ev.bus, t.ID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return err
	case run.StartedAt == nil || run.StartedAt.After(ev.At):
		return ignoreTripEvent(ctx, q, ev, &t.ID, res) // an old start replayed after the bus's newer trip
	default:
		if _, err := q.EndTripAt(ctx, ev.At, "auto", ev.tenant, run.ID); err != nil {
			return err
		}
		if _, err := q.QueueArrivedSchoolPlatform(ctx, ev.Lat, ev.Lon, ev.tenant, run.ID); err != nil {
			return err
		}
		res.TripsEnded++
	}
	if _, err := q.StartTripByUnit(ctx, ev.At, ev.tenant, t.ID); err != nil {
		return err // locked and scheduled: a no-row can't happen
	}
	if _, err := q.QueueTripStartedPlatform(ctx, ev.tenant, t.ID); err != nil {
		return err
	}
	res.TripsStarted++
	return tripChanged(ctx, q, ev, resultTripStart, t.ID)
}

func tripChanged(ctx context.Context, q *platformq.Queries, ev storedEvent, result string, trip int64) error {
	if err := q.NotifyTripsPlatform(ctx); err != nil {
		return err
	}
	return q.SetEventOutcome(ctx, result, &trip, ev.tenant, ev.id)
}

func ignoreTripEvent(ctx context.Context, q *platformq.Queries, ev storedEvent, trip *int64,
	res *EventResult) error {
	res.TripsIgnored++
	return q.SetEventOutcome(ctx, resultIgnored, trip, ev.tenant, ev.id)
}
