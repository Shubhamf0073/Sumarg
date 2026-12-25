package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/locks"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/platformq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/protocol"
)

// shouldEndRunningTrip reports whether a running trip on the bus should be auto-ended to make way for an automatic
// start at startAt: true only when the running trip started at or before startAt (never rewind a newer trip).
// Pure: host-tested.
func shouldEndRunningTrip(runStartedAt *time.Time, startAt time.Time) bool {
	return runStartedAt != nil && !runStartedAt.After(startAt)
}

// recheckScanCards reconstructs the card list and known flag for a previously stored no_trip SCAN event.
// A non-nil scan_cards column means the full baseline was known (including empty slice []); nil means only d.in is
// known. Pure: host-tested.
func recheckScanCards(scanCards []string, d scanIn) (cards []string, known bool) {
	if scanCards != nil {
		return uniq(scanCards), true
	}
	return uniq(d.In), false
}

// sortAutoStartCandidates returns first-occurrence, eligible Rev R DOOR/SCAN events ordered by (At, Seq).
// It mirrors StoreEvents's InsertUnitEvent loop: events before allocatedAt are skipped without consuming seq, the
// first occurrence of each seq at/after allocatedAt consumes that seq (even if before installedAt), and only
// first-occurrence DOOR/SCAN events at/after installedAt are eligible. Pure: host-tested.
func sortAutoStartCandidates(evs []Event, allocatedAt, installedAt *time.Time) []Event {
	if allocatedAt == nil || installedAt == nil {
		return nil
	}
	seenSeq := make(map[int64]bool, len(evs))
	var out []Event
	for _, e := range evs {
		if e.At.Before(*allocatedAt) {
			continue
		}
		if seenSeq[e.Seq] {
			continue
		}
		seenSeq[e.Seq] = true
		if e.At.Before(*installedAt) {
			continue
		}
		if e.Kind != protocol.KindDoor && e.Kind != protocol.KindScan {
			continue
		}
		out = append(out, e)
	}
	slices.SortFunc(out, func(a, b Event) int {
		if !a.At.Equal(b.At) {
			if a.At.Before(b.At) {
				return -1
			}
			return 1
		}
		switch {
		case a.Seq < b.Seq:
			return -1
		case a.Seq > b.Seq:
			return 1
		default:
			return 0
		}
	})
	return out
}

// excludeExistingSourceKeys filters out candidates whose source_key is already stored in unit_events so resent
// telemetry events remain strict no-ops in prepareAutoStartsForBatch (invariant 5). Pure: host-tested.
func excludeExistingSourceKeys(evs []Event, unitUID string, existing []string) []Event {
	if len(evs) == 0 || len(existing) == 0 {
		return evs
	}
	stored := make(map[string]bool, len(existing))
	for _, k := range existing {
		stored[k] = true
	}
	out := make([]Event, 0, len(evs))
	for _, e := range evs {
		if stored[sourceKey(unitUID, e.Seq)] {
			continue
		}
		out = append(out, e)
	}
	return out
}

type batchScanSnap struct {
	cards []string
	known bool
}

// prepareAutoStartsForBatch runs at the top of StoreEvents before the event loop ever takes Space 1, 3, or 4 locks,
// keeping the global lock order strictly trips row -> Space 2 -> Space 1 -> Space 3 -> Space 4 (M8R.26). For each
// eligible Rev R DOOR or non-empty SCAN matching an active school card, it auto-ends an older still-running trip when
// entering an upcoming trip's pre-start window and auto-starts any scheduled trip that is due.
func prepareAutoStartsForBatch(ctx context.Context, q *platformq.Queries, u Unit, pl platformq.UnitPlacementRow,
	evs []Event, res *EventResult) error {
	if pl.VehicleID == nil {
		return nil
	}
	bus := *pl.VehicleID
	candidates := sortAutoStartCandidates(evs, pl.AllocatedAt, pl.InstalledAt)
	if len(candidates) == 0 {
		return nil
	}
	keys := make([]string, len(candidates))
	for i, e := range candidates {
		keys[i] = sourceKey(u.UID, e.Seq)
	}
	existing, err := q.ExistingUnitEventSourceKeys(ctx, u.TenantID, keys)
	if err != nil {
		return err
	}
	candidates = excludeExistingSourceKeys(candidates, u.UID, existing)
	if len(candidates) == 0 {
		return nil
	}
	batchScans := make(map[int64]batchScanSnap)
	for _, e := range candidates {
		var cards []string
		switch e.Kind {
		case protocol.KindDoor:
			var d doorIn
			if err := json.Unmarshal(e.D, &d); err != nil {
				return fmt.Errorf("door d: %w", err)
			}
			cards = []string{d.UID}
		case protocol.KindScan:
			var d scanIn
			if err := json.Unmarshal(e.D, &d); err != nil {
				return fmt.Errorf("scan d: %w", err)
			}
			var prevCards []string
			prevKnown := false
			if d.Pv != nil {
				if snap, ok := batchScans[int64(*d.Pv)]; ok {
					prevCards, prevKnown = snap.cards, snap.known
				} else {
					r, err := q.ScanCardsOf(ctx, platformq.ScanCardsOfParams{
						TenantID:  u.TenantID,
						VehicleID: bus,
						UnitID:    u.ID,
						ScanID:    strconv.FormatInt(int64(*d.Pv), 10),
						At:        e.At,
						Since:     e.At.Add(-lookback),
					})
					switch {
					case errors.Is(err, pgx.ErrNoRows):
					case err != nil:
						return err
					default:
						prevCards, prevKnown = r.ScanCards, r.Known
					}
				}
			}
			rebuilt, known := scanCards(d, prevCards, prevKnown)
			if known {
				batchScans[int64(d.ID)] = batchScanSnap{cards: rebuilt, known: true}
			}
			if d.Why == protocol.ScanEmpty {
				continue
			}
			cards = rebuilt
		}
		if len(cards) == 0 {
			continue
		}
		owners, err := q.CardsStudentsAt(ctx, u.TenantID, uniq(cards), e.At)
		if err != nil {
			return err
		}
		if len(owners) == 0 {
			continue
		}
		day := pgtype.Date{Time: serviceDate(e.At), Valid: true}
		// 1. Pre-window check: end an older still-running trip when reads enter an upcoming trip's pre-start window.
		up, err := q.UpcomingScheduledTripWindow(ctx, u.TenantID, bus, day, e.At)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err == nil {
			if err := q.LockBusTripsPlatform(ctx, locks.BusTrips(bus)); err != nil {
				return err
			}
			run, err := q.RunningTripOnBusPlatform(ctx, u.TenantID, bus, up.ID)
			switch {
			case errors.Is(err, pgx.ErrNoRows):
			case err != nil:
				return err
			case run.StartedAt != nil && run.StartedAt.Before(up.WindowStart):
				// End strictly before e.At (1 µs) so TripAtTap's ended_at >= e.At does not bind this pre-window read
				// to the older trip; it stays trip_id NULL for the upcoming trip's auto-start, AttachCampusScans, and recheck.
				if _, err := q.EndTripAt(ctx, e.At.Add(-time.Microsecond), "auto", u.TenantID, run.ID); err != nil {
					return err
				}
				if _, err := q.QueueArrivedSchoolPlatform(ctx, e.Lat, e.Lon, u.TenantID, run.ID); err != nil {
					return err
				}
				if err := q.NotifyTripsPlatform(ctx); err != nil {
					return err
				}
				if res != nil {
					res.TripsEnded++
				}
			}
		}
		// 2. Due trip auto-start: planned_start <= e.At <= planned_start + 2h.
		due, err := q.ScheduledTripDueForAutoStart(ctx, u.TenantID, bus, day, e.At)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if _, err := autoStartTripLocked(ctx, q, u.TenantID, bus, due.ID, e.At, e.Lat, e.Lon, res); err != nil {
			return err
		}
	}
	return nil
}

// autoStartTripLocked starts tripID automatically under locks.BusTrips (key space 2). The caller MUST already hold
// the FOR UPDATE row lock on the scheduled trip (matching driver/trips and events_trips.go lock order).
func autoStartTripLocked(ctx context.Context, q *platformq.Queries, tenantID, vehicleID, tripID int64,
	startAt time.Time, lat, lon *float64, res *EventResult) (bool, error) {
	if err := q.LockBusTripsPlatform(ctx, locks.BusTrips(vehicleID)); err != nil {
		return false, err
	}
	run, err := q.RunningTripOnBusPlatform(ctx, tenantID, vehicleID, tripID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return false, err
	case !shouldEndRunningTrip(run.StartedAt, startAt):
		return false, nil // an older read must not end a newer running trip
	default:
		if _, err := q.EndTripAt(ctx, startAt, "auto", tenantID, run.ID); err != nil {
			return false, err
		}
		if _, err := q.QueueArrivedSchoolPlatform(ctx, lat, lon, tenantID, run.ID); err != nil {
			return false, err
		}
		if res != nil {
			res.TripsEnded++
		}
	}
	if _, err := q.StartTripByAuto(ctx, startAt, tenantID, tripID); errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	if _, err := q.QueueTripStartedPlatform(ctx, tenantID, tripID); err != nil {
		return false, err
	}
	if err := q.NotifyTripsPlatform(ctx); err != nil {
		return false, err
	}
	if res != nil {
		res.TripsStarted++
	}
	return true, nil
}
