package ingest

import (
	"encoding/json"
	"math"
	"sort"
	"strconv"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/maps"
)

// Alerts from a bus's fixes (M4.3a, docs/05 §4): overspeed and route deviation are episodes — a condition held long
// enough raises one alert; the episode ends once the bus is back within limits for episodeEndAfter, and its end time
// goes into the alert's details. The alert itself stays open for staff (human decision 2026-12-08).
const (
	overspeedConfirm = 20 * time.Second // speed over the school's limit this long → overspeed (normal)
	deviationConfirm = 2 * time.Minute  // further than deviationM from the route this long → route_deviation (high)
	deviationM       = 300.0
	// episodeEndAfter: back within limits this long ends an episode (one good fix doesn't).
	episodeEndAfter = time.Minute
	// episodeMaxGap: a candidate isn't held across a longer gap between fixes (it must be seen to last).
	// episodeEndGap: a confirmed episode ends at its last bad fix after this long without fixes (the unit was away).
	episodeMaxGap = 2 * time.Minute
	episodeEndGap = 10 * time.Minute
	// episodeResumeFor: after a restart, an unended episode raised this recently goes on instead of a second alert.
	episodeResumeFor = 30 * time.Minute
	// speedLimitFor: how long a school's speed limit is cached.
	speedLimitFor = 5 * time.Minute
)

// Alert kinds raised from fixes.
const (
	alertOverspeed = "overspeed"
	alertDeviation = "route_deviation"
)

// AlertOp is one change to an episode's alert, written in the fixes' transaction: Raise inserts it (Details whole),
// otherwise Details is merged into the alert's details (found by Key).
type AlertOp struct {
	Raise    bool
	Kind     string
	Severity string
	Key      string
	TripID   *int64
	At       time.Time
	Lat, Lon float64
	Details  map[string]any
}

// OpenEpisode is an unended episode's alert found after a restart (OpenEpisodeAlert).
type OpenEpisode struct {
	Present bool
	Key     string
	At      time.Time
	LastAt  time.Time // details.last_at, else At
	Max     float64
}

// TripShape is the running trip's route as deviation sees it: its stored road path (Path nil = none or unreadable:
// no deviation check).
type TripShape struct {
	Found   bool
	Started time.Time
	Path    []maps.Point
}

// episode tracks one condition (over the speed limit, off the route) through a bus's fixes.
type episode struct {
	kind     string
	confirm  time.Duration
	last     time.Time // newest fix looked at
	candAt   time.Time // first bad fix of the current run (zero = none)
	candLat  float64
	candLon  float64
	alertKey string // the raised alert ("" = not confirmed)
	lastBad  time.Time
	goodFrom time.Time // first good fix since the last bad one (zero = none)
	max      float64
	dirty    bool // max/lastBad advanced since the alert was written
}

func (e *episode) resume(o OpenEpisode) {
	if !o.Present {
		return
	}
	e.alertKey, e.candAt, e.lastBad, e.max = o.Key, o.At, o.LastAt, o.Max
	e.last = o.LastAt
}

// raiseFunc builds the alert of a confirmed episode that started at start (lat, lon) with max so far.
type raiseFunc func(start time.Time, lat, lon, max float64) AlertOp

// step looks at one fix newer than the last: bad = the condition holds, v = its measure (km/h, metres). It returns
// the alert changes this fix causes.
func (e *episode) step(at time.Time, lat, lon float64, bad bool, v float64, raise raiseFunc) []AlertOp {
	var ops []AlertOp
	if !e.last.IsZero() {
		gap := at.Sub(e.last)
		if e.alertKey != "" && gap > episodeEndGap {
			ops = append(ops, e.end())
		} else if e.alertKey == "" && gap > episodeMaxGap {
			e.candAt = time.Time{}
		}
	}
	e.last = at
	switch {
	case bad && e.alertKey != "":
		e.goodFrom = time.Time{}
		e.lastBad = at
		e.max = math.Max(e.max, v)
		e.dirty = true
	case bad:
		if e.candAt.IsZero() {
			e.candAt, e.candLat, e.candLon, e.max = at, lat, lon, v
		}
		e.max = math.Max(e.max, v)
		e.lastBad = at
		if at.Sub(e.candAt) >= e.confirm {
			op := raise(e.candAt, e.candLat, e.candLon, e.max)
			e.alertKey = op.Key
			ops = append(ops, op)
			e.dirty = false
		}
	case e.alertKey == "":
		e.candAt = time.Time{}
	default:
		if e.goodFrom.IsZero() {
			e.goodFrom = at
		}
		if at.Sub(e.goodFrom) >= episodeEndAfter {
			ops = append(ops, e.end())
		}
	}
	return ops
}

// end closes the confirmed episode at its last bad fix.
func (e *episode) end() AlertOp {
	op := AlertOp{Kind: e.kind, Key: e.alertKey, Details: map[string]any{"max": round1(e.max),
		"last_at": e.lastBad, "ended_at": e.lastBad}}
	e.candAt, e.alertKey, e.lastBad, e.goodFrom, e.max, e.dirty = time.Time{}, "", time.Time{}, time.Time{}, 0, false
	return op
}

// flush is the episode's progress (max, last bad fix) when it goes on past a batch.
func (e *episode) flush() []AlertOp {
	if e.alertKey == "" || !e.dirty {
		return nil
	}
	e.dirty = false
	return []AlertOp{{Kind: e.kind, Key: e.alertKey, Details: map[string]any{"max": round1(e.max),
		"last_at": e.lastBad}}}
}

// busWatch is one bus's alert episodes: overspeed whenever its unit sends fixes, deviation on its running trip from
// the trip's start (human decision 2026-12-08).
type busWatch struct {
	vehicle    int64
	limit      float64 // km/h; 0 = not known yet
	limitUntil time.Time
	over       episode
	trip       int64 // 0 = no trip watched
	shape      TripShape
	dev        episode
}

func newBusWatch(vehicle int64, open OpenEpisode) *busWatch {
	w := &busWatch{vehicle: vehicle, over: episode{kind: alertOverspeed, confirm: overspeedConfirm}}
	w.over.resume(open)
	return w
}

// setTrip starts watching a trip's route (0 = none); a deviation episode belongs to its trip.
func (w *busWatch) setTrip(trip int64, shape TripShape, open OpenEpisode) {
	w.trip, w.shape = trip, shape
	w.dev = episode{kind: alertDeviation, confirm: deviationConfirm}
	w.dev.resume(open)
}

func (w *busWatch) clone() *busWatch {
	c := *w
	return &c
}

// observe takes a batch's fixes (any order) and returns the alert changes they cause. Fixes not newer than the last
// one seen (a resend, a late journal batch) are left out, as in stop detection.
func (w *busWatch) observe(fixes []Fix) []AlertOp {
	fs := append([]Fix(nil), fixes...)
	sort.SliceStable(fs, func(i, j int) bool { return fs[i].At.Before(fs[j].At) })
	var ops []AlertOp
	for _, f := range fs {
		if f.Speed != nil && w.limit > 0 && f.At.After(w.over.last) {
			ops = append(ops, w.over.step(f.At, f.Lat, f.Lon, *f.Speed > w.limit, *f.Speed, w.raiseOver)...)
		}
		if w.trip != 0 && len(w.shape.Path) >= 2 && !f.At.Before(w.shape.Started) && f.At.After(w.dev.last) {
			d := distToPath(w.shape.Path, f.Lat, f.Lon)
			ops = append(ops, w.dev.step(f.At, f.Lat, f.Lon, d > deviationM, d, w.raiseDev)...)
		}
	}
	ops = append(ops, w.over.flush()...)
	return append(ops, w.dev.flush()...)
}

// episodeKey is an episode alert's source_key: one per bus and start second.
func episodeKey(kind string, vehicle int64, start time.Time) string {
	return kind + ":" + strconv.FormatInt(vehicle, 10) + ":" + strconv.FormatInt(start.Unix(), 10)
}

func (w *busWatch) raiseOver(start time.Time, lat, lon, max float64) AlertOp {
	return AlertOp{Raise: true, Kind: alertOverspeed, Severity: "normal", Key: episodeKey(alertOverspeed, w.vehicle,
		start), At: start, Lat: lat, Lon: lon, Details: map[string]any{"limit_kmph": w.limit, "max": round1(max),
		"started_at": start, "last_at": start}}
}

func (w *busWatch) raiseDev(start time.Time, lat, lon, max float64) AlertOp {
	trip := w.trip
	return AlertOp{Raise: true, Kind: alertDeviation, Severity: "high", Key: episodeKey(alertDeviation, w.vehicle,
		start), TripID: &trip, At: start, Lat: lat, Lon: lon, Details: map[string]any{"threshold_m": deviationM,
		"max": round1(max), "started_at": start, "last_at": start}}
}

// distToPath is the distance in metres from (lat, lon) to the nearest segment of path.
func distToPath(path []maps.Point, lat, lon float64) float64 {
	best := math.Inf(1)
	for i := 1; i < len(path); i++ {
		ax, ay := localM(lat, lon, path[i-1].Lat, path[i-1].Lon)
		bx, by := localM(lat, lon, path[i].Lat, path[i].Lon)
		best = math.Min(best, distToSegment(ax, ay, bx, by))
	}
	return best
}

// distToSegment is the distance from the origin to the segment a–b (metres, local plane).
func distToSegment(ax, ay, bx, by float64) float64 {
	dx, dy := bx-ax, by-ay
	l2 := dx*dx + dy*dy
	t := 0.0
	if l2 > 0 {
		t = math.Max(0, math.Min(1, -(ax*dx+ay*dy)/l2))
	}
	return math.Hypot(ax+t*dx, ay+t*dy)
}

// shapeFrom is the trip's route path: the stored road polyline only. Without one (not computed, or unreadable) there
// is no deviation check: straight lines between stops would put a bending road off the route (human decision
// 2026-12-08, after review).
func shapeFrom(started time.Time, polyline *string) TripShape {
	s := TripShape{Found: true, Started: started}
	if polyline != nil {
		if p, err := maps.DecodePolyline(*polyline); err == nil && len(p) >= 2 {
			s.Path = p
		}
	}
	return s
}

// openEpisodeFrom reads an unended alert's details (max, last_at) to resume its episode.
func openEpisodeFrom(alertKey string, at time.Time, details []byte) OpenEpisode {
	var d struct {
		Max    float64    `json:"max"`
		LastAt *time.Time `json:"last_at"`
	}
	_ = json.Unmarshal(details, &d) // written by this package; a bad row resumes from the alert's time
	o := OpenEpisode{Present: true, Key: alertKey, At: at, LastAt: at, Max: d.Max}
	if d.LastAt != nil && d.LastAt.After(at) {
		o.LastAt = *d.LastAt
	}
	return o
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }
