// Package alerts is the portal's alert actions (docs/04 "School portal", docs/05 §4, §7): the open SOS alerts the
// siren rings for, acknowledging an alert (an SOS then stops repeating its staff pushes), and the inbox (M6.1): list,
// resolve, and asking the bus's unit to clear its SOS.
package alerts

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

// Paths: the siren's list and an alert's acknowledge action.
const (
	PathSOS     = "/api/school/alerts/sos"
	PathAck     = "/api/school/alerts/{id}/acknowledge"
	PathList    = "/api/school/alerts"
	PathResolve = "/api/school/alerts/{id}/resolve"
	PathClear   = "/api/school/alerts/{id}/clear-unit"
)

// Register adds the portal's alert operations.
func Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "alerts-sos", Method: http.MethodGet, Path: PathSOS, Tags: []string{"school"},
		Summary: "Open SOS alerts of my scope, newest first (at most 20): the portal rings its siren while any is " +
			"listed. Polled every 10 s on every screen",
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden},
	}, listSOS)
	huma.Register(api, huma.Operation{
		OperationID: "alerts-acknowledge", Method: http.MethodPost, Path: PathAck, Tags: []string{"school"},
		Summary: "Acknowledge an open alert (an SOS stops repeating its pushes and ringing); already acknowledged " +
			"or resolved → unchanged, 200",
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusLocked},
	}, acknowledgeOp)
	huma.Register(api, huma.Operation{
		OperationID: "alerts-list", Method: http.MethodGet, Path: PathList, Tags: []string{"school"},
		Summary: "Alerts inbox of my scope, newest first (paged by before); urgent_first lists high/critical " +
			"before normal ones, one page only (the portal bell)",
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusUnprocessableEntity},
	}, listOp)
	huma.Register(api, huma.Operation{
		OperationID: "alerts-resolve", Method: http.MethodPost, Path: PathResolve, Tags: []string{"school"},
		Summary: "Resolve an open or acknowledged alert with a resolution (an open one is acknowledged too)",
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict,
			http.StatusLocked},
	}, resolveOp)
	huma.Register(api, huma.Operation{
		OperationID: "alerts-clear-unit", Method: http.MethodPost, Path: PathClear, Tags: []string{"school"},
		Summary:       "Ask the bus's unit to clear a unit SOS (SOS_CLEAR, queued by ingest); doesn't acknowledge it",
		DefaultStatus: http.StatusAccepted,
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict,
			http.StatusLocked},
	}, clearOp)
}

// AlertRef is a named row an alert or incident points to; null when the alert has none.
type AlertRef struct {
	_     struct{} `nullable:"true"`
	ID    int64    `json:"id"`
	Label string   `json:"label"`
}

// InboxAlert is one alert in the inbox.
type InboxAlert struct {
	ID             int64           `json:"id"`
	Kind           string          `json:"kind"`
	Severity       string          `json:"severity" enum:"critical,high,normal"`
	Status         string          `json:"status" enum:"open,acknowledged,resolved"`
	At             time.Time       `json:"at"`
	Source         string          `json:"source" enum:"unit,driver_app,system,admin"`
	Bus            *AlertRef       `json:"bus" doc:"label = the bus label"`
	Route          *AlertRef       `json:"route" doc:"label = the route code"`
	TripID         *int64          `json:"trip_id"`
	Student        *AlertRef       `json:"student" doc:"label = the student's name"`
	Students       []AlertRef      `json:"students" doc:"students listed in details.student_ids (e.g. not_on_bus, left_on_bus)"`
	Lat            *float64        `json:"lat"`
	Lon            *float64        `json:"lon"`
	Details        json.RawMessage `json:"details" doc:"kind-specific facts (max km/h, ended_at, cleared_at …)"`
	AcknowledgedBy *string         `json:"acknowledged_by"`
	AcknowledgedAt *time.Time      `json:"acknowledged_at"`
	ResolvedBy     *string         `json:"resolved_by"`
	ResolvedAt     *time.Time      `json:"resolved_at"`
	Resolution     *string         `json:"resolution"`
	CanClearUnit   bool            `json:"can_clear_unit" doc:"a unit SOS not yet cleared at the unit, whose bus has an installed unit"`
}

type listIn struct {
	Status string `query:"status" enum:"active,open,acknowledged,resolved" default:"active"`
	Kind   string `query:"kind" enum:"sos,overspeed,route_deviation,late_start,delay,unit_offline,power_cut,tamper,not_dropped,unknown_card,inspection_failed,left_on_bus,not_on_bus"`
	Before int64  `query:"before" minimum:"0" doc:"cursor from the previous page's next"`
	Limit  int32  `query:"limit" minimum:"1" maximum:"200" default:"50"`
	Urgent bool   `query:"urgent_first" doc:"high/critical first, then newest; one page only (no before), next only says more remain"`
}

type listOut struct {
	Body struct {
		Items []InboxAlert `json:"items"`
		Next  *int64       `json:"next" doc:"null on the last page"`
	}
}

// AlertResolution is the resolve body.
type AlertResolution struct {
	Resolution string `json:"resolution" minLength:"1" maxLength:"500"`
}

type resolveIn struct {
	ID   int64 `path:"id" minimum:"1"`
	Body AlertResolution
}

type alertOut struct{ Body InboxAlert }

// SOSClearRequest is the clear-unit answer.
type SOSClearRequest struct {
	ID               int64     `json:"id"`
	ClearRequestedAt time.Time `json:"clear_requested_at"`
}

type clearOut struct{ Body SOSClearRequest }

func listOp(ctx context.Context, in *listIn) (*listOut, error) {
	if in.Urgent && in.Before > 0 {
		return nil, errUrgentPaged
	}
	items, next, err := list(ctx, in.Status, in.Kind, in.Before, in.Limit, in.Urgent)
	if err != nil {
		return nil, err
	}
	out := &listOut{}
	out.Body.Items, out.Body.Next = items, next
	return out, nil
}

func resolveOp(ctx context.Context, in *resolveIn) (*alertOut, error) {
	a, err := resolve(ctx, in.ID, in.Body.Resolution)
	if err != nil {
		return nil, err
	}
	return &alertOut{Body: *a}, nil
}

func clearOp(ctx context.Context, in *ackIn) (*clearOut, error) {
	c, err := clearUnit(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	return &clearOut{Body: *c}, nil
}

// SOS is one open SOS alert for the siren.
type SOS struct {
	ID        int64      `json:"id"`
	At        time.Time  `json:"at"`
	Source    string     `json:"source" enum:"unit,driver_app" doc:"the bus unit's button or the driver app"`
	Bus       *string    `json:"bus" doc:"null: raised from the app with no trip today"`
	Route     *string    `json:"route"`
	TripID    *int64     `json:"trip_id"`
	Lat       *float64   `json:"lat"`
	Lon       *float64   `json:"lon"`
	Position  string     `json:"position" enum:"unit,app,bus,none" doc:"where lat/lon came from: the unit's fix, the app's, the bus's last fix (pos_at), none"`
	PosAt     *time.Time `json:"pos_at" doc:"the bus's last fix time, when position = bus"`
	RaisedBy  *string    `json:"raised_by" doc:"the crew member who pressed it in the app"`
	ClearedAt *time.Time `json:"cleared_at" doc:"cleared at the unit (key switch): still open until acknowledged"`
	Pushes    int        `json:"pushes" doc:"rounds of staff pushes so far (one a minute)"`
}

// SOSList is the siren's list.
type SOSList struct {
	Items []SOS `json:"items"`
}

// Ack is the alert after an acknowledge.
type Ack struct {
	ID             int64      `json:"id"`
	Kind           string     `json:"kind"`
	Status         string     `json:"status" enum:"open,acknowledged,resolved"`
	AcknowledgedAt *time.Time `json:"acknowledged_at"`
}

type sosOut struct{ Body SOSList }

type ackIn struct {
	ID int64 `path:"id" minimum:"1"`
}

type ackOut struct{ Body Ack }

func listSOS(ctx context.Context, _ *struct{}) (*sosOut, error) {
	l, err := openSOS(ctx)
	if err != nil {
		return nil, err
	}
	return &sosOut{Body: *l}, nil
}

func acknowledgeOp(ctx context.Context, in *ackIn) (*ackOut, error) {
	a, err := acknowledge(ctx, in.ID)
	if err != nil {
		return nil, err
	}
	return &ackOut{Body: *a}, nil
}
