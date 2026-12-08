package ingest

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/maps"
)

// speedFix is a fix at t0+s seconds with speed v km/h (nil speed when v < 0).
func speedFix(s int, v float64) Fix {
	f := fixAt(sLat, sLon, 0, 0, s)
	if v >= 0 {
		f.Speed = &v
	}
	return f
}

func speeds(s0, step int, vs ...float64) []Fix {
	out := make([]Fix, len(vs))
	for i, v := range vs {
		out[i] = speedFix(s0+step*i, v)
	}
	return out
}

func watch40() *busWatch {
	w := newBusWatch(5, OpenEpisode{})
	w.limit = 40
	return w
}

type opWant struct {
	raise bool
	kind  string
	start int // raise: the episode's start (t0+s); patch: -1
	ended bool
	max   float64
}

func checkOps(t *testing.T, got []AlertOp, want []opWant) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("ops = %+v, want %d", got, len(want))
	}
	for i, w := range want {
		g := got[i]
		if g.Raise != w.raise || g.Kind != w.kind {
			t.Fatalf("op %d = %+v, want %+v", i, g, w)
		}
		if w.raise {
			start := stopT0.Add(time.Duration(w.start) * time.Second)
			if !g.At.Equal(start) || g.Key != episodeKey(w.kind, 5, start) {
				t.Fatalf("op %d raised at %v key %s, want start %v", i, g.At.Sub(stopT0), g.Key, w.start)
			}
		}
		_, ended := g.Details["ended_at"]
		if ended != w.ended {
			t.Fatalf("op %d ended = %v, want %v (%+v)", i, ended, w.ended, g.Details)
		}
		if w.max != 0 && g.Details["max"] != w.max {
			t.Fatalf("op %d max = %v, want %v", i, g.Details["max"], w.max)
		}
	}
}

func TestOverspeedEpisode(t *testing.T) {
	for name, tc := range map[string]struct {
		batches [][]Fix
		want    [][]opWant
	}{
		"10 s over is not an episode": {
			batches: [][]Fix{speeds(0, 10, 50, 55, 30)},
			want:    [][]opWant{nil},
		},
		"20 s over raises once, goes on, ends after 60 s under": {
			batches: [][]Fix{
				speeds(0, 10, 50, 55, 52),          // confirmed at +20 s, started at 0
				speeds(30, 10, 61),                 // goes on: max 61
				speeds(40, 10, 30, 30, 30, 30, 30), // under from +40; +100 is 60 s later → ends
				speeds(100, 10, 30),
			},
			want: [][]opWant{
				{{raise: true, kind: alertOverspeed, start: 0, max: 55}},
				{{kind: alertOverspeed, max: 61}},
				nil,
				{{kind: alertOverspeed, ended: true, max: 61}},
			},
		},
		"one fix under before confirming resets": {
			batches: [][]Fix{speeds(0, 10, 50, 30, 50, 50, 50)}, // new run from +20, confirmed at +40
			want:    [][]opWant{{{raise: true, kind: alertOverspeed, start: 20}}},
		},
		"a dip under the limit doesn't end a confirmed episode": {
			batches: [][]Fix{speeds(0, 10, 50, 50, 50, 30, 50, 30, 30)},
			want:    [][]opWant{{{raise: true, kind: alertOverspeed, start: 0}, {kind: alertOverspeed}}},
		},
		"a gap over 2 min breaks a candidate": {
			batches: [][]Fix{{speedFix(0, 50), speedFix(10, 50), speedFix(200, 50)}},
			want:    [][]opWant{nil},
		},
		"10 min without fixes ends a confirmed episode": {
			batches: [][]Fix{speeds(0, 10, 50, 50, 50), {speedFix(800, 50)}},
			want: [][]opWant{
				{{raise: true, kind: alertOverspeed, start: 0}},
				{{kind: alertOverspeed, ended: true}}, // and +800 starts a new candidate
			},
		},
		"fixes without speed are skipped": {
			batches: [][]Fix{{speedFix(0, 50), speedFix(10, -1), speedFix(20, 50)}},
			want:    [][]opWant{{{raise: true, kind: alertOverspeed, start: 0}}},
		},
		"exactly the limit is not over": {
			batches: [][]Fix{speeds(0, 10, 40, 40, 40, 40)},
			want:    [][]opWant{nil},
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := watch40()
			for i, b := range tc.batches {
				checkOps(t, w.observe(b), tc.want[i])
			}
		})
	}
}

func TestOverspeedResendAndOrder(t *testing.T) {
	w := watch40()
	b := speeds(0, 10, 50, 55, 52)
	// Out of order in the batch: sorted first.
	checkOps(t, w.observe([]Fix{b[2], b[0], b[1]}), []opWant{{raise: true, kind: alertOverspeed, start: 0}})
	checkOps(t, w.observe(b), nil) // a resend: nothing newer
	// A clone advances alone (the pipeline keeps it only once the batch is stored).
	c := w.clone()
	checkOps(t, c.observe(speeds(30, 10, 70)), []opWant{{kind: alertOverspeed, max: 70}})
	checkOps(t, w.observe(speeds(30, 10, 70)), []opWant{{kind: alertOverspeed, max: 70}})
}

func TestOverspeedResumesAfterRestart(t *testing.T) {
	start := stopT0
	open := OpenEpisode{Present: true, Key: episodeKey(alertOverspeed, 5, start), At: start,
		LastAt: start.Add(30 * time.Second), Max: 58}
	w := newBusWatch(5, open)
	w.limit = 40
	// Still over: the same episode goes on (no second alert).
	ops := w.observe(speeds(40, 10, 62))
	checkOps(t, ops, []opWant{{kind: alertOverspeed, max: 62}})
	if ops[0].Key != open.Key {
		t.Fatalf("key %s, want %s", ops[0].Key, open.Key)
	}
	// After a restart much later: the episode ends at its last bad fix, a new one may start.
	w = newBusWatch(5, open)
	w.limit = 40
	ops = w.observe(speeds(1000, 10, 30))
	checkOps(t, ops, []opWant{{kind: alertOverspeed, ended: true, max: 58}})
	if got := ops[0].Details["ended_at"]; got != open.LastAt {
		t.Fatalf("ended_at %v, want %v", got, open.LastAt)
	}
}

func TestOpenEpisodeFromDetails(t *testing.T) {
	at := stopT0
	o := openEpisodeFrom("k", at, []byte(`{"max":61.5,"last_at":"2026-12-08T01:31:00Z"}`))
	if !o.Present || o.Max != 61.5 || !o.LastAt.Equal(at.Add(time.Minute)) {
		t.Fatalf("%+v", o)
	}
	o = openEpisodeFrom("k", at, []byte(`not json`))
	if !o.Present || !o.LastAt.Equal(at) {
		t.Fatalf("%+v", o)
	}
}

// eastPath is a straight route east of the stop, 5 km long.
func eastPath() TripShape {
	end := fixAt(sLat, sLon, 5000, 0, 0)
	return TripShape{Found: true, Started: stopT0, Path: []maps.Point{{Lat: sLat, Lon: sLon}, {Lat: end.Lat, Lon: end.Lon}}}
}

// offRoute is fixes every 30 s, y metres north of the route.
func offRoute(s0, n int, y float64) []Fix {
	out := make([]Fix, n)
	for i := range out {
		out[i] = fixAt(sLat, sLon, 1000, y, s0+30*i)
	}
	return out
}

func TestDeviationEpisode(t *testing.T) {
	w := watch40()
	checkOps(t, w.observe(offRoute(0, 6, 800)), nil) // no trip: nothing
	w.setTrip(9, eastPath(), OpenEpisode{})
	// 250 m off is on the route; 400 m off for 90 s is not enough.
	checkOps(t, w.observe(offRoute(0, 2, 250)), nil)
	checkOps(t, w.observe(offRoute(60, 4, 400)), nil)
	// 2 min off (from +60): raised, high, with the trip.
	ops := w.observe(offRoute(180, 1, 450))
	checkOps(t, ops, []opWant{{raise: true, kind: alertDeviation, start: 60, max: 450}})
	if ops[0].Severity != "high" || ops[0].TripID == nil || *ops[0].TripID != 9 {
		t.Fatalf("%+v", ops[0])
	}
	// Back on the route for 60 s: ends.
	checkOps(t, w.observe(offRoute(210, 3, 20)), []opWant{{kind: alertDeviation, ended: true, max: 450}})
}

func TestDeviationFromTripStart(t *testing.T) {
	// Human decision 2026-12-08: checked from the trip's start — a depot off the route alerts after 2 min; fixes
	// before the start aren't looked at.
	w := watch40()
	shape := eastPath()
	shape.Started = stopT0.Add(time.Minute)
	w.setTrip(9, shape, OpenEpisode{})
	ops := w.observe(offRoute(0, 7, 2000)) // 0…180 s; the start is +60 s
	checkOps(t, ops, []opWant{{raise: true, kind: alertDeviation, start: 60}})
}

func TestDistToPath(t *testing.T) {
	p := eastPath().Path
	for name, tc := range map[string]struct {
		x, y, want float64
	}{
		"on":           {1000, 0, 0},
		"beside":       {2500, 300, 300},
		"before start": {-400, 300, 500},
		"past end":     {5300, -400, 500},
	} {
		f := fixAt(sLat, sLon, tc.x, tc.y, 0)
		if got := distToPath(p, f.Lat, f.Lon); math.Abs(got-tc.want) > 1 {
			t.Errorf("%s: %.1f, want %.1f", name, got, tc.want)
		}
	}
}

func TestShapeFrom(t *testing.T) {
	// Human decision 2026-12-08: only the stored road path; none (or unreadable) → no deviation check.
	if s := shapeFrom(stopT0, nil); !s.Found || s.Path != nil {
		t.Errorf("no polyline %+v", s)
	}
	poly := "_p~iF~ps|U_ulLnnqC_mqNvxq`@"
	if s := shapeFrom(stopT0, &poly); len(s.Path) != 3 || s.Path[0].Lat != 38.5 {
		t.Errorf("polyline %v", s.Path)
	}
	bad := "_p~iF"
	if s := shapeFrom(stopT0, &bad); s.Path != nil {
		t.Errorf("bad polyline %v", s.Path)
	}
	// Without a path nothing is raised, however far off the bus is.
	w := watch40()
	w.setTrip(9, shapeFrom(stopT0, nil), OpenEpisode{})
	if ops := w.observe(offRoute(0, 8, 5000)); len(ops) != 0 {
		t.Errorf("no path: %+v", ops)
	}
	if !strings.HasPrefix(episodeKey(alertDeviation, 5, stopT0), "route_deviation:5:") {
		t.Error("key")
	}
}
