package ingest

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/locks"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/notonbus"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/platformq"
)

// notOnBusClear records one qualifying student card read collected during an event batch or tap recheck.
type notOnBusClear struct {
	vehicleID int64
	tripID    *int64 // nil for a no_trip read
	at        time.Time
	studentID int64
}

// notOnBusBatch collects M8R.14 clearance candidates and from_school judgment candidates during event processing so
// lock space 4 (locks.TenantNotOnBus) is acquired ONCE at the very end of the tx, strictly after spaces 1–3.
type notOnBusBatch struct {
	clears     []notOnBusClear
	judgeTrips map[int64]time.Time // tripID -> latest triggering scan time
}

func (b *notOnBusBatch) addClear(vehicleID int64, tripID *int64, at time.Time, studentIDs ...int64) {
	if b == nil || len(studentIDs) == 0 {
		return
	}
	var tid *int64
	if tripID != nil {
		v := *tripID
		tid = &v
	}
	for _, sid := range studentIDs {
		b.clears = append(b.clears, notOnBusClear{
			vehicleID: vehicleID,
			tripID:    tid,
			at:        at,
			studentID: sid,
		})
	}
}

func (b *notOnBusBatch) addJudgeTrip(tripID int64, at time.Time) {
	if b == nil {
		return
	}
	if b.judgeTrips == nil {
		b.judgeTrips = make(map[int64]time.Time)
	}
	if prev, ok := b.judgeTrips[tripID]; !ok || at.After(prev) {
		b.judgeTrips[tripID] = at
	}
}

func (b *notOnBusBatch) empty() bool {
	return b == nil || (len(b.clears) == 0 && len(b.judgeTrips) == 0)
}

type clearGroupKey struct {
	vehicleID int64
	hasTrip   bool
	tripID    int64
	atUnixNS  int64
}

type clearGroup struct {
	vehicleID  int64
	tripID     *int64
	at         time.Time
	studentIDs []int64
}

// groupNotOnBusClears deduplicates student IDs per (vehicle, trip, timestamp) in deterministic order.
// Pure: host-tested.
func groupNotOnBusClears(clears []notOnBusClear) []clearGroup {
	if len(clears) == 0 {
		return nil
	}
	byKey := make(map[clearGroupKey]*clearGroup)
	var keys []clearGroupKey
	for _, c := range clears {
		k := clearGroupKey{
			vehicleID: c.vehicleID,
			hasTrip:   c.tripID != nil,
			atUnixNS:  c.at.UnixNano(),
		}
		if c.tripID != nil {
			k.tripID = *c.tripID
		}
		g, ok := byKey[k]
		if !ok {
			var tid *int64
			if c.tripID != nil {
				v := *c.tripID
				tid = &v
			}
			g = &clearGroup{vehicleID: c.vehicleID, tripID: tid, at: c.at}
			byKey[k] = g
			keys = append(keys, k)
		}
		g.studentIDs = append(g.studentIDs, c.studentID)
	}
	slices.SortFunc(keys, func(a, b clearGroupKey) int {
		switch {
		case a.atUnixNS != b.atUnixNS:
			if a.atUnixNS < b.atUnixNS {
				return -1
			}
			return 1
		case a.vehicleID != b.vehicleID:
			if a.vehicleID < b.vehicleID {
				return -1
			}
			return 1
		case a.hasTrip != b.hasTrip:
			if !a.hasTrip {
				return -1
			}
			return 1
		case a.tripID != b.tripID:
			if a.tripID < b.tripID {
				return -1
			}
			return 1
		default:
			return 0
		}
	})
	out := make([]clearGroup, 0, len(keys))
	for _, k := range keys {
		g := byKey[k]
		slices.Sort(g.studentIDs)
		g.studentIDs = slices.Compact(g.studentIDs)
		out = append(out, *g)
	}
	return out
}

// latestClearAt returns the latest clearance timestamp in entries. Pure: host-tested.
func latestClearAt(entries []notonbus.ClearedEntry) time.Time {
	var latest time.Time
	for _, e := range entries {
		if e.At.After(latest) {
			latest = e.At
		}
	}
	return latest
}

// flush acquires locks.TenantNotOnBus (key space 4, strictly after spaces 1–3), clears any open trip_not_boarded rows
// matching collected reads, updates/auto-resolves their alerts, and then judges any collected from_school trips.
func (b *notOnBusBatch) flush(ctx context.Context, q *platformq.Queries, tenantID int64) (int, error) {
	if b.empty() {
		return 0, nil
	}
	if err := q.LockTenantNotOnBus(ctx, locks.TenantNotOnBus(tenantID)); err != nil {
		return 0, err
	}
	byTrip := make(map[int64][]notonbus.ClearedEntry)
	for _, g := range groupNotOnBusClears(b.clears) {
		if g.tripID != nil {
			rows, err := q.ClearOpenNotOnBusOnTrip(ctx, platformq.ClearOpenNotOnBusOnTripParams{
				TenantID:      tenantID,
				StudentIds:    g.studentIDs,
				ReadTripID:    *g.tripID,
				ReadVehicleID: g.vehicleID,
				ReadAt:        g.at,
			})
			if err != nil {
				return 0, err
			}
			for _, r := range rows {
				tid := *g.tripID
				byTrip[r.TripID] = append(byTrip[r.TripID], notonbus.ClearedEntry{
					StudentID: r.StudentID,
					VehicleID: g.vehicleID,
					TripID:    &tid,
					At:        g.at,
				})
			}
		} else {
			rows, err := q.ClearOpenNotOnBusNoTrip(ctx, platformq.ClearOpenNotOnBusNoTripParams{
				TenantID:      tenantID,
				StudentIds:    g.studentIDs,
				ReadVehicleID: g.vehicleID,
				ReadAt:        g.at,
				ReadDay:       pgtype.Date{Time: serviceDate(g.at), Valid: true},
			})
			if err != nil {
				return 0, err
			}
			for _, r := range rows {
				byTrip[r.TripID] = append(byTrip[r.TripID], notonbus.ClearedEntry{
					StudentID: r.StudentID,
					VehicleID: g.vehicleID,
					TripID:    nil,
					At:        g.at,
				})
			}
		}
	}
	for _, tripID := range slices.Sorted(maps.Keys(byTrip)) {
		entries := byTrip[tripID]
		alert, err := q.LockNotOnBusAlert(ctx, tenantID, tripID)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return 0, err
		}
		updated, sid, rem, changed, err := notonbus.ApplyClearance(alert.Details, entries)
		if err != nil {
			return 0, err
		}
		if !changed {
			continue
		}
		if err := q.UpdateNotOnBusAlert(ctx, platformq.UpdateNotOnBusAlertParams{
			TenantID:   tenantID,
			ID:         alert.ID,
			StudentID:  sid,
			Details:    updated,
			Resolve:    rem == 0,
			At:         latestClearAt(entries),
			Resolution: notonbus.ResolutionAuto,
		}); err != nil {
			return 0, err
		}
	}
	raised := 0
	for _, tripID := range slices.Sorted(maps.Keys(b.judgeTrips)) {
		n, err := judgeNotOnBusTripLocked(ctx, q, tenantID, tripID, b.judgeTrips[tripID])
		if err != nil {
			return raised, err
		}
		raised += n
	}
	return raised, nil
}

// judgeNotOnBusTripLocked evaluates one trip under locks.TenantNotOnBus (key space 4). Returns 1 if a new
// not_on_bus alert was raised, else 0.
func judgeNotOnBusTripLocked(ctx context.Context, q *platformq.Queries, tenantID, tripID int64, now time.Time) (int, error) {
	ready, err := q.TripNotOnBusReady(ctx, now, tenantID, tripID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	missing, err := q.MissingStudentsForTrip(ctx, tenantID, tripID, ready.JudgedAt.Add(2*time.Hour))
	if err != nil {
		return 0, err
	}
	if err := q.MarkTripNotOnBusJudged(ctx, ready.JudgedAt, tenantID, tripID); err != nil {
		return 0, err
	}
	if len(missing) == 0 {
		return 0, nil
	}
	if err := q.InsertTripNotBoarded(ctx, tenantID, tripID, ready.JudgedAt, missing); err != nil {
		return 0, err
	}
	details, sid, err := notonbus.MarshalInitial(ready.Direction, missing)
	if err != nil {
		return 0, err
	}
	alertID, err := q.InsertNotOnBusAlert(ctx, platformq.InsertNotOnBusAlertParams{
		TenantID:  tenantID,
		VehicleID: ready.VehicleID,
		TripID:    tripID,
		StudentID: sid,
		At:        ready.JudgedAt,
		Details:   details,
		SourceKey: "not_on_bus:" + strconv.FormatInt(tripID, 10),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if _, err := q.QueueAlertStaffPush(ctx, tenantID, alertID); err != nil {
		return 0, err
	}
	return 1, nil
}
