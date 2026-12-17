// Package dashboard is the portal's home screen counts (docs/04 "School portal", M6.1): open alerts, today's trips,
// buses online, open incidents and requests, today's absences — all in the user's campus scope.
package dashboard

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/perms"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
)

// Path is the dashboard's route.
const Path = "/api/school/dashboard"

// Register adds the dashboard operation.
func Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "dashboard-get", Method: http.MethodGet, Path: Path, Tags: []string{"school"},
		Summary: "The dashboard's counts in my scope",
		Errors:  []int{http.StatusUnauthorized, http.StatusForbidden},
	}, get)
}

// Dashboard is the home screen's counts.
type Dashboard struct {
	Alerts struct {
		Open     int32 `json:"open" doc:"not resolved"`
		Critical int32 `json:"critical"`
		High     int32 `json:"high"`
	} `json:"alerts"`
	Trips struct {
		Scheduled int32 `json:"scheduled"`
		Started   int32 `json:"started"`
		Completed int32 `json:"completed"`
		Cancelled int32 `json:"cancelled"`
	} `json:"trips" doc:"today (IST)"`
	Buses struct {
		Active int32 `json:"active" doc:"not retired"`
		Online int32 `json:"online" doc:"the unit's last state"`
	} `json:"buses"`
	IncidentsOpen int32 `json:"incidents_open" doc:"open or in progress"`
	RequestsOpen  int32 `json:"requests_open"`
	AbsencesToday int32 `json:"absences_today"`
}

type out struct{ Body Dashboard }

var errNoTx = errors.New("dashboard: no request transaction")

func get(ctx context.Context, _ *struct{}) (*out, error) {
	p, err := auth.Require(ctx, perms.Live)
	if err != nil {
		return nil, err
	}
	tx, ok := db.TxFrom(ctx)
	if !ok {
		return nil, errNoTx
	}
	r, err := tenantq.New(tx).Dashboard(ctx, p.Scope())
	if err != nil {
		return nil, fmt.Errorf("dashboard: %w", err)
	}
	var d Dashboard
	d.Alerts.Open, d.Alerts.Critical, d.Alerts.High = r.AlertsOpen, r.AlertsCritical, r.AlertsHigh
	d.Trips.Scheduled, d.Trips.Started, d.Trips.Completed, d.Trips.Cancelled = r.TripsScheduled, r.TripsStarted,
		r.TripsCompleted, r.TripsCancelled
	d.Buses.Active, d.Buses.Online = r.BusesActive, r.BusesOnline
	d.IncidentsOpen, d.RequestsOpen, d.AbsencesToday = r.IncidentsOpen, r.RequestsOpen, r.AbsencesToday
	return &out{Body: d}, nil
}
