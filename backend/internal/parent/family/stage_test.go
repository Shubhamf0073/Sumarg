package family

import (
	"testing"
	"time"
)

func TestLegStage(t *testing.T) {
	t1 := time.Date(2026, 12, 27, 2, 0, 0, 0, time.UTC)
	t2 := t1.Add(20 * time.Minute)
	t3 := t2.Add(5 * time.Minute)

	tests := []struct {
		name              string
		status            string
		absent            bool
		boarded, alighted *time.Time
		want              string
	}{
		{name: "cancelled wins over all", status: "cancelled", absent: true, boarded: &t1, alighted: &t2, want: "cancelled"},
		{name: "boarded overrides absent", status: "started", absent: true, boarded: &t1, want: "boarded"},
		{name: "boarded and alighted is completed", status: "started", boarded: &t1, alighted: &t2, want: "completed"},
		{name: "re-boarded after alight is boarded", status: "started", boarded: &t3, alighted: &t2, want: "boarded"},
		{name: "boarded on completed trip is completed", status: "completed", boarded: &t1, want: "completed"},
		{name: "absent without board", status: "started", absent: true, want: "absent"},
		{name: "absent with no trip", status: "none", absent: true, want: "absent"},
		{name: "started not boarded", status: "started", want: "in_transit"},
		{name: "scheduled not absent", status: "scheduled", want: "scheduled"},
		{name: "completed without board (distinct from absent)", status: "completed", want: "completed"},
		{name: "no trip today", status: "none", want: "none"},
		{name: "alighted only", status: "started", alighted: &t2, want: "completed"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := legStage(tc.status, tc.absent, tc.boarded, tc.alighted); got != tc.want {
				t.Errorf("legStage() = %q, want %q", got, tc.want)
			}
		})
	}
}
