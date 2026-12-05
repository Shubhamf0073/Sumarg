package motion

import (
	"math"
	"testing"

	"github.com/Shubhamf0073/previa-school-fleet/tools/simulator/internal/scenario"
)

func TestPolyline(t *testing.T) {
	// Google's documented example.
	pts := [][2]float64{{38.5, -120.2}, {40.7, -120.95}, {43.252, -126.453}}
	if got := EncodePolyline(pts); got != "_p~iF~ps|U_ulLnnqC_mqNvxq`@" {
		t.Errorf("encode: %q", got)
	}
	back := DecodePolyline(EncodePolyline(pts))
	if len(back) != len(pts) {
		t.Fatalf("decode: %v", back)
	}
	for i := range pts {
		if math.Abs(back[i][0]-pts[i][0]) > 1e-5 || math.Abs(back[i][1]-pts[i][1]) > 1e-5 {
			t.Errorf("point %d: %v, want %v", i, back[i], pts[i])
		}
	}
}

func TestPlan(t *testing.T) {
	sc := &scenario.Scenario{Route: scenario.Route{SpeedKmh: 36, DwellS: 30, Path: []scenario.Waypoint{
		{At: [2]float64{23.0, 72.5}, Stop: "A"}, {At: [2]float64{23.0, 72.51}}, {At: [2]float64{23.01, 72.51}, Stop: "B"}}}}
	p := New(sc)
	legA := Distance([2]float64{23.0, 72.5}, [2]float64{23.0, 72.51})
	legB := Distance([2]float64{23.0, 72.51}, [2]float64{23.01, 72.51})
	if math.Abs(p.DistanceM-(legA+legB)) > 0.01 || legA < 1000 || legA > 1050 {
		t.Fatalf("distance %.1f (legs %.1f + %.1f)", p.DistanceM, legA, legB)
	}
	a, _ := p.Stop("A")
	b, _ := p.Stop("B")
	if a.ArriveS != 0 || a.DepartS != 30 || math.Abs(b.ArriveS-(30+(legA+legB)/10)) > 0.01 || b.DepartS != b.ArriveS+30 {
		t.Errorf("stops %+v %+v", a, b)
	}
	if math.Abs(p.DurationS()-b.DepartS) > 0.01 {
		t.Errorf("duration %.1f", p.DurationS())
	}
	if s := p.At(10); s.Moving || s.Lat != 23.0 || s.Lon != 72.5 {
		t.Errorf("standing at A: %+v", s)
	}
	mid := p.At(30 + legA/20) // half way along the first leg
	if !mid.Moving || mid.SpeedKmh != 36 || math.Abs(mid.Lon-72.505) > 1e-6 || mid.HeadingDeg != 90 {
		t.Errorf("mid leg: %+v", mid)
	}
	if s := p.At(b.ArriveS + 5); s.Moving || s.Lat != 23.01 || s.HeadingDeg != 0 {
		t.Errorf("standing at B: %+v", s)
	}
	if s := p.At(1e9); s.Lat != 23.01 || s.Moving {
		t.Errorf("after the end: %+v", s)
	}
}
