// Package trips is the school portal's Trips page: one day's trips, a trip's detail, starting or ending a trip for
// the school (M8R.16), cancelling a trip that hasn't started and adding one by hand for a half-day/activity route
// (docs/04 "School portal", docs/05 §1).
package trips

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

// Path is the collection's route; an item is Path + "/{id}".
const Path = "/api/school/trips"

// Register adds the trip operations.
func Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "trips-list", Method: http.MethodGet, Path: Path, Tags: []string{"school"},
		Summary: "One day's trips (default today, IST), optionally one status, paged by id; a campus user gets only " +
			"their campus's",
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusUnprocessableEntity},
	}, list)
	huma.Register(api, huma.Operation{
		OperationID: "trips-get", Method: http.MethodGet, Path: Path + "/{id}", Tags: []string{"school"},
		Summary: "One trip",
		Errors:  []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound},
	}, get)
	huma.Register(api, huma.Operation{
		OperationID: "trips-scans", Method: http.MethodGet, Path: Path + "/{id}/scans", Tags: []string{"school"},
		Summary: "A Rev R trip's cabin scans: a to-school trip's \"arrived with\" list, a from-school trip's " +
			"departure scans, and the route's students",
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound},
	}, scans)
	writeErrs := []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict,
		http.StatusUnprocessableEntity, http.StatusLocked}
	huma.Register(api, huma.Operation{
		OperationID: "trips-create", Method: http.MethodPost, Path: Path, Tags: []string{"school"},
		Summary: "Add a trip by hand (transport), today up to 30 days ahead; a cancelled trip of that route and day " +
			"is brought back (200, restored)",
		DefaultStatus: http.StatusCreated, Errors: writeErrs,
	}, create)
	huma.Register(api, huma.Operation{
		OperationID: "trips-inspection-override", Method: http.MethodPost, Path: Path + "/{id}/inspection-override",
		Tags: []string{"school"},
		Summary: "Let a trip whose inspection failed start (transport), with a reason; conditional on version. " +
			"Resolves the trip's inspection_failed alert",
		Errors: writeErrs,
	}, override)
	huma.Register(api, huma.Operation{
		OperationID: "trips-start", Method: http.MethodPost, Path: Path + "/{id}/start", Tags: []string{"school"},
		Summary: "Start today's scheduled trip now (transport; started_by admin); conditional on version. Another " +
			"trip running on the bus → 409 trip_running unless end_running",
		Errors: writeErrs,
	}, start)
	huma.Register(api, huma.Operation{
		OperationID: "trips-end", Method: http.MethodPost, Path: Path + "/{id}/end", Tags: []string{"school"},
		Summary: "End a running trip now (transport; ended_by admin); conditional on version",
		Errors:  writeErrs,
	}, end)
	huma.Register(api, huma.Operation{
		OperationID: "trips-cancel", Method: http.MethodPost, Path: Path + "/{id}/cancel", Tags: []string{"school"},
		Summary: "Cancel a trip that hasn't started (transport), with a reason; conditional on version",
		Errors:  writeErrs,
	}, cancel)
}

// ── shapes ──

// TripRoute is the trip's route as listed.
type TripRoute struct {
	ID           int64  `json:"id"`
	Code         string `json:"code"`
	Name         string `json:"name"`
	Direction    string `json:"direction" enum:"to_school,from_school"`
	Shift        string `json:"shift" enum:"regular,half_day,activity"`
	PlannedStart string `json:"planned_start" doc:"HH:MM, IST"`
}

// TripVehicle is the bus the trip runs on.
type TripVehicle struct {
	ID    int64  `json:"id"`
	Label string `json:"label"`
	RegNo string `json:"reg_no"`
}

// CrewRef is a driver or attendant on the trip.
type CrewRef struct {
	ID   int64  `json:"id" doc:"crew record id"`
	Name string `json:"name"`
}

// Trip is a trip as the portal shows it (list and detail).
type Trip struct {
	ID           int64       `json:"id"`
	ServiceDate  string      `json:"service_date" format:"date" doc:"IST date"`
	Status       string      `json:"status" enum:"scheduled,started,completed,cancelled"`
	Route        TripRoute   `json:"route"`
	Vehicle      TripVehicle `json:"vehicle"`
	UnitUID      *string     `json:"unit_uid" doc:"the unit installed on the bus when the trip was made; null = none"`
	Driver       *CrewRef    `json:"driver"`
	Attendant    *CrewRef    `json:"attendant"`
	StartedAt    *time.Time  `json:"started_at"`
	StartedBy    *string     `json:"started_by" enum:"driver_app,unit,auto,admin"`
	EndedAt      *time.Time  `json:"ended_at"`
	EndedBy      *string     `json:"ended_by" enum:"driver_app,unit,auto,admin"`
	CancelReason *string     `json:"cancel_reason" doc:"\"holiday\" for a holiday's cancel"`
	InspectionOK *bool       `json:"inspection_ok" doc:"the driver's latest inspection passed; null = none yet"`
	// The school let the trip start after a failed inspection.
	OverrideAt     *time.Time `json:"inspection_override_at" doc:"null = not overridden"`
	OverrideReason *string    `json:"inspection_override_reason"`
	DistanceM      *int32     `json:"distance_m"`
	Version        int32      `json:"version" doc:"send it back on cancel"`
	CreatedAt      time.Time  `json:"created_at"`
}

type listIn struct {
	Date   string `query:"date" doc:"YYYY-MM-DD (IST); empty = today"`
	Status string `query:"status" enum:"scheduled,started,completed,cancelled" doc:"empty = all"`
	After  int64  `query:"after" minimum:"0" doc:"cursor from the previous page's next"`
	Limit  int32  `query:"limit" minimum:"1" maximum:"200" default:"50"`
}

type listOut struct {
	Body struct {
		Items []Trip `json:"items"`
		Next  *int64 `json:"next" doc:"null on the last page"`
	}
}

type idIn struct {
	ID int64 `path:"id" minimum:"1"`
}

type tripOut struct{ Body Trip }

// ScanStudent is a student a cabin scan found.
type ScanStudent struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	OnRoute bool   `json:"on_route" doc:"an active transport student of the trip's route"`
}

// RouteStudent is one of the route's active transport students.
type RouteStudent struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// ScanList is one cabin scan kept with the trip (docs/05 §3, M8R.13).
type ScanList struct {
	Why          string        `json:"why" enum:"arrived,camp,dep" doc:"arrived = the to-school trip's last moving scan; camp = campus boarding; dep = moving off the campus"`
	At           time.Time     `json:"at"`
	Known        bool          `json:"known" doc:"false: only the scan's new cards were known, so it may miss some"`
	Students     []ScanStudent `json:"students"`
	UnknownCards int32         `json:"unknown_cards" doc:"cards found that are no student's"`
}

// TripNotBoardedItem is a student judged not on any bus for this trip (docs/05 §3, M8R.14).
type TripNotBoardedItem struct {
	StudentID        int64      `json:"student_id"`
	StudentName      string     `json:"student_name"`
	At               time.Time  `json:"at"`
	ClearedAt        *time.Time `json:"cleared_at"`
	ClearedVehicleID *int64     `json:"cleared_vehicle_id"`
	ClearedBusLabel  *string    `json:"cleared_bus_label"`
	ClearedTripID    *int64     `json:"cleared_trip_id"`
}

// TripScans is a trip's cabin-scan lists.
type TripScans struct {
	Arrived       *ScanList            `json:"arrived" doc:"to-school trips; null = no scan yet"`
	Departure     []ScanList           `json:"departure" doc:"from-school trips, oldest first"`
	RouteStudents []RouteStudent       `json:"route_students"`
	NotBoarded    []TripNotBoardedItem `json:"not_boarded" doc:"students judged not on any bus for this trip (M8R.14)"`
}

type scansOut struct{ Body TripScans }

// TripAdd is a trip added by hand.
type TripAdd struct {
	RouteID     int64  `json:"route_id" minimum:"1"`
	ServiceDate string `json:"service_date" format:"date" doc:"today up to 30 days ahead (IST)"`
}

type createIn struct{ Body TripAdd }

type createOut struct {
	Status int
	Body   struct {
		Trip     Trip `json:"trip"`
		Restored bool `json:"restored" doc:"the route's cancelled trip that day was brought back (200) instead of a new one (201)"`
	}
}

// TripCancel is the cancel form.
type TripCancel struct {
	Version int32  `json:"version" minimum:"1"`
	Reason  string `json:"reason" minLength:"1" maxLength:"200" pattern:"\\S" doc:"why, shown on the Trips page"`
	// Replaced: a half-day/activity bus takes these children instead, so their parents aren't told "not running".
	Replaced bool `json:"replaced,omitempty" doc:"another bus (half day, activity) replaces it: no trip_cancelled to parents"`
}

// InspectionOverride lets a trip with a failed inspection start.
type InspectionOverride struct {
	Version int32  `json:"version" minimum:"1"`
	Reason  string `json:"reason" minLength:"1" maxLength:"200" pattern:"\\S" doc:"why the bus may run anyway, kept on the trip"`
}

type overrideIn struct {
	ID   int64 `path:"id" minimum:"1"`
	Body InspectionOverride
}

func override(ctx context.Context, in *overrideIn) (*tripOut, error) {
	t, err := overrideInspection(ctx, in.ID, in.Body)
	if err != nil {
		return nil, err
	}
	return &tripOut{Body: *t}, nil
}

// TripStart is the portal's start of a trip.
type TripStart struct {
	Version    int32 `json:"version" minimum:"1"`
	EndRunning bool  `json:"end_running,omitempty" doc:"the user confirmed: complete the bus's running trip first"`
}

type startIn struct {
	ID   int64 `path:"id" minimum:"1"`
	Body TripStart
}

func start(ctx context.Context, in *startIn) (*tripOut, error) {
	t, err := startTrip(ctx, in.ID, in.Body)
	if err != nil {
		return nil, err
	}
	return &tripOut{Body: *t}, nil
}

// TripEnd is the portal's end of a running trip.
type TripEnd struct {
	Version int32 `json:"version" minimum:"1"`
}

type endIn struct {
	ID   int64 `path:"id" minimum:"1"`
	Body TripEnd
}

func end(ctx context.Context, in *endIn) (*tripOut, error) {
	t, err := endTrip(ctx, in.ID, in.Body)
	if err != nil {
		return nil, err
	}
	return &tripOut{Body: *t}, nil
}

type cancelIn struct {
	ID   int64 `path:"id" minimum:"1"`
	Body TripCancel
}

func list(ctx context.Context, in *listIn) (*listOut, error) {
	items, next, err := listTrips(ctx, in.Date, in.Status, in.After, in.Limit)
	if err != nil {
		return nil, err
	}
	out := &listOut{}
	out.Body.Items, out.Body.Next = items, next
	return out, nil
}

func get(ctx context.Context, in *idIn) (*tripOut, error) {
	t, err := getTrip(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	return &tripOut{Body: *t}, nil
}

func scans(ctx context.Context, in *idIn) (*scansOut, error) {
	t, err := tripScans(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	return &scansOut{Body: *t}, nil
}

func create(ctx context.Context, in *createIn) (*createOut, error) {
	t, restored, err := addTrip(ctx, in.Body)
	if err != nil {
		return nil, err
	}
	out := &createOut{Status: http.StatusCreated}
	if restored {
		out.Status = http.StatusOK
	}
	out.Body.Trip, out.Body.Restored = *t, restored
	return out, nil
}

func cancel(ctx context.Context, in *cancelIn) (*tripOut, error) {
	t, err := cancelTrip(ctx, in.ID, in.Body)
	if err != nil {
		return nil, err
	}
	return &tripOut{Body: *t}, nil
}
