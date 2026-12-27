// Package student serves the 4th mobile role's self-only endpoints (/api/student/*, M8R.33, docs/02 A40).
// Every operation runs in db.InTenant / InTenantReadOnly on sf_app, requires client == "student_app", and returns
// 404 not_found (never 403) for any out-of-scope id or disabled feature switch.
package student

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
)

// Paths (docs/04 /api/student/*).
const (
	PathMe               = "/api/student/me"
	PathHome             = "/api/student/home"
	PathTrip             = "/api/student/trips/{id}"
	PathAbsences         = "/api/student/absences"
	PathAbsence          = "/api/student/absences/{id}"
	PathAnnouncementRead = "/api/student/announcements/{id}/read"
	PathNotifications    = "/api/student/notifications"
)

// Register adds the student mobile operations (live tracking is registered by internal/tenant/live).
func Register(api huma.API) {
	readErrs := []int{http.StatusUnauthorized, http.StatusForbidden}
	itemErrs := []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound}
	huma.Register(api, huma.Operation{
		OperationID: "student-me", Method: http.MethodGet, Path: PathMe, Tags: []string{"student"},
		Summary: "Signed-in student identity, school metadata, and active feature toggles",
		Errors:  readErrs,
	}, me)
	huma.Register(api, huma.Operation{
		OperationID: "student-home", Method: http.MethodGet, Path: PathHome, Tags: []string{"student"},
		Summary: "Home + Digital Bus Pass metadata, today's trips, and unread announcements (<= 3 SQL queries)",
		Errors:  readErrs,
	}, home)
	huma.Register(api, huma.Operation{
		OperationID: "student-trip", Method: http.MethodGet, Path: PathTrip, Tags: []string{"student"},
		Summary: "Timeline of a trip (last 14 days) on one of this student's own routes, with own boardings only",
		Errors:  itemErrs,
	}, trip)
	huma.Register(api, huma.Operation{
		OperationID: "student-absences", Method: http.MethodGet, Path: PathAbsences, Tags: []string{"student"},
		Summary: "Own standing absences from today (IST) onwards",
		Errors:  readErrs,
	}, listAbsences)
	huma.Register(api, huma.Operation{
		OperationID: "student-absence-create", Method: http.MethodPost, Path: PathAbsences, Tags: []string{"student"},
		Summary:       "Mark self absent when student_self_absence is enabled; atomically notifies active linked guardians",
		DefaultStatus: http.StatusCreated,
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict,
			http.StatusUnprocessableEntity, http.StatusLocked},
	}, createAbsence)
	huma.Register(api, huma.Operation{
		OperationID: "student-absence-cancel", Method: http.MethodDelete, Path: PathAbsence, Tags: []string{"student"},
		Summary:       "Cancel own student-marked absence before cutoff (parent-marked → 409)",
		DefaultStatus: http.StatusNoContent,
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict,
			http.StatusLocked},
	}, cancelAbsence)
	huma.Register(api, huma.Operation{
		OperationID: "student-announcement-read", Method: http.MethodPost, Path: PathAnnouncementRead,
		Tags: []string{"student"}, Summary: "Mark an in-scope announcement read (again: no-op)",
		DefaultStatus: http.StatusNoContent,
		Errors:        []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusLocked},
	}, announcementRead)
	huma.Register(api, huma.Operation{
		OperationID: "student-notifications", Method: http.MethodGet, Path: PathNotifications, Tags: []string{"student"},
		Summary: "Own push notifications of the last 30 days, newest first, paged by id",
		Errors:  readErrs,
	}, notifications)
}

// ── shapes ──

type StudentProfile struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	FirstName   string    `json:"first_name"`
	AdmissionNo string    `json:"admission_no"`
	ClassName   string    `json:"class_name"`
	Section     string    `json:"section"`
	CampusID    int64     `json:"campus_id"`
	CampusName  string    `json:"campus_name"`
	CardLast4   *string   `json:"card_last4,omitempty" doc:"last 4 hex chars of active RFID/UHF card if any"`
	Transport   bool      `json:"transport"`
	ServerTime  time.Time `json:"server_time"`
}

type StudentRouteRef struct {
	ID   int64  `json:"id"`
	Code string `json:"code"`
	Name string `json:"name"`
}

type StudentStopRef struct {
	ID             int64  `json:"id"`
	Name           string `json:"name,omitempty" doc:"omitted when live_location is off (M8R.11a)"`
	PlannedOffsetS int32  `json:"planned_offset_s"`
}

type StudentTodayTrip struct {
	Direction    string          `json:"direction" enum:"to_school,from_school"`
	Route        StudentRouteRef `json:"route"`
	Stop         *StudentStopRef `json:"stop"`
	TripID       *int64          `json:"trip_id"`
	Status       string          `json:"status" enum:"scheduled,started,completed,cancelled,none"`
	Stage        string          `json:"stage" enum:"scheduled,in_transit,boarded,completed,absent,cancelled,none" doc:"derived Hero Ride Card stage"`
	PlannedStart string          `json:"planned_start" doc:"HH:MM, IST"`
	StartedAt    *time.Time      `json:"started_at"`
	EndedAt      *time.Time      `json:"ended_at"`
	BoardedAt    *time.Time      `json:"boarded_at"`
	AlightedAt   *time.Time      `json:"alighted_at"`
	Absent       bool            `json:"absent"`
	BusLabel     *string         `json:"bus_label" doc:"assigned bus label from today's trip else the route"`
	BusRegNo     *string         `json:"bus_reg_no" doc:"assigned bus registration number from today's trip else the route"`
	DriverName   *string         `json:"driver_name" doc:"assigned driver display name from today's trip else the route"`
}

type StudentAnnouncement struct {
	ID        int64     `json:"id"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
}

type StudentHome struct {
	Today               string                `json:"today" doc:"YYYY-MM-DD, IST"`
	Language            string                `json:"language" enum:"en,gu,hi"`
	SelfAbsenceEnabled  bool                  `json:"self_absence_enabled"`
	UnreadNotifications int32                 `json:"unread_notifications" doc:"push notifications received in the last 7 days"`
	Student             StudentProfile        `json:"student"`
	Trips               []StudentTodayTrip    `json:"trips"`
	Announcements       []StudentAnnouncement `json:"announcements"`
}

type StudentTripRoute struct {
	StudentRouteRef
	Direction string `json:"direction" enum:"to_school,from_school"`
}

type StudentTripBus struct {
	Label string `json:"label"`
	RegNo string `json:"reg_no"`
}

type StudentTripStop struct {
	ID         int64      `json:"id"`
	Seq        int16      `json:"seq"`
	Name       string     `json:"name,omitempty" doc:"omitted when live_location is off (M8R.11a)"`
	Lat        *float64   `json:"lat,omitempty" doc:"omitted when live_location is off"`
	Lon        *float64   `json:"lon,omitempty" doc:"omitted when live_location is off"`
	PlannedAt  time.Time  `json:"planned_at"`
	ArrivedAt  *time.Time `json:"arrived_at"`
	DepartedAt *time.Time `json:"departed_at"`
	Skipped    bool       `json:"skipped"`
}

type StudentTripBoarding struct {
	BoardingID int64     `json:"boarding_id"`
	Kind       string    `json:"kind" enum:"board,alight"`
	At         time.Time `json:"at"`
	StopID     *int64    `json:"stop_id"`
	Method     string    `json:"method" enum:"rfid,manual,door,scan"`
}

type StudentTrip struct {
	ID          int64                 `json:"id"`
	ServiceDate string                `json:"service_date"`
	Status      string                `json:"status" enum:"scheduled,started,completed,cancelled"`
	StartedAt   *time.Time            `json:"started_at"`
	EndedAt     *time.Time            `json:"ended_at"`
	Route       StudentTripRoute      `json:"route"`
	Bus         StudentTripBus        `json:"bus"`
	Polyline    *string               `json:"polyline,omitempty" doc:"omitted when live_location is off"`
	Stops       []StudentTripStop     `json:"stops"`
	Boardings   []StudentTripBoarding `json:"boardings" doc:"own boardings only"`
}

type StudentAbsenceFields struct {
	Date      string `json:"date" format:"date" doc:"IST date: today (before cutoff) up to 30 days ahead"`
	Direction string `json:"direction" enum:"to_school,from_school,both"`
	Reason    string `json:"reason,omitempty" maxLength:"200"`
}

type StudentAbsence struct {
	ID        int64     `json:"id"`
	OnDate    string    `json:"on_date"`
	Direction string    `json:"direction" enum:"to_school,from_school,both"`
	Reason    string    `json:"reason"`
	ByStudent bool      `json:"by_student"`
	CreatedAt time.Time `json:"created_at"`
}

type StudentNotification struct {
	ID    int64          `json:"id"`
	Event string         `json:"event"`
	Title string         `json:"title"`
	Body  string         `json:"body"`
	Data  map[string]any `json:"data"`
	At    time.Time      `json:"at"`
}

// ── handlers ──

type meOut struct{ Body auth.MeBody }

func me(ctx context.Context, _ *struct{}) (*meOut, error) {
	b, err := GetMe(ctx)
	if err != nil {
		return nil, err
	}
	return &meOut{Body: *b}, nil
}

type homeOut struct{ Body StudentHome }

func home(ctx context.Context, _ *struct{}) (*homeOut, error) {
	h, err := GetHome(ctx)
	if err != nil {
		return nil, err
	}
	return &homeOut{Body: *h}, nil
}

type idIn struct {
	ID int64 `path:"id" minimum:"1"`
}

type tripOut struct{ Body StudentTrip }

func trip(ctx context.Context, in *idIn) (*tripOut, error) {
	t, err := GetTrip(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	return &tripOut{Body: *t}, nil
}

type absencesOut struct {
	Body struct {
		Items []StudentAbsence `json:"items"`
	}
}

func listAbsences(ctx context.Context, _ *struct{}) (*absencesOut, error) {
	items, err := ListAbsences(ctx)
	if err != nil {
		return nil, err
	}
	out := &absencesOut{}
	out.Body.Items = items
	return out, nil
}

type absenceIn struct{ Body StudentAbsenceFields }

type absenceOut struct{ Body StudentAbsence }

func createAbsence(ctx context.Context, in *absenceIn) (*absenceOut, error) {
	a, err := CreateAbsence(ctx, in.Body)
	if err != nil {
		return nil, err
	}
	return &absenceOut{Body: *a}, nil
}

func cancelAbsence(ctx context.Context, in *idIn) (*struct{}, error) {
	return nil, CancelAbsence(ctx, in.ID)
}

func announcementRead(ctx context.Context, in *idIn) (*struct{}, error) {
	return nil, MarkAnnouncementRead(ctx, in.ID)
}

type listIn struct {
	After int64 `query:"after" minimum:"0"`
	Limit int32 `query:"limit" minimum:"1" maximum:"100" default:"50"`
}

type listOut struct {
	Body struct {
		Items []StudentNotification `json:"items"`
		Next  *int64                `json:"next"`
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
