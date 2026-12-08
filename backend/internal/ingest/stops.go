package ingest

import (
	"math"
	"sort"
	"time"
)

// Stop detection (M4.2b, docs/05 §5): when a running trip's bus arrives at and leaves each stop of its route, from
// the fixes the unit sends. A fix every ~10 s (or 150 m) can step over a 60 m geofence, so each pair of consecutive
// fixes is checked as a segment: a bus passing through a stop without a fix inside it still arrives (and departs) at
// the interpolated times. The first arrival and the first departure count; a stop visited again stays as it was.
const (
	// stopExitMarginM: a bus is gone from a stop only beyond radius + this (GNSS jitter at the edge isn't a departure).
	stopExitMarginM = 30.0
	// stopSegmentMax: fixes further apart than this (time or distance) aren't joined into a segment — an offline
	// gap or a jump; each fix is then tested alone.
	stopSegmentMaxGap = 2 * time.Minute
	stopSegmentMaxM   = 3000.0
	// stopLookAhead: a stop is reached only in route order — the first stop not yet reached or one of the next
	// stopLookAhead (a bus may pass up to that many in a row unseen). A loop route's last stop by its first, or a later
	// stop on the same road, isn't taken early. Beyond that, a stop counts once the trip has run half its offset
	// (human decision 2026-12-08), so a detour past more stops doesn't stop detection for the rest of the trip.
	stopLookAhead = 3
)

// StopGeo is one active stop of a trip's route, as stop detection sees it.
type StopGeo struct {
	ID      int64
	Lat     float64
	Lon     float64
	RadiusM float64
	OffsetS int // time from trip start: learned, else planned (0 = unknown: only the route-order window applies)
}

// StopVisit is a stop's arrival and/or departure seen in one batch (nil = not seen now), written to trip_stops.
type StopVisit struct {
	StopID     int64      `json:"stop_id"`
	ArrivedAt  *time.Time `json:"arrived_at,omitempty"`
	DepartedAt *time.Time `json:"departed_at,omitempty"`
}

// TripStopsState is what is recorded for a running trip (TripStopsForDetect), to start or rebuild its detector.
type TripStopsState struct {
	StartedAt time.Time
	Stops     []StopGeo   // in route order
	Arrived   []time.Time // per stop; zero = not yet
	Departed  []time.Time // per stop; zero = not yet
	Found     bool        // false = no started trip with that id on this bus
}

type stopPoint struct {
	at       time.Time
	lat, lon float64
}

// stopTracker follows one running trip. Not safe for concurrent use: the pipeline holds the unit's lock.
type stopTracker struct {
	trip     int64
	found    bool // the trip's stops were loaded (else nothing is detected and the tracker isn't kept)
	started  time.Time
	stops    []StopGeo
	arrived  []time.Time
	departed []time.Time
	inUntil  []time.Time // last time the bus was within the radius (departure time once it is clear)
	last     *stopPoint
}

func newStopTracker(trip int64, s TripStopsState) *stopTracker {
	n := len(s.Stops)
	t := &stopTracker{trip: trip, found: s.Found, started: s.StartedAt, stops: s.Stops, arrived: make([]time.Time, n),
		departed: make([]time.Time, n), inUntil: make([]time.Time, n)}
	copy(t.arrived, s.Arrived)
	copy(t.departed, s.Departed)
	for i := range t.inUntil {
		if !t.arrived[i].IsZero() && t.departed[i].IsZero() {
			t.inUntil[i] = t.arrived[i] // rebuilt after a restart: at the stop since it arrived
		}
	}
	return t
}

// clone is a copy observe can change without touching t (kept only once the batch is stored).
func (t *stopTracker) clone() *stopTracker {
	c := *t
	c.arrived = append([]time.Time(nil), t.arrived...)
	c.departed = append([]time.Time(nil), t.departed...)
	c.inUntil = append([]time.Time(nil), t.inUntil...)
	if t.last != nil {
		l := *t.last
		c.last = &l
	}
	return &c
}

// observe takes a batch's fixes and returns the arrivals and departures they show, by stop. Fixes before the trip
// started, or not newer than the last one seen, are left out (a journal replay of older fixes, a resend).
func (t *stopTracker) observe(fixes []Fix) []StopVisit {
	fs := append([]Fix(nil), fixes...)
	sort.SliceStable(fs, func(i, j int) bool { return fs[i].At.Before(fs[j].At) })
	visits := map[int]*StopVisit{}
	visit := func(i int) *StopVisit {
		v, ok := visits[i]
		if !ok {
			v = &StopVisit{StopID: t.stops[i].ID}
			visits[i] = v
		}
		return v
	}
	for _, f := range fs {
		if f.At.Before(t.started) || (t.last != nil && !f.At.After(t.last.at)) {
			continue
		}
		cur := stopPoint{at: f.At, lat: f.Lat, lon: f.Lon}
		prev := t.last
		if prev != nil && (cur.at.Sub(prev.at) > stopSegmentMaxGap || distM(prev.lat, prev.lon, cur.lat, cur.lon) > stopSegmentMaxM) {
			prev = nil
		}
		limit := t.reachable()
		ran := cur.at.Sub(t.started)
		for i, s := range t.stops {
			due := s.OffsetS > 0 && ran >= time.Duration(s.OffsetS)*time.Second/2
			t.step(i, s, prev, cur, visit, i <= limit || due)
		}
		t.last = &cur
	}
	out := make([]StopVisit, 0, len(visits))
	for i := range t.stops {
		if v, ok := visits[i]; ok {
			out = append(out, *v)
		}
	}
	return out
}

// reachable is the last stop index that may be reached now: stopLookAhead past the first stop after the last one
// reached (in route order).
func (t *stopTracker) reachable() int {
	last := -1
	for i, a := range t.arrived {
		if !a.IsZero() {
			last = i
		}
	}
	return last + 1 + stopLookAhead
}

// step moves stop i on by the segment prev→cur (prev nil = cur alone); canArrive = i is within reach in route order.
func (t *stopTracker) step(i int, s StopGeo, prev *stopPoint, cur stopPoint, visit func(int) *StopVisit,
	canArrive bool) {
	if !t.departed[i].IsZero() {
		return
	}
	dCur := distM(s.Lat, s.Lon, cur.lat, cur.lon)
	var in, out time.Time // when the segment enters and leaves the radius (zero = it doesn't)
	if prev != nil {
		in, out = crossing(s, *prev, cur)
	} else if dCur <= s.RadiusM {
		in, out = cur.at, cur.at
	}
	if t.arrived[i].IsZero() {
		if in.IsZero() || !canArrive {
			return
		}
		t.arrived[i] = in
		a := in
		visit(i).ArrivedAt = &a
	}
	if !out.IsZero() && out.After(t.inUntil[i]) {
		t.inUntil[i] = out
	}
	if dCur > s.RadiusM+stopExitMarginM {
		d := t.inUntil[i]
		if d.Before(t.arrived[i]) {
			d = t.arrived[i]
		}
		t.departed[i] = d
		visit(i).DepartedAt = &d
	}
}

// crossing returns when the segment a→b is first and last within s's radius (zero times = never), interpolated
// linearly in time along the segment on a local flat projection around the stop (fine for a few km).
func crossing(s StopGeo, a, b stopPoint) (in, out time.Time) {
	ax, ay := localM(s.Lat, s.Lon, a.lat, a.lon)
	bx, by := localM(s.Lat, s.Lon, b.lat, b.lon)
	dx, dy := bx-ax, by-ay
	r := s.RadiusM
	qa := dx*dx + dy*dy
	qc := ax*ax + ay*ay - r*r
	dt := b.at.Sub(a.at)
	at := func(u float64) time.Time { return a.at.Add(time.Duration(u * float64(dt))) }
	if qa < 1e-9 { // not moving: inside or not
		if qc <= 0 {
			return a.at, b.at
		}
		return time.Time{}, time.Time{}
	}
	qb := 2 * (ax*dx + ay*dy)
	disc := qb*qb - 4*qa*qc
	if disc < 0 {
		return time.Time{}, time.Time{}
	}
	sq := math.Sqrt(disc)
	u1, u2 := (-qb-sq)/(2*qa), (-qb+sq)/(2*qa)
	if u2 < 0 || u1 > 1 {
		return time.Time{}, time.Time{}
	}
	return at(math.Max(u1, 0)), at(math.Min(u2, 1))
}

const earthRadiusM = 6371000.0

// localM is (lat, lon) in metres east/north of the origin (equirectangular).
func localM(lat0, lon0, lat, lon float64) (x, y float64) {
	rad := math.Pi / 180
	return (lon - lon0) * rad * math.Cos(lat0*rad) * earthRadiusM, (lat - lat0) * rad * earthRadiusM
}

func distM(lat1, lon1, lat2, lon2 float64) float64 {
	x, y := localM(lat1, lon1, lat2, lon2)
	return math.Hypot(x, y)
}
