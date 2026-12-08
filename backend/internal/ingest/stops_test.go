package ingest

import (
	"math"
	"testing"
	"time"
)

var stopT0 = time.Date(2026, 12, 8, 1, 30, 0, 0, time.UTC) // 07:00 IST

// at is a fix east (x) / north (y) of (lat0, lon0) by metres, at t0+s seconds.
func fixAt(lat0, lon0, x, y float64, s int) Fix {
	rad := math.Pi / 180
	return Fix{At: stopT0.Add(time.Duration(s) * time.Second),
		Lat: lat0 + y/(earthRadiusM*rad), Lon: lon0 + x/(earthRadiusM*rad*math.Cos(lat0*rad))}
}

const sLat, sLon = 23.04, 72.51

func oneStop() TripStopsState {
	return TripStopsState{Found: true, StartedAt: stopT0, Stops: []StopGeo{{ID: 7, Lat: sLat, Lon: sLon, RadiusM: 60}}}
}

// along is fixes every 10 s along the x axis (y = 0) from x0, speed m/s.
func along(x0, speed float64, s0, n int) []Fix {
	out := make([]Fix, n)
	for i := range out {
		out[i] = fixAt(sLat, sLon, x0+speed*float64(10*i), 0, s0+10*i)
	}
	return out
}

func near(t *testing.T, name string, got *time.Time, want time.Time) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s: none, want %v", name, want.Sub(stopT0))
		return
	}
	if d := got.Sub(want); d < -time.Second || d > time.Second {
		t.Fatalf("%s: %v, want %v", name, got.Sub(stopT0), want.Sub(stopT0))
	}
}

func TestStopPassThroughWithoutFixInside(t *testing.T) {
	// Fixes at -84 and +84 m (both outside the 60 m geofence): the bus passes the stop between them.
	tr := newStopTracker(1, oneStop())
	v := tr.observe([]Fix{fixAt(sLat, sLon, -84, 0, 0), fixAt(sLat, sLon, 84, 0, 10)})
	if len(v) != 1 || v[0].StopID != 7 {
		t.Fatalf("visits %+v", v)
	}
	// Enters at x = -60 (24/168 of the way), leaves at +60 (144/168); +84 is within the exit margin: no departure yet.
	near(t, "arrived", v[0].ArrivedAt, stopT0.Add(10*time.Second*24/168))
	if v[0].DepartedAt != nil {
		t.Fatalf("departed inside the margin: %v", v[0].DepartedAt)
	}
	v = tr.observe([]Fix{fixAt(sLat, sLon, 200, 0, 20)})
	if len(v) != 1 || v[0].ArrivedAt != nil {
		t.Fatalf("second batch %+v", v)
	}
	near(t, "departed", v[0].DepartedAt, stopT0.Add(10*time.Second*144/168))
}

func TestStopDwellAndEdgeJitter(t *testing.T) {
	tr := newStopTracker(1, oneStop())
	fs := []Fix{
		fixAt(sLat, sLon, -200, 0, 0),
		fixAt(sLat, sLon, -100, 0, 10),
		fixAt(sLat, sLon, -20, 0, 20), // enters at -60: half way between 10 s and 20 s
		fixAt(sLat, sLon, 0, 0, 60),
		fixAt(sLat, sLon, 75, 0, 70), // jitter: outside the radius, inside the margin
		fixAt(sLat, sLon, 10, 0, 80), // back in
		fixAt(sLat, sLon, 50, 0, 120),
		fixAt(sLat, sLon, 250, 0, 130), // gone: left at +60, 1/20 of the way
	}
	v := tr.observe(fs)
	if len(v) != 1 {
		t.Fatalf("visits %+v", v)
	}
	near(t, "arrived", v[0].ArrivedAt, stopT0.Add(15*time.Second))
	near(t, "departed", v[0].DepartedAt, stopT0.Add(120*time.Second+500*time.Millisecond))
	// A later visit to the same stop changes nothing.
	if v = tr.observe(along(250, -20, 140, 20)); len(v) != 0 {
		t.Fatalf("second visit %+v", v)
	}
}

func TestStopIgnoresOldFixesAndGaps(t *testing.T) {
	st := oneStop()
	st.StartedAt = stopT0.Add(time.Minute)
	tr := newStopTracker(1, st)
	// Inside before the trip started: not an arrival.
	if v := tr.observe([]Fix{fixAt(sLat, sLon, 0, 0, 0), fixAt(sLat, sLon, 0, 0, 30)}); len(v) != 0 {
		t.Fatalf("before start %+v", v)
	}
	// After the start, out of order in the batch: sorted; then a resend of the same fixes adds nothing.
	b := []Fix{fixAt(sLat, sLon, 300, 0, 120), fixAt(sLat, sLon, -300, 0, 70), fixAt(sLat, sLon, 0, 0, 90)}
	v := tr.observe(b)
	if len(v) != 1 || v[0].ArrivedAt == nil || v[0].DepartedAt == nil {
		t.Fatalf("after start %+v", v)
	}
	if v := tr.observe(b); len(v) != 0 {
		t.Fatalf("resend %+v", v)
	}

	// Fixes more than 2 min apart aren't joined: a pass between them isn't seen.
	tr = newStopTracker(1, oneStop())
	if v := tr.observe([]Fix{fixAt(sLat, sLon, -300, 0, 0), fixAt(sLat, sLon, 300, 0, 180)}); len(v) != 0 {
		t.Fatalf("gap %+v", v)
	}
	// Nor more than 3 km.
	tr = newStopTracker(1, oneStop())
	if v := tr.observe([]Fix{fixAt(sLat, sLon, -2000, 0, 0), fixAt(sLat, sLon, 2000, 0, 60)}); len(v) != 0 {
		t.Fatalf("jump %+v", v)
	}
}

func TestStopRebuildAndClone(t *testing.T) {
	st := oneStop()
	st.Stops = append(st.Stops, StopGeo{ID: 8, Lat: sLat, Lon: sLon + 0.01, RadiusM: 60}) // ~1 km east
	arrived := stopT0.Add(30 * time.Second)
	st.Arrived = []time.Time{arrived, {}}
	st.Departed = []time.Time{{}, {}}
	tr := newStopTracker(1, st)
	// After a restart the bus is known to be at stop 7: the first fix away is its departure, at its arrival (the
	// last time known inside).
	c := tr.clone()
	v := c.observe([]Fix{fixAt(sLat, sLon, 400, 0, 100)})
	if len(v) != 1 || v[0].StopID != 7 || v[0].ArrivedAt != nil {
		t.Fatalf("rebuilt %+v", v)
	}
	near(t, "departed", v[0].DepartedAt, arrived)
	// The clone moved, the original didn't (a batch that failed to store is seen again).
	if !tr.departed[0].IsZero() || tr.last != nil {
		t.Fatal("clone shares state")
	}
	// Two stops in order along one road, nothing recorded yet.
	st.Arrived, st.Departed = nil, nil
	tr = newStopTracker(1, st)
	east := 0.01 * math.Pi / 180 * earthRadiusM * math.Cos(sLat*math.Pi/180)
	var got []StopVisit
	for _, f := range along(-100, 15, 200, int((east+200)/150)+2) {
		got = append(got, tr.observe([]Fix{f})...)
	}
	ids := map[int64]int{}
	for _, v := range got {
		if v.ArrivedAt != nil {
			ids[v.StopID]++
		}
	}
	if ids[7] != 1 || ids[8] != 1 || tr.departed[0].IsZero() || tr.arrived[1].Before(tr.departed[0]) {
		t.Fatalf("two stops: %v arrived %v departed %v", ids, tr.arrived, tr.departed)
	}
}

func TestCrossingStill(t *testing.T) {
	s := StopGeo{Lat: sLat, Lon: sLon, RadiusM: 60}
	a := stopPoint{at: stopT0, lat: sLat, lon: sLon}
	b := stopPoint{at: stopT0.Add(10 * time.Second), lat: sLat, lon: sLon}
	if in, out := crossing(s, a, b); !in.Equal(a.at) || !out.Equal(b.at) {
		t.Fatalf("still inside: %v %v", in, out)
	}
	f := fixAt(sLat, sLon, 500, 0, 0)
	a.lat, a.lon, b.lat, b.lon = f.Lat, f.Lon, f.Lat, f.Lon
	if in, _ := crossing(s, a, b); !in.IsZero() {
		t.Fatal("still outside crossed")
	}
}

// A loop route whose last stop is by its first (review M4.2b): the start reaches stop 1 only; the last stop is
// reached when the bus comes back, after the stops between. A later stop beyond the look-ahead isn't taken early.
func TestStopRouteOrder(t *testing.T) {
	east := func(m float64) (float64, float64) {
		f := fixAt(sLat, sLon, m, 0, 0)
		return f.Lat, f.Lon
	}
	var st TripStopsState
	st.Found, st.StartedAt = true, stopT0
	for i, x := range []float64{0, 800, 1600, 2400, 3200} {
		la, lo := east(x)
		st.Stops = append(st.Stops, StopGeo{ID: int64(i + 1), Lat: la, Lon: lo, RadiusM: 60})
	}
	back := fixAt(sLat, sLon, 0, 40, 0) // the loop's last stop, 40 m north of the first
	st.Stops = append(st.Stops, StopGeo{ID: 6, Lat: back.Lat, Lon: back.Lon, RadiusM: 60})
	tr := newStopTracker(1, st)
	v := tr.observe([]Fix{fixAt(sLat, sLon, 0, 0, 10)})
	if len(v) != 1 || v[0].StopID != 1 {
		t.Fatalf("start reaches %+v, want stop 1 only", v)
	}
	// Out to the far end and back along the same road, 100 m per 10 s.
	s := 20
	for x := 100.0; x <= 3300; x += 100 {
		tr.observe([]Fix{fixAt(sLat, sLon, x, 0, s)})
		s += 10
	}
	for x := 3200.0; x >= 0; x -= 100 {
		tr.observe([]Fix{fixAt(sLat, sLon, x, 20, s)})
		s += 10
	}
	for i := range st.Stops {
		if tr.arrived[i].IsZero() {
			t.Fatalf("stop %d never reached: %v", i+1, tr.arrived)
		}
		if i > 0 && tr.arrived[i].Before(tr.arrived[i-1]) {
			t.Fatalf("stop %d reached before stop %d: %v", i+1, i, tr.arrived)
		}
	}
	if !tr.arrived[5].After(tr.arrived[4]) {
		t.Fatal("loop's last stop taken at the start")
	}

	// Within reach of both stop 1 and stop 6 (each ≤ 60 m away): only stop 1, in route order.
	tr = newStopTracker(1, st)
	if v := tr.observe([]Fix{fixAt(sLat, sLon, 0, 40, 10)}); len(v) != 1 || v[0].StopID != 1 {
		t.Fatalf("by stops 1 and 6 at the start: %+v", v)
	}
}

// Beyond the route-order window a stop counts once the trip has run half its offset (human decision 2026-12-08): a
// detour past five stops doesn't stop detection, and a loop's last stop (large offset) isn't taken at the start.
func TestStopTimeGateBeyondWindow(t *testing.T) {
	var st TripStopsState
	st.Found, st.StartedAt = true, stopT0
	for i := 0; i < 8; i++ { // 500 m apart, 2 min each
		f := fixAt(sLat, sLon, 500*float64(i), 0, 0)
		st.Stops = append(st.Stops, StopGeo{ID: int64(i + 1), Lat: f.Lat, Lon: f.Lon, RadiusM: 60, OffsetS: 120 * i})
	}
	loop := fixAt(sLat, sLon, 0, 40, 0) // last stop by the first, due at 20 min
	st.Stops = append(st.Stops, StopGeo{ID: 9, Lat: loop.Lat, Lon: loop.Lon, RadiusM: 60, OffsetS: 1200})

	tr := newStopTracker(1, st)
	if v := tr.observe([]Fix{fixAt(sLat, sLon, 0, 0, 10)}); len(v) != 1 || v[0].StopID != 1 {
		t.Fatalf("start: %+v (the loop's last stop isn't due yet)", v)
	}
	// Signal lost; next heard at stop 7 (index 6, 5 stops beyond stop 1), 11 min in: past half its 12 min.
	v := tr.observe([]Fix{fixAt(sLat, sLon, 3000, 0, 660)})
	if len(v) != 2 || v[0].StopID != 1 || v[0].DepartedAt == nil || v[1].StopID != 7 || v[1].ArrivedAt == nil {
		t.Fatalf("after the detour: %+v", v)
	}
	// Not due: index 6 reached only at 5 min in (half of 12 min is 6) — the window alone decides, and it is out.
	tr = newStopTracker(1, st)
	tr.observe([]Fix{fixAt(sLat, sLon, 0, 0, 10)})
	if v := tr.observe([]Fix{fixAt(sLat, sLon, 3000, 0, 300)}); len(v) != 1 || v[0].StopID != 1 {
		t.Fatalf("not yet due: %+v", v)
	}
	// Back at the start 15 min in: the loop's last stop (due at 20 min, half = 10) counts.
	if v := tr.observe([]Fix{fixAt(sLat, sLon, 0, 40, 900)}); len(v) != 1 || v[0].StopID != 9 {
		t.Fatalf("loop end: %+v", v)
	}
}
