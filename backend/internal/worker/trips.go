package worker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/platformq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
)

// ist is India Standard Time: UTC+05:30 all year (no DST), so a fixed zone needs no tzdata in the image.
var ist = time.FixedZone("IST", 5*3600+30*60)

// tripRunAt is when the day's trips are made: 00:30 IST (docs/05 §1).
const tripRunAt = 30 * time.Minute

// ServiceDate is the IST calendar day of t, as a date at UTC midnight (what pgtype.Date stores).
func ServiceDate(t time.Time) time.Time {
	y, m, d := t.In(ist).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// NextTripRun is the first 00:30 IST strictly after t.
func NextTripRun(t time.Time) time.Time {
	y, m, d := t.In(ist).Date()
	next := time.Date(y, m, d, 0, 0, 0, 0, ist).Add(tripRunAt)
	if !next.After(t) {
		next = time.Date(y, m, d+1, 0, 0, 0, 0, ist).Add(tripRunAt)
	}
	return next
}

// TripPlanner creates each school day's trips (docs/05 §1): once when the worker starts (a run missed while it
// was down is made up; a second run adds nothing) and then at 00:30 IST every day. Before that it ends the trips of
// earlier days left running (EndStale); after it, it learns each stop's offset from the trips run so far (ETA).
type TripPlanner struct {
	DB    InPlatform
	Log   *slog.Logger
	Clock clock.Clock
}

// Run plans today, then sleeps until each next 00:30 IST. A failed run is logged and retried in a minute.
func (w TripPlanner) Run(ctx context.Context) error {
	for {
		now := w.Clock.Now()
		wait := NextTripRun(now).Sub(now)
		if _, err := w.EndStale(ctx, now); err != nil && ctx.Err() == nil {
			w.Log.ErrorContext(ctx, "ending stale trips failed", slog.Any("error", err))
			wait = min(wait, time.Minute)
		}
		if err := w.PlanDay(ctx, ServiceDate(now)); err != nil && ctx.Err() == nil {
			w.Log.ErrorContext(ctx, "trip planning failed", slog.Any("error", err))
			wait = min(wait, time.Minute)
		}
		if _, err := w.LearnOffsets(ctx, now); err != nil && ctx.Err() == nil {
			w.Log.ErrorContext(ctx, "learning stop offsets failed", slog.Any("error", err))
			wait = min(wait, time.Minute)
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil
		case <-t.C:
		}
	}
}

// EndStale completes the trips of earlier IST days still running at now (no app end, no unit TRIP_END), ended_by
// auto at the bus's last moving fix on the trip, or at their start without one (docs/05 §1). One statement for every
// school; the trips are platform rows named by their own tenant_id. Returns how many ended.
func (w TripPlanner) EndStale(ctx context.Context, now time.Time) (int, error) {
	var n int
	err := w.DB(ctx, func(tx pgx.Tx) error {
		q := platformq.New(tx)
		rows, err := q.EndStaleTrips(ctx, now, pgtype.Date{Time: ServiceDate(now), Valid: true})
		if err != nil {
			return err
		}
		n = len(rows)
		if n > 0 {
			return q.NotifyTripsPlatform(ctx)
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("trips: end stale: %w", err)
	}
	if n > 0 {
		w.Log.InfoContext(ctx, "trips left running ended", slog.Int("trips", n))
	}
	return n, nil
}

// learnDays: stop offsets are learnt from completed trips of this many days back (docs/05 §5: the last 10).
const learnDays = 60

// LearnOffsets sets every stop's learned_offset_s (docs/05 §5): the median time from trip start to arrival over its
// last 10 arrivals on completed trips, or NULL (the planned offset applies) until 3 exist. One statement for every
// school; returns how many stops changed.
func (w TripPlanner) LearnOffsets(ctx context.Context, now time.Time) (int, error) {
	var n int64
	err := w.DB(ctx, func(tx pgx.Tx) error {
		var err error
		n, err = platformq.New(tx).LearnStopOffsets(ctx,
			pgtype.Date{Time: ServiceDate(now).AddDate(0, 0, -learnDays), Valid: true})
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("trips: learn offsets: %w", err)
	}
	if n > 0 {
		w.Log.InfoContext(ctx, "stop offsets learnt", slog.Int64("stops", n))
	}
	return int(n), nil
}

// PlanDay creates the trips of date for every school, one transaction per school, so one school's failure
// doesn't hold back the others (the first error is returned after trying them all).
func (w TripPlanner) PlanDay(ctx context.Context, date time.Time) error {
	var schools []int64
	if err := w.DB(ctx, func(tx pgx.Tx) error {
		var err error
		schools, err = platformq.New(tx).TripPlanSchools(ctx)
		return err
	}); err != nil {
		return fmt.Errorf("trips: schools: %w", err)
	}
	day := pgtype.Date{Time: date, Valid: true}
	var first error
	for _, id := range schools {
		if ctx.Err() != nil {
			return nil
		}
		if err := w.planSchool(ctx, id, day); err != nil {
			w.Log.ErrorContext(ctx, "trip planning failed for a school", slog.Int64("tenant_id", id),
				slog.Any("error", err))
			if first == nil {
				first = err
			}
		}
	}
	return first
}

func (w TripPlanner) planSchool(ctx context.Context, tenant int64, day pgtype.Date) error {
	var created int64
	var noVehicle int32
	err := w.DB(ctx, func(tx pgx.Tx) error {
		q := platformq.New(tx)
		if _, err := q.LockSchoolSettings(ctx, tenant); errors.Is(err, pgx.ErrNoRows) {
			return nil // no settings, no trips
		} else if err != nil {
			return fmt.Errorf("lock settings: %w", err)
		}
		schoolDay, err := q.IsSchoolDay(ctx, day, tenant)
		if err != nil {
			return fmt.Errorf("school day: %w", err)
		}
		if !schoolDay {
			return nil // a weekday off or a holiday
		}
		if created, err = q.CreateDayTrips(ctx, day, tenant); err != nil {
			return fmt.Errorf("create: %w", err)
		}
		noVehicle, err = q.CountRoutesWithoutVehicle(ctx, tenant)
		return err
	})
	if err != nil {
		return fmt.Errorf("trips: school %d: %w", tenant, err)
	}
	if created > 0 {
		w.Log.InfoContext(ctx, "trips created", slog.Int64("tenant_id", tenant),
			slog.String("date", day.Time.Format(time.DateOnly)), slog.Int64("trips", created))
	}
	if noVehicle > 0 {
		w.Log.WarnContext(ctx, "routes without a vehicle get no trip", slog.Int64("tenant_id", tenant),
			slog.Int("routes", int(noVehicle)))
	}
	return nil
}
