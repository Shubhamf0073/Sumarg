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
}
