package positions

import (
	"math"
	"testing"
	"time"
)

func f32(v float32) *float32 { return &v }

func TestFilterFixes(t *testing.T) {
	now := time.Date(2026, 12, 26, 3, 0, 0, 0, time.UTC)
	started := now.Add(-15 * time.Minute)

	in := []FixIn{
		{At: now.Add(-2 * time.Minute), Lat: 23.03, Lon: 72.58, AccuracyM: f32(25)},   // kept
		{At: now.Add(-2 * time.Minute), Lat: 23.031, Lon: 72.581, AccuracyM: f32(10)}, // sharper at same ts -> replaces
		{At: now.Add(10 * time.Minute), Lat: 23.04, Lon: 72.59, AccuracyM: f32(8)},    // fast-clock en-route fix
		{At: now.Add(14 * time.Minute), Lat: 23.045, Lon: 72.595, AccuracyM: f32(18)}, // newer fast-clock campus fix -> wins over older 8m fix
		{At: now.Add(-time.Minute), Lat: 0, Lon: 0, AccuracyM: f32(5)},                // null island -> dropped
		{At: now.Add(-time.Minute), Lat: 23.05, Lon: 72.60, AccuracyM: f32(250)},      // coarse > 200 m -> dropped
		{At: started.Add(-10 * time.Minute), Lat: 23.05, Lon: 72.60},                  // before started_at - 5m -> dropped
		{At: now.Add(-time.Minute), Lat: math.NaN(), Lon: 72.60},                      // NaN -> dropped
		{At: time.Time{}, Lat: 23.05, Lon: 72.60},                                     // zero ts -> dropped
	}
	got := filterFixes(in, now, &started)
	if len(got) != 2 {
		t.Fatalf("len = %d (%+v), want 2", len(got), got)
	}
	if got[0].Lat != 23.031 || got[0].AccuracyM == nil || *got[0].AccuracyM != 10 {
		t.Fatalf("got[0] = %+v, want sharper deduped fix", got[0])
	}
	if !got[1].At.Equal(now) || got[1].Lat != 23.045 {
		t.Fatalf("got[1] = %+v, want clamped %v with newer fast-clock campus lat 23.045", got[1], now)
	}
	// A smaller +3m fast-clock drift also clamps to now (never stores future timestamps).
	clamped := filterFixes([]FixIn{{At: now.Add(3 * time.Minute), Lat: 23.046, Lon: 72.596, AccuracyM: f32(15)}}, now, &started)
	if len(clamped) != 1 || !clamped[0].At.Equal(now) || clamped[0].Lat != 23.046 {
		t.Fatalf("3m fast-clock got = %+v, want clamped to %v", clamped, now)
	}
}

func TestHaversineMAndAnyFixInCampus(t *testing.T) {
	// Campus center in Ahmedabad; ~0.001 deg lat is ~111.2 m.
	const cLat, cLon = 23.0300, 72.5800
	if d := haversineM(cLat, cLon, cLat, cLon); d != 0 {
		t.Fatalf("same point distance = %v, want 0", d)
	}
	nearLat := cLat + 0.001 // ~111 m
	farLat := cLat + 0.005  // ~556 m
	if d := haversineM(cLat, cLon, nearLat, cLon); d < 105 || d > 118 {
		t.Fatalf("near distance = %v, want ~111 m", d)
	}
	if d := haversineM(cLat, cLon, farLat, cLon); d < 540 || d > 570 {
		t.Fatalf("far distance = %v, want ~556 m", d)
	}
	for _, tc := range []struct {
		name      string
		fixes     []cleanFix
		geofenceM int32
		want      bool
	}{
		{"empty batch", nil, 150, false},
		{"outside campus only", []cleanFix{{Lat: farLat, Lon: cLon}}, 150, false},
		{"exact campus center", []cleanFix{{Lat: cLat, Lon: cLon}}, 150, true},
		{"mixed batch with one inside", []cleanFix{{Lat: farLat, Lon: cLon}, {Lat: nearLat, Lon: cLon}}, 150, true},
		{"just outside tighter geofence", []cleanFix{{Lat: nearLat, Lon: cLon}}, 100, false},
	} {
		if got := anyFixInCampus(tc.fixes, cLat, cLon, tc.geofenceM); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}
