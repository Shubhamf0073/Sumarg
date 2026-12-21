// Package today is the driver app's home (docs/04 "Driver / attendant app"): my trips today (or still running) as
// driver or attendant, each with its stops in route order and the students to pick up or drop at each — first names
// only, absences, special-needs notes and where each child is now on the trip.
package today

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

// Path is the driver app's today list.
const Path = "/api/crew/today"

// Register adds the crew's today operation.
func Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "crew-today", Method: http.MethodGet, Path: Path, Tags: []string{"crew"},
		Summary: "Today (driver or attendant): my trips dated today or still running, with stops and students " +
			"per stop — one call",
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden},
	}, todayOp)
}

// CrewRoute is the trip's route.
type CrewRoute struct {
	ID        int64  `json:"id"`
	Code      string `json:"code"`
	Name      string `json:"name"`
	Direction string `json:"direction" enum:"to_school,from_school"`
}

// CrewLast is the student's latest boarding on the trip (not voided).
type CrewLast struct {
	Kind   string    `json:"kind" enum:"board,alight"`
	At     time.Time `json:"at"`
	Method string    `json:"method" enum:"rfid,manual,door,scan"`
}

// CrewStudent is a child on the trip's roster.
type CrewStudent struct {
	ID           int64     `json:"id"`
	FirstName    string    `json:"first_name"`
	ClassName    string    `json:"class_name"`
	Section      string    `json:"section"`
	SpecialNeeds *string   `json:"special_needs_note,omitempty" doc:"for the crew only"`
	HasPhoto     bool      `json:"has_photo"`
	Absent       bool      `json:"absent" doc:"a parent said not travelling on this trip's day and direction"`
	Last         *CrewLast `json:"last,omitempty" doc:"where the child is on this trip; none = not marked yet"`
}

// CrewStop is a stop of the route with its students.
type CrewStop struct {
	ID             int64         `json:"id"`
	Seq            int16         `json:"seq"`
	Name           string        `json:"name"`
	Lat            float64       `json:"lat"`
	Lon            float64       `json:"lon"`
	PlannedOffsetS int32         `json:"planned_offset_s" doc:"seconds after the route's planned start"`
	Students       []CrewStudent `json:"students"`
}

// CrewTrip is one of my trips.
type CrewTrip struct {
	ID           int64         `json:"id"`
	Status       string        `json:"status" enum:"scheduled,started,completed,cancelled"`
	ServiceDate  string        `json:"service_date" format:"date"`
	PlannedStart string        `json:"planned_start" doc:"HH:MM IST"`
	Role         string        `json:"role" enum:"driver,attendant"`
	Route        CrewRoute     `json:"route"`
	Bus          string        `json:"bus"`
	InspectionOK *bool         `json:"inspection_ok" doc:"the latest inspection passed; null = none yet"`
	Overridden   bool          `json:"inspection_overridden"`
	StartedAt    *time.Time    `json:"started_at"`
	EndedAt      *time.Time    `json:"ended_at"`
	CancelReason *string       `json:"cancel_reason,omitempty"`
	Stops        []CrewStop    `json:"stops"`
	OffStop      []CrewStudent `json:"off_stop" doc:"students on the roster with no active stop of this route"`
}

// CrewToday is the driver app's home.
type CrewToday struct {
	Trips []CrewTrip `json:"trips"`
}

type todayOut struct{ Body CrewToday }

func todayOp(ctx context.Context, _ *struct{}) (*todayOut, error) {
	t, err := list(ctx)
	if err != nil {
		return nil, err
	}
	return &todayOut{Body: *t}, nil
}
