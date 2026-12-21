package tripbus

import (
	"testing"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
)

func TestRunningErr(t *testing.T) {
	at := time.Date(2026, 12, 21, 1, 50, 0, 0, time.UTC) // 7:20 AM IST
	for _, c := range []struct {
		name string
		row  tenantq.RunningTripOnBusRow
		want string
	}{
		{"with start", tenantq.RunningTripOnBusRow{RouteCode: "R-02", StartedAt: &at},
			"This bus is still running R-02 (started 7:20 AM). Start anyway to end it."},
		{"no start time", tenantq.RunningTripOnBusRow{RouteCode: "R-02"},
			"This bus is still running R-02. Start anyway to end it."},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := RunningErr(c.row)
			if e.Status != 409 || e.Code != "trip_running" || e.Message != c.want {
				t.Fatalf("got %d %s %q", e.Status, e.Code, e.Message)
			}
		})
	}
}
