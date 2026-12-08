package eta

import (
	"testing"
	"time"
)

var start = time.Date(2026, 12, 8, 1, 30, 0, 0, time.UTC)

func at(s int) *time.Time {
	t := start.Add(time.Duration(s) * time.Second)
	return &t
}

func secs(t *time.Time) int {
	if t == nil {
		return -1
	}
	return int(t.Sub(start).Seconds())
}

func TestCompute(t *testing.T) {
	route := func() []Stop { // offsets 0, 300, 600, 900
		return []Stop{{ID: 1, OffsetS: 0}, {ID: 2, OffsetS: 300}, {ID: 3, OffsetS: 600}, {ID: 4, OffsetS: 900}}
	}
	cases := []struct {
		name string
		set  func(s []Stop)
		now  int
		next int
		etas []int // seconds after start per stop; -1 = behind the bus
	}{
		{"just started: planned times", func([]Stop) {}, 10, 0, []int{10, 300, 600, 900}},
		{"at stop 2 on time: it's now, the rest as planned", func(s []Stop) {
			s[0].Arrived, s[0].Departed = at(0), at(30)
			s[1].Arrived = at(300)
		}, 320, 1, []int{-1, 320, 600, 900}},
		{"left stop 2 late (×1.5)", func(s []Stop) {
			s[0].Arrived, s[0].Departed = at(0), at(30)
			s[1].Arrived, s[1].Departed = at(450), at(480)
		}, 500, 2, []int{-1, -1, 450 + 450, 450 + 900}},
		{"very late: factor capped at 2", func(s []Stop) {
			s[1].Arrived, s[1].Departed = at(1500), at(1520)
		}, 1530, 2, []int{-1, -1, 1500 + 600, 1500 + 1200}},
		{"early: factor floored at 0.8, never before now", func(s []Stop) {
			s[1].Arrived, s[1].Departed = at(60), at(70)
		}, 500, 2, []int{-1, -1, 500, 60 + 480}},
		{"stop 1 missed: behind the bus", func(s []Stop) {
			s[1].Arrived, s[1].Departed = at(300), at(320)
		}, 330, 2, []int{-1, -1, 600, 900}},
		{"skipped stop ahead is left out", func(s []Stop) {
			s[1].Arrived, s[1].Departed = at(300), at(320)
			s[2].Skipped = true
		}, 330, 3, []int{-1, -1, -1, 900}},
		{"all reached", func(s []Stop) {
			for i := range s {
				s[i].Arrived, s[i].Departed = at(i*300), at(i*300+20)
			}
		}, 1000, -1, []int{-1, -1, -1, -1}},
		{"zero offset reference: factor 1", func(s []Stop) {
			s[0].Arrived, s[0].Departed = at(200), at(220)
		}, 230, 1, []int{-1, 500, 800, 1100}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := route()
			c.set(s)
			p := Compute(s, start, start.Add(time.Duration(c.now)*time.Second))
			if p.Next != c.next {
				t.Errorf("next = %d, want %d", p.Next, c.next)
			}
			for i, want := range c.etas {
				if got := secs(p.ETA[i]); got != want {
					t.Errorf("stop %d eta %d, want %d", i+1, got, want)
				}
			}
		})
	}
	if p := Compute(nil, start, start); p.Next != -1 || len(p.ETA) != 0 {
		t.Fatalf("no stops: %+v", p)
	}
}
