package ingest

import (
	"slices"
	"testing"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/protocol"
)

func TestSortAutoStartCandidates(t *testing.T) {
	alloc := time.Date(2026, 12, 26, 1, 0, 0, 0, time.UTC)
	inst := alloc.Add(30 * time.Minute)
	e1 := Event{Seq: 5, At: inst.Add(10 * time.Minute), Kind: protocol.KindScan}
	e2 := Event{Seq: 2, At: inst, Kind: protocol.KindDoor}
	e3 := Event{Seq: 1, At: inst, Kind: protocol.KindDoor}
	before := Event{Seq: 0, At: inst.Add(-time.Second), Kind: protocol.KindDoor}
	beforeAlloc := Event{Seq: 2, At: alloc.Add(-time.Second), Kind: protocol.KindDoor}
	dupAfterBefore := Event{Seq: 0, At: inst.Add(time.Minute), Kind: protocol.KindDoor}
	dupE2 := Event{Seq: 2, At: inst.Add(2 * time.Minute), Kind: protocol.KindScan}
	tap := Event{Seq: 3, At: inst, Kind: protocol.KindTap}

	// beforeAlloc (< alloc) does NOT consume seq 2; before (alloc <= t < inst) DOES consume seq 0 so dupAfterBefore
	// is dropped; dupE2 shares seq 2 with earlier e2 so only e2 survives.
	got := sortAutoStartCandidates([]Event{beforeAlloc, e1, tap, before, dupAfterBefore, e2, dupE2, e3}, &alloc, &inst)
	if len(got) != 3 || got[0].Seq != 1 || got[1].Seq != 2 || got[1].Kind != protocol.KindDoor || got[2].Seq != 5 {
		t.Fatalf("got = %+v", got)
	}
	if nilGot := sortAutoStartCandidates([]Event{e2}, nil, &inst); nilGot != nil {
		t.Fatalf("expected nil when unallocated, got %+v", nilGot)
	}
}

func TestExcludeExistingSourceKeys(t *testing.T) {
	evs := []Event{{Seq: 1}, {Seq: 2}, {Seq: 3}}
	got := excludeExistingSourceKeys(evs, "SB-AA1122", []string{"SB-AA1122:2", "SB-OTHER:1"})
	if len(got) != 2 || got[0].Seq != 1 || got[1].Seq != 3 {
		t.Fatalf("got = %+v", got)
	}
	if same := excludeExistingSourceKeys(evs, "SB-AA1122", nil); len(same) != 3 {
		t.Fatalf("nil existing: got = %+v", same)
	}
}

func TestShouldEndRunningTrip(t *testing.T) {
	start := time.Date(2026, 12, 26, 2, 0, 0, 0, time.UTC)
	before := start.Add(-time.Minute)
	after := start.Add(time.Minute)

	for _, tc := range []struct {
		name string
		run  *time.Time
		at   time.Time
		want bool
	}{
		{"nil started_at does not end", nil, start, false},
		{"running started before auto start ends", &before, start, true},
		{"running started at exact auto start ends", &start, start, true},
		{"newer running trip is preserved", &after, start, false},
	} {
		if got := shouldEndRunningTrip(tc.run, tc.at); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestRecheckScanCards(t *testing.T) {
	cards, known := recheckScanCards([]string{"B", "A", "B"}, scanIn{In: []string{"IGNORED"}})
	if !known || !slices.Equal(cards, []string{"A", "B"}) {
		t.Fatalf("known non-empty: got %v, %v", cards, known)
	}
	cards, known = recheckScanCards([]string{}, scanIn{In: []string{"IGNORED"}})
	if !known || cards == nil || len(cards) != 0 {
		t.Fatalf("known empty: got %v (nil=%v), %v", cards, cards == nil, known)
	}
	cards, known = recheckScanCards(nil, scanIn{In: []string{"C", "A", "C"}})
	if known || !slices.Equal(cards, []string{"A", "C"}) {
		t.Fatalf("unknown baseline: got %v, %v", cards, known)
	}
}
