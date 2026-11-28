package worker

import (
	"testing"
	"time"
)

func TestServiceDateAndNextRun(t *testing.T) {
	cases := []struct {
		now     string // UTC
		date    string
		nextUTC string
	}{
		// 18:59 UTC = 00:29 IST the next day: already that day, run in a minute.
		{"2026-11-27T18:59:00Z", "2026-11-28", "2026-11-27T19:00:00Z"},
		// exactly 00:30 IST: the run is now, so the next one is tomorrow's.
		{"2026-11-27T19:00:00Z", "2026-11-28", "2026-11-28T19:00:00Z"},
		// 18:29 UTC = 23:59 IST: still the 27th in India.
		{"2026-11-27T18:29:00Z", "2026-11-27", "2026-11-27T19:00:00Z"},
		// month and year end.
		{"2026-12-31T20:00:00Z", "2027-01-01", "2027-01-01T19:00:00Z"},
	}
	for _, c := range cases {
		now, _ := time.Parse(time.RFC3339, c.now)
		if got := ServiceDate(now).Format(time.DateOnly); got != c.date {
			t.Errorf("ServiceDate(%s) = %s, want %s", c.now, got, c.date)
		}
		if got := NextTripRun(now).UTC().Format(time.RFC3339); got != c.nextUTC {
			t.Errorf("NextTripRun(%s) = %s, want %s", c.now, got, c.nextUTC)
		}
	}
}
