// Package actions serves the parent app's writes (docs/04 "Parent app", M5.1b): absences with their cutoffs,
// requests to the school, the language setting and announcement reads. The guardian comes from the session; every
// child, absence and announcement id is checked against my own active children (invariant 3): out of scope → 404.
package actions

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

// Paths (docs/04).
const (
	PathAbsences         = "/api/parent/absences"
	PathAbsence          = "/api/parent/absences/{id}"
	PathRequests         = "/api/parent/requests"
	PathSettings         = "/api/parent/settings"
	PathAnnouncementRead = "/api/parent/announcements/{id}/read"
)

// Register adds the parent write operations.
func Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "parent-absence-create", Method: http.MethodPost, Path: PathAbsences, Tags: []string{"parent"},
		Summary: "Mark my child absent for a day (today before the cutoff, up to 30 days ahead); pushes absence_ack " +
			"to the child's guardians",
		DefaultStatus: http.StatusCreated,
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict,
			http.StatusUnprocessableEntity, http.StatusLocked},
	}, createAbsence)
	huma.Register(api, huma.Operation{
		OperationID: "parent-absence-cancel", Method: http.MethodDelete, Path: PathAbsence, Tags: []string{"parent"},
		Summary:       "Cancel my child's absence before its cutoff (the child travels after all)",
		DefaultStatus: http.StatusNoContent,
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict,
			http.StatusLocked},
	}, cancelAbsence)
	huma.Register(api, huma.Operation{
		OperationID: "parent-requests", Method: http.MethodGet, Path: PathRequests, Tags: []string{"parent"},
		Summary: "Requests to the school for my children (any of their guardians) of the last 90 days, newest first",
		Errors:  []int{http.StatusUnauthorized, http.StatusForbidden},
	}, listRequests)
	huma.Register(api, huma.Operation{
		OperationID: "parent-request-create", Method: http.MethodPost, Path: PathRequests, Tags: []string{"parent"},
		Summary:       "Ask the school for a stop change, a pickup person, a contact change or something else",
		DefaultStatus: http.StatusCreated,
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict,
			http.StatusUnprocessableEntity, http.StatusLocked},
	}, createRequest)
	huma.Register(api, huma.Operation{
		OperationID: "parent-settings", Method: http.MethodPatch, Path: PathSettings, Tags: []string{"parent"},
		Summary: "Set my app and push language", DefaultStatus: http.StatusNoContent,
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusUnprocessableEntity, http.StatusLocked},
	}, settings)
	huma.Register(api, huma.Operation{
		OperationID: "parent-announcement-read", Method: http.MethodPost, Path: PathAnnouncementRead,
		Tags: []string{"parent"}, Summary: "Mark one of my announcements read (again: no-op)",
		DefaultStatus: http.StatusNoContent,
		Errors:        []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusLocked},
	}, announcementRead)
}

// ── shapes ──

// ParentAbsenceFields are what a parent sends to mark an absence.
type ParentAbsenceFields struct {
	StudentID int64  `json:"student_id" minimum:"1"`
	Date      string `json:"date" format:"date" doc:"IST date: today (before the cutoff) up to 30 days ahead"`
	Direction string `json:"direction" enum:"to_school,from_school,both" doc:"today: to_school/both until 06:00, from_school until 12:00 IST"`
	Reason    string `json:"reason,omitempty" maxLength:"200"`
}

// ParentMarkedAbsence is a marked absence.
type ParentMarkedAbsence struct {
	ID        int64  `json:"id"`
	StudentID int64  `json:"student_id"`
	OnDate    string `json:"on_date" doc:"YYYY-MM-DD, IST"`
	Direction string `json:"direction" enum:"to_school,from_school,both"`
	Reason    string `json:"reason"`
}

// ParentRequestDetails are a request's fields; each kind takes its own (docs/04).
type ParentRequestDetails struct {
	Direction string `json:"direction,omitempty" enum:"to_school,from_school" doc:"stop_change: required"`
	StopID    *int64 `json:"stop_id,omitempty" minimum:"1" doc:"stop_change: the stop wanted, on the child's campus; or say it in note"`
	Name      string `json:"name,omitempty" maxLength:"80" doc:"pickup_person: required"`
	Mobile    string `json:"mobile,omitempty" pattern:"^[6-9][0-9]{9}$" doc:"pickup_person: required; contact: optional"`
	Relation  string `json:"relation,omitempty" enum:"mother,father,guardian,grandparent,sibling,other" doc:"pickup_person: required"`
	Note      string `json:"note,omitempty" maxLength:"500" doc:"contact, other: required; stop_change: required without stop_id"`
}

// ParentRequestFields are what a parent sends to file a request.
type ParentRequestFields struct {
	StudentID int64                `json:"student_id" minimum:"1"`
	Kind      string               `json:"kind" enum:"stop_change,pickup_person,contact,other"`
	Details   ParentRequestDetails `json:"details"`
}

// ParentRequest is a request to the school for one of my children (sent by me or another of the child's guardians).
type ParentRequest struct {
	ID          int64          `json:"id"`
	StudentID   int64          `json:"student_id"`
	StudentName string         `json:"student_name,omitempty"`
	SentBy      string         `json:"sent_by" doc:"the guardian who sent it, name only"`
	Kind        string         `json:"kind" enum:"stop_change,pickup_person,contact,other"`
	Details     map[string]any `json:"details" doc:"the fields of its kind; stop_change adds stop_name"`
	Status      string         `json:"status" enum:"open,approved,rejected,closed"`
	Response    *string        `json:"response" doc:"the school's answer"`
	CreatedAt   time.Time      `json:"created_at"`
	HandledAt   *time.Time     `json:"handled_at"`
}

// ── operations ──

type absenceIn struct{ Body ParentAbsenceFields }

type absenceOut struct{ Body ParentMarkedAbsence }

func createAbsence(ctx context.Context, in *absenceIn) (*absenceOut, error) {
	a, err := CreateAbsence(ctx, in.Body)
	if err != nil {
		return nil, err
	}
	return &absenceOut{*a}, nil
}

type idIn struct {
	ID int64 `path:"id" minimum:"1"`
}

func cancelAbsence(ctx context.Context, in *idIn) (*struct{}, error) {
	return nil, CancelAbsence(ctx, in.ID)
}

type requestsOut struct {
	Body struct {
		Items []ParentRequest `json:"items" doc:"at most 100"`
	}
}

func listRequests(ctx context.Context, _ *struct{}) (*requestsOut, error) {
	items, err := ListRequests(ctx)
	if err != nil {
		return nil, err
	}
	out := &requestsOut{}
	out.Body.Items = items
	return out, nil
}

type requestIn struct{ Body ParentRequestFields }

type requestOut struct{ Body ParentRequest }

func createRequest(ctx context.Context, in *requestIn) (*requestOut, error) {
	r, err := CreateRequest(ctx, in.Body)
	if err != nil {
		return nil, err
	}
	return &requestOut{*r}, nil
}

type settingsIn struct {
	Body struct {
		Language string `json:"language" enum:"en,gu,hi"`
	}
}

func settings(ctx context.Context, in *settingsIn) (*struct{}, error) {
	return nil, SetLanguage(ctx, in.Body.Language)
}

func announcementRead(ctx context.Context, in *idIn) (*struct{}, error) {
	return nil, MarkAnnouncementRead(ctx, in.ID)
}
