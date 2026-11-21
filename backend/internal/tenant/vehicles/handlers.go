// Package vehicles is the school portal's Fleet → Vehicles (docs/04 "School portal", docs/05 §2).
package vehicles

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

// Path is the collection's route; an item is Path + "/{id}".
const Path = "/api/school/vehicles"

// Register adds the vehicle operations.
func Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "vehicles-list", Method: http.MethodGet, Path: Path, Tags: []string{"school"},
		Summary: "Vehicles of the school (a campus-scoped user gets only their campus's), paged by id",
		Errors:  []int{http.StatusUnauthorized, http.StatusForbidden},
	}, list)
	huma.Register(api, huma.Operation{
		OperationID: "vehicles-get", Method: http.MethodGet, Path: Path + "/{id}", Tags: []string{"school"},
		Summary: "One vehicle",
		Errors:  []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound},
	}, get)
	huma.Register(api, huma.Operation{
		OperationID: "vehicles-create", Method: http.MethodPost, Path: Path, Tags: []string{"school"},
		Summary:       "Add a vehicle (transport; a campus user on their own campus)",
		DefaultStatus: http.StatusCreated,
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict,
			http.StatusUnprocessableEntity, http.StatusLocked},
	}, create)
	huma.Register(api, huma.Operation{
		OperationID: "vehicles-update", Method: http.MethodPatch, Path: Path + "/{id}", Tags: []string{"school"},
		Summary: "Edit a vehicle (transport), conditional on version",
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict,
			http.StatusUnprocessableEntity, http.StatusLocked},
	}, update)
}

// ── shapes ──

// VehicleFields are what a school edits. Optional strings left out (or blank) are stored as null.
type VehicleFields struct {
	CampusID        int64   `json:"campus_id" minimum:"1"`
	RegNo           string  `json:"reg_no" pattern:"^[A-Z]{2}[0-9]{1,2}[A-Z]{0,3}[0-9]{1,4}$" doc:"e.g. GJ01AB1234, no spaces"`
	Label           string  `json:"label" minLength:"1" maxLength:"60" pattern:"\\S" doc:"\"Bus 12\"; not blank"`
	MakeModel       string  `json:"make_model" maxLength:"120"`
	Seats           int16   `json:"seats" minimum:"4" maximum:"80"`
	Ownership       string  `json:"ownership" enum:"school,contractor"`
	ContractorName  *string `json:"contractor_name,omitempty" maxLength:"120" doc:"required for a contractor's bus"`
	FitnessExpiry   *string `json:"fitness_expiry,omitempty" format:"date"`
	InsuranceExpiry *string `json:"insurance_expiry,omitempty" format:"date"`
	PermitExpiry    *string `json:"permit_expiry,omitempty" format:"date"`
	PucExpiry       *string `json:"puc_expiry,omitempty" format:"date"`
	VltdVendor      *string `json:"vltd_vendor,omitempty" maxLength:"120" doc:"the bus's AIS-140 tracker, if known"`
	Status          string  `json:"status" enum:"active,off_road,retired"`
}

// Vehicle is a vehicle as the portal shows it.
type Vehicle struct {
	ID int64 `json:"id"`
	VehicleFields
	Version   int32     `json:"version" doc:"send it back on PATCH"`
	CreatedAt time.Time `json:"created_at"`
}

type listIn struct {
	After int64 `query:"after" minimum:"0" doc:"cursor from the previous page's next"`
	Limit int32 `query:"limit" minimum:"1" maximum:"200" default:"50"`
}

type listOut struct {
	Body struct {
		Items []Vehicle `json:"items"`
		Next  *int64    `json:"next" doc:"null on the last page"`
	}
}

type idIn struct {
	ID int64 `path:"id" minimum:"1"`
}

type vehicleOut struct{ Body Vehicle }

type createIn struct{ Body VehicleFields }

// VehicleUpdate replaces every editable field.
type VehicleUpdate struct {
	Version int32 `json:"version" minimum:"1"`
	VehicleFields
}

type updateIn struct {
	ID   int64 `path:"id" minimum:"1"`
	Body VehicleUpdate
}

func list(ctx context.Context, in *listIn) (*listOut, error) {
	items, next, err := listVehicles(ctx, in.After, in.Limit)
	if err != nil {
		return nil, err
	}
	out := &listOut{}
	out.Body.Items, out.Body.Next = items, next
	return out, nil
}

func get(ctx context.Context, in *idIn) (*vehicleOut, error) {
	v, err := getVehicle(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	return &vehicleOut{Body: *v}, nil
}

func create(ctx context.Context, in *createIn) (*vehicleOut, error) {
	v, err := createVehicle(ctx, in.Body)
	if err != nil {
		return nil, err
	}
	return &vehicleOut{Body: *v}, nil
}

func update(ctx context.Context, in *updateIn) (*vehicleOut, error) {
	v, err := updateVehicle(ctx, in.ID, in.Body)
	if err != nil {
		return nil, err
	}
	return &vehicleOut{Body: *v}, nil
}
