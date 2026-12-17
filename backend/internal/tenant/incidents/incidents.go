// Package incidents is the portal's incidents list and status (docs/04 "School portal", docs/05 §4; M6.1). The
// driver app files them (internal/driver/incidents).
package incidents

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/audit"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/perms"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

// Path is the collection's route; an item is Path + "/{id}".
const Path = "/api/school/incidents"

// Register adds the incident operations.
func Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "incidents-list", Method: http.MethodGet, Path: Path, Tags: []string{"school"},
		Summary: "Incidents of my scope, newest first (paged by before)",
		Errors:  []int{http.StatusUnauthorized, http.StatusForbidden},
	}, list)
	huma.Register(api, huma.Operation{
		OperationID: "incidents-status", Method: http.MethodPatch, Path: Path + "/{id}", Tags: []string{"school"},
		Summary: "Move an incident on: open → in_progress/resolved, in_progress → resolved (resolution required)",
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict,
			http.StatusUnprocessableEntity, http.StatusLocked},
	}, patch)
}

// IncidentRef is a named row.
type IncidentRef struct {
	ID    int64  `json:"id"`
	Label string `json:"label"`
}

// Incident is one incident as listed.
type Incident struct {
	ID          int64        `json:"id"`
	Kind        string       `json:"kind" enum:"breakdown,accident,medical,student_issue,traffic,harassment,other"`
	Description string       `json:"description"`
	Status      string       `json:"status" enum:"open,in_progress,resolved"`
	At          time.Time    `json:"at"`
	TripID      *int64       `json:"trip_id"`
	Bus         *IncidentRef `json:"bus" doc:"label = the bus label"`
	Route       *IncidentRef `json:"route" doc:"label = the route code"`
	ReportedBy  IncidentRef  `json:"reported_by" doc:"label = the user's name"`
	Photos      int32        `json:"photos"`
	Resolution  *string      `json:"resolution"`
}

type listIn struct {
	Status string `query:"status" enum:"active,open,in_progress,resolved" default:"active"`
	Before int64  `query:"before" minimum:"0" doc:"cursor from the previous page's next"`
	Limit  int32  `query:"limit" minimum:"1" maximum:"200" default:"50"`
}

type listOut struct {
	Body struct {
		Items []Incident `json:"items"`
		Next  *int64     `json:"next" doc:"null on the last page"`
	}
}

// IncidentStatusChange is the PATCH body.
type IncidentStatusChange struct {
	FromStatus string `json:"from_status" enum:"open,in_progress,resolved" doc:"the status the user saw"`
	Status     string `json:"status" enum:"in_progress,resolved"`
	Resolution string `json:"resolution,omitempty" maxLength:"500" doc:"required for resolved"`
}

type patchIn struct {
	ID   int64 `path:"id" minimum:"1"`
	Body IncidentStatusChange
}

type itemOut struct{ Body Incident }

var (
	errNotFound   = httpx.NewError(http.StatusNotFound, "not_found", "No such incident.")
	errChanged    = httpx.NewError(http.StatusConflict, "incident_changed", "Someone changed this incident meanwhile. Reload it.")
	errTransition = httpx.NewError(http.StatusUnprocessableEntity, "status_transition", "An incident can't move that way.")
	errNoTx       = errors.New("incidents: no request transaction")
)

func queries(ctx context.Context) (*tenantq.Queries, error) {
	tx, ok := db.TxFrom(ctx)
	if !ok {
		return nil, errNoTx
	}
	return tenantq.New(tx), nil
}

func ref(id *int64, label *string) *IncidentRef {
	if id == nil {
		return nil
	}
	r := &IncidentRef{ID: *id}
	if label != nil {
		r.Label = *label
	}
	return r
}

func rows(ctx context.Context, q *tenantq.Queries, status string, before *int64, scope *int64, lim int32) ([]Incident, error) {
	rs, err := q.ListIncidents(ctx, status, before, scope, lim)
	if err != nil {
		return nil, fmt.Errorf("incidents: list: %w", err)
	}
	out := make([]Incident, 0, len(rs))
	for _, r := range rs {
		out = append(out, Incident{ID: r.ID, Kind: r.Kind, Description: r.Description, Status: r.Status, At: r.At,
			TripID: r.TripID, Bus: ref(r.VehicleID, r.BusLabel), Route: ref(r.RouteID, r.RouteCode),
			ReportedBy: IncidentRef{ID: r.ReportedBy, Label: r.ReporterName}, Photos: r.Photos, Resolution: r.Resolution})
	}
	return out, nil
}

func list(ctx context.Context, in *listIn) (*listOut, error) {
	p, err := auth.Require(ctx, perms.Live)
	if err != nil {
		return nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	var before *int64
	if in.Before > 0 {
		before = &in.Before
	}
	items, err := rows(ctx, q, in.Status, before, p.Scope(), in.Limit+1)
	if err != nil {
		return nil, err
	}
	out := &listOut{}
	if len(items) > int(in.Limit) {
		items = items[:in.Limit]
		n := items[in.Limit-1].ID
		out.Body.Next = &n
	}
	out.Body.Items = items
	return out, nil
}

// allowed: open → in_progress/resolved, in_progress → resolved; resolved is final.
func allowed(from, to string) bool {
	return (from == "open" && (to == "in_progress" || to == "resolved")) || (from == "in_progress" && to == "resolved")
}

func patch(ctx context.Context, in *patchIn) (*itemOut, error) {
	p, err := auth.RequireWrite(ctx, perms.Live)
	if err != nil {
		return nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	b := in.Body
	res := strings.Join(strings.Fields(b.Resolution), " ")
	var resolution *string
	if b.Status == "resolved" {
		if res == "" {
			return nil, httpx.NewError(http.StatusUnprocessableEntity, "value_invalid", "Say how it was resolved.")
		}
		resolution = &res
	}
	cur, err := q.IncidentInScope(ctx, in.ID, p.Scope())
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("incidents: lock: %w", err)
	}
	if cur.Status != b.FromStatus {
		return nil, errChanged
	}
	if !allowed(b.FromStatus, b.Status) {
		return nil, errTransition
	}
	n, err := q.SetIncidentStatus(ctx, b.Status, resolution, in.ID, b.FromStatus)
	if err != nil {
		return nil, fmt.Errorf("incidents: status: %w", err)
	}
	if n == 0 {
		return nil, errChanged
	}
	changes := map[string]any{"from": b.FromStatus, "to": b.Status}
	if resolution != nil {
		changes["resolution"] = *resolution
	}
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "incident.status", Entity: "incident", EntityID: in.ID,
		Summary: "Incident " + b.FromStatus + " → " + b.Status, Changes: changes}); err != nil {
		return nil, err
	}
	before := in.ID + 1
	items, err := rows(ctx, q, "any", &before, p.Scope(), 1)
	if err != nil {
		return nil, err
	}
	if len(items) != 1 || items[0].ID != in.ID {
		return nil, errNotFound
	}
	return &itemOut{Body: items[0]}, nil
}
