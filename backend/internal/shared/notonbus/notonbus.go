// Package notonbus holds the shared JSON details helpers for M8R.14 ("not on the bus") alerts, used identically by
// ingest (sf_platform) and driver/marks (sf_app) under advisory lock space 4 (locks.TenantNotOnBus).
package notonbus

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"
)

// ResolutionAuto is recorded when a later read on another bus clears the last missing student from a not_on_bus alert.
const ResolutionAuto = "Read on another bus"

// ClearedEntry records one student cleared from a not_on_bus alert by a later read on a bus.
type ClearedEntry struct {
	StudentID int64     `json:"student_id"`
	VehicleID int64     `json:"vehicle_id"`
	TripID    *int64    `json:"trip_id"`
	At        time.Time `json:"at"`
}

// Details is the JSON stored in alerts.details for kind = 'not_on_bus'.
type Details struct {
	Direction  string         `json:"direction"`
	StudentIDs []int64        `json:"student_ids"`
	Cleared    []ClearedEntry `json:"cleared"`
}

// MarshalInitial builds the initial alerts.details payload and alerts.student_id for a newly judged trip.
// student_id is set only when exactly one student is missing.
func MarshalInitial(direction string, studentIDs []int64) (raw []byte, studentID *int64, err error) {
	ids := slices.Clone(studentIDs)
	slices.Sort(ids)
	ids = slices.Compact(ids)
	if ids == nil {
		ids = []int64{}
	}
	d := Details{
		Direction:  direction,
		StudentIDs: ids,
		Cleared:    []ClearedEntry{},
	}
	raw, err = json.Marshal(d)
	if err != nil {
		return nil, nil, fmt.Errorf("notonbus marshal: %w", err)
	}
	if len(ids) == 1 {
		id := ids[0]
		studentID = &id
	}
	return raw, studentID, nil
}

// ApplyClearance removes the cleared students from details.student_ids, appends them to details.cleared, recomputes
// alerts.student_id, and reports how many students remain and whether anything changed. Entries for students not
// currently in student_ids are ignored so repeated clearances stay idempotent.
func ApplyClearance(raw []byte, entries []ClearedEntry) (updated []byte, studentID *int64, remaining int, changed bool, err error) {
	var d Details
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &d); err != nil {
			return nil, nil, 0, false, fmt.Errorf("notonbus unmarshal: %w", err)
		}
	}
	if d.StudentIDs == nil {
		d.StudentIDs = []int64{}
	}
	if d.Cleared == nil {
		d.Cleared = []ClearedEntry{}
	}
	for _, e := range entries {
		idx := slices.Index(d.StudentIDs, e.StudentID)
		if idx < 0 {
			continue
		}
		d.StudentIDs = slices.Delete(d.StudentIDs, idx, idx+1)
		d.Cleared = append(d.Cleared, e)
		changed = true
	}
	remaining = len(d.StudentIDs)
	if remaining == 1 {
		id := d.StudentIDs[0]
		studentID = &id
	}
	if !changed {
		return raw, studentID, remaining, false, nil
	}
	updated, err = json.Marshal(d)
	if err != nil {
		return nil, nil, 0, false, fmt.Errorf("notonbus marshal: %w", err)
	}
	return updated, studentID, remaining, true, nil
}
