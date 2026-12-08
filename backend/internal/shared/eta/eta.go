// Package eta works out a running trip's next stop and the expected arrival at each stop still ahead (docs/05 §5),
// from the stops' offsets and what trip_stops recorded. No external API, no database: the callers load the rows.
package eta

import "time"

// Slowdown factor bounds (docs/05 §5).
const (
	minFactor = 0.8
	maxFactor = 2.0
)

// Stop is one active stop of the trip's route, in route order.
type Stop struct {
	ID int64
	// OffsetS is the stop's time from trip start: learned_offset_s, or planned_offset_s until it is learnt.
	OffsetS  int
	Arrived  *time.Time
	Departed *time.Time
	Skipped  bool
}

// Plan is the trip's progress at a moment.
type Plan struct {
	// Next is the index of the stop the bus is at or heading to; -1 = every stop is behind it.
	Next int
	// ETA per stop: when the bus is expected there; nil = behind the bus (reached, or passed without stopping).
	// The stop the bus is at has now.
	ETA []*time.Time
}

// Compute is the plan of a trip started at started, at now. The last stop the bus reached (in route order) is the
// reference: ETA(s) = arrival(ref) + (offset(s) − offset(ref)) × factor, where factor = (arrival(ref) − start) /
// offset(ref) clamped to 0.8–2.0 (1 without a reference or offset), and never before now. Stops before the
// reference that the bus never reached are behind it.
func Compute(stops []Stop, started, now time.Time) Plan {
	p := Plan{Next: -1, ETA: make([]*time.Time, len(stops))}
	ref := -1
	for i, s := range stops {
		if s.Arrived != nil {
			ref = i
		}
	}
	refAt, refOff, factor := started, 0, 1.0
	if ref >= 0 {
		refAt, refOff = *stops[ref].Arrived, stops[ref].OffsetS
		if refOff > 0 {
			factor = clamp(refAt.Sub(started).Seconds() / float64(refOff))
		}
		if stops[ref].Departed == nil {
			p.Next = ref
			at := now
			p.ETA[ref] = &at
		}
	}
	for i := ref + 1; i < len(stops); i++ {
		s := stops[i]
		if s.Skipped || s.Arrived != nil {
			continue
		}
		at := refAt.Add(time.Duration(float64(s.OffsetS-refOff) * factor * float64(time.Second)))
		if at.Before(now) {
			at = now
		}
		p.ETA[i] = &at
		if p.Next < 0 {
			p.Next = i
		}
	}
	return p
}

func clamp(f float64) float64 {
	switch {
	case f < minFactor:
		return minFactor
	case f > maxFactor:
		return maxFactor
	}
	return f
}
