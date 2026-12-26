package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/locks"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/platformq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/protocol"
)

// TripsChannel is the NOTIFY channel a trip start or end sends on (driver app, unit event, worker), in its tx.
const TripsChannel = "sf_trips"

const (
	followEvery = 10 * time.Second // the follow-up also runs on every sf_trips notice
	// pokeCooldown coalesces rapid sf_trips notifications (e.g. 30 buses dwelling at campus gate posting GPS) so
	// TripFollowUp.Run never spins at 0 ms under DB_MAX_CONNS pressure.
	pokeCooldown = 500 * time.Millisecond
	// tripCommandTTL: a TRIP_START/TRIP_END is useful this long after the trip started/ended. Later, the retained
	// config (trip present or absent) is what a unit that was offline picks up.
	tripCommandTTL = 10 * time.Minute
	// recheckSince: no_trip taps this old are still re-checked (a trip of the tap's IST day or the day before).
	recheckSince = 36 * time.Hour
	// skipSince: trips completed this recently get their never-reached stops marked skipped (M4.2b).
	skipSince = 36 * time.Hour
	// completedFullEvery: this often the whole skipSince is scanned again, not only trips ended since the last
	// round — a unit's TRIP_END sets ended_at to the event's time, which a late (journal) batch puts far back.
	completedFullEvery = time.Minute
	followBatch        = 200
)

// TripFollowUp does what follows a trip's start or end outside the unit (M4.2, docs/05 §1, §3): it queues
// TRIP_START/TRIP_END for the bus's installed unit (once per unit and trip; unit_commands_trip), and re-runs the
// bus's no_trip taps that the started trip now takes through the tap logic — boarding and parent notices in the
// tap's own transaction, as if the trip had been running; and it marks the stops a completed trip never reached
// as skipped (trip_stops, M4.2b) and raises not_dropped for a from-school trip's riders still on board (M4.3b),
// whoever ended it. It runs every followEvery and when Poke is called (NOTIFY
// sf_trips), in ingest mode only (one process: the re-check's row lock makes a second one harmless).
type TripFollowUp struct {
	db    InPlatform
	clock clock.Clock
	log   *slog.Logger
	sent  func() // commands were queued: wake the broker's downlink (nil = wait for its tick)
	poke  chan struct{}
	// skippedTo: trips completed up to here have their unreached stops marked (zero = since start: skipSince back).
	skippedTo time.Time
	fullAt    time.Time // the last scan of the whole skipSince
}

// NewTripFollowUp builds the follow-up. sent may be nil.
func NewTripFollowUp(db InPlatform, clk clock.Clock, log *slog.Logger, sent func()) *TripFollowUp {
	return &TripFollowUp{db: db, clock: clk, log: log.With(slog.String("component", "trips")), sent: sent,
		poke: make(chan struct{}, 1)}
}

// Poke asks for a round now (never blocks; pokes during a round make one more round).
func (f *TripFollowUp) Poke() {
	select {
	case f.poke <- struct{}{}:
	default:
	}
}

// Run does a round at start, every followEvery and on each Poke (coalesced by pokeCooldown), until ctx ends.
func (f *TripFollowUp) Run(ctx context.Context) error {
	t := time.NewTicker(followEvery)
	defer t.Stop()
	for {
		if _, err := f.Round(ctx); err != nil && ctx.Err() == nil {
			f.log.ErrorContext(ctx, "ingest: trip follow-up", slog.Any("error", err))
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		case <-f.poke:
			timer := time.NewTimer(pokeCooldown)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil
			case <-timer.C:
			}
			// Drain any additional pokes coalesced during the cooldown window.
			select {
			case <-f.poke:
			default:
			}
		}
	}
}

// FollowResult is what one round did.
type FollowResult struct {
	AutoStarted int         // scheduled trips started automatically (M8R.26)
	AutoEnded   int         // running trips ended automatically on campus return + empty cabin (M8R.29)
	Commands    int         // TRIP_START/TRIP_END queued
	Rechecked   int         // no_trip reads (TAP, DOOR, moving SCAN) decided again
	Skipped     int         // trip_stops marked skipped
	NotDropped  int         // not_dropped alerts raised (M4.3b)
	NotOnBus    int         // not_on_bus alerts raised (M8R.14)
	Campus      int         // campus scans read before their from-school trip started, attached to it (M8R.13)
	Taps        EventResult // what they became
}

// Round auto-starts due trips, re-checks no_trip reads, auto-ends campus-returned empty trips, queues due commands,
// then follows completed trips, campus scans, and M8R.14 not_on_bus checks (tests call it directly).
func (f *TripFollowUp) Round(ctx context.Context) (FollowResult, error) {
	var out FollowResult
	var aerr, eerr error
	out.AutoStarted, aerr = f.autoStart(ctx)
	var err error
	out.Rechecked, out.Taps, err = f.recheck(ctx)
	out.AutoEnded, eerr = f.autoEnd(ctx)
	n, cerr0 := f.commands(ctx)
	out.Commands = n
	if cerr0 != nil {
		return out, errors.Join(aerr, err, eerr, cerr0)
	}
	if (n > 0 || out.AutoEnded > 0) && f.sent != nil {
		f.sent()
	}
	var serr, cerr, nerr error
	var since, now time.Time
	var full bool
	out.Skipped, out.NotDropped, since, now, full, serr = f.completed(ctx)
	out.Campus, cerr = f.campusScans(ctx)
	if cerr == nil {
		out.NotOnBus, nerr = f.notOnBus(ctx, since, now)
	}
	if serr == nil && cerr == nil && nerr == nil {
		f.skippedTo = now
		if full {
			f.fullAt = now
		}
	}
	return out, errors.Join(aerr, err, eerr, serr, cerr, nerr)
}

// autoEnd ends running trips whose bus has an unbroken known 0-card stop/empty cabin scan paired with an unbroken
// in-campus crew phone fix (M8R.29, docs/09 V37). Paginates via keyset (tenant_id, id) so lower-ID schools with
// unended candidate trips can never starve higher-ID schools. Each trip runs in its own tx locking locks.BusTrips
// (key space 2) strictly before the running trip row (global DAG: Row(T_scheduled) -> BusTrips -> Row(T_started)).
func (f *TripFollowUp) autoEnd(ctx context.Context) (int, error) {
	const maxAutoEndPages = 25
	now := f.clock.Now()
	dayBefore := pgtype.Date{Time: serviceDate(now).AddDate(0, 0, -1), Valid: true}
	var afterTenantID, afterID int64
	ended := 0
	var errs []error
	for range maxAutoEndPages {
		var rows []platformq.RunningTripsToAutoEndRow
		err := f.db(ctx, func(tx pgx.Tx) error {
			var err error
			rows, err = platformq.New(tx).RunningTripsToAutoEnd(ctx, dayBefore, afterTenantID, afterID)
			return err
		})
		if err != nil {
			return ended, fmt.Errorf("auto-end candidates: %w", err)
		}
		if len(rows) == 0 {
			break
		}
		for _, r := range rows {
			ok, err := tryAutoEndTrip(ctx, f.db, r.TenantID, r.ID, r.VehicleID, now)
			if err != nil {
				if ctx.Err() != nil {
					return ended, ctx.Err()
				}
				errs = append(errs, fmt.Errorf("trip %d: %w", r.ID, err))
				continue
			}
			if ok {
				ended++
			}
		}
		last := rows[len(rows)-1]
		afterTenantID, afterID = last.TenantID, last.ID
		if len(rows) < followBatch {
			break
		}
	}
	if len(errs) > 0 {
		return ended, fmt.Errorf("auto-end: %w", errors.Join(errs...))
	}
	return ended, nil
}

// autoStart starts today's scheduled trips whose planned_start has arrived (up to +2 h, no newer trip window active)
// when the bus already has an active-school card read in [planned_start - 30m, now] (M8R.26, docs/09 V37). Each trip
// runs in its own tx locking the scheduled trip before locks.BusTrips (key space 2).
func (f *TripFollowUp) autoStart(ctx context.Context) (int, error) {
	now := f.clock.Now()
	day := pgtype.Date{Time: serviceDate(now), Valid: true}
	var rows []platformq.ScheduledTripsToAutoStartRow
	err := f.db(ctx, func(tx pgx.Tx) error {
		var err error
		rows, err = platformq.New(tx).ScheduledTripsToAutoStart(ctx, now, day)
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("auto-start candidates: %w", err)
	}
	started := 0
	var errs []error
	for _, r := range rows {
		var ok bool
		err := f.db(ctx, func(tx pgx.Tx) error {
			q := platformq.New(tx)
			if _, err := q.LockScheduledTripForAutoStart(ctx, platformq.LockScheduledTripForAutoStartParams{
				TenantID:  r.TenantID,
				ID:        r.ID,
				VehicleID: r.VehicleID,
				Day:       day,
				Now:       now,
			}); errors.Is(err, pgx.ErrNoRows) {
				return nil
			} else if err != nil {
				return err
			}
			var err error
			ok, err = autoStartTripLocked(ctx, q, r.TenantID, r.VehicleID, r.ID, r.StartAt, nil, nil, nil)
			return err
		})
		if err != nil {
			if ctx.Err() != nil {
				return started, ctx.Err()
			}
			errs = append(errs, fmt.Errorf("trip %d: %w", r.ID, err))
			continue
		}
		if ok {
			started++
		}
	}
	if len(errs) > 0 {
		return started, fmt.Errorf("auto-start: %w", errors.Join(errs...))
	}
	return started, nil
}

// campusScans attaches to a started from-school trip the campus scans (camp, dep) its bus read before the start,
// within the trip's window, as no_trip taps are re-checked (M8R.13; human decision 2026-12-22): they join its
// departure list only — no boarding. One statement for every school; each row names its own tenant; idempotent.
func (f *TripFollowUp) campusScans(ctx context.Context) (int, error) {
	var n int64
	err := f.db(ctx, func(tx pgx.Tx) error {
		var err error
		n, err = platformq.New(tx).AttachCampusScans(ctx, f.clock.Now().Add(-recheckSince))
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("campus scans: %w", err)
	}
	return int(n), nil
}

// completed follows the trips completed recently (one statement each for every school; each row names its trip's
// own tenant): their active stops the bus never reached are marked skipped, and a from-school trip's students whose
// latest boarding is a board get a not_dropped alert (high, staff pushed; parents aren't told — docs/05 §3, M4.3b).
// A tap replayed after the trip ended can't undo the alert: staff check it.
// Most rounds scan only trips that ended since the previous round (a minute's overlap for commits in flight); at
// start and every completedFullEvery, the whole skipSince — an end replayed late carries its own, older ended_at
// (both writes are idempotent). Rounds run one at a time (Run), so the cursors need no lock.
func (f *TripFollowUp) completed(ctx context.Context) (int, int, time.Time, time.Time, bool, error) {
	now := f.clock.Now()
	since := now.Add(-skipSince)
	full := f.skippedTo.IsZero() || now.Sub(f.fullAt) >= completedFullEvery
	if !full {
		since = f.skippedTo.Add(-time.Minute)
	}
	var n int64
	var raised int
	err := f.db(ctx, func(tx pgx.Tx) error {
		q := platformq.New(tx)
		var err error
		if n, err = q.MarkSkippedStops(ctx, since); err != nil {
			return err
		}
		rows, err := q.RaiseNotDropped(ctx, since)
		if err != nil {
			return err
		}
		raised = len(rows)
		for _, r := range rows {
			if _, err := q.QueueAlertStaffPush(ctx, r.TenantID, r.ID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, 0, since, now, full, fmt.Errorf("completed trips: %w", err)
	}
	return int(n), raised, since, now, full, nil
}

// notOnBus judges M8R.14 "not on the bus" after completed and campusScans: to-school trips completed since since,
// and from-school trips running today or completed since since. Each trip runs in its own tx under
// locks.TenantNotOnBus (key space 4; no spaces 1–3 held here), so one school's lock never blocks another's.
func (f *TripFollowUp) notOnBus(ctx context.Context, since, now time.Time) (int, error) {
	type target struct{ tenantID, tripID int64 }
	var targets []target
	err := f.db(ctx, func(tx pgx.Tx) error {
		q := platformq.New(tx)
		toRows, err := q.ToSchoolTripsToJudge(ctx, since)
		if err != nil {
			return err
		}
		for _, r := range toRows {
			targets = append(targets, target{tenantID: r.TenantID, tripID: r.ID})
		}
		fromRows, err := q.FromSchoolTripsToJudge(ctx, pgtype.Date{Time: serviceDate(now), Valid: true}, since)
		if err != nil {
			return err
		}
		for _, r := range fromRows {
			targets = append(targets, target{tenantID: r.TenantID, tripID: r.ID})
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("not_on_bus candidates: %w", err)
	}
	raised := 0
	var errs []error
	for _, tgt := range targets {
		var n int
		err := f.db(ctx, func(tx pgx.Tx) error {
			q := platformq.New(tx)
			if err := q.LockTenantNotOnBus(ctx, locks.TenantNotOnBus(tgt.tenantID)); err != nil {
				return err
			}
			var err error
			n, err = judgeNotOnBusTripLocked(ctx, q, tgt.tenantID, tgt.tripID, now)
			return err
		})
		if err != nil {
			if ctx.Err() != nil {
				return raised, ctx.Err()
			}
			errs = append(errs, fmt.Errorf("trip %d: %w", tgt.tripID, err))
			continue
		}
		raised += n
	}
	if len(errs) > 0 {
		return raised, fmt.Errorf("not_on_bus judge: %w", errors.Join(errs...))
	}
	return raised, nil
}

// tripCommand is a TRIP_START/TRIP_END as stored (no id; ingest adds "c<id>" when sending), validated.
func tripCommand(typ string, trip, route int64, exp time.Time) ([]byte, error) {
	p := map[string]int64{"trip": trip}
	if typ == protocol.CmdTripStart {
		p["route"] = route
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(protocol.Command{V: 1, Type: typ, Exp: exp.Unix(), P: raw})
	if err != nil {
		return nil, err
	}
	if err := checkCommand(body); err != nil {
		return nil, err
	}
	return body, nil
}

func (f *TripFollowUp) commands(ctx context.Context) (int, error) {
	now := f.clock.Now()
	queued := 0
	err := f.db(ctx, func(tx pgx.Tx) error {
		queued = 0
		q := platformq.New(tx)
		due, err := q.TripCommandsDue(ctx, now.Add(-tripCommandTTL))
		if err != nil {
			return err
		}
		for _, d := range due {
			if d.At == nil {
				continue
			}
			exp := d.At.Add(tripCommandTTL)
			if !exp.After(now) {
				continue
			}
			body, err := tripCommand(d.Type, d.TripID, d.RouteID, exp)
			if err != nil {
				f.log.ErrorContext(ctx, "ingest: trip command not valid; not queued", slog.Int64("trip", d.TripID),
					slog.Any("error", err))
				continue // an id beyond the protocol's range: the retained config still carries the trip
			}
			n, err := q.EnqueueTripCommand(ctx, d.UnitID, body)
			if err != nil {
				return err
			}
			queued += int(n)
		}
		n, err := f.sosClears(ctx, q, now)
		queued += n
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("trip commands: %w", err)
	}
	return queued, nil
}

// sosClears queues SOS_CLEAR for the unit of each unit SOS a portal user asked to clear (M6.1, docs/05 §7), once:
// the alert keeps the command's id (clear_cmd_id). The command expires tripCommandTTL after the request; a request
// older than that is left (the user can ask again).
func (f *TripFollowUp) sosClears(ctx context.Context, q *platformq.Queries, now time.Time) (int, error) {
	due, err := q.SOSClearsDue(ctx, now.Add(-tripCommandTTL))
	if err != nil {
		return 0, err
	}
	queued := 0
	for _, d := range due {
		exp := d.RequestedAt.Add(tripCommandTTL)
		if !exp.After(now) {
			continue
		}
		body, err := sosClearCommand(exp)
		if err != nil {
			return queued, err
		}
		id, err := q.EnqueueUnitCommand(ctx, d.UnitID, body, nil)
		if err != nil {
			return queued, err
		}
		if _, err := q.MarkSOSClearQueued(ctx, id, d.TenantID, d.ID); err != nil {
			return queued, err
		}
		queued++
	}
	return queued, nil
}

func sosClearCommand(exp time.Time) ([]byte, error) {
	body, err := json.Marshal(protocol.Command{V: 1, Type: protocol.CmdSOSClear, Exp: exp.Unix()})
	if err != nil {
		return nil, err
	}
	if err := checkCommand(body); err != nil {
		return nil, err
	}
	return body, nil
}

// recheck decides again, oldest first, the no_trip TAP, DOOR, and non-campus/non-empty SCAN events a started trip
// now takes — each in its own transaction with its row locked, so each event is decided once (a resend or a second
// round finds it decided). Campus scans (camp/dep) stay in AttachCampusScans (list-only, M8R.13a).
func (f *TripFollowUp) recheck(ctx context.Context) (int, EventResult, error) {
	var res EventResult
	var rows []platformq.NoTripEventsToRecheckRow
	err := f.db(ctx, func(tx pgx.Tx) error {
		var err error
		rows, err = platformq.New(tx).NoTripEventsToRecheck(ctx, f.clock.Now().Add(-recheckSince))
		return err
	})
	if err != nil {
		return 0, res, fmt.Errorf("no_trip events: %w", err)
	}
	done := 0
	for _, r := range rows {
		var one EventResult
		err := f.db(ctx, func(tx pgx.Tx) error {
			one = EventResult{}
			q := platformq.New(tx)
			if _, err := q.LockNoTripEvent(ctx, r.TenantID, r.ID); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return nil // decided meanwhile
				}
				return err
			}
			ev := storedEvent{Event: Event{Seq: r.Seq, At: r.At, Kind: r.Kind, Lat: r.Lat, Lon: r.Lon,
				D: r.D}, id: r.ID, key: r.SourceKey, tenant: r.TenantID, unit: r.UnitID, bus: r.VehicleID}
			var nb notOnBusBatch
			switch r.Kind {
			case protocol.KindTap:
				var d tapIn
				if err := json.Unmarshal(r.D, &d); err != nil {
					return fmt.Errorf("tap d: %w", err)
				}
				if err := tapOnTrip(ctx, q, ev, d.UID, &tapTrip{ID: r.TripID, RouteID: r.RouteID}, &one, &nb); err != nil {
					return err
				}
			case protocol.KindDoor:
				var d doorIn
				if err := json.Unmarshal(r.D, &d); err != nil {
					return fmt.Errorf("door d: %w", err)
				}
				t := platformq.TripAtTapRow{ID: r.TripID, RouteID: r.RouteID, Direction: r.Direction, StartedAt: r.StartedAt}
				if err := doorOnTrip(ctx, q, ev, d.UID, &t, &one, &nb); err != nil {
					return err
				}
			case protocol.KindScan:
				var d scanIn
				if err := json.Unmarshal(r.D, &d); err != nil {
					return fmt.Errorf("scan d: %w", err)
				}
				cards, known := recheckScanCards(r.ScanCards, d)
				t := platformq.TripAtTapRow{ID: r.TripID, RouteID: r.RouteID, Direction: r.Direction, StartedAt: r.StartedAt}
				if err := scanOnTrip(ctx, q, ev, d, cards, known, &t, &one, &nb); err != nil {
					return err
				}
			default:
				return nil
			}
			if !nb.empty() {
				raised, err := nb.flush(ctx, q, r.TenantID)
				if err != nil {
					return err
				}
				one.Alerts += raised
			}
			return nil
		})
		if err != nil {
			if ctx.Err() != nil {
				return done, res, ctx.Err()
			}
			// one event's failure must not hold back the others: logged, retried next round (until it ages out)
			f.log.ErrorContext(ctx, "ingest: re-check of a no_trip event failed", slog.Int64("event_id", r.ID),
				slog.String("kind", r.Kind), slog.Int64("tenant_id", r.TenantID), slog.Any("error", err))
			continue
		}
		done++
		res.Boarded += one.Boarded
		res.Alight += one.Alight
		res.Pending += one.Pending
		res.Withdrawn += one.Withdrawn
		res.Waiting += one.Waiting
		res.Duplicates += one.Duplicates
		res.UnknownCards += one.UnknownCards
		res.Alerts += one.Alerts
	}
	if done > 0 {
		f.log.InfoContext(ctx, "ingest: no_trip events taken by a started trip", slog.Int("events", done),
			slog.Int("boarded", res.Boarded), slog.Int("alighted", res.Alight), slog.Int("duplicates", res.Duplicates))
	}
	return done, res, nil
}
