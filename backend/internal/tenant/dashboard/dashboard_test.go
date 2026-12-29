package dashboard

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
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

func TestMapActiveTripA44Fields(t *testing.T) {
	seq3 := int32(3)
	eta := time.Date(2026, 12, 29, 2, 10, 0, 0, time.UTC)
	boardAt := time.Date(2026, 12, 29, 1, 50, 0, 0, time.UTC)
	evAt := time.Date(2026, 12, 29, 1, 55, 0, 0, time.UTC)

	tests := []struct {
		name         string
		row          tenantq.DashboardActiveTripsRow
		wantNotOnBus int32
		wantAbsent   int32
		wantTotal    int32
		wantDone     int32
		wantSeq      *int32
		wantStopName *string
		wantETA      *time.Time
		wantLastEv   *time.Time
	}{
		{
			name: "live trip with distinct absence/not_on_bus and AIS-140 ETA",
			row: tenantq.DashboardActiveTripsRow{
				TripID:          11,
				PlannedStart:    pgtype.Time{Microseconds: (7 * 60) * 6e7, Valid: true},
				AbsentCount:     2,
				NotOnBusCount:   1,
				StopsTotal:      4,
				StopsDone:       2,
				NextStopSeq:     &seq3,
				NextStopName:    strPtr("SG Highway Circle"),
				EtaNextAt:       &eta,
				LastBoardingAt:  &boardAt,
				LastUnitEventAt: &evAt,
			},
			wantNotOnBus: 1,
			wantAbsent:   2,
			wantTotal:    4,
			wantDone:     2,
			wantSeq:      &seq3,
			wantStopName: strPtr("SG Highway Circle"),
			wantETA:      &eta,
			wantLastEv:   &evAt,
		},
		{
			name: "pre-M8R.2 trip with no arrivals keeps stops_done 0 and eta_next_at nil",
			row: tenantq.DashboardActiveTripsRow{
				TripID:        12,
				PlannedStart:  pgtype.Time{Microseconds: (13*60 + 30) * 6e7, Valid: true},
				StopsTotal:    3,
				StopsDone:     0,
				NextStopSeq:   &seq3,
				NextStopName:  strPtr("Gate A"),
				NotOnBusCount: 0,
				AbsentCount:   1,
			},
			wantNotOnBus: 0,
			wantAbsent:   1,
			wantTotal:    3,
			wantDone:     0,
			wantSeq:      &seq3,
			wantStopName: strPtr("Gate A"),
		},
		{
			name: "route without stops keeps next_stop and eta null",
			row: tenantq.DashboardActiveTripsRow{
				TripID:     13,
				StopsTotal: 0,
				StopsDone:  0,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := mapActiveTrip(tc.row)
			if got.NotOnBusCount != tc.wantNotOnBus || got.AbsentCount != tc.wantAbsent ||
				got.StopsTotal != tc.wantTotal || got.StopsDone != tc.wantDone {
				t.Fatalf("counts mismatch: got %+v", got)
			}
			if (got.NextStopSeq == nil) != (tc.wantSeq == nil) ||
				(got.NextStopSeq != nil && *got.NextStopSeq != *tc.wantSeq) {
				t.Fatalf("NextStopSeq = %v, want %v", got.NextStopSeq, tc.wantSeq)
			}
			if (got.NextStopName == nil) != (tc.wantStopName == nil) ||
				(got.NextStopName != nil && *got.NextStopName != *tc.wantStopName) {
				t.Fatalf("NextStopName = %v, want %v", got.NextStopName, tc.wantStopName)
			}
			if (got.ETANextAt == nil) != (tc.wantETA == nil) ||
				(got.ETANextAt != nil && !got.ETANextAt.Equal(*tc.wantETA)) {
				t.Fatalf("ETANextAt = %v, want %v", got.ETANextAt, tc.wantETA)
			}
			if (got.LastEventAt == nil) != (tc.wantLastEv == nil) ||
				(got.LastEventAt != nil && !got.LastEventAt.Equal(*tc.wantLastEv)) {
				t.Fatalf("LastEventAt = %v, want %v", got.LastEventAt, tc.wantLastEv)
			}

			raw, err := json.Marshal(got)
			if err != nil {
				t.Fatalf("json.Marshal: %v", err)
			}
			var obj map[string]any
			if err := json.Unmarshal(raw, &obj); err != nil {
				t.Fatalf("json.Unmarshal: %v", err)
			}
			for _, key := range []string{
				"not_on_bus_count", "stops_total", "stops_done",
				"next_stop_seq", "next_stop_name", "eta_next_at",
			} {
				if _, ok := obj[key]; !ok {
					t.Errorf("missing JSON key %q in %s", key, raw)
				}
			}
		})
	}
}
