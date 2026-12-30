package worker

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/platformq"
)

// TestLateStops (M4.3b, docs/05 §1): a running trip is delayed when the next stop not reached yet has an ETA at least
// delay_alert_minutes after its plan (planned start + offset); then every stop ahead that late is returned.
func TestLateStops(t *testing.T) {
	planned := time.Date(2026, 12, 16, 1, 30, 0, 0, time.UTC) // 07:00 IST
	at := func(s int) *time.Time {
		v := planned.Add(time.Duration(s) * time.Second)
		return &v
	}
	// offsets 0, 600, 1200, 1800 s; limit 10 min
	trip := func(started int) []platformq.DelayTripStopsRow {
		rows := make([]platformq.DelayTripStopsRow, 4)
		for i := range rows {
			rows[i] = platformq.DelayTripStopsRow{TenantID: 1, TripID: 9, StartedAt: *at(started),
				PlannedStart: planned, DelayAlertMinutes: 10, StopID: int64(i + 1), OffsetS: int32(600 * i)}
		}
		return rows
	}
	cases := []struct {
		name string
		rows func() []platformq.DelayTripStopsRow
		now  int
		want []int64 // late stops, next first
		mins []int
	}{
		{"on time", func() []platformq.DelayTripStopsRow { return trip(0) }, 60, nil, nil},
		{"started 9 min late: under the limit", func() []platformq.DelayTripStopsRow { return trip(540) }, 560, nil, nil},
		{"started 15 min late: every stop ahead", func() []platformq.DelayTripStopsRow { return trip(900) }, 910,
			[]int64{1, 2, 3, 4}, []int{15, 15, 15, 15}},
		{"slow (×1.5): the next stop exactly 10 min late counts", func() []platformq.DelayTripStopsRow {
			r := trip(0)
			r[0].ArrivedAt, r[0].DepartedAt = at(0), at(30)
			r[1].ArrivedAt, r[1].DepartedAt = at(900), at(930) // 600 s planned → 900: factor 1.5
			return r
		}, 940, []int64{3, 4}, []int{10, 15}},
		{"slow (×1.4): next 8 min late, the last 12 — the next is on time, so none", func() []platformq.DelayTripStopsRow {
			r := trip(0)
			r[1].ArrivedAt, r[1].DepartedAt = at(840), at(870)
			return r
		}, 880, nil, nil},
		{"slow (×2): next 20 min late, the last 30", func() []platformq.DelayTripStopsRow {
			r := trip(0)
			r[1].ArrivedAt, r[1].DepartedAt = at(1200), at(1230)
			return r
		}, 1240, []int64{3, 4}, []int{20, 30}},
		{"at a stop: the bus is there, the next one counts", func() []platformq.DelayTripStopsRow {
			r := trip(0)
			r[1].ArrivedAt = at(1300) // still there; factor 2.17 capped at 2: 1300 + 600×2 vs 1200
			return r
		}, 1310, []int64{3, 4}, []int{22, 32}},
		{"skipped stop ahead left out", func() []platformq.DelayTripStopsRow {
			r := trip(900)
			r[0].Skipped = true
			return r
		}, 910, []int64{2, 3, 4}, []int{15, 15, 15}},
		{"all reached", func() []platformq.DelayTripStopsRow {
			r := trip(900)
			for i := range r {
				r[i].ArrivedAt, r[i].DepartedAt = at(900+600*i), at(930+600*i)
			}
			return r
		}, 3000, nil, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := LateStops(c.rows(), planned.Add(time.Duration(c.now)*time.Second))
			if len(got) != len(c.want) {
				t.Fatalf("late = %+v, want stops %v", got, c.want)
			}
			for i, g := range got {
				if g.StopID != c.want[i] || g.LateMin != c.mins[i] {
					t.Errorf("late[%d] = stop %d %d min, want stop %d %d min", i, g.StopID, g.LateMin, c.want[i], c.mins[i])
				}
			}
		})
	}
	if LateStops(nil, planned) != nil {
		t.Fatal("no stops: want none")
	}
	t.Run("notify_delay off", func(t *testing.T) {
		rows := trip(900)
		for i := range rows {
			rows[i].NotifyDelay = false
		}
		late := LateStops(rows, planned.Add(910*time.Second))
		if len(late) != 4 {
			t.Fatalf("staff LateStops = %+v, want 4 stops even when notify_delay is off", late)
		}
		if got := delayPushStops(rows[0], late); got != nil {
			t.Fatalf("delayPushStops(notify_delay=false) = %+v, want nil", got)
		}
		rows[0].NotifyDelay = true
		if got := delayPushStops(rows[0], late); len(got) != 4 {
			t.Fatalf("delayPushStops(notify_delay=true) = %+v, want 4 stops", got)
		}
	})
}

// TestApproachStops (M4.4, docs/05 §5): a stop not reached yet is approached when its ETA is within the school's
// approach_minutes or the bus is within 1.5 km of it; Min is the ETA rounded up (at least 1); off when the school has
// notify_approach off.
func TestApproachStops(t *testing.T) {
	start := time.Date(2026, 12, 16, 1, 30, 0, 0, time.UTC)
	at := func(s int) *time.Time {
		v := start.Add(time.Duration(s) * time.Second)
		return &v
	}
	// Stops every 600 s along a meridian, 3 km apart (~0.027°); the bus at the first stop's place.
	trip := func() []platformq.DelayTripStopsRow {
		rows := make([]platformq.DelayTripStopsRow, 4)
		for i := range rows {
			rows[i] = platformq.DelayTripStopsRow{TenantID: 1, TripID: 9, StartedAt: start, PlannedStart: start,
				ApproachMinutes: 5, NotifyApproach: true, BusLat: 23.0, BusLon: 72.5, StopID: int64(i + 1),
				OffsetS: int32(600 * i), StopLat: 23.0 + 0.027*float64(i), StopLon: 72.5}
		}
		return rows
	}
	ids := func(s []ApproachStop) (out []int64, mins []int) {
		for _, x := range s {
			out = append(out, x.StopID)
			mins = append(mins, x.Min)
		}
		return out, mins
	}
	cases := []struct {
		name string
		rows func() []platformq.DelayTripStopsRow
		now  int
		want []int64
		mins []int
	}{
		{"at start: stop 1 is here (ETA now → 1 min)", trip, 0, []int64{1}, []int{1}},
		{"stop 1 reached: stop 2 is 10 min off and 3 km away", func() []platformq.DelayTripStopsRow {
			r := trip()
			r[0].ArrivedAt, r[0].DepartedAt = at(0), at(30)
			return r
		}, 60, nil, nil},
		{"stop 2 within 5 min by ETA", func() []platformq.DelayTripStopsRow {
			r := trip()
			r[0].ArrivedAt, r[0].DepartedAt = at(0), at(30)
			return r
		}, 301, []int64{2}, []int{5}},
		{"bus 0.8 km from the next stop though its ETA is 9 min off", func() []platformq.DelayTripStopsRow {
			r := trip()
			r[0].ArrivedAt, r[0].DepartedAt = at(0), at(30)
			for i := range r {
				r[i].BusLat = 23.020 // stop 2 at 23.027: ~0.8 km
			}
			return r
		}, 60, []int64{2}, []int{9}},
		{"distance counts for the next stop only: stop 3 1 km off, 12 min by ETA", func() []platformq.DelayTripStopsRow {
			r := trip()
			r[0].ArrivedAt, r[0].DepartedAt = at(0), at(30)
			for i := range r {
				r[i].BusLat = 23.045 // stop 3 at 23.054: ~1 km; stop 2 is next (2 min by ETA)
			}
			return r
		}, 480, []int64{2}, []int{2}},
		{"loop route: the last stop beside the start isn't near at start", func() []platformq.DelayTripStopsRow {
			r := trip()
			r[3].StopLat = 23.0 // stop 4 back at the start, 30 min by ETA
			return r
		}, 0, []int64{1}, []int{1}},
		{"reached and skipped stops left out", func() []platformq.DelayTripStopsRow {
			r := trip()
			r[0].ArrivedAt = at(0) // still there
			r[1].Skipped = true
			return r
		}, 10, nil, nil},
		{"notify_approach off", func() []platformq.DelayTripStopsRow {
			r := trip()
			for i := range r {
				r[i].NotifyApproach = false
			}
			return r
		}, 0, nil, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, mins := ids(ApproachStops(c.rows(), start.Add(time.Duration(c.now)*time.Second)))
			if !slices.Equal(got, c.want) || !slices.Equal(mins, c.mins) {
				t.Fatalf("got %v %v, want %v %v", got, mins, c.want, c.mins)
			}
		})
	}
}

func TestGroundM(t *testing.T) {
	if d := groundM(23.0, 72.5, 23.0+1500.0/111195, 72.5); math.Abs(d-1500) > 1 {
		t.Fatalf("1500 m north = %.1f", d)
	}
}
