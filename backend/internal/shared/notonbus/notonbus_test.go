package notonbus

import (
	"encoding/json"
	"slices"
	"testing"
	"time"
)

func TestMarshalInitial(t *testing.T) {
	tests := []struct {
		name        string
		direction   string
		studentIDs  []int64
		wantIDs     []int64
		wantStudent *int64
	}{
		{"single student sets student_id", "to_school", []int64{42}, []int64{42}, ptr(int64(42))},
		{"multiple students leaves student_id nil and sorts/compacts", "from_school", []int64{9, 3, 9, 5}, []int64{3, 5, 9}, nil},
		{"empty slice encodes []", "to_school", nil, []int64{}, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			raw, sid, err := MarshalInitial(tc.direction, tc.studentIDs)
			if err != nil {
				t.Fatalf("MarshalInitial: %v", err)
			}
			var got Details
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if got.Direction != tc.direction {
				t.Errorf("direction = %q, want %q", got.Direction, tc.direction)
			}
			if !slices.Equal(got.StudentIDs, tc.wantIDs) {
				t.Errorf("student_ids = %v, want %v", got.StudentIDs, tc.wantIDs)
			}
			if got.Cleared == nil || len(got.Cleared) != 0 {
				t.Errorf("cleared = %v, want empty non-nil slice", got.Cleared)
			}
			if !samePtr(sid, tc.wantStudent) {
				t.Errorf("student_id = %v, want %v", sid, tc.wantStudent)
			}
		})
	}
}

func TestApplyClearance(t *testing.T) {
	t0 := time.Date(2026, 12, 25, 2, 15, 0, 0, time.UTC)
	trip2 := int64(200)
	base, _, err := MarshalInitial("to_school", []int64{10, 20, 30})
	if err != nil {
		t.Fatalf("MarshalInitial: %v", err)
	}

	// Partial clear: 3 -> 2 (student_id stays nil).
	got, sid, rem, changed, err := ApplyClearance(base, []ClearedEntry{
		{StudentID: 20, VehicleID: 7, TripID: &trip2, At: t0},
	})
	if err != nil || !changed || rem != 2 || sid != nil {
		t.Fatalf("step 1: changed=%v rem=%d sid=%v err=%v", changed, rem, sid, err)
	}
	var d Details
	if err := json.Unmarshal(got, &d); err != nil {
		t.Fatalf("unmarshal step 1: %v", err)
	}
	if !slices.Equal(d.StudentIDs, []int64{10, 30}) || len(d.Cleared) != 1 || d.Cleared[0].StudentID != 20 {
		t.Fatalf("step 1 details = %+v", d)
	}

	// Re-clearing already-cleared student is a no-op.
	same, sid, rem, changed, err := ApplyClearance(got, []ClearedEntry{
		{StudentID: 20, VehicleID: 8, TripID: nil, At: t0.Add(time.Minute)},
	})
	if err != nil || changed || rem != 2 || sid != nil || string(same) != string(got) {
		t.Fatalf("idempotent step: changed=%v rem=%d sid=%v err=%v", changed, rem, sid, err)
	}

	// Clear down to 1 -> student_id becomes that last student.
	got2, sid, rem, changed, err := ApplyClearance(got, []ClearedEntry{
		{StudentID: 10, VehicleID: 7, TripID: nil, At: t0.Add(2 * time.Minute)},
	})
	if err != nil || !changed || rem != 1 || !samePtr(sid, ptr(int64(30))) {
		t.Fatalf("step 2: changed=%v rem=%d sid=%v err=%v", changed, rem, sid, err)
	}

	// Clear final student -> 0 remaining, student_id nil, caller resolves.
	got3, sid, rem, changed, err := ApplyClearance(got2, []ClearedEntry{
		{StudentID: 30, VehicleID: 9, TripID: &trip2, At: t0.Add(3 * time.Minute)},
	})
	if err != nil || !changed || rem != 0 || sid != nil {
		t.Fatalf("step 3: changed=%v rem=%d sid=%v err=%v", changed, rem, sid, err)
	}
	if err := json.Unmarshal(got3, &d); err != nil {
		t.Fatalf("unmarshal step 3: %v", err)
	}
	if len(d.StudentIDs) != 0 || len(d.Cleared) != 3 || d.Cleared[1].TripID != nil {
		t.Fatalf("step 3 details = %+v", d)
	}

	// Bad JSON returns an error.
	if _, _, _, _, err := ApplyClearance([]byte("{"), []ClearedEntry{{StudentID: 1}}); err == nil {
		t.Fatal("expected error for invalid JSON")
	}
}

func ptr[T any](v T) *T { return &v }

func samePtr(a, b *int64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
