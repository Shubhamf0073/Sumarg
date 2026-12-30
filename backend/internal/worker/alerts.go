package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/eta"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/platformq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
)

const (
	alertEvery = time.Minute
	// liveFresh: a running trip's delay is judged only while its bus's live position is this recent, so a unit
	// replaying its backlog (or silent: unit_offline) isn't taken for a late bus.
	liveFresh = 2 * time.Minute
	// alertPatchSince: late_start / unit_offline alerts this recent still get started_at / back_at.
	alertPatchSince = 36 * time.Hour
)

// AlertClock raises the alerts that come from time passing (M4.3b, docs/05 §1, §4; human decisions 2026-12-16), and
// queues the parents' "approaching" pushes (M4.4, docs/05 §5):
// late_start (high, staff pushed), unit_offline (high on a started trip, staff pushed; else normal) and delay (normal, + parent 'delay' rows), for every
// school, every minute. Each alert stays open for staff when its condition clears; the clear time goes into its
// details (started_at, back_at). It also repeats the staff pushes of every SOS not yet acknowledged (M4.5, docs/05 §7).
type AlertClock struct {
	DB    InPlatform
	Log   *slog.Logger
	Clock clock.Clock
}

// AlertResult is what one Check did.
type AlertResult struct {
	LateStarts  int // late_start alerts raised
	Offline     int // unit_offline alerts raised
	Delays      int // delay alerts raised or moved to another stop/lateness
	DelayPushes int // parent 'delay' rows queued
	Approaches  int // parent 'approaching' rows queued
	SOSPushes   int // staff 'sos' rows queued for SOS alerts still not acknowledged (M4.5)
}

// Run checks at start and then every minute until ctx ends; a failed check is logged and tried again next minute.
func (w AlertClock) Run(ctx context.Context) error {
	t := time.NewTicker(alertEvery)
	defer t.Stop()
	for {
		if _, err := w.Check(ctx, w.Clock.Now()); err != nil && ctx.Err() == nil {
			w.Log.ErrorContext(ctx, "time alerts failed", slog.Any("error", err))
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

// Check runs the checks at now (tests call it directly with their own now); one failing doesn't stop the
// others.
func (w AlertClock) Check(ctx context.Context, now time.Time) (AlertResult, error) {
	var out AlertResult
	var errs [4]error
	out.SOSPushes, errs[3] = w.sosRepeats(ctx, now) // first: an SOS must not wait on the other checks
	out.LateStarts, errs[0] = w.lateStarts(ctx, now)
	out.Offline, errs[1] = w.unitsOffline(ctx, now)
	out.Delays, out.DelayPushes, out.Approaches, errs[2] = w.delays(ctx, now)
	return out, errors.Join(errs[:]...)
}

// sosRepeat: an SOS still open pushes its staff again once its last round is this old (the clock ticks every
// minute; the slack keeps a slightly early tick from skipping a round).
const sosRepeat = 55 * time.Second

// sosRepeats queues another round of staff pushes for every SOS still open — until a human acknowledges it, no cap
// (human decisions 2026-12-16).
func (w AlertClock) sosRepeats(ctx context.Context, now time.Time) (int, error) {
	var n int64
	err := w.DB(ctx, func(tx pgx.Tx) error {
		var err error
		n, err = platformq.New(tx).QueueSOSRepeats(ctx, now, now.Add(-sosRepeat))
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("alerts: sos repeats: %w", err)
	}
	return int(n), nil
}

func (w AlertClock) lateStarts(ctx context.Context, now time.Time) (int, error) {
	n := 0
	err := w.DB(ctx, func(tx pgx.Tx) error {
		q := platformq.New(tx)
		rows, err := q.RaiseLateStarts(ctx, pgtype.Date{Time: ServiceDate(now), Valid: true}, now)
		if err != nil {
			return err
		}
		n = len(rows)
		for _, r := range rows { // high: the campus's owner/admin/transport managers are pushed
			if _, err := q.QueueAlertStaffPush(ctx, r.TenantID, r.ID); err != nil {
				return err
			}
		}
		_, err = q.LateStartsStarted(ctx, now.Add(-alertPatchSince))
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("alerts: late start: %w", err)
	}
	return n, nil
}

func (w AlertClock) unitsOffline(ctx context.Context, now time.Time) (int, error) {
	n := 0
	day := ServiceDate(now)
	err := w.DB(ctx, func(tx pgx.Tx) error {
		q := platformq.New(tx)
		rows, err := q.RaiseUnitOffline(ctx, pgtype.Date{Time: day.AddDate(0, 0, -1), Valid: true},
			pgtype.Date{Time: day, Valid: true}, now)
		if err != nil {
			return err
		}
		n = len(rows)
		for _, r := range rows { // high on a started trip: staff pushed (a normal one queues nothing)
			if _, err := q.QueueAlertStaffPush(ctx, r.TenantID, r.ID); err != nil {
				return err
			}
		}
		_, err = q.UnitsBackOnline(ctx, now.Add(-alertPatchSince))
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("alerts: unit offline: %w", err)
	}
	return n, nil
}

// LateStop is a stop ahead whose ETA is later than its plan by at least the school's delay_alert_minutes.
type LateStop struct {
	StopID  int64     `json:"stop_id"`
	Name    string    `json:"-"`
	LateMin int       `json:"late_min"`
	ETA     time.Time `json:"eta"`
	Planned time.Time `json:"-"`
}

// LateStops decides a running trip's delay (docs/05 §1; human decision 2026-12-16): the stops not reached yet, in
// route order, with their ETA (internal/shared/eta, as the apps show it) against their plan — the route's planned
// start + the stop's offset (learned, else planned). Only when the next of them is late by ≥ the school's
// delay_alert_minutes is the trip delayed; then every stop ahead that late is returned (the next one first).
// rows: one trip's stops in route order (DelayTripStops).
func LateStops(rows []platformq.DelayTripStopsRow, now time.Time) []LateStop {
	if len(rows) == 0 {
		return nil
	}
	stops := make([]eta.Stop, len(rows))
	for i, r := range rows {
		stops[i] = eta.Stop{ID: r.StopID, OffsetS: int(r.OffsetS), Arrived: r.ArrivedAt, Departed: r.DepartedAt,
			Skipped: r.Skipped}
	}
	p := eta.Compute(stops, rows[0].StartedAt, now)
	limit := time.Duration(rows[0].DelayAlertMinutes) * time.Minute
	var out []LateStop
	first := true
	for i, r := range rows {
		if p.ETA[i] == nil || r.ArrivedAt != nil { // behind the bus, skipped, or the bus is there now
			continue
		}
		planned := rows[0].PlannedStart.Add(time.Duration(r.OffsetS) * time.Second)
		late := p.ETA[i].Sub(planned)
		if late >= limit {
			out = append(out, LateStop{StopID: r.StopID, Name: r.StopName, LateMin: int(math.Round(late.Minutes())),
				ETA: *p.ETA[i], Planned: planned})
		} else if first {
			return nil // the next stop is on time: no delay now
		}
		first = false
	}
	return out
}

// approachM: a stop ahead within this distance of the bus is approached whatever its ETA (docs/05 §5).
const approachM = 1500.0

// ApproachStop is a stop ahead the bus is approaching: its ETA is within the school's approach_minutes, or — for the
// next stop not reached yet only (human decision 2026-12-16, after review: a loop route's later stop beside the start
// isn't "near") — the bus is within 1.5 km of it (docs/05 §5). Min is the ETA in whole minutes from now (at least 1).
type ApproachStop struct {
	StopID int64     `json:"stop_id"`
	Min    int       `json:"min"`
	ETA    time.Time `json:"eta"`
}

// ApproachStops are a running trip's stops not reached yet that the bus is approaching at now, in route order, with
// the same ETA as LateStops and the apps. rows: one trip's stops in route order (DelayTripStops).
func ApproachStops(rows []platformq.DelayTripStopsRow, now time.Time) []ApproachStop {
	if len(rows) == 0 || !rows[0].NotifyApproach {
		return nil
	}
	stops := make([]eta.Stop, len(rows))
	for i, r := range rows {
		stops[i] = eta.Stop{ID: r.StopID, OffsetS: int(r.OffsetS), Arrived: r.ArrivedAt, Departed: r.DepartedAt,
			Skipped: r.Skipped}
	}
	p := eta.Compute(stops, rows[0].StartedAt, now)
	within := time.Duration(rows[0].ApproachMinutes) * time.Minute
	var out []ApproachStop
	next := true // the first stop ahead not reached yet
	for i, r := range rows {
		if p.ETA[i] == nil || r.ArrivedAt != nil {
			continue
		}
		left := p.ETA[i].Sub(now)
		near := next && groundM(r.BusLat, r.BusLon, r.StopLat, r.StopLon) <= approachM
		next = false
		if left > within && !near {
			continue
		}
		out = append(out, ApproachStop{StopID: r.StopID, Min: max(1, int(math.Ceil(left.Minutes()))), ETA: *p.ETA[i]})
	}
	return out
}

// groundM is the distance in metres between two nearby points (equirectangular; ample at a few km).
func groundM(lat1, lon1, lat2, lon2 float64) float64 {
	const earthM, rad = 6371000.0, math.Pi / 180
	x := (lon2 - lon1) * rad * math.Cos((lat1+lat2)/2*rad) * earthM
	y := (lat2 - lat1) * rad * earthM
	return math.Hypot(x, y)
}

// delays raises or updates each late trip's delay alert and queues its parents' rows, and queues the "approaching"
// rows of the stops the bus is nearing (M4.4) — one transaction per trip and kind (a trip that fails is logged and
// tried again next minute).
func (w AlertClock) delays(ctx context.Context, now time.Time) (int, int, int, error) {
	var rows []platformq.DelayTripStopsRow
	err := w.DB(ctx, func(tx pgx.Tx) error {
		var err error
		rows, err = platformq.New(tx).DelayTripStops(ctx, now.Add(-liveFresh))
		return err
	})
	if err != nil {
		return 0, 0, 0, fmt.Errorf("alerts: delay: %w", err)
	}
	alerts, pushes, approaches := 0, 0, 0
	var first error
	for start := 0; start < len(rows); {
		end := start + 1
		for end < len(rows) && rows[end].TenantID == rows[start].TenantID && rows[end].TripID == rows[start].TripID {
			end++
		}
		trip := rows[start:end]
		start = end
		fail := func(msg string, err error) {
			w.Log.ErrorContext(ctx, msg, slog.Int64("tenant_id", trip[0].TenantID),
				slog.Int64("trip_id", trip[0].TripID), slog.Any("error", err))
			if first == nil {
				first = err
			}
		}
		if near := ApproachStops(trip, now); len(near) > 0 {
			n, err := w.approachTrip(ctx, trip[0], near)
			if ctx.Err() != nil {
				return alerts, pushes, approaches, ctx.Err()
			}
			if err != nil {
				fail("approaching push failed", err)
			}
			approaches += n
		}
		late := LateStops(trip, now)
		if len(late) == 0 {
			continue
		}
		a, n, err := w.delayTrip(ctx, trip[0], late, now)
		if err != nil {
			if ctx.Err() != nil {
				return alerts, pushes, approaches, ctx.Err()
			}
			fail("delay alert failed", err)
			continue
		}
		alerts += a
		pushes += n
	}
	return alerts, pushes, approaches, first
}

// approachTrip queues the trip's parent 'approaching' rows for the stops in near (once per trip, stop and guardian).
func (w AlertClock) approachTrip(ctx context.Context, trip platformq.DelayTripStopsRow, near []ApproachStop) (int, error) {
	stops, err := json.Marshal(near)
	if err != nil {
		return 0, err
	}
	var n int64
	err = w.DB(ctx, func(tx pgx.Tx) error {
		var err error
		n, err = platformq.New(tx).QueueApproachPush(ctx, stops, trip.TenantID, trip.TripID)
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("alerts: approaching trip %d: %w", trip.TripID, err)
	}
	return int(n), nil
}

// delayPushStops returns the late stops that trigger guardian delay pushes (nil when the school turned notify_delay off).
func delayPushStops(trip platformq.DelayTripStopsRow, late []LateStop) []LateStop {
	if !trip.NotifyDelay {
		return nil
	}
	return late
}

func (w AlertClock) delayTrip(ctx context.Context, trip platformq.DelayTripStopsRow, late []LateStop,
	now time.Time) (int, int, error) {
	next := late[0]
	details, err := json.Marshal(map[string]any{"stop_id": next.StopID, "stop": next.Name, "late_min": next.LateMin,
		"eta": next.ETA, "planned": next.Planned})
	if err != nil {
		return 0, 0, err
	}
	pushStops := delayPushStops(trip, late)
	var stops []byte
	if len(pushStops) > 0 {
		if stops, err = json.Marshal(pushStops); err != nil {
			return 0, 0, err
		}
	}
	var a, n int64
	err = w.DB(ctx, func(tx pgx.Tx) error {
		q := platformq.New(tx)
		var err error
		if a, err = q.UpsertDelayAlert(ctx, platformq.UpsertDelayAlertParams{TenantID: trip.TenantID,
			VehicleID: trip.VehicleID, TripID: trip.TripID, At: now, Details: details}); err != nil {
			return err
		}
		if len(pushStops) == 0 {
			return nil
		}
		n, err = q.QueueDelayPush(ctx, stops, trip.TenantID, trip.TripID)
		return err
	})
	if err != nil {
		return 0, 0, fmt.Errorf("alerts: delay trip %d: %w", trip.TripID, err)
	}
	return int(a), int(n), nil
}
