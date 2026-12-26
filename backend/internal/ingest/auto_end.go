package ingest

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/locks"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/platformq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/protocol"
)

const (
	autoEndWindow          = 10 * time.Minute
	autoEndDepartBufferM   = 100.0
	autoEndPendingLookback = 30 * time.Minute
	kindIgnOn              = "IGN_ON"
	kindIgnOff             = "IGN_OFF"
)

// haversineM returns the great-circle distance in metres between two WGS84 coordinates (matching the SQL formula).
func haversineM(lat1, lon1, lat2, lon2 float64) float64 {
	const rad = math.Pi / 180
	dLat := (lat2 - lat1) * rad / 2
	dLon := (lon2 - lon1) * rad / 2
	a := math.Sin(dLat)*math.Sin(dLat) +
		math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Sin(dLon)*math.Sin(dLon)
	if a < 0 {
		a = 0
	} else if a > 1 {
		a = 1
	}
	return 2 * earthRadiusM * math.Asin(math.Sqrt(a))
}

type autoEndTrip struct {
	ID          int64
	VehicleID   int64
	StartedAt   time.Time
	WindowStart time.Time
	Direction   string // "to_school" | "from_school"
	CampusLat   float64
	CampusLon   float64
	GeofenceM   float64
}

type autoEndFix struct {
	ID     int64
	CrewID int64
	At     time.Time
	Lat    float64
	Lon    float64
}

type autoEndEvent struct {
	ID        int64
	At        time.Time
	Kind      string
	Result    string
	Why       string
	ScanCards []string // nil = unknown (!known); non-nil empty = known 0-card
	TripID    *int64
}

type autoEndBoardings struct {
	HasAnyBoarding        bool
	LatestBoardAt         *time.Time
	HasOnboardRider       bool
	HasManualOnboardRider bool
}

type autoEndInput struct {
	Trip      autoEndTrip
	Now       time.Time
	Fixes     []autoEndFix
	Events    []autoEndEvent
	Boardings autoEndBoardings
}

type autoEndDecision struct {
	EndedAt      time.Time
	ScanEventID  int64
	LinkScanTrip bool
	FixLat       float64
	FixLon       float64
}

// evaluateAutoEnd implements the confirmed M8R.29 Option 1 rule (docs/05 §1, docs/09 V37):
//   - Pairs the earliest qualifying unbroken known 0-card cabin scan (why stop/empty; never camp/dep; unattached
//     empty scans must not follow a pre-start IGN_OFF) with a per-crew unbroken in-campus phone visit (no newer fix
//     of that crew_id outside geofence_m, no other crew_id's latest fix outside geofence_m + 100 m at/after F_onset).
//   - Defers (deferred=true) when a campus-ready trip still has an undecided no_trip read in [WindowStart, scan.At]
//     within recheckSince of Now, so TripFollowUp runs recheck before autoEnd.
//   - Guards against stale campus fixes (scan <= F_latest + 10m), scan-before-campus > 10m with onboard riders (and
//     zero-boarding from_school trips), yard-start false ends (from_school requires departure outside
//     geofence_m + 100m before F_onset; to_school requires departure before min(S, F_onset), or any non-voided
//     boarding with LatestBoardAt <= F_onset), and future-clock ended_at values (> Now).
//
// Pure: host-tested.
func evaluateAutoEnd(in autoEndInput) (autoEndDecision, bool, bool) {
	if in.Trip.Direction != "to_school" && in.Trip.Direction != "from_school" {
		return autoEndDecision{}, false, false
	}
	// Any unsettled pending DOOR read on the bus blocks auto-end.
	for _, e := range in.Events {
		if e.Kind == protocol.KindDoor && e.Result == resultPending {
			return autoEndDecision{}, false, false
		}
	}

	// Select the earliest qualifying scan S in the bus's current unbroken 0-card sequence.
	var scanEv autoEndEvent
	hasScan := false
	for _, e := range in.Events {
		if e.At.Before(in.Trip.StartedAt) {
			continue
		}
		if e.Kind != protocol.KindScan || e.Result != resultScan {
			continue
		}
		if e.Why != protocol.ScanStop && e.Why != protocol.ScanEmpty {
			continue
		}
		if e.ScanCards == nil || len(e.ScanCards) != 0 {
			continue
		}
		matchesTrip := (e.TripID != nil && *e.TripID == in.Trip.ID) ||
			(e.TripID == nil && e.Why == protocol.ScanEmpty)
		if !matchesTrip {
			continue
		}
		if isPreStartEmptyScan(e, in.Events, in.Trip.StartedAt) {
			continue
		}
		if isAutoEndScanBroken(e, in.Events, in.Boardings.LatestBoardAt) {
			continue
		}
		if !hasScan || beforeByAtID(e.At, e.ID, scanEv.At, scanEv.ID) {
			scanEv = e
			hasScan = true
		}
	}
	if !hasScan {
		return autoEndDecision{}, false, false
	}

	// Group fixes at/after trip start by crew_id so dual-crew phones never mix into a fake trajectory.
	fixesByCrew := make(map[int64][]autoEndFix)
	latestByCrew := make(map[int64]autoEndFix)
	for _, f := range in.Fixes {
		if f.At.Before(in.Trip.StartedAt) {
			continue
		}
		fixesByCrew[f.CrewID] = append(fixesByCrew[f.CrewID], f)
		prev, ok := latestByCrew[f.CrewID]
		if !ok || beforeByAtID(prev.At, prev.ID, f.At, f.ID) {
			latestByCrew[f.CrewID] = f
		}
	}
	if len(fixesByCrew) == 0 {
		return autoEndDecision{}, false, false
	}
	crewIDs := make([]int64, 0, len(fixesByCrew))
	for cid := range fixesByCrew {
		crewIDs = append(crewIDs, cid)
	}
	slices.Sort(crewIDs)

	departLimit := in.Trip.GeofenceM + autoEndDepartBufferM
	hasFreshVisit := false
	var best autoEndDecision
	hasBest := false

	for _, cid := range crewIDs {
		fixes := fixesByCrew[cid]
		hasOutside := false
		var latestOutsideAt time.Time
		for _, f := range fixes {
			if haversineM(in.Trip.CampusLat, in.Trip.CampusLon, f.Lat, f.Lon) > in.Trip.GeofenceM {
				if !hasOutside || f.At.After(latestOutsideAt) {
					latestOutsideAt = f.At
					hasOutside = true
				}
			}
		}

		var fOnset, fLatest autoEndFix
		hasFix := false
		for _, f := range fixes {
			if haversineM(in.Trip.CampusLat, in.Trip.CampusLon, f.Lat, f.Lon) > in.Trip.GeofenceM {
				continue
			}
			if hasOutside && latestOutsideAt.After(f.At) {
				continue
			}
			if !hasFix {
				fOnset, fLatest, hasFix = f, f, true
				continue
			}
			if beforeByAtID(f.At, f.ID, fOnset.At, fOnset.ID) {
				fOnset = f
			}
			if beforeByAtID(fLatest.At, fLatest.ID, f.At, f.ID) {
				fLatest = f
			}
		}
		if !hasFix {
			continue
		}

		// Anti-stale campus fix: the latest fix in this crew's campus visit must be within 10 min before (or after) S.
		if scanEv.At.After(fLatest.At.Add(autoEndWindow)) {
			continue
		}
		hasFreshVisit = true

		// Cross-crew contradiction: reject if another crew's latest fix is outside geofence_m + 100 m at/after F_onset.
		contradicted := false
		for _, otherID := range crewIDs {
			if otherID == cid {
				continue
			}
			ol := latestByCrew[otherID]
			if !ol.At.Before(fOnset.At) &&
				haversineM(in.Trip.CampusLat, in.Trip.CampusLon, ol.Lat, ol.Lon) > departLimit {
				contradicted = true
				break
			}
		}
		if contradicted {
			continue
		}

		// On from_school, never auto-end while any rider's latest non-voided boarding is 'board' (prevents spoofed
		// GPS or single-scan RF shadow near campus from firing false HIGH not_dropped alerts).
		if in.Trip.Direction == "from_school" && in.Boardings.HasOnboardRider {
			continue
		}

		// Scan > 10 min before entering campus (e.g. last drop-off on from_school): forbid onboard riders, and on
		// from_school also require that the trip actually had a boarding.
		if fOnset.At.After(scanEv.At.Add(autoEndWindow)) {
			if in.Boardings.HasOnboardRider {
				continue
			}
			if in.Trip.Direction == "from_school" && !in.Boardings.HasAnyBoarding {
				continue
			}
		}

		// Departure / activity guard (prevents yard-start and stationary office-phone false ends).
		departedBefore := func(cutoff time.Time) bool {
			for _, f := range fixes {
				if !f.At.Before(cutoff) {
					continue
				}
				if haversineM(in.Trip.CampusLat, in.Trip.CampusLon, f.Lat, f.Lon) > departLimit {
					return true
				}
			}
			return false
		}
		switch in.Trip.Direction {
		case "from_school":
			if !departedBefore(fOnset.At) {
				continue
			}
		case "to_school":
			early := scanEv.At
			if fOnset.At.Before(early) {
				early = fOnset.At
			}
			// Cardless manually-boarded riders are invisible to UHF 0-card scans: require genuine route departure
			// and campus arrival strictly after the latest boarding (within the 10-min campus-scan window).
			if in.Boardings.HasManualOnboardRider {
				if !departedBefore(fOnset.At) || in.Boardings.LatestBoardAt == nil || !fOnset.At.After(*in.Boardings.LatestBoardAt) {
					continue
				}
			}
			if !departedBefore(early) {
				if !in.Boardings.HasAnyBoarding {
					continue
				}
				// Reject stationary office phones that stayed on campus while children boarded out on the route.
				if in.Boardings.LatestBoardAt != nil && in.Boardings.LatestBoardAt.After(fOnset.At) {
					continue
				}
			}
		}

		endedAt := in.Trip.StartedAt
		if scanEv.At.After(endedAt) {
			endedAt = scanEv.At
		}
		if fOnset.At.After(endedAt) {
			endedAt = fOnset.At
		}
		if !in.Now.IsZero() && endedAt.After(in.Now) {
			endedAt = in.Now
			if endedAt.Before(in.Trip.StartedAt) {
				endedAt = in.Trip.StartedAt
			}
		}
		if !hasBest || endedAt.Before(best.EndedAt) {
			best = autoEndDecision{
				EndedAt:      endedAt,
				ScanEventID:  scanEv.ID,
				LinkScanTrip: scanEv.TripID == nil && scanEv.Why == protocol.ScanEmpty,
				FixLat:       fLatest.Lat,
				FixLon:       fLatest.Lon,
			}
			hasBest = true
		}
	}

	if hasFreshVisit && hasPendingRecheck(in, scanEv.At) {
		return autoEndDecision{}, false, true
	}
	if !hasBest {
		return autoEndDecision{}, false, false
	}
	return best, true, false
}

func beforeByAtID(atA time.Time, idA int64, atB time.Time, idB int64) bool {
	if !atA.Equal(atB) {
		return atA.Before(atB)
	}
	return idA < idB
}

func isPreStartEmptyScan(s autoEndEvent, events []autoEndEvent, startedAt time.Time) bool {
	if s.Why != protocol.ScanEmpty || s.TripID != nil {
		return false
	}
	found := false
	var latest autoEndEvent
	for _, e := range events {
		if e.Kind != kindIgnOff && e.Kind != kindIgnOn {
			continue
		}
		if !beforeByAtID(e.At, e.ID, s.At, s.ID) {
			continue
		}
		if !found || beforeByAtID(latest.At, latest.ID, e.At, e.ID) {
			latest = e
			found = true
		}
	}
	return found && latest.Kind == kindIgnOff && latest.At.Before(startedAt)
}

func hasPendingRecheck(in autoEndInput, scanAt time.Time) bool {
	var recheckFloor time.Time
	if !in.Now.IsZero() {
		recheckFloor = in.Now.Add(-recheckSince)
	}
	for _, e := range in.Events {
		if e.At.Before(in.Trip.WindowStart) || e.At.After(scanAt) {
			continue
		}
		if !recheckFloor.IsZero() && e.At.Before(recheckFloor) {
			continue
		}
		switch e.Kind {
		case protocol.KindDoor, protocol.KindTap:
			if e.Result == resultNoTrip {
				return true
			}
		case protocol.KindScan:
			if e.Result == resultScan && e.TripID == nil &&
				e.Why != protocol.ScanCampus && e.Why != protocol.ScanDepart && e.Why != protocol.ScanEmpty {
				return true
			}
		}
	}
	return false
}

func isAutoEndScanBroken(s autoEndEvent, events []autoEndEvent, latestBoardAt *time.Time) bool {
	if latestBoardAt != nil && latestBoardAt.After(s.At) {
		return true
	}
	for _, e := range events {
		switch e.Kind {
		case protocol.KindScan:
			if (e.ScanCards == nil || len(e.ScanCards) > 0) &&
				(e.At.After(s.At) || (e.At.Equal(s.At) && e.ID > s.ID)) {
				return true
			}
		case protocol.KindDoor, protocol.KindTap:
			if (e.Result == resultBoard || e.Result == resultNoTrip) &&
				(e.At.After(s.At) || (e.At.Equal(s.At) && e.ID > s.ID)) {
				return true
			}
		}
	}
	return false
}

type autoEndTripRow struct {
	ID              int64
	TenantID        int64
	RouteID         int64
	VehicleID       int64
	StartedAt       *time.Time
	WindowStart     time.Time
	Direction       string
	CampusLat       float64
	CampusLon       float64
	CampusGeofenceM int32
	InstalledUnitID int64
}

// autoEndTripLocked evaluates and atomically ends a locked running trip. Strict lock DAG: the caller MUST hold
// locks.BusTrips(t.VehicleID) (key space 2) BEFORE locking the running trip row (FOR UPDATE OF t), matching
// every trip-start path (preventing 40P01 deadlocks), and MUST NOT hold spaces 1, 3, or 4.
func autoEndTripLocked(ctx context.Context, q *platformq.Queries, t autoEndTripRow, now time.Time) (ended, deferred bool, err error) {
	if t.StartedAt == nil {
		return false, false, nil
	}
	startedAt := *t.StartedAt
	fixRows, err := q.TripCrewPositionsForAutoEnd(ctx, t.TenantID, t.ID, startedAt)
	if err != nil {
		return false, false, err
	}
	if len(fixRows) == 0 {
		return false, false, nil
	}
	since := startedAt.Add(-autoEndPendingLookback)
	if !t.WindowStart.IsZero() && t.WindowStart.Before(since) {
		since = t.WindowStart
	}
	evRows, err := q.BusEventsForAutoEnd(ctx, t.TenantID, t.VehicleID, since)
	if err != nil {
		return false, false, err
	}
	if len(evRows) == 0 {
		return false, false, nil
	}
	bs, err := q.TripBoardingSummaryForAutoEnd(ctx, t.TenantID, t.ID)
	if err != nil {
		return false, false, err
	}

	fixes := make([]autoEndFix, len(fixRows))
	for i, f := range fixRows {
		fixes[i] = autoEndFix{ID: f.ID, CrewID: f.CrewID, At: f.At, Lat: f.Lat, Lon: f.Lon}
	}
	evs := make([]autoEndEvent, len(evRows))
	for i, e := range evRows {
		evs[i] = autoEndEvent{
			ID:        e.ID,
			At:        e.At,
			Kind:      e.Kind,
			Result:    e.Result,
			Why:       e.Why,
			ScanCards: e.ScanCards,
			TripID:    e.TripID,
		}
	}
	var latestBoardAt *time.Time
	if bs.HasBoard {
		lb := bs.LatestBoardAt
		latestBoardAt = &lb
	}
	dec, ok, deferred := evaluateAutoEnd(autoEndInput{
		Trip: autoEndTrip{
			ID:          t.ID,
			VehicleID:   t.VehicleID,
			StartedAt:   startedAt,
			WindowStart: t.WindowStart,
			Direction:   t.Direction,
			CampusLat:   t.CampusLat,
			CampusLon:   t.CampusLon,
			GeofenceM:   float64(t.CampusGeofenceM),
		},
		Now:    now,
		Fixes:  fixes,
		Events: evs,
		Boardings: autoEndBoardings{
			HasAnyBoarding:        bs.HasAnyBoarding,
			LatestBoardAt:         latestBoardAt,
			HasOnboardRider:       bs.HasOnboardRider,
			HasManualOnboardRider: bs.HasManualOnboardRider,
		},
	})
	if !ok {
		return false, deferred, nil
	}
	if dec.LinkScanTrip {
		if err := q.LinkEmptyScanTrip(ctx, t.ID, t.TenantID, t.VehicleID, dec.ScanEventID); err != nil {
			return false, false, err
		}
	}
	if _, err := q.EndTripAt(ctx, dec.EndedAt, "auto", t.TenantID, t.ID); errors.Is(err, pgx.ErrNoRows) {
		return false, false, nil
	} else if err != nil {
		return false, false, err
	}
	lat, lon := dec.FixLat, dec.FixLon
	if _, err := q.QueueArrivedSchoolPlatform(ctx, &lat, &lon, t.TenantID, t.ID); err != nil {
		return false, false, err
	}
	// Enqueue TRIP_END atomically with TTL from now (not dec.EndedAt), so a 4G-delayed phone GPS upload
	// ending a still-running trip still notifies the bus's installed unit immediately (idempotent on conflict).
	if t.InstalledUnitID > 0 {
		if body, err := tripCommand(protocol.CmdTripEnd, t.ID, t.RouteID, now.Add(tripCommandTTL)); err != nil {
			slog.ErrorContext(ctx, "ingest: auto-end trip command not valid; not queued",
				slog.Int64("trip", t.ID), slog.Any("error", err))
		} else if _, err := q.EnqueueTripCommand(ctx, t.InstalledUnitID, body); err != nil {
			return false, false, err
		}
	}
	if err := q.NotifyTripsPlatform(ctx); err != nil {
		return false, false, err
	}
	return true, false, nil
}

// tryAutoEndBus runs the post-commit M8R.29 check for a bus after StoreEvents commits a known 0-card scan.
// Locks locks.BusTrips(vehicleID) strictly BEFORE LockRunningTripOnBusForAutoEnd to match trip-start lock order.
// Errors are logged and left to TripFollowUp's 10 s safety loop so a committed batch is never falsely failed.
func tryAutoEndBus(ctx context.Context, db InPlatform, tenantID, vehicleID int64, now time.Time, res *EventResult) {
	var ended bool
	err := db(ctx, func(tx pgx.Tx) error {
		q := platformq.New(tx)
		if err := q.LockBusTripsPlatform(ctx, locks.BusTrips(vehicleID)); err != nil {
			return err
		}
		t, err := q.LockRunningTripOnBusForAutoEnd(ctx, tenantID, vehicleID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		var deferred bool
		ended, deferred, err = autoEndTripLocked(ctx, q, autoEndTripRow{
			ID:              t.ID,
			TenantID:        t.TenantID,
			RouteID:         t.RouteID,
			VehicleID:       t.VehicleID,
			StartedAt:       t.StartedAt,
			WindowStart:     t.WindowStart,
			Direction:       t.Direction,
			CampusLat:       t.CampusLat,
			CampusLon:       t.CampusLon,
			CampusGeofenceM: t.CampusGeofenceM,
			InstalledUnitID: t.InstalledUnitID,
		}, now)
		if err != nil {
			return err
		}
		if deferred {
			return q.NotifyTripsPlatform(ctx)
		}
		return nil
	})
	if err != nil {
		slog.WarnContext(ctx, "ingest: post-scan auto-end failed",
			slog.Int64("tenant_id", tenantID), slog.Int64("vehicle_id", vehicleID), slog.Any("error", err))
		return
	}
	if ended && res != nil {
		res.TripsEnded++
	}
}

// tryAutoEndTrip runs M8R.29 for one candidate trip discovered by TripFollowUp.
// Locks locks.BusTrips(vehicleID) strictly BEFORE LockRunningTripForAutoEnd to match trip-start lock order.
func tryAutoEndTrip(ctx context.Context, db InPlatform, tenantID, tripID, vehicleID int64, now time.Time) (bool, error) {
	var ended bool
	err := db(ctx, func(tx pgx.Tx) error {
		q := platformq.New(tx)
		if err := q.LockBusTripsPlatform(ctx, locks.BusTrips(vehicleID)); err != nil {
			return err
		}
		t, err := q.LockRunningTripForAutoEnd(ctx, tenantID, tripID, vehicleID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		var err2 error
		ended, _, err2 = autoEndTripLocked(ctx, q, autoEndTripRow{
			ID:              t.ID,
			TenantID:        t.TenantID,
			RouteID:         t.RouteID,
			VehicleID:       t.VehicleID,
			StartedAt:       t.StartedAt,
			WindowStart:     t.WindowStart,
			Direction:       t.Direction,
			CampusLat:       t.CampusLat,
			CampusLon:       t.CampusLon,
			CampusGeofenceM: t.CampusGeofenceM,
			InstalledUnitID: t.InstalledUnitID,
		}, now)
		return err2
	})
	return ended, err
}
