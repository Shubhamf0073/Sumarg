// Package campuses is the school portal's Settings → Campuses (docs/04 "School portal", docs/05 §2).
package campuses

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

// Path is the collection's route; an item is Path + "/{id}".
const Path = "/api/school/campuses"

// Register adds the campus operations.
func Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "campuses-list", Method: http.MethodGet, Path: Path, Tags: []string{"school"},
		Summary: "Campuses of the school (a campus-scoped user gets only their own), paged by id",
		Errors:  []int{http.StatusUnauthorized, http.StatusForbidden},
	}, list)
	huma.Register(api, huma.Operation{
		OperationID: "campuses-get", Method: http.MethodGet, Path: Path + "/{id}", Tags: []string{"school"},
		Summary: "One campus",
		Errors:  []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound},
	}, get)
	huma.Register(api, huma.Operation{
		OperationID: "campuses-create", Method: http.MethodPost, Path: Path, Tags: []string{"school"},
		Summary:       "Add a campus (all-campus owner/admin)",
		DefaultStatus: http.StatusCreated,
		Errors:        []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity},
	}, create)
	huma.Register(api, huma.Operation{
		OperationID: "campuses-update", Method: http.MethodPatch, Path: Path + "/{id}", Tags: []string{"school"},
		Summary: "Edit or deactivate a campus (all-campus owner/admin), conditional on version",
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict,
			http.StatusUnprocessableEntity},
	}, update)
}

// ── shapes ──

// CampusFields are what a school edits.
type CampusFields struct {
	Code      string  `json:"code" pattern:"^[A-Z0-9]{2,8}$" doc:"short code used in the onboarding CSVs"`
	Name      string  `json:"name" minLength:"1" maxLength:"120" pattern:"\\S" doc:"not blank"`
	Address   string  `json:"address" maxLength:"500"`
	Lat       float64 `json:"lat" minimum:"-90" maximum:"90"`
	Lon       float64 `json:"lon" minimum:"-180" maximum:"180"`
	GeofenceM int32   `json:"geofence_m" minimum:"30" maximum:"1000" doc:"arrival radius in metres"`
}

// Campus is a campus as the portal shows it.
type Campus struct {
	ID int64 `json:"id"`
	CampusFields
	IsActive  bool      `json:"is_active"`
	Version   int32     `json:"version" doc:"send it back on PATCH"`
	CreatedAt time.Time `json:"created_at"`
}

type listIn struct {
	After int64 `query:"after" minimum:"0" doc:"cursor from the previous page's next"`
	Limit int32 `query:"limit" minimum:"1" maximum:"200" default:"50"`
}

type listOut struct {
	Body struct {
		Items []Campus `json:"items"`
		Next  *int64   `json:"next" doc:"null on the last page"`
	}
}

type idIn struct {
	ID int64 `path:"id" minimum:"1"`
}

type campusOut struct{ Body Campus }

type createIn struct{ Body CampusFields }

// CampusUpdate replaces every editable field; is_active false deactivates.
type CampusUpdate struct {
	Version int32 `json:"version" minimum:"1"`
	CampusFields
	IsActive bool `json:"is_active"`
}

type updateIn struct {
	ID   int64 `path:"id" minimum:"1"`
	Body CampusUpdate
}

func list(ctx context.Context, in *listIn) (*listOut, error) {
	items, next, err := listCampuses(ctx, in.After, in.Limit)
	if err != nil {
		return nil, err
	}
	out := &listOut{}
	out.Body.Items, out.Body.Next = items, next
	return out, nil
}

func get(ctx context.Context, in *idIn) (*campusOut, error) {
	c, err := getCampus(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	return &campusOut{Body: *c}, nil
}

func create(ctx context.Context, in *createIn) (*campusOut, error) {
	c, err := createCampus(ctx, in.Body)
	if err != nil {
		return nil, err
	}
	return &campusOut{Body: *c}, nil
}

func update(ctx context.Context, in *updateIn) (*campusOut, error) {
	c, err := updateCampus(ctx, in.ID, in.Body)
	if err != nil {
		return nil, err
	}
	return &campusOut{Body: *c}, nil
}
