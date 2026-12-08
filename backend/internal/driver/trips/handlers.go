// Package trips is the driver app's trip actions (docs/04 "Apps", docs/05 §1): the pre-trip safety inspection,
// starting today's trip and ending it. Only the trip's driver may (the attendant gets 404, like anyone else's trip).
// A start or end wakes ingest (NOTIFY sf_trips), which queues TRIP_START/TRIP_END for the bus's unit.
package trips

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

// Path is the trip item's route; actions are Path + "/inspection" | "/start" | "/end".
const Path = "/api/crew/trips/{id}"

// Register adds the driver's trip operations.
func Register(api huma.API) {
	errs := []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict,
		http.StatusUnprocessableEntity, http.StatusLocked}
	huma.Register(api, huma.Operation{
		OperationID: "crew-trip-inspection", Method: http.MethodPost, Path: Path + "/inspection", Tags: []string{"crew"},
		Summary: "Pre-trip safety inspection (driver): every check ok or fail; the latest counts. A failure alerts " +
			"the school, which may allow the start",
		Errors: errs,
	}, inspection)
	huma.Register(api, huma.Operation{
		OperationID: "crew-trip-start", Method: http.MethodPost, Path: Path + "/start", Tags: []string{"crew"},
		Summary: "Start today's trip (driver) after a passed inspection or the school's override. Another trip " +
			"running on the bus → 409 trip_running; send end_running to end it and start this one",
		Errors: errs,
	}, startOp)
	huma.Register(api, huma.Operation{
		OperationID: "crew-trip-end", Method: http.MethodPost, Path: Path + "/end", Tags: []string{"crew"},
		Summary: "End the running trip (driver)",
		Errors:  errs,
	}, endOp)
}

// ── shapes ──

// InspectionItems is the checklist (the demo's seven checks), each "ok" or "fail".
type InspectionItems struct {
	Tyres    string `json:"tyres" enum:"ok,fail"`
	Brakes   string `json:"brakes" enum:"ok,fail"`
	Lights   string `json:"lights" enum:"ok,fail"`
	EmKit    string `json:"emkit" enum:"ok,fail" doc:"emergency kit"`
	Fire     string `json:"fire" enum:"ok,fail" doc:"fire extinguisher"`
	FirstAid string `json:"firstaid" enum:"ok,fail"`
	Other    string `json:"other" enum:"ok,fail"`
}

// Inspection is the driver's checklist for the trip.
type Inspection struct {
	Items InspectionItems `json:"items"`
	Notes string          `json:"notes,omitempty" maxLength:"500" doc:"for the school"`
}

// TripState is the trip as the driver app needs it after an action.
type TripState struct {
	ID           int64      `json:"id"`
	Status       string     `json:"status" enum:"scheduled,started,completed,cancelled"`
	StartedAt    *time.Time `json:"started_at"`
	StartedBy    *string    `json:"started_by" enum:"driver_app,unit,auto,admin"`
	EndedAt      *time.Time `json:"ended_at"`
	EndedBy      *string    `json:"ended_by" enum:"driver_app,unit,auto,admin"`
	InspectionOK *bool      `json:"inspection_ok" doc:"the latest inspection passed; null = none yet"`
	Overridden   bool       `json:"inspection_overridden" doc:"the school allowed the start after a failed inspection"`
}

// StartOptions confirms ending the bus's running trip.
type StartOptions struct {
	EndRunning bool `json:"end_running,omitempty" doc:"end the bus's other running trip (after 409 trip_running)"`
}

type idIn struct {
	ID int64 `path:"id" minimum:"1"`
}

type inspectionIn struct {
	ID   int64 `path:"id" minimum:"1"`
	Body Inspection
}

type startIn struct {
	ID   int64         `path:"id" minimum:"1"`
	Body *StartOptions `required:"false"`
}

type stateOut struct{ Body TripState }

func inspection(ctx context.Context, in *inspectionIn) (*stateOut, error) {
	s, err := inspect(ctx, in.ID, in.Body)
	if err != nil {
		return nil, err
	}
	return &stateOut{Body: *s}, nil
}

func startOp(ctx context.Context, in *startIn) (*stateOut, error) {
	s, err := start(ctx, in.ID, in.Body != nil && in.Body.EndRunning)
	if err != nil {
		return nil, err
	}
	return &stateOut{Body: *s}, nil
}

func endOp(ctx context.Context, in *idIn) (*stateOut, error) {
	s, err := end(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	return &stateOut{Body: *s}, nil
}
