// Package routes is the school portal's Routes + stops editor (docs/04 "School portal", docs/05 §14).
package routes

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

// Path is the collection's route; an item is Path + "/{id}", its stops Path + "/{id}/stops".
const Path = "/api/school/routes"

// MaxStops per route in Phase 1 (docs/05 §14).
const MaxStops = 25

// Register adds the route operations.
func Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "routes-list", Method: http.MethodGet, Path: Path, Tags: []string{"school"},
		Summary: "Routes of the school (a campus-scoped user gets only their campus's), paged by id",
		Errors:  []int{http.StatusUnauthorized, http.StatusForbidden},
	}, list)
	huma.Register(api, huma.Operation{
		OperationID: "routes-get", Method: http.MethodGet, Path: Path + "/{id}", Tags: []string{"school"},
		Summary: "One route",
		Errors:  []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound},
	}, get)
	writeErrs := []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict,
		http.StatusUnprocessableEntity, http.StatusLocked}
	huma.Register(api, huma.Operation{
		OperationID: "routes-create", Method: http.MethodPost, Path: Path, Tags: []string{"school"},
		Summary:       "Add a route (transport; a campus user on their own campus)",
		DefaultStatus: http.StatusCreated, Errors: writeErrs,
	}, create)
	huma.Register(api, huma.Operation{
		OperationID: "routes-update", Method: http.MethodPatch, Path: Path + "/{id}", Tags: []string{"school"},
		Summary: "Edit a route (transport), conditional on version", Errors: writeErrs,
	}, update)
	huma.Register(api, huma.Operation{
		OperationID: "routes-stops-get", Method: http.MethodGet, Path: Path + "/{id}/stops", Tags: []string{"school"},
		Summary: "The route's stops editor: active stops in order, stored path, campus, maps browser key",
		Errors:  []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound},
	}, getStops)
	huma.Register(api, huma.Operation{
		OperationID: "routes-stops-put", Method: http.MethodPut, Path: Path + "/{id}/stops", Tags: []string{"school"},
		Summary: "Replace the route's stops; when their positions change, Google Routes is called once for the path " +
			"and planned offsets",
		Errors: writeErrs,
	}, putStops)
}

// ── shapes ──

// RouteFields are what a school edits. Ids left out are stored as null (not assigned).
type RouteFields struct {
	CampusID        int64  `json:"campus_id" minimum:"1"`
	Code            string `json:"code" pattern:"^[A-Z0-9-]{2,12}$" doc:"e.g. R-01"`
	Name            string `json:"name" minLength:"1" maxLength:"80" pattern:"\\S" doc:"not blank"`
	Direction       string `json:"direction" enum:"to_school,from_school"`
	Shift           string `json:"shift" enum:"regular,half_day,activity"`
	PlannedStart    string `json:"planned_start" pattern:"^([01][0-9]|2[0-3]):[0-5][0-9]$" doc:"HH:MM, IST"`
	VehicleID       *int64 `json:"vehicle_id,omitempty" minimum:"1"`
	DriverCrewID    *int64 `json:"driver_crew_id,omitempty" minimum:"1" doc:"a driver's crew record id"`
	AttendantCrewID *int64 `json:"attendant_crew_id,omitempty" minimum:"1" doc:"an attendant's crew record id"`
	IsActive        bool   `json:"is_active"`
}

// Route is a route as the portal lists it.
type Route struct {
	ID int64 `json:"id"`
	RouteFields
	StopCount int32     `json:"stop_count" doc:"active stops"`
	DistanceM *int32    `json:"distance_m" doc:"from the stored path; null until computed"`
	HasPath   bool      `json:"has_path" doc:"a Routes API path is stored (route deviation needs it)"`
	Version   int32     `json:"version" doc:"send it back on PATCH and on PUT …/stops"`
	CreatedAt time.Time `json:"created_at"`
}

type listIn struct {
	After int64 `query:"after" minimum:"0" doc:"cursor from the previous page's next"`
	Limit int32 `query:"limit" minimum:"1" maximum:"200" default:"50"`
}

type listOut struct {
	Body struct {
		Items []Route `json:"items"`
		Next  *int64  `json:"next" doc:"null on the last page"`
	}
}

type idIn struct {
	ID int64 `path:"id" minimum:"1"`
}

type routeOut struct{ Body Route }

type createIn struct{ Body RouteFields }

// RouteUpdate replaces every editable field.
type RouteUpdate struct {
	Version int32 `json:"version" minimum:"1"`
	RouteFields
}

type updateIn struct {
	ID   int64 `path:"id" minimum:"1"`
	Body RouteUpdate
}

// LatLon is a position.
type LatLon struct {
	Lat float64 `json:"lat" minimum:"-90" maximum:"90"`
	Lon float64 `json:"lon" minimum:"-180" maximum:"180"`
}

// StopIn is one stop of the list being saved, in route order.
type StopIn struct {
	ID   *int64 `json:"id,omitempty" minimum:"1" doc:"an active stop of this route to keep; left out = a new stop"`
	Name string `json:"name" minLength:"1" maxLength:"80" pattern:"\\S"`
	LatLon
	RadiusM        int16  `json:"radius_m" minimum:"20" maximum:"300" doc:"arrival geofence"`
	PlannedOffsetS *int32 `json:"planned_offset_s,omitempty" minimum:"0" maximum:"86400" doc:"seconds from the route start; used only when the positions didn't change (else computed)"`
}

// Stop is a stored active stop.
type Stop struct {
	ID   int64  `json:"id"`
	Seq  int16  `json:"seq"`
	Name string `json:"name"`
	LatLon
	RadiusM        int16 `json:"radius_m"`
	PlannedOffsetS int32 `json:"planned_offset_s"`
}

// StopsBody is the editor's view of a route.
type StopsBody struct {
	RouteID   int64   `json:"route_id"`
	Version   int32   `json:"version" doc:"the route's version; send it back on PUT"`
	Direction string  `json:"direction" enum:"to_school,from_school"`
	Campus    LatLon  `json:"campus" doc:"the route ends here to_school and starts here from_school"`
	Polyline  *string `json:"polyline" doc:"Google encoded polyline; null until computed"`
	DistanceM *int32  `json:"distance_m"`
	Stops     []Stop  `json:"stops"`
	MapsKey   string  `json:"maps_key" doc:"Maps JavaScript browser key (referrer-restricted); empty when not configured"`
	// RoutingFailed: on a save whose positions changed, the Routes API call failed or isn't configured; the stops
	// are saved without a path. Saving again retries.
	RoutingFailed bool `json:"routing_failed"`
}

type stopsOut struct{ Body StopsBody }

// StopsUpdate replaces the route's stops.
type StopsUpdate struct {
	Version int32    `json:"version" minimum:"1"`
	Stops   []StopIn `json:"stops" maxItems:"25" doc:"in route order; empty clears the route"`
}

type putStopsIn struct {
	ID   int64 `path:"id" minimum:"1"`
	Body StopsUpdate
}

func list(ctx context.Context, in *listIn) (*listOut, error) {
	items, next, err := listRoutes(ctx, in.After, in.Limit)
	if err != nil {
		return nil, err
	}
	out := &listOut{}
	out.Body.Items, out.Body.Next = items, next
	return out, nil
}

func get(ctx context.Context, in *idIn) (*routeOut, error) {
	r, err := getRoute(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	return &routeOut{Body: *r}, nil
}

func create(ctx context.Context, in *createIn) (*routeOut, error) {
	r, err := createRoute(ctx, in.Body)
	if err != nil {
		return nil, err
	}
	return &routeOut{Body: *r}, nil
}

func update(ctx context.Context, in *updateIn) (*routeOut, error) {
	r, err := updateRoute(ctx, in.ID, in.Body)
	if err != nil {
		return nil, err
	}
	return &routeOut{Body: *r}, nil
}

func getStops(ctx context.Context, in *idIn) (*stopsOut, error) {
	b, err := stopsOf(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	return &stopsOut{Body: *b}, nil
}

func putStops(ctx context.Context, in *putStopsIn) (*stopsOut, error) {
	b, err := saveStops(ctx, in.ID, in.Body)
	if err != nil {
		return nil, err
	}
	return &stopsOut{Body: *b}, nil
}
