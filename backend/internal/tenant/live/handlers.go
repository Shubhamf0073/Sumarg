// Package live serves the live endpoints (docs/04): the portal's live board, the parent app's tracking screen and
// the crew app's trip live view. Positions come from the api's in-memory map (internal/shared/live), fed by NOTIFY
// sf_live; each request runs one scoping query in its tenant transaction (plus, once per school after the api's
// LISTEN (re)started, the school's vehicle_live rows to warm the map); the parent and crew views add one query for the
// trip's stops (next_stop, eta_my_stop: internal/shared/eta, M4.2b).
package live

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

// Paths (docs/04).
const (
	PathBoard   = "/api/school/live"
	PathParent  = "/api/parent/live/{route_id}"
	PathCrew    = "/api/crew/trips/{id}/live"
	PathStudent = "/api/student/live/{route_id}"
)

// Register adds the live operations.
func Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "live-board", Method: http.MethodGet, Path: PathBoard, Tags: []string{"school"},
		Summary: "Live board (live): every bus in the user's scope that isn't retired, with its running trip and " +
			"latest position; polled every 10 s",
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden},
	}, board)
	huma.Register(api, huma.Operation{
		OperationID: "live-parent", Method: http.MethodGet, Path: PathParent, Tags: []string{"parent"},
		Summary: "Tracking: the bus of a route carrying one of my children, only while its trip runs (else 409 " +
			"no_trip); polled every 10 s",
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict},
	}, parent)
	huma.Register(api, huma.Operation{
		OperationID: "live-student", Method: http.MethodGet, Path: PathStudent, Tags: []string{"student"},
		Summary: "Student tracking: own route's bus while live_location is on and a trip is running (else 404); polled every 10 s",
		Errors:  []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound},
	}, student)
	huma.Register(api, huma.Operation{
		OperationID: "live-crew", Method: http.MethodGet, Path: PathCrew, Tags: []string{"crew"},
		Summary: "Own trip's bus position while it runs (else 409 no_trip); polled every 10 s",
		Errors:  []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict},
	}, crew)
}

// ── shapes ──

// Position is a bus's latest fix.
type Position struct {
	At       time.Time `json:"at" doc:"time of the fix"`
	Lat      float64   `json:"lat"`
	Lon      float64   `json:"lon"`
	SpeedKmh *float64  `json:"speed_kmh"`
	Heading  *int      `json:"heading" doc:"degrees, 0 = north"`
}

// Bus names the vehicle.
type Bus struct {
	ID    int64  `json:"id"`
	Label string `json:"label"`
	RegNo string `json:"reg_no"`
}

// BoardRoute is the route a bus is running.
type BoardRoute struct {
	ID        int64  `json:"id"`
	Code      string `json:"code"`
	Name      string `json:"name"`
	Direction string `json:"direction" enum:"to_school,from_school"`
}

// BoardTrip is a bus's running trip.
type BoardTrip struct {
	ID        int64      `json:"id"`
	StartedAt *time.Time `json:"started_at"`
	Route     BoardRoute `json:"route"`
}

// BoardBus is one row of the live board.
type BoardBus struct {
	Bus      Bus        `json:"bus"`
	CampusID int64      `json:"campus_id"`
	Status   string     `json:"status" enum:"active,off_road"`
	Trip     *BoardTrip `json:"trip" doc:"the running trip; null = none"`
	Online   bool       `json:"online" doc:"the bus's unit is connected"`
	Position *Position  `json:"position" doc:"null = no fix yet"`
}

// Board is the live board.
type Board struct {
	Items   []BoardBus `json:"items" doc:"by label; at most 500"`
	MapsKey string     `json:"maps_key" doc:"referrer-restricted browser key; empty = no map here"`
}

// StopRef names a stop.
type StopRef struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// TripLive is a running trip's bus for the parent and crew apps.
type TripLive struct {
	TripID   int64     `json:"trip_id"`
	Bus      Bus       `json:"bus"`
	Online   bool      `json:"online" doc:"the bus's unit is connected"`
	Position *Position `json:"position" doc:"latest fix since the trip started; null = none yet"`
	NextStop *StopRef  `json:"next_stop" doc:"the stop the bus is at or heading to; null = every stop is behind it"`
}

// ParentLive is the tracking screen.
type ParentLive struct {
	TripLive
	EtaMyStop *time.Time `json:"eta_my_stop" doc:"expected arrival at my child's stop on this route (the earliest, for several children); null = behind the bus"`
}

// ── operations ──

// noStore: live answers are never cached (docs/04 "Live").
const noStore = "no-store"

type boardOut struct {
	CacheControl string `header:"Cache-Control"`
	Body         Board
}

func board(ctx context.Context, _ *struct{}) (*boardOut, error) {
	b, err := GetBoard(ctx)
	if err != nil {
		return nil, err
	}
	return &boardOut{noStore, *b}, nil
}

type parentIn struct {
	RouteID int64 `path:"route_id" minimum:"1"`
}

type parentOut struct {
	CacheControl string `header:"Cache-Control"`
	Body         ParentLive
}

func parent(ctx context.Context, in *parentIn) (*parentOut, error) {
	l, err := ForParent(ctx, in.RouteID)
	if err != nil {
		return nil, err
	}
	return &parentOut{noStore, *l}, nil
}

func student(ctx context.Context, in *parentIn) (*parentOut, error) {
	l, err := ForStudent(ctx, in.RouteID)
	if err != nil {
		return nil, err
	}
	return &parentOut{noStore, *l}, nil
}

type crewIn struct {
	ID int64 `path:"id" minimum:"1"`
}

type crewOut struct {
	CacheControl string `header:"Cache-Control"`
	Body         TripLive
}

func crew(ctx context.Context, in *crewIn) (*crewOut, error) {
	l, err := ForCrew(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	return &crewOut{noStore, *l}, nil
}
