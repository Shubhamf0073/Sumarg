package ingest

import (
	"testing"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/protocol"
)

func i64p(v int64) *int64       { return &v }
func tp(t time.Time) *time.Time { return &t }

func TestEvaluateAutoEnd(t *testing.T) {
	const (
		cLat   = 23.0300
		cLon   = 72.5800
		geoM   = 150.0
		trip   = int64(101)
		other  = int64(202)
		bus    = int64(7)
		driver = int64(11)
		didi   = int64(12)
	)
	// Offsets north of campus center: ~111 m per 0.001 deg lat.
	inCampusLat := cLat + 0.0005  // ~56 m (<= 150 m)
	teaStallLat := cLat + 0.00162 // ~180 m (> 150 m, <= 250 m buffer)
	jitterOutLat := cLat + 0.0018 // ~200 m (> 150 m, <= 250 m buffer)
	departedLat := cLat + 0.0050  // ~556 m (> 250 m)

	base := time.Date(2026, 12, 26, 1, 30, 0, 0, time.UTC) // 07:00 IST
	at := func(min int) time.Time { return base.Add(time.Duration(min) * time.Minute) }

	toTrip := autoEndTrip{
		ID: trip, VehicleID: bus, StartedAt: at(0), WindowStart: at(-30), Direction: "to_school",
		CampusLat: cLat, CampusLon: cLon, GeofenceM: geoM,
	}
	fromTrip := autoEndTrip{
		ID: trip, VehicleID: bus, StartedAt: at(0), WindowStart: at(-30), Direction: "from_school",
		CampusLat: cLat, CampusLon: cLon, GeofenceM: geoM,
	}

	cases := []struct {
		name         string
		in           autoEndInput
		wantOK       bool
		wantDeferred bool
		wantEndedAt  time.Time
		wantScanID   int64
		wantLinkScan bool
		wantFixLat   float64
	}{
		{
			name: "to_school campus fix then empty scan ends at scan time",
			in: autoEndInput{
				Trip: toTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(45), Lat: inCampusLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 10, At: at(48), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanEmpty, ScanCards: []string{}, TripID: nil},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true, LatestBoardAt: tp(at(10))},
			},
			wantOK:       true,
			wantEndedAt:  at(48),
			wantScanID:   10,
			wantLinkScan: true,
			wantFixLat:   inCampusLat,
		},
		{
			name: "commutativity: blackout replay of campus fixes yields identical ended_at",
			in: autoEndInput{
				Trip: toTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(45), Lat: inCampusLat, Lon: cLon},
					{ID: 2, CrewID: driver, At: at(49), Lat: cLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 10, At: at(48), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanEmpty, ScanCards: []string{}, TripID: nil},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true, LatestBoardAt: tp(at(10))},
			},
			wantOK:       true,
			wantEndedAt:  at(48),
			wantScanID:   10,
			wantLinkScan: true,
			wantFixLat:   cLat,
		},
		{
			name: "long dwell at campus: F_latest keeps scan fresh even >10m after F_onset",
			in: autoEndInput{
				Trip: toTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(45), Lat: inCampusLat, Lon: cLon},
					{ID: 2, CrewID: driver, At: at(54), Lat: cLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 10, At: at(56), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanEmpty, ScanCards: []string{}, TripID: nil},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true, LatestBoardAt: tp(at(10))},
			},
			wantOK:       true,
			wantEndedAt:  at(56),
			wantScanID:   10,
			wantLinkScan: true,
			wantFixLat:   cLat,
		},
		{
			name: "stale campus fix rejected when scan > F_latest + 10m",
			in: autoEndInput{
				Trip: toTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(45), Lat: inCampusLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 10, At: at(56), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanEmpty, ScanCards: []string{}, TripID: nil},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true, LatestBoardAt: tp(at(10))},
			},
			wantOK: false,
		},
		{
			name: "camp and dep scans never qualify as S",
			in: autoEndInput{
				Trip: toTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(10), Lat: departedLat, Lon: cLon},
					{ID: 2, CrewID: driver, At: at(45), Lat: inCampusLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 10, At: at(46), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanCampus, ScanCards: []string{}, TripID: i64p(trip)},
					{ID: 11, At: at(47), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanDepart, ScanCards: []string{}, TripID: i64p(trip)},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true},
			},
			wantOK: false,
		},
		{
			name: "camp scan with cards after stop scan breaks empty state",
			in: autoEndInput{
				Trip: toTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(45), Lat: inCampusLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 10, At: at(46), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanStop, ScanCards: []string{}, TripID: i64p(trip)},
					{ID: 11, At: at(47), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanCampus, ScanCards: []string{"C1"}, TripID: i64p(trip)},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true},
			},
			wantOK: false,
		},
		{
			name: "unknown scan (nil ScanCards) does not qualify and breaks earlier 0-card scan",
			in: autoEndInput{
				Trip: toTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(45), Lat: inCampusLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 10, At: at(46), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanStop, ScanCards: []string{}, TripID: i64p(trip)},
					{ID: 11, At: at(47), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanStop, ScanCards: nil, TripID: i64p(trip)},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true},
			},
			wantOK: false,
		},
		{
			name: "same-timestamp higher-ID non-empty scan breaks earlier-ID 0-card scan",
			in: autoEndInput{
				Trip: toTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(45), Lat: inCampusLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 10, At: at(46), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanStop, ScanCards: []string{}, TripID: i64p(trip)},
					{ID: 11, At: at(46), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanStop, ScanCards: []string{"C1"}, TripID: i64p(trip)},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true},
			},
			wantOK: false,
		},
		{
			name: "unsettled pending door blocks auto-end even when pre-start",
			in: autoEndInput{
				Trip: toTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(45), Lat: inCampusLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 5, At: at(-5), Kind: protocol.KindDoor, Result: resultPending},
					{ID: 10, At: at(46), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanStop, ScanCards: []string{}, TripID: i64p(trip)},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true},
			},
			wantOK: false,
		},
		{
			name: "later door board or no_trip tap breaks 0-card scan",
			in: autoEndInput{
				Trip: toTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(45), Lat: inCampusLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 10, At: at(46), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanStop, ScanCards: []string{}, TripID: i64p(trip)},
					{ID: 11, At: at(47), Kind: protocol.KindTap, Result: resultNoTrip},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true},
			},
			wantOK: false,
		},
		{
			name: "later non-voided board in boardings breaks 0-card scan",
			in: autoEndInput{
				Trip: toTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(45), Lat: inCampusLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 10, At: at(46), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanStop, ScanCards: []string{}, TripID: i64p(trip)},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true, LatestBoardAt: tp(at(47))},
			},
			wantOK: false,
		},
		{
			name: "picks earliest unbroken scan after a breaker",
			in: autoEndInput{
				Trip: toTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(45), Lat: inCampusLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 10, At: at(40), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanStop, ScanCards: []string{}, TripID: i64p(trip)},
					{ID: 11, At: at(42), Kind: protocol.KindDoor, Result: resultBoard},
					{ID: 12, At: at(46), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanStop, ScanCards: []string{}, TripID: i64p(trip)},
					{ID: 13, At: at(48), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanEmpty, ScanCards: []string{}, TripID: nil},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true, LatestBoardAt: tp(at(42))},
			},
			wantOK:       true,
			wantEndedAt:  at(46),
			wantScanID:   12,
			wantLinkScan: false,
			wantFixLat:   inCampusLat,
		},
		{
			name: "stop scan with nil trip_id and empty scan on another trip do not qualify",
			in: autoEndInput{
				Trip: toTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(45), Lat: inCampusLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 10, At: at(46), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanStop, ScanCards: []string{}, TripID: nil},
					{ID: 11, At: at(47), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanEmpty, ScanCards: []string{}, TripID: i64p(other)},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true},
			},
			wantOK: false,
		},
		{
			name: "newer outside fix breaks campus visit",
			in: autoEndInput{
				Trip: toTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(45), Lat: inCampusLat, Lon: cLon},
					{ID: 2, CrewID: driver, At: at(49), Lat: jitterOutLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 10, At: at(46), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanStop, ScanCards: []string{}, TripID: i64p(trip)},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true},
			},
			wantOK: false,
		},
		{
			name: "to_school yard start rejected without boarding or departure",
			in: autoEndInput{
				Trip: toTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(1), Lat: inCampusLat, Lon: cLon},
					{ID: 2, CrewID: driver, At: at(2), Lat: jitterOutLat, Lon: cLon}, // within +100m buffer -> not departed
					{ID: 3, CrewID: driver, At: at(4), Lat: inCampusLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 10, At: at(5), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanStop, ScanCards: []string{}, TripID: i64p(trip)},
				},
			},
			wantOK: false,
		},
		{
			name: "to_school empty run ends once bus departed beyond geofence + 100m and returned",
			in: autoEndInput{
				Trip: toTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(1), Lat: inCampusLat, Lon: cLon},
					{ID: 2, CrewID: driver, At: at(10), Lat: departedLat, Lon: cLon},
					{ID: 3, CrewID: driver, At: at(25), Lat: inCampusLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 10, At: at(26), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanStop, ScanCards: []string{}, TripID: i64p(trip)},
				},
			},
			wantOK:      true,
			wantEndedAt: at(26),
			wantScanID:  10,
			wantFixLat:  inCampusLat,
		},
		{
			name: "from_school yard start rejected even with boardings when bus never left campus + 100m",
			in: autoEndInput{
				Trip: fromTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(1), Lat: inCampusLat, Lon: cLon},
					{ID: 2, CrewID: driver, At: at(3), Lat: jitterOutLat, Lon: cLon},
					{ID: 3, CrewID: driver, At: at(5), Lat: inCampusLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 10, At: at(6), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanStop, ScanCards: []string{}, TripID: i64p(trip)},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true, LatestBoardAt: tp(at(2))},
			},
			wantOK: false,
		},
		{
			name: "from_school last drop >10m before return ends at F_onset when no rider onboard",
			in: autoEndInput{
				Trip: fromTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(5), Lat: departedLat, Lon: cLon},
					{ID: 2, CrewID: driver, At: at(50), Lat: inCampusLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 10, At: at(32), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanStop, ScanCards: []string{}, TripID: i64p(trip)},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true, LatestBoardAt: tp(at(2)), HasOnboardRider: false},
			},
			wantOK:      true,
			wantEndedAt: at(50),
			wantScanID:  10,
			wantFixLat:  inCampusLat,
		},
		{
			name: "from_school scan >10m before return rejected if rider still onboard",
			in: autoEndInput{
				Trip: fromTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(5), Lat: departedLat, Lon: cLon},
					{ID: 2, CrewID: driver, At: at(50), Lat: inCampusLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 10, At: at(32), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanStop, ScanCards: []string{}, TripID: i64p(trip)},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true, LatestBoardAt: tp(at(2)), HasOnboardRider: true},
			},
			wantOK: false,
		},
		{
			name: "from_school scan >10m before return rejected with zero boardings",
			in: autoEndInput{
				Trip: fromTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(5), Lat: departedLat, Lon: cLon},
					{ID: 2, CrewID: driver, At: at(50), Lat: inCampusLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 10, At: at(32), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanStop, ScanCards: []string{}, TripID: i64p(trip)},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: false},
			},
			wantOK: false,
		},
		{
			name: "from_school zero boardings allowed when 0-card scan occurs within 10m of campus return",
			in: autoEndInput{
				Trip: fromTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(5), Lat: departedLat, Lon: cLon},
					{ID: 2, CrewID: driver, At: at(35), Lat: inCampusLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 10, At: at(36), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanStop, ScanCards: []string{}, TripID: i64p(trip)},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: false},
			},
			wantOK:      true,
			wantEndedAt: at(36),
			wantScanID:  10,
			wantFixLat:  inCampusLat,
		},
		{
			name: "to_school scan >10m before return rejected if rider still onboard",
			in: autoEndInput{
				Trip: toTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(5), Lat: departedLat, Lon: cLon},
					{ID: 2, CrewID: driver, At: at(50), Lat: inCampusLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 10, At: at(32), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanStop, ScanCards: []string{}, TripID: i64p(trip)},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true, LatestBoardAt: tp(at(10)), HasOnboardRider: true},
			},
			wantOK: false,
		},
		{
			name: "to_school scan >10m before return allowed when departed and no rider onboard",
			in: autoEndInput{
				Trip: toTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(5), Lat: departedLat, Lon: cLon},
					{ID: 2, CrewID: driver, At: at(50), Lat: inCampusLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 10, At: at(32), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanStop, ScanCards: []string{}, TripID: i64p(trip)},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: false},
			},
			wantOK:      true,
			wantEndedAt: at(50),
			wantScanID:  10,
			wantFixLat:  inCampusLat,
		},
		{
			name: "same-timestamp inside/outside tie keeps inside fix",
			in: autoEndInput{
				Trip: toTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(45), Lat: inCampusLat, Lon: cLon},
					{ID: 2, CrewID: driver, At: at(45), Lat: jitterOutLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 10, At: at(46), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanStop, ScanCards: []string{}, TripID: i64p(trip)},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true},
			},
			wantOK:      true,
			wantEndedAt: at(46),
			wantScanID:  10,
			wantFixLat:  inCampusLat,
		},
		// --- SEV-1 #2: Dual-crew trajectory & stationary office phone ---
		{
			name: "dual-crew teleportation rejected: driver on highway while didi office phone in campus",
			in: autoEndInput{
				Trip: fromTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(10), Lat: departedLat, Lon: cLon},
					{ID: 2, CrewID: didi, At: at(25), Lat: inCampusLat, Lon: cLon},
					{ID: 3, CrewID: driver, At: at(30), Lat: departedLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 10, At: at(26), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanStop, ScanCards: []string{}, TripID: i64p(trip)},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true, LatestBoardAt: tp(at(5))},
			},
			wantOK: false,
		},
		{
			name: "dual-crew valid arrival: both rode into campus picks earliest ended_at",
			in: autoEndInput{
				Trip: fromTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(10), Lat: departedLat, Lon: cLon},
					{ID: 2, CrewID: didi, At: at(10), Lat: departedLat, Lon: cLon},
					{ID: 3, CrewID: driver, At: at(44), Lat: inCampusLat, Lon: cLon},
					{ID: 4, CrewID: didi, At: at(45), Lat: cLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 10, At: at(40), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanStop, ScanCards: []string{}, TripID: i64p(trip)},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true, LatestBoardAt: tp(at(5))},
			},
			wantOK:      true,
			wantEndedAt: at(44),
			wantScanID:  10,
			wantFixLat:  inCampusLat,
		},
		{
			name: "dual-crew valid arrival: driver battery died en route before didi entered campus",
			in: autoEndInput{
				Trip: fromTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(15), Lat: departedLat, Lon: cLon},
					{ID: 2, CrewID: didi, At: at(15), Lat: departedLat, Lon: cLon},
					{ID: 3, CrewID: didi, At: at(45), Lat: inCampusLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 10, At: at(46), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanStop, ScanCards: []string{}, TripID: i64p(trip)},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true, LatestBoardAt: tp(at(5))},
			},
			wantOK:      true,
			wantEndedAt: at(46),
			wantScanID:  10,
			wantFixLat:  inCampusLat,
		},
		{
			name: "dual-crew valid arrival: didi tea-stall walk 180m (< +100m buffer) does not contradict driver",
			in: autoEndInput{
				Trip: fromTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(10), Lat: departedLat, Lon: cLon},
					{ID: 2, CrewID: driver, At: at(45), Lat: inCampusLat, Lon: cLon},
					{ID: 3, CrewID: didi, At: at(48), Lat: teaStallLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 10, At: at(46), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanStop, ScanCards: []string{}, TripID: i64p(trip)},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true, LatestBoardAt: tp(at(5))},
			},
			wantOK:      true,
			wantEndedAt: at(46),
			wantScanID:  10,
			wantFixLat:  inCampusLat,
		},
		{
			name: "to_school stationary office phone rejected when LatestBoardAt > fOnset",
			in: autoEndInput{
				Trip: toTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(2), Lat: inCampusLat, Lon: cLon},
					{ID: 2, CrewID: driver, At: at(20), Lat: inCampusLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 10, At: at(21), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanStop, ScanCards: []string{}, TripID: i64p(trip)},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true, LatestBoardAt: tp(at(10))},
			},
			wantOK: false,
		},
		{
			name: "to_school phone opened at campus after boardings accepted (LatestBoardAt <= fOnset)",
			in: autoEndInput{
				Trip: toTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(30), Lat: inCampusLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 10, At: at(31), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanStop, ScanCards: []string{}, TripID: i64p(trip)},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true, LatestBoardAt: tp(at(30))},
			},
			wantOK:      true,
			wantEndedAt: at(31),
			wantScanID:  10,
			wantFixLat:  inCampusLat,
		},
		// --- SEV-1 #3: Pre-start no_trip recheck deferral ---
		{
			name: "pre-start no_trip DOOR in [WindowStart, scan.At] defers auto-end",
			in: autoEndInput{
				Trip: toTrip,
				Now:  at(50),
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(45), Lat: inCampusLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 4, At: at(-10), Kind: protocol.KindDoor, Result: resultNoTrip},
					{ID: 10, At: at(46), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanEmpty, ScanCards: []string{}, TripID: nil},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: false},
			},
			wantOK:       false,
			wantDeferred: true,
		},
		{
			name: "pre-start unattached moving SCAN in [WindowStart, scan.At] defers auto-end",
			in: autoEndInput{
				Trip: toTrip,
				Now:  at(50),
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(45), Lat: inCampusLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 4, At: at(-10), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanStop, ScanCards: []string{"C1"}, TripID: nil},
					{ID: 10, At: at(46), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanEmpty, ScanCards: []string{}, TripID: nil},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true, LatestBoardAt: tp(at(10))},
			},
			wantOK:       false,
			wantDeferred: true,
		},
		{
			name: "no_trip older than recheckSince (36h) does not stall auto-end",
			in: autoEndInput{
				Trip: autoEndTrip{
					ID: trip, VehicleID: bus, StartedAt: at(0), WindowStart: at(-40 * 60), Direction: "to_school",
					CampusLat: cLat, CampusLon: cLon, GeofenceM: geoM,
				},
				Now: at(50),
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(45), Lat: inCampusLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 4, At: at(-38 * 60), Kind: protocol.KindDoor, Result: resultNoTrip},
					{ID: 10, At: at(46), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanEmpty, ScanCards: []string{}, TripID: nil},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true, LatestBoardAt: tp(at(10))},
			},
			wantOK:       true,
			wantEndedAt:  at(46),
			wantScanID:   10,
			wantLinkScan: true,
			wantFixLat:   inCampusLat,
		},
		// --- SEV-2 #5A: Pre-start IGN_OFF empty scan guard ---
		{
			name: "pre-start IGN_OFF disqualifies unattached empty scan",
			in: autoEndInput{
				Trip: toTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(10), Lat: inCampusLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 2, At: at(-5), Kind: kindIgnOff},
					{ID: 10, At: at(12), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanEmpty, ScanCards: []string{}, TripID: nil},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true, LatestBoardAt: tp(at(5))},
			},
			wantOK: false,
		},
		{
			name: "IGN_OFF after StartedAt qualifies unattached empty scan",
			in: autoEndInput{
				Trip: toTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(45), Lat: inCampusLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 2, At: at(44), Kind: kindIgnOff},
					{ID: 10, At: at(46), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanEmpty, ScanCards: []string{}, TripID: nil},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true, LatestBoardAt: tp(at(10))},
			},
			wantOK:       true,
			wantEndedAt:  at(46),
			wantScanID:   10,
			wantLinkScan: true,
			wantFixLat:   inCampusLat,
		},
		{
			name: "pre-start IGN_OFF followed by IGN_ON then post-start IGN_OFF qualifies empty scan",
			in: autoEndInput{
				Trip: toTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(45), Lat: inCampusLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 1, At: at(-10), Kind: kindIgnOff},
					{ID: 2, At: at(-2), Kind: kindIgnOn},
					{ID: 3, At: at(44), Kind: kindIgnOff},
					{ID: 10, At: at(46), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanEmpty, ScanCards: []string{}, TripID: nil},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true, LatestBoardAt: tp(at(10))},
			},
			wantOK:       true,
			wantEndedAt:  at(46),
			wantScanID:   10,
			wantLinkScan: true,
			wantFixLat:   inCampusLat,
		},
		// --- SEV-2 #5B: Future-clock ended_at clamp ---
		{
			name: "future-clock ended_at clamped to Now",
			in: autoEndInput{
				Trip: toTrip,
				Now:  at(47),
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(45), Lat: inCampusLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 10, At: at(52), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanEmpty, ScanCards: []string{}, TripID: nil},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true, LatestBoardAt: tp(at(10))},
			},
			wantOK:       true,
			wantEndedAt:  at(47),
			wantScanID:   10,
			wantLinkScan: true,
			wantFixLat:   inCampusLat,
		},
		// --- /hack HIGH #2: 1-second DOOR/TAP tie & manual / from_school onboard rider guards ---
		{
			name: "same-second higher-ID DOOR board breaks earlier 0-card SCAN",
			in: autoEndInput{
				Trip: toTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(10), Lat: departedLat, Lon: cLon},
					{ID: 2, CrewID: driver, At: at(45), Lat: inCampusLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 10, At: at(46), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanStop, ScanCards: []string{}, TripID: i64p(trip)},
					{ID: 11, At: at(46), Kind: protocol.KindDoor, Result: resultBoard},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true, LatestBoardAt: tp(at(46))},
			},
			wantOK: false,
		},
		{
			name: "from_school rejects auto-end within 10m when HasOnboardRider is true",
			in: autoEndInput{
				Trip: fromTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(10), Lat: departedLat, Lon: cLon},
					{ID: 2, CrewID: driver, At: at(45), Lat: inCampusLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 10, At: at(46), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanStop, ScanCards: []string{}, TripID: i64p(trip)},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true, LatestBoardAt: tp(at(5)), HasOnboardRider: true},
			},
			wantOK: false,
		},
		{
			name: "to_school rejects manual onboard rider without prior departure",
			in: autoEndInput{
				Trip: toTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(45), Lat: inCampusLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 10, At: at(46), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanEmpty, ScanCards: []string{}, TripID: nil},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true, LatestBoardAt: tp(at(10)), HasOnboardRider: true, HasManualOnboardRider: true},
			},
			wantOK: false,
		},
		{
			name: "to_school accepts manual onboard rider after route departure and post-board campus return",
			in: autoEndInput{
				Trip: toTrip,
				Fixes: []autoEndFix{
					{ID: 1, CrewID: driver, At: at(10), Lat: departedLat, Lon: cLon},
					{ID: 2, CrewID: driver, At: at(45), Lat: inCampusLat, Lon: cLon},
				},
				Events: []autoEndEvent{
					{ID: 10, At: at(46), Kind: protocol.KindScan, Result: resultScan, Why: protocol.ScanEmpty, ScanCards: []string{}, TripID: nil},
				},
				Boardings: autoEndBoardings{HasAnyBoarding: true, LatestBoardAt: tp(at(20)), HasOnboardRider: true, HasManualOnboardRider: true},
			},
			wantOK:       true,
			wantEndedAt:  at(46),
			wantScanID:   10,
			wantLinkScan: true,
			wantFixLat:   inCampusLat,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok, deferred := evaluateAutoEnd(tc.in)
			if ok != tc.wantOK || deferred != tc.wantDeferred {
				t.Fatalf("ok=%v deferred=%v, want ok=%v deferred=%v (dec=%+v)",
					ok, deferred, tc.wantOK, tc.wantDeferred, got)
			}
			if !ok {
				return
			}
			if !got.EndedAt.Equal(tc.wantEndedAt) {
				t.Errorf("EndedAt = %v, want %v", got.EndedAt, tc.wantEndedAt)
			}
			if got.ScanEventID != tc.wantScanID {
				t.Errorf("ScanEventID = %d, want %d", got.ScanEventID, tc.wantScanID)
			}
			if got.LinkScanTrip != tc.wantLinkScan {
				t.Errorf("LinkScanTrip = %v, want %v", got.LinkScanTrip, tc.wantLinkScan)
			}
			if got.FixLat != tc.wantFixLat {
				t.Errorf("FixLat = %v, want %v", got.FixLat, tc.wantFixLat)
			}
		})
	}
}
