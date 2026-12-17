package actions

import (
	"testing"
	"time"
)

func TestAbsenceOpen(t *testing.T) {
	day := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	at := func(h, m int) time.Time { return time.Date(2026, 12, 17, h, m, 0, 0, time.UTC) }
	cases := []struct {
		name string
		day  time.Time
		now  time.Time
		dir  string
		want bool
	}{
		{"to school before 06:00", day, at(5, 59), "to_school", true},
		{"to school at 06:00", day, at(6, 0), "to_school", false},
		{"both before 06:00", day, at(5, 0), "both", true},
		{"both after 06:00", day, at(6, 1), "both", false},
		{"from school before 12:00", day, at(11, 59), "from_school", true},
		{"from school at 12:00", day, at(12, 0), "from_school", false},
		{"from school after 06:00", day, at(9, 0), "from_school", true},
		{"yesterday", day.AddDate(0, 0, -1), at(0, 1), "from_school", false},
		{"tomorrow late evening", day.AddDate(0, 0, 1), at(23, 59), "to_school", true},
	}
	for _, c := range cases {
		if got := absenceOpen(c.day, c.now, c.dir); got != c.want {
			t.Errorf("%s: absenceOpen = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestAbsenceTooFar(t *testing.T) {
	now := time.Date(2026, 12, 17, 23, 0, 0, 0, time.UTC)
	if absenceTooFar(time.Date(2027, 1, 16, 0, 0, 0, 0, time.UTC), now) {
		t.Error("today + 30 is allowed")
	}
	if !absenceTooFar(time.Date(2027, 1, 17, 0, 0, 0, 0, time.UTC), now) {
		t.Error("today + 31 is too far")
	}
}
