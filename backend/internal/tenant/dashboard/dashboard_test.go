package dashboard

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

func strPtr(s string) *string { return &s }

func TestAlertMessage(t *testing.T) {
	tests := []struct {
		name    string
		kind    string
		bus     *string
		route   *string
		details []byte
		want    string
	}{
		{name: "sos with bus", kind: "sos", bus: strPtr("Bus 12"), route: strPtr("R-01"), want: "SOS triggered on Bus 12"},
		{name: "left_on_bus with bus", kind: "left_on_bus", bus: strPtr("Bus 04"), want: "Empty-bus scan found card/child on Bus 04"},
		{name: "not_on_bus one student count-only", kind: "not_on_bus", route: strPtr("R-07"), details: []byte(`{"student_ids":[101]}`), want: "1 student not on bus on R-07"},
		{name: "not_on_bus multiple students count-only", kind: "not_on_bus", bus: strPtr("Bus 03"), details: []byte(`{"student_ids":[1,2,3]}`), want: "3 students not on bus on Bus 03"},
		{name: "not_on_bus malformed details", kind: "not_on_bus", bus: strPtr("Bus 03"), details: []byte(`bad`), want: "Student not on bus on Bus 03"},
		{name: "delay route fallback", kind: "delay", route: strPtr("R-09"), want: "Trip delay on R-09"},
		{name: "unknown kind no location", kind: "custom_alert", want: "custom_alert"},
		{name: "inspection_failed", kind: "inspection_failed", bus: strPtr("Bus 01"), want: "Pre-trip inspection failed on Bus 01"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := alertMessage(tc.kind, tc.bus, tc.route, tc.details)
			if got != tc.want {
				t.Errorf("alertMessage() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestClockStringAndLatestTime(t *testing.T) {
	if got := clockString(pgtype.Time{Valid: false}); got != "" {
		t.Errorf("invalid clockString = %q, want empty", got)
	}
	if got := clockString(pgtype.Time{Microseconds: (7*60 + 15) * 6e7, Valid: true}); got != "07:15" {
		t.Errorf("07:15 clockString = %q", got)
	}
	t1 := time.Date(2026, 12, 27, 1, 30, 0, 0, time.UTC)
	t2 := t1.Add(5 * time.Minute)
	if latestTime(nil, nil) != nil {
		t.Error("expected nil for two nil times")
	}
	if got := latestTime(&t1, nil); got == nil || !got.Equal(t1) {
		t.Errorf("got %v, want %v", got, t1)
	}
	if got := latestTime(nil, &t2); got == nil || !got.Equal(t2) {
		t.Errorf("got %v, want %v", got, t2)
	}
	if got := latestTime(&t1, &t2); got == nil || !got.Equal(t2) {
		t.Errorf("got %v, want %v", got, t2)
	}
	if got := latestTime(&t2, &t1); got == nil || !got.Equal(t2) {
		t.Errorf("got %v, want %v", got, t2)
	}
}
