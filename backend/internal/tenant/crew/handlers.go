// Package crew is the school portal's Fleet → Crew: driver/attendant compliance records (docs/04 "School portal",
// docs/05 §2).
package crew

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

// Path is the collection's route; an item is Path + "/{id}" (the record's id).
const Path = "/api/school/crew"

// Register adds the crew operations.
func Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "crew-list", Method: http.MethodGet, Path: Path, Tags: []string{"school"},
		Summary: "Drivers and attendants with their compliance records (a campus user gets only their campus's), paged by user id",
		Errors:  []int{http.StatusUnauthorized, http.StatusForbidden},
	}, list)
	huma.Register(api, huma.Operation{
		OperationID: "crew-get", Method: http.MethodGet, Path: Path + "/{id}", Tags: []string{"school"},
		Summary: "One compliance record",
		Errors:  []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound},
	}, get)
	huma.Register(api, huma.Operation{
		OperationID: "crew-create", Method: http.MethodPost, Path: Path, Tags: []string{"school"},
		Summary:       "Add a driver's or attendant's compliance record (transport)",
		DefaultStatus: http.StatusCreated,
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict,
			http.StatusUnprocessableEntity, http.StatusLocked},
	}, create)
	huma.Register(api, huma.Operation{
		OperationID: "crew-update", Method: http.MethodPatch, Path: Path + "/{id}", Tags: []string{"school"},
		Summary: "Edit a compliance record (transport), conditional on version",
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict,
			http.StatusUnprocessableEntity, http.StatusLocked},
	}, update)
}

// ── shapes ──

// CrewRecordFields are what a school edits. Optional strings left out (or blank) are stored as null.
type CrewRecordFields struct {
	LicenceNo        *string `json:"licence_no,omitempty" maxLength:"30" doc:"driving licence; uppercased, spaces/hyphens dropped; required for a driver"`
	LicenceExpiry    *string `json:"licence_expiry,omitempty" format:"date" doc:"required for a driver"`
	BadgeNo          *string `json:"badge_no,omitempty" maxLength:"30"`
	PoliceVerifiedOn *string `json:"police_verified_on,omitempty" format:"date"`
	MedicalCheckedOn *string `json:"medical_checked_on,omitempty" format:"date"`
	Status           string  `json:"status" enum:"active,on_leave,left"`
}

// CrewRecord is a stored compliance record.
type CrewRecord struct {
	ID   int64  `json:"id"`
	Kind string `json:"kind" enum:"driver,attendant" doc:"the user's role"`
	CrewRecordFields
	Version   int32     `json:"version" doc:"send it back on PATCH"`
	CreatedAt time.Time `json:"created_at"`
}

// CrewMember is a driver/attendant user with their record (left out until one is added).
type CrewMember struct {
	UserID     int64       `json:"user_id"`
	CampusID   *int64      `json:"campus_id" doc:"null = all campuses"`
	Name       string      `json:"name"`
	Mobile     string      `json:"mobile"`
	Role       string      `json:"role" enum:"driver,attendant"`
	UserActive bool        `json:"user_active"`
	Record     *CrewRecord `json:"record,omitempty" doc:"left out until one is added"`
}

type listIn struct {
	After int64 `query:"after" minimum:"0" doc:"cursor (a user id) from the previous page's next"`
	Limit int32 `query:"limit" minimum:"1" maximum:"200" default:"50"`
}

type listOut struct {
	Body struct {
		Items []CrewMember `json:"items"`
		Next  *int64       `json:"next" doc:"null on the last page"`
	}
}

type idIn struct {
	ID int64 `path:"id" minimum:"1"`
}

type memberOut struct{ Body CrewMember }

// CrewRecordCreate names the user the record is for.
type CrewRecordCreate struct {
	UserID int64 `json:"user_id" minimum:"1"`
	CrewRecordFields
}

type createIn struct{ Body CrewRecordCreate }

// CrewRecordUpdate replaces every editable field.
type CrewRecordUpdate struct {
	Version int32 `json:"version" minimum:"1"`
	CrewRecordFields
}

type updateIn struct {
	ID   int64 `path:"id" minimum:"1"`
	Body CrewRecordUpdate
}

func list(ctx context.Context, in *listIn) (*listOut, error) {
	items, next, err := listCrew(ctx, in.After, in.Limit)
	if err != nil {
		return nil, err
	}
	out := &listOut{}
	out.Body.Items, out.Body.Next = items, next
	return out, nil
}

func get(ctx context.Context, in *idIn) (*memberOut, error) {
	m, err := getCrew(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	return &memberOut{Body: *m}, nil
}

func create(ctx context.Context, in *createIn) (*memberOut, error) {
	m, err := createCrew(ctx, in.Body)
	if err != nil {
		return nil, err
	}
	return &memberOut{Body: *m}, nil
}

func update(ctx context.Context, in *updateIn) (*memberOut, error) {
	m, err := updateCrew(ctx, in.ID, in.Body)
	if err != nil {
		return nil, err
	}
	return &memberOut{Body: *m}, nil
}
