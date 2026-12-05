// Package motion moves a virtual bus along its route path: constant speed between waypoints, a dwell at each stop.
// Everything is a pure function of the scenario, so a run is reproducible.
package motion

import (
	"math"
	"strings"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/tools/simulator/internal/scenario"
)

// Plan is the bus's timeline, in seconds from the run's start.
type Plan struct {
	legs  []leg
	stops map[string]StopWindow
	total float64
	// DistanceM is the length of the path.
	DistanceM float64
}

// StopWindow is when the bus stands at a stop: from ArriveS to DepartS.
type StopWindow struct {
	ArriveS, DepartS float64
	Lat, Lon         float64
}

// leg is either a drive from A to B or a stand at A (A == B).
type leg struct {
	from, to   [2]float64
	startS     float64
	durS       float64
	moving     bool
	speedKmh   float64
	headingDeg int
}

// Sample is the bus's state at a moment.
type Sample struct {
	Lat, Lon   float64
	SpeedKmh   float64
	HeadingDeg int
	Moving     bool
}

// New plans a run of sc's route. The bus stands at the first waypoint's stop (if any) before it drives.
func New(sc *scenario.Scenario) *Plan {
	p := &Plan{stops: map[string]StopWindow{}}
	r := sc.Route
	speed := r.SpeedKmh / 3.6 // m/s
	t := 0.0
	head := 0
	stand := func(w scenario.Waypoint) {
		dw := float64(r.DwellS)
		p.legs = append(p.legs, leg{from: w.At, to: w.At, startS: t, durS: dw, headingDeg: head})
		p.stops[w.Stop] = StopWindow{ArriveS: t, DepartS: t + dw, Lat: w.At[0], Lon: w.At[1]}
		t += dw
	}
	for i, w := range r.Path {
		if i > 0 {
			prev := r.Path[i-1].At
			d := Distance(prev, w.At)
			head = Bearing(prev, w.At)
			p.legs = append(p.legs, leg{from: prev, to: w.At, startS: t, durS: d / speed, moving: true,
				speedKmh: r.SpeedKmh, headingDeg: head})
			p.DistanceM += d
			t += d / speed
		}
		if w.Stop != "" {
			stand(w)
		}
	}
	p.total = t
	return p
}

// DurationS is the run's length in seconds.
func (p *Plan) DurationS() float64 { return p.total }

// Stop returns the named stop's window.
func (p *Plan) Stop(name string) (StopWindow, bool) {
	w, ok := p.stops[name]
	return w, ok
}

// At is the bus's state s seconds after the start (clamped to the run).
func (p *Plan) At(s float64) Sample {
	if len(p.legs) == 0 {
		return Sample{}
	}
	if s < 0 {
		s = 0
	}
	for i, l := range p.legs {
		if s > l.startS+l.durS && i < len(p.legs)-1 {
			continue
		}
		f := 0.0
		if l.durS > 0 {
			f = math.Min(1, math.Max(0, (s-l.startS)/l.durS))
		}
		out := Sample{Lat: l.from[0] + (l.to[0]-l.from[0])*f, Lon: l.from[1] + (l.to[1]-l.from[1])*f,
			HeadingDeg: l.headingDeg}
		if l.moving && f < 1 {
			out.SpeedKmh, out.Moving = l.speedKmh, true
		}
		return out
	}
	return Sample{}
}

const earthR = 6371008.8 // m

// Distance is the great-circle distance in metres between two [lat, lon] points.
func Distance(a, b [2]float64) float64 {
	la1, la2 := rad(a[0]), rad(b[0])
	dla, dlo := la2-la1, rad(b[1]-a[1])
	h := math.Sin(dla/2)*math.Sin(dla/2) + math.Cos(la1)*math.Cos(la2)*math.Sin(dlo/2)*math.Sin(dlo/2)
	return 2 * earthR * math.Asin(math.Sqrt(h))
}

// Bearing is the initial heading from a to b in whole degrees, 0–359.
func Bearing(a, b [2]float64) int {
	la1, la2 := rad(a[0]), rad(b[0])
	dlo := rad(b[1] - a[1])
	y := math.Sin(dlo) * math.Cos(la2)
	x := math.Cos(la1)*math.Sin(la2) - math.Sin(la1)*math.Cos(la2)*math.Cos(dlo)
	d := int(math.Round(math.Atan2(y, x)*180/math.Pi)) % 360
	if d < 0 {
		d += 360
	}
	return d
}

func rad(d float64) float64 { return d * math.Pi / 180 }

// EncodePolyline encodes [lat, lon] points as a Google encoded polyline (precision 5), as routes.polyline holds.
func EncodePolyline(pts [][2]float64) string {
	var b strings.Builder
	var pla, plo int64
	for _, p := range pts {
		la, lo := int64(math.Round(p[0]*1e5)), int64(math.Round(p[1]*1e5))
		encodeValue(&b, la-pla)
		encodeValue(&b, lo-plo)
		pla, plo = la, lo
	}
	return b.String()
}

func encodeValue(b *strings.Builder, v int64) {
	u := uint64(v) << 1 // #nosec G115 -- zig-zag encoding of a small signed delta
	if v < 0 {
		u = ^u
	}
	for u >= 0x20 {
		b.WriteByte(byte((0x20 | (u & 0x1f)) + 63))
		u >>= 5
	}
	b.WriteByte(byte(u + 63))
}

// DecodePolyline is the inverse of EncodePolyline.
func DecodePolyline(s string) [][2]float64 {
	var out [][2]float64
	var la, lo int64
	i := 0
	next := func() (int64, bool) {
		var res uint64
		shift := uint(0)
		for i < len(s) {
			c := uint64(s[i]) - 63
			i++
			res |= (c & 0x1f) << shift
			shift += 5
			if c < 0x20 {
				v := int64(res >> 1) // #nosec G115 -- small values
				if res&1 != 0 {
					v = ^v
				}
				return v, true
			}
		}
		return 0, false
	}
	for i < len(s) {
		dla, ok1 := next()
		dlo, ok2 := next()
		if !ok1 || !ok2 {
			break
		}
		la += dla
		lo += dlo
		out = append(out, [2]float64{float64(la) / 1e5, float64(lo) / 1e5})
	}
	return out
}

// Seconds converts a float second count to a Duration.
func Seconds(s float64) time.Duration { return time.Duration(s * float64(time.Second)) }
