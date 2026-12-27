// Package students is the school portal's Students screen and stop assignment (docs/04 "School portal",
// docs/05 §2, docs/07 §3).
package students

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

// Path is the collection's route; an item is Path + "/{id}".
const Path = "/api/school/students"

// Register adds the student operations.
func Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "students-list", Method: http.MethodGet, Path: Path, Tags: []string{"school"},
		Summary: "Students of the school (a campus-scoped user gets only their campus's), paged by id",
		Errors:  []int{http.StatusUnauthorized, http.StatusForbidden},
	}, list)
	huma.Register(api, huma.Operation{
		OperationID: "students-get", Method: http.MethodGet, Path: Path + "/{id}", Tags: []string{"school"},
		Summary: "One student",
		Errors:  []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound},
	}, get)
	huma.Register(api, huma.Operation{
		OperationID: "students-create", Method: http.MethodPost, Path: Path, Tags: []string{"school"},
		Summary:       "Add a student with their stops (transport; a campus user on their own campus)",
		DefaultStatus: http.StatusCreated,
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict,
			http.StatusUnprocessableEntity, http.StatusLocked},
	}, create)
	huma.Register(api, huma.Operation{
		OperationID: "students-update", Method: http.MethodPatch, Path: Path + "/{id}", Tags: []string{"school"},
		Summary: "Edit a student and their stops (transport), conditional on version",
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict,
			http.StatusUnprocessableEntity, http.StatusLocked},
	}, update)
	huma.Register(api, huma.Operation{
		OperationID: "students-card-issue", Method: http.MethodPost, Path: Path + "/{id}/card", Tags: []string{"school"},
		Summary: "Issue an RFID card to an active student (transport); replaces their current card, the same uid again is a no-op",
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict,
			http.StatusUnprocessableEntity, http.StatusLocked},
	}, cardIssue)
	huma.Register(api, huma.Operation{
		OperationID: "students-card-revoke", Method: http.MethodDelete, Path: Path + "/{id}/card", Tags: []string{"school"},
		Summary:       "Revoke the student's current RFID card with a reason (transport)",
		DefaultStatus: http.StatusNoContent,
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound,
			http.StatusUnprocessableEntity, http.StatusLocked},
	}, cardRevoke)
}

// ── shapes ──

// StudentFields are what a school edits. Each direction's route and stop come together or not at all.
type StudentFields struct {
	CampusID         int64   `json:"campus_id" minimum:"1"`
	AdmissionNo      string  `json:"admission_no" minLength:"1" maxLength:"20" pattern:"^[A-Za-z0-9/-]+$" doc:"stored uppercased"`
	Name             string  `json:"name" minLength:"1" maxLength:"120" pattern:"\\S"`
	ClassName        string  `json:"class_name" minLength:"1" maxLength:"30" pattern:"\\S" doc:"\"Grade 5\""`
	Section          string  `json:"section" maxLength:"10"`
	Transport        bool    `json:"transport" doc:"uses school transport (billed); false drops both stops"`
	ToRouteID        *int64  `json:"to_route_id,omitempty" minimum:"1" doc:"morning (to_school) route"`
	ToStopID         *int64  `json:"to_stop_id,omitempty" minimum:"1" doc:"pick-up stop on to_route_id"`
	FromRouteID      *int64  `json:"from_route_id,omitempty" minimum:"1" doc:"afternoon (from_school) route"`
	FromStopID       *int64  `json:"from_stop_id,omitempty" minimum:"1" doc:"drop stop on from_route_id"`
	SpecialNeedsNote *string `json:"special_needs_note,omitempty" maxLength:"300" doc:"shown to the crew of the child's trips only"`
	Status           string  `json:"status" enum:"active,left"`
	LeftOn           *string `json:"left_on,omitempty" format:"date" doc:"a left student's last day (IST); default today, at most today"`
	Mobile           *string `json:"mobile,omitempty" pattern:"^[6-9][0-9]{9}$" doc:"10-digit Indian mobile for student app OTP login (M8R.33)"`
	AppAccess        bool    `json:"app_access,omitempty" doc:"allow this student to sign in to the student app (requires mobile)"`
	Language         string  `json:"language,omitempty" enum:"en,gu,hi" default:"en" doc:"student app and push language"`
}

// Student is a student as the portal shows it.
type Student struct {
	ID int64 `json:"id"`
	StudentFields
	Version   int32     `json:"version" doc:"send it back on PATCH"`
	CreatedAt time.Time `json:"created_at"`
	Card      *Card     `json:"card,omitempty" doc:"current RFID card; only on get and update, absent when none"`
}

type listIn struct {
	After   int64  `query:"after" minimum:"0" doc:"cursor from the previous page's next"`
	Limit   int32  `query:"limit" minimum:"1" maximum:"200" default:"50"`
	Q       string `query:"q" maxLength:"60" doc:"name contains, or admission no starts with"`
	RouteID int64  `query:"route_id" minimum:"0" doc:"students on this route, either direction"`
	Status  string `query:"status" pattern:"^(active|left)?$" doc:"active or left; omit for both"`
}

type listOut struct {
	Body struct {
		Items []Student `json:"items"`
		Next  *int64    `json:"next" doc:"null on the last page"`
	}
}

type idIn struct {
	ID int64 `path:"id" minimum:"1"`
}

type studentOut struct{ Body Student }

type createIn struct{ Body StudentFields }

// StudentUpdate replaces every editable field.
type StudentUpdate struct {
	Version int32 `json:"version" minimum:"1"`
	StudentFields
}

type updateIn struct {
	ID   int64 `path:"id" minimum:"1"`
	Body StudentUpdate
}

func list(ctx context.Context, in *listIn) (*listOut, error) {
	items, next, err := listStudents(ctx, *in)
	if err != nil {
		return nil, err
	}
	out := &listOut{}
	out.Body.Items, out.Body.Next = items, next
	return out, nil
}

func get(ctx context.Context, in *idIn) (*studentOut, error) {
	s, err := getStudent(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	return &studentOut{Body: *s}, nil
}

func create(ctx context.Context, in *createIn) (*studentOut, error) {
	s, err := createStudent(ctx, in.Body)
	if err != nil {
		return nil, err
	}
	return &studentOut{Body: *s}, nil
}

func update(ctx context.Context, in *updateIn) (*studentOut, error) {
	s, err := updateStudent(ctx, in.ID, in.Body)
	if err != nil {
		return nil, err
	}
	return &studentOut{Body: *s}, nil
}

type cardIssueIn struct {
	ID   int64 `path:"id" minimum:"1"`
	Body struct {
		UID string `json:"uid" minLength:"1" maxLength:"64" doc:"as the desk reader typed it or a person entered it: hex; spaces, ':' and '-' are dropped"`
	}
}

type cardOut struct{ Body Card }

type cardRevokeIn struct {
	ID   int64 `path:"id" minimum:"1"`
	Body struct {
		Reason string `json:"reason" minLength:"1" maxLength:"120" pattern:"\\S" doc:"lost, damaged, returned…"`
	}
}

func cardIssue(ctx context.Context, in *cardIssueIn) (*cardOut, error) {
	c, err := issueCard(ctx, in.ID, in.Body.UID)
	if err != nil {
		return nil, err
	}
	return &cardOut{Body: *c}, nil
}

func cardRevoke(ctx context.Context, in *cardRevokeIn) (*struct{}, error) {
	if err := revokeCard(ctx, in.ID, in.Body.Reason); err != nil {
		return nil, err
	}
	return &struct{}{}, nil
}
