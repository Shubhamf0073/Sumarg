package ingest

import (
	"slices"
	"testing"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/notonbus"
)

func TestGroupNotOnBusClears(t *testing.T) {
	t1 := time.Date(2026, 12, 25, 2, 10, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)
	tripA := int64(11)

	got := groupNotOnBusClears([]notOnBusClear{
		{vehicleID: 2, tripID: &tripA, at: t2, studentID: 30},
		{vehicleID: 1, tripID: nil, at: t1, studentID: 5},
		{vehicleID: 2, tripID: &tripA, at: t2, studentID: 10},
		{vehicleID: 2, tripID: &tripA, at: t2, studentID: 30}, // duplicate
		{vehicleID: 1, tripID: &tripA, at: t1, studentID: 9},
	})
	if len(got) != 3 {
		t.Fatalf("len = %d, want 3: %+v", len(got), got)
	}
	// Deterministic order: t1 no-trip, t1 tripA, t2 tripA (sorted/compacted students).
	if got[0].tripID != nil || got[0].vehicleID != 1 || !slices.Equal(got[0].studentIDs, []int64{5}) {
		t.Errorf("got[0] = %+v", got[0])
	}
	if got[1].tripID == nil || *got[1].tripID != tripA || !slices.Equal(got[1].studentIDs, []int64{9}) {
		t.Errorf("got[1] = %+v", got[1])
	}
	if got[2].tripID == nil || *got[2].tripID != tripA || !slices.Equal(got[2].studentIDs, []int64{10, 30}) {
		t.Errorf("got[2] = %+v", got[2])
	}
}

func TestNotOnBusBatchAddJudgeTripKeepsLatestAt(t *testing.T) {
	t1 := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)
	t2 := t1.Add(2 * time.Minute)
	var b notOnBusBatch
	if !b.empty() {
		t.Fatal("new batch must be empty")
	}
	b.addJudgeTrip(100, t2)
	b.addJudgeTrip(100, t1) // older scan in same batch must not rewind trigger time
	if b.empty() {
		t.Fatal("batch with judge trip must not be empty")
	}
	if !b.judgeTrips[100].Equal(t2) {
		t.Fatalf("judgeTrips[100] = %v, want %v", b.judgeTrips[100], t2)
	}
	if got := latestClearAt([]notonbus.ClearedEntry{{At: t1}, {At: t2}, {At: t1}}); !got.Equal(t2) {
		t.Fatalf("latestClearAt = %v, want %v", got, t2)
	}
}
