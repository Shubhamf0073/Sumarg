package worker

import (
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
}
