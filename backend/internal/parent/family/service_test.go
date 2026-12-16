package family

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
)

func ptr[T any](v T) *T { return &v }

func TestRouteStart(t *testing.T) {
	d := pgtype.Date{Time: time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC), Valid: true}
	st := pgtype.Time{Microseconds: (7*3600 + 30*60) * 1e6, Valid: true}
	if got, want := routeStart(d, st), time.Date(2026, 12, 17, 2, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Fatalf("routeStart = %v, want %v (07:30 IST)", got, want)
	}
	if got := clockString(st); got != "07:30" {
		t.Fatalf("clockString = %q", got)
	}
	if got := clockString(pgtype.Time{}); got != "" {
		t.Fatalf("clockString(null) = %q", got)
	}
}

func TestHomeChildren(t *testing.T) {
	rows := []tenantq.ParentHomeLegsRow{
		{ID: 1, Name: "Asha", Direction: ptr("to_school"), RouteID: ptr(int64(10)), TripID: ptr(int64(100)),
			TripStatus: ptr("started"), StopID: ptr(int64(5)), StopName: ptr("Gate")},
		{ID: 1, Name: "Asha", Direction: ptr("from_school"), RouteID: ptr(int64(11)), Absent: true},
		{ID: 2, Name: "Ravi"}, // no route
	}
	got := homeChildren(rows)
	if len(got) != 2 || len(got[0].Trips) != 2 || len(got[1].Trips) != 0 {
		t.Fatalf("homeChildren = %+v", got)
	}
	to, from := got[0].Trips[0], got[0].Trips[1]
	if to.Status != "started" || to.Stop == nil || to.Stop.ID != 5 || from.Status != "none" || !from.Absent ||
		from.Stop != nil || from.TripID != nil {
		t.Fatalf("legs = %+v / %+v", to, from)
	}
}

func TestTripChildren(t *testing.T) {
	at := time.Date(2026, 12, 17, 2, 0, 0, 0, time.UTC)
	rows := []tenantq.ParentTripChildrenRow{
		{ID: 1, Name: "Asha", RouteID: 10, ToRouteID: ptr(int64(10)), ToStopID: ptr(int64(5)),
			BoardingID: ptr(int64(7)), Kind: ptr("board"), At: &at, Method: ptr("rfid"), HasPhoto: true},
		{ID: 1, Name: "Asha", RouteID: 10, ToRouteID: ptr(int64(10)), ToStopID: ptr(int64(5)),
			BoardingID: ptr(int64(8)), Kind: ptr("alight"), At: ptr(at.Add(time.Hour)), Method: ptr("manual")},
		{ID: 2, Name: "Ravi", RouteID: 10, FromRouteID: ptr(int64(10)), FromStopID: ptr(int64(6))},
		{ID: 3, Name: "Mira", RouteID: 10, ToRouteID: ptr(int64(99)), BoardingID: ptr(int64(9)), Kind: ptr("board"),
			At: &at, Method: ptr("rfid")}, // moved to another route: no stop here
	}
	got := tripChildren(rows)
	if len(got) != 3 || len(got[0].Events) != 2 || *got[0].StopID != 5 || !got[0].Events[0].HasPhoto ||
		len(got[1].Events) != 0 || *got[1].StopID != 6 || got[2].StopID != nil || len(got[2].Events) != 1 {
		t.Fatalf("tripChildren = %+v", got)
	}
}
