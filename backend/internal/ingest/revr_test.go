package ingest

import (
	"slices"
	"testing"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/platformq"
)

// The docs/05 §3 Rev R table, rows 2–6 (row 1 is the door event itself), plus the decided edges.
func TestDecide(t *testing.T) {
	tests := []struct {
		name string
		r    rider
		want verdict
	}{
		{"row 2: found, not on the bus → boarded, found by scan", rider{Found: true, Known: true}, vBoardScan},
		{"row 2 with a partial set: found still counts", rider{Found: true}, vBoardScan},
		{"partial set, got off on this trip: a card left on the bus waits for a known scan",
			rider{Found: true, GotOff: true}, vNone},
		{"known set, got off on this trip, not on the last scan → boarded again", rider{Found: true, GotOff: true,
			Known: true}, vBoardScan},
		{"found, not on the bus, but on the last scan → nothing (a card left on the bus)",
			rider{Found: true, Known: true, OnPrev: true}, vNone},
		{"row 1 confirmed: on the bus and found → nothing", rider{OnBoard: true, Found: true, Known: true}, vNone},
		{"row 3: got off and absent → dropped at the door", rider{OnBoard: true, Pending: true, Known: true}, vDropDoor},
		{"row 4: absent once, seen last scan → wait", rider{OnBoard: true, Known: true, SeenLast: true}, vWait},
		{"row 5: absent twice → dropped by scan", rider{OnBoard: true, Known: true}, vDropScan},
		{"row 6: got off but found → withdrawn", rider{OnBoard: true, Pending: true, Found: true, Known: true},
			vWithdraw},
		{"got off, set not known → still pending", rider{OnBoard: true, Pending: true}, vNone},
		{"absent from a partial set → nothing", rider{OnBoard: true}, vNone},
		{"not on the bus, not found → nothing", rider{Known: true}, vNone},
		{"empty-bus scan settles a got off", rider{OnBoard: true, Pending: true, Known: true, Empty: true},
			vDropDoor},
		{"empty-bus scan finding a card withdraws its got off",
			rider{OnBoard: true, Pending: true, Found: true, Known: true, Empty: true}, vWithdraw},
		{"empty-bus scan boards no one", rider{Found: true, Known: true, Empty: true}, vNone},
		{"empty-bus scan drops no one by absence", rider{OnBoard: true, Known: true, Empty: true}, vNone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := decide(tt.r); got != tt.want {
				t.Fatalf("decide(%+v) = %d, want %d", tt.r, got, tt.want)
			}
		})
	}
}

func TestScanCards(t *testing.T) {
	pv := 40.0
	tests := []struct {
		name      string
		d         scanIn
		prev      []string
		prevKnown bool
		want      []string
		known     bool
	}{
		{"no pv: in is everything", scanIn{In: []string{"B", "A", "A"}}, nil, false, []string{"A", "B"}, true},
		{"no pv, none found: known and empty", scanIn{}, nil, false, []string{}, true},
		{"pv known: prev − out + in", scanIn{Pv: &pv, In: []string{"D"}, Out: []string{"B"}},
			[]string{"A", "B", "C"}, true, []string{"A", "C", "D"}, true},
		{"pv known and empty", scanIn{Pv: &pv, In: []string{"A"}}, []string{}, true, []string{"A"}, true},
		{"pv not on record: only in", scanIn{Pv: &pv, In: []string{"D"}, Out: []string{"B"}}, nil, false,
			[]string{"D"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, known := scanCards(tt.d, tt.prev, tt.prevKnown)
			if !slices.Equal(got, tt.want) || known != tt.known || got == nil {
				t.Fatalf("scanCards = %v, %v; want %v, %v", got, known, tt.want, tt.known)
			}
		})
	}
}

func TestTripHint(t *testing.T) {
	for _, f := range []float64{0, -1, 1 << 31} {
		if tripHint(&f) != nil {
			t.Fatalf("tripHint(%v) should be nil", f)
		}
	}
	f := 123.0
	if h := tripHint(&f); h == nil || *h != 123 {
		t.Fatalf("tripHint(123) = %v", h)
	}
}

// An empty-bus scan's cards → the left_on_bus alert's students and count of cards that are no student's (M8R.13).
func TestLeftOnBusStudents(t *testing.T) {
	owners := []platformq.CardsStudentsAtRow{{Uid: "A", StudentID: 7}, {Uid: "B", StudentID: 3},
		{Uid: "C", StudentID: 7}}
	tests := []struct {
		name    string
		cards   []string
		want    []int64
		unknown int
	}{
		{"one child's card", []string{"A"}, []int64{7}, 0},
		{"two cards of one child, sorted and once", []string{"C", "B", "A", "A"}, []int64{3, 7}, 0},
		{"a card of no student counts as unknown", []string{"X", "B"}, []int64{3}, 1},
		{"only unknown cards", []string{"X", "Y"}, []int64{}, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, unknown := leftOnBusStudents(tt.cards, owners)
			if !slices.Equal(got, tt.want) || unknown != tt.unknown || got == nil {
				t.Fatalf("leftOnBusStudents(%v) = %v, %d; want %v, %d", tt.cards, got, unknown, tt.want, tt.unknown)
			}
		})
	}
}
