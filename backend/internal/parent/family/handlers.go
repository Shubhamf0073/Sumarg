// Package family serves the parent app's read screens (docs/04 "Parent app", M5.1a): home, child card, trip
// timeline, a boarding's photo and the push history. Every id is checked against the guardian's own active children
// in the same statement that reads it (CLAUDE.md invariant 3): another guardian's or school's id → 404.
package family

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

// Paths (docs/04).
const (
	PathHome          = "/api/parent/home"
	PathChild         = "/api/parent/children/{id}"
	PathChildStops    = "/api/parent/children/{id}/stops"
	PathTrip          = "/api/parent/trips/{id}"
	PathPhoto         = "/api/parent/boardings/{id}/photo"
	PathNotifications = "/api/parent/notifications"
)

// Register adds the parent read operations.
func Register(api huma.API) {
	errs := []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound}
	huma.Register(api, huma.Operation{
		OperationID: "parent-home", Method: http.MethodGet, Path: PathHome, Tags: []string{"parent"},
		Summary: "Home: my children with today's trips, and the unread announcements of the last 30 days — one call",
		Errors:  errs[:2],
	}, home)
	huma.Register(api, huma.Operation{
		OperationID: "parent-child", Method: http.MethodGet, Path: PathChild, Tags: []string{"parent"},
		Summary: "Child card: routes and stops, other guardians (names only), absences ahead, 14 days of boardings",
		Errors:  errs,
	}, child)
	huma.Register(api, huma.Operation{
		OperationID: "parent-child-stops", Method: http.MethodGet, Path: PathChildStops, Tags: []string{"parent"},
		Summary: "Stops my child may ask to change to: active stops on active routes of the child's campus, by route",
		Errors:  errs,
	}, childStops)
	huma.Register(api, huma.Operation{
		OperationID: "parent-trip", Method: http.MethodGet, Path: PathTrip, Tags: []string{"parent"},
		Summary: "Trip timeline: stops passed and my children's board/alight (a trip of the last 14 days)",
		Errors:  errs,
	}, trip)
	huma.Register(api, huma.Operation{
		OperationID: "parent-boarding-photo", Method: http.MethodGet, Path: PathPhoto, Tags: []string{"parent"},
		Summary: "My child's tap photo while it is kept: empty 200 with X-Accel-Redirect (Nginx serves the JPEG)",
		Errors:  errs,
	}, photo)
	huma.Register(api, huma.Operation{
		OperationID: "parent-notifications", Method: http.MethodGet, Path: PathNotifications, Tags: []string{"parent"},
		Summary: "Push history: my pushes of the last 30 days, newest first",
		Errors:  errs[:2],
	}, notifications)
}

// ── shapes ──

// ParentRouteRef names a route.
type ParentRouteRef struct {
	ID   int64  `json:"id"`
	Code string `json:"code"`
	Name string `json:"name"`
}

// ParentStopRef names a stop.
type ParentStopRef struct {
	ID             int64  `json:"id"`
	Name           string `json:"name"`
	PlannedOffsetS int32  `json:"planned_offset_s" doc:"seconds after the route's planned start: the child's stop time"`
}

// ParentTodayTrip is one direction of a child's day.
type ParentTodayTrip struct {
	Direction    string         `json:"direction" enum:"to_school,from_school"`
	Route        ParentRouteRef `json:"route"`
	Stop         *ParentStopRef `json:"stop" doc:"the child's stop on this route; null = none set"`
	TripID       *int64         `json:"trip_id" doc:"today's trip; null = none (holiday, not generated)"`
	Status       string         `json:"status" enum:"scheduled,started,completed,cancelled,none"`
	Stage        string         `json:"stage" enum:"scheduled,in_transit,boarded,completed,absent,cancelled,none" doc:"derived Hero Ride Card stage"`
	PlannedStart string         `json:"planned_start" doc:"HH:MM, IST"`
	StartedAt    *time.Time     `json:"started_at"`
	EndedAt      *time.Time     `json:"ended_at"`
	BoardedAt    *time.Time     `json:"boarded_at" doc:"the child's latest board on this trip"`
	AlightedAt   *time.Time     `json:"alighted_at" doc:"the child's latest alight on this trip"`
	Absent       bool           `json:"absent" doc:"marked absent today for this direction"`
	BusLabel     *string        `json:"bus_label" doc:"assigned bus label from today's trip else the route"`
	BusRegNo     *string        `json:"bus_reg_no" doc:"assigned bus registration number from today's trip else the route"`
	DriverName   *string        `json:"driver_name" doc:"assigned driver display name from today's trip else the route"`
}

// ParentHomeChild is one of my children on the home screen.
type ParentHomeChild struct {
	ID        int64             `json:"id"`
	Name      string            `json:"name"`
	ClassName string            `json:"class_name"`
	Section   string            `json:"section"`
	Trips     []ParentTodayTrip `json:"trips" doc:"to school first; empty = no route"`
}

// ParentAnnouncement is a school notice.
type ParentAnnouncement struct {
	ID        int64     `json:"id"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
}

// ParentHome is the parent app's home screen.
type ParentHome struct {
	Today               string               `json:"today" doc:"YYYY-MM-DD, IST"`
	Language            string               `json:"language" enum:"en,gu,hi" doc:"my app and push language (PATCH /parent/settings)"`
	UnreadNotifications int32                `json:"unread_notifications" doc:"push notifications received in the last 7 days"`
	Children            []ParentHomeChild    `json:"children"`
	Announcements       []ParentAnnouncement `json:"announcements" doc:"the ones I have not read, of the last 30 days, newest first, at most 20"`
}

// ParentChildStop is the child's stop on a route.
type ParentChildStop struct {
	ID             int64   `json:"id"`
	Name           string  `json:"name"`
	Lat            float64 `json:"lat"`
	Lon            float64 `json:"lon"`
	PlannedOffsetS int32   `json:"planned_offset_s" doc:"seconds after the route's start"`
}

// ParentChildRoute is one direction of the child's transport.
type ParentChildRoute struct {
	Direction    string           `json:"direction" enum:"to_school,from_school"`
	Route        ParentRouteRef   `json:"route"`
	PlannedStart string           `json:"planned_start" doc:"HH:MM, IST"`
	Stop         *ParentChildStop `json:"stop"`
}

// ParentGuardianName is another guardian of the child, name only.
type ParentGuardianName struct {
	Name      string `json:"name"`
	Relation  string `json:"relation"`
	IsPrimary bool   `json:"is_primary"`
}

// ParentAbsence is a day the child won't travel.
type ParentAbsence struct {
	ID        int64  `json:"id"`
	OnDate    string `json:"on_date" doc:"YYYY-MM-DD, IST"`
	Direction string `json:"direction" enum:"to_school,from_school,both"`
	Reason    string `json:"reason"`
}

// ParentBoarding is a tap or manual mark of the child.
type ParentBoarding struct {
	ID       int64     `json:"id"`
	TripID   int64     `json:"trip_id"`
	Kind     string    `json:"kind" enum:"board,alight"`
	At       time.Time `json:"at"`
	StopName *string   `json:"stop_name" doc:"null = away from any stop"`
	Method   string    `json:"method" enum:"rfid,manual,door,scan"`
	HasPhoto bool      `json:"has_photo"`
}

// ParentChild is the child card.
type ParentChild struct {
	ID        int64                `json:"id"`
	Name      string               `json:"name"`
	ClassName string               `json:"class_name"`
	Section   string               `json:"section"`
	Routes    []ParentChildRoute   `json:"routes" doc:"to school first"`
	Guardians []ParentGuardianName `json:"guardians" doc:"the child's other guardians"`
	Absences  []ParentAbsence      `json:"absences" doc:"today onwards"`
	Boardings []ParentBoarding     `json:"boardings" doc:"last 14 days, newest first, at most 100"`
}

// ParentTripRoute names the trip's route.
type ParentTripRoute struct {
	ParentRouteRef
	Direction string `json:"direction" enum:"to_school,from_school"`
}

// ParentTripBus names the trip's bus.
type ParentTripBus struct {
	Label string `json:"label"`
	RegNo string `json:"reg_no"`
}

// ParentTripStop is a stop on the timeline.
type ParentTripStop struct {
	ID         int64      `json:"id"`
	Seq        int16      `json:"seq"`
	Name       string     `json:"name"`
	Lat        float64    `json:"lat"`
	Lon        float64    `json:"lon"`
	PlannedAt  time.Time  `json:"planned_at"`
	ArrivedAt  *time.Time `json:"arrived_at"`
	DepartedAt *time.Time `json:"departed_at"`
	Skipped    bool       `json:"skipped"`
}

// ParentTripEvent is one of my child's boardings on the trip.
type ParentTripEvent struct {
	BoardingID int64     `json:"boarding_id"`
	Kind       string    `json:"kind" enum:"board,alight"`
	At         time.Time `json:"at"`
	StopID     *int64    `json:"stop_id"`
	Method     string    `json:"method" enum:"rfid,manual,door,scan"`
	HasPhoto   bool      `json:"has_photo"`
}

// ParentTripChild is one of my children on the trip.
type ParentTripChild struct {
	ID     int64             `json:"id"`
	Name   string            `json:"name"`
	StopID *int64            `json:"stop_id" doc:"the child's stop on this route now; null = not on it any more"`
	Events []ParentTripEvent `json:"events" doc:"in time order"`
}

// ParentTrip is the trip timeline.
type ParentTrip struct {
	ID          int64             `json:"id"`
	ServiceDate string            `json:"service_date" doc:"YYYY-MM-DD, IST"`
	Status      string            `json:"status" enum:"scheduled,started,completed,cancelled"`
	StartedAt   *time.Time        `json:"started_at"`
	EndedAt     *time.Time        `json:"ended_at"`
	Route       ParentTripRoute   `json:"route"`
	Bus         ParentTripBus     `json:"bus"`
	Polyline    *string           `json:"polyline" doc:"the route's encoded polyline; null = not computed"`
	Stops       []ParentTripStop  `json:"stops" doc:"route order"`
	Children    []ParentTripChild `json:"children" doc:"mine only"`
}

// ParentNotification is one push sent to me.
type ParentNotification struct {
	ID    int64          `json:"id"`
	Event string         `json:"event"`
	Title string         `json:"title"`
	Body  string         `json:"body"`
	Data  map[string]any `json:"data" doc:"deep link, e.g. {\"screen\":\"tracking\",\"trip_id\":…}"`
	At    time.Time      `json:"at"`
}

// ── operations ──

type homeOut struct{ Body ParentHome }

func home(ctx context.Context, _ *struct{}) (*homeOut, error) {
	h, err := GetHome(ctx)
	if err != nil {
		return nil, err
	}
	return &homeOut{*h}, nil
}

type idIn struct {
	ID int64 `path:"id" minimum:"1"`
}

type childOut struct{ Body ParentChild }

func child(ctx context.Context, in *idIn) (*childOut, error) {
	c, err := GetChild(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	return &childOut{*c}, nil
}

// ParentStopOption is a stop a parent may ask for.
type ParentStopOption struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// ParentRouteStops is one active route of the child's campus with its active stops in route order.
type ParentRouteStops struct {
	Direction string             `json:"direction" enum:"to_school,from_school"`
	Route     ParentRouteRef     `json:"route"`
	Stops     []ParentStopOption `json:"stops"`
}

type childStopsOut struct {
	Body struct {
		Items []ParentRouteStops `json:"items" doc:"to school first, by route code"`
	}
}

func childStops(ctx context.Context, in *idIn) (*childStopsOut, error) {
	rs, err := ChildStops(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	out := &childStopsOut{}
	out.Body.Items = rs
	return out, nil
}

type tripOut struct{ Body ParentTrip }

func trip(ctx context.Context, in *idIn) (*tripOut, error) {
	t, err := GetTrip(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	return &tripOut{*t}, nil
}

type photoOut struct {
	Status         int
	XAccelRedirect string `header:"X-Accel-Redirect"`
	ContentType    string `header:"Content-Type"`
	CacheControl   string `header:"Cache-Control"`
}

func photo(ctx context.Context, in *idIn) (*photoOut, error) {
	key, ctype, err := PhotoPath(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	return &photoOut{Status: http.StatusOK, XAccelRedirect: filesPrefix + key, ContentType: ctype, CacheControl: "private, no-store"}, nil
}

type listIn struct {
	After int64 `query:"after" minimum:"0" doc:"cursor from the previous page's next"`
	Limit int32 `query:"limit" minimum:"1" maximum:"100" default:"50"`
}

type listOut struct {
	Body struct {
		Items []ParentNotification `json:"items"`
		Next  *int64               `json:"next" doc:"null on the last page"`
	}
}

func notifications(ctx context.Context, in *listIn) (*listOut, error) {
	items, next, err := ListNotifications(ctx, in.After, in.Limit)
	if err != nil {
		return nil, err
	}
	out := &listOut{}
	out.Body.Items, out.Body.Next = items, next
	return out, nil
}
