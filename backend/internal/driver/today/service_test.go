package today

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
)

func ptr[T any](v T) *T { return &v }

// TestAssemble: students go under the stop of the trip's direction; a stop missing from the route (inactive) or none
// → off_stop; last boarding only when there is one; empty lists are [] not null.
func TestAssemble(t *testing.T) {
	day := pgtype.Date{Time: time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC), Valid: true}
	trips := []tenantq.CrewTodayRow{
		{ID: 1, Status: "scheduled", ServiceDate: day, PlannedStart: "07:00", Role: "driver", Direction: "to_school"},
		{ID: 2, Status: "scheduled", ServiceDate: day, PlannedStart: "14:00", Role: "driver", Direction: "from_school"},
		{ID: 3, Status: "cancelled", ServiceDate: day, PlannedStart: "16:00", Role: "attendant", Direction: "to_school"},
	}
	stops := []tenantq.CrewTodayStopsRow{
		{TripID: 1, ID: 10, Seq: 1, Name: "Gate"}, {TripID: 1, ID: 11, Seq: 2, Name: "Park"},
		{TripID: 2, ID: 20, Seq: 1, Name: "Mall"},
	}
	at := time.Date(2026, 12, 17, 1, 30, 0, 0, time.UTC)
	roster := []tenantq.CrewTodayRosterRow{
		{TripID: 1, ID: 100, FirstName: "Asha", Direction: "to_school", ToStopID: ptr(int64(11)),
			FromStopID: ptr(int64(20)), LastKind: ptr("board"), LastAt: &at, LastMethod: ptr("rfid")},
		{TripID: 1, ID: 101, FirstName: "Ravi", Direction: "to_school", ToStopID: ptr(int64(99)), Absent: true},
		{TripID: 2, ID: 100, FirstName: "Asha", Direction: "from_school", ToStopID: ptr(int64(11)),
			FromStopID: ptr(int64(20))},
		{TripID: 2, ID: 102, FirstName: "Meera", Direction: "from_school"},
	}
	got := assemble(trips, stops, roster)
	if len(got.Trips) != 3 {
		t.Fatalf("trips = %d", len(got.Trips))
	}
	t1, t2, t3 := got.Trips[0], got.Trips[1], got.Trips[2]
	if t1.ServiceDate != "2026-12-17" || len(t1.Stops) != 2 || len(t1.Stops[0].Students) != 0 {
		t.Fatalf("trip 1: %+v", t1)
	}
	if s := t1.Stops[1].Students; len(s) != 1 || s[0].ID != 100 || s[0].Last == nil || s[0].Last.Kind != "board" {
		t.Fatalf("trip 1 Park: %+v", s)
	}
	if len(t1.OffStop) != 1 || t1.OffStop[0].ID != 101 || !t1.OffStop[0].Absent {
		t.Fatalf("trip 1 off-stop: %+v", t1.OffStop)
	}
	if s := t2.Stops[0].Students; len(s) != 1 || s[0].ID != 100 || s[0].Last != nil {
		t.Fatalf("trip 2 Mall (from_stop counts): %+v", s)
	}
	if len(t2.OffStop) != 1 || t2.OffStop[0].ID != 102 {
		t.Fatalf("trip 2 off-stop: %+v", t2.OffStop)
	}
	if t3.Stops == nil || t3.OffStop == nil || len(t3.Stops) != 0 {
		t.Fatalf("trip 3 lists must be empty, not null: %+v", t3)
	}
}
