// Package alerts is the portal's alert actions (docs/04 "School portal", docs/05 §4, §7): the open SOS alerts the
// siren rings for, and acknowledging an alert (an SOS then stops repeating its staff pushes). The inbox with resolve
// is M6.1.
package alerts

import (
	"context"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

// Paths: the siren's list and an alert's acknowledge action.
const (
	PathSOS = "/api/school/alerts/sos"
	PathAck = "/api/school/alerts/{id}/acknowledge"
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
