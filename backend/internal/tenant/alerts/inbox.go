package alerts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/audit"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/perms"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

var (
	errResolved    = httpx.NewError(http.StatusConflict, "alert_resolved", "This alert is already resolved.")
	errNotUnitSOS  = httpx.NewError(http.StatusConflict, "not_unit_sos", "Only an SOS from the bus unit can be cleared at the unit.")
	errCleared     = httpx.NewError(http.StatusConflict, "sos_cleared", "The unit has already cleared this SOS.")
	errNoUnit      = httpx.NewError(http.StatusConflict, "no_unit", "The bus has no installed unit.")
	errUrgentPaged = httpx.NewError(http.StatusUnprocessableEntity, "value_invalid",
		"urgent_first lists one page only; it can't be used with before.")
)

func ref(id *int64, label *string) *AlertRef {
	if id == nil {
		return nil
	}
	r := &AlertRef{ID: *id}
	if label != nil {
		r.Label = *label
	}
	return r
}

func fromRow(r tenantq.ListAlertsRow) InboxAlert {
	d := r.Details
	if len(d) == 0 {
		d = []byte("{}")
	}
	students := []AlertRef{}
	if len(r.Students) > 0 {
		var parsed []AlertRef
		if err := json.Unmarshal(r.Students, &parsed); err == nil && parsed != nil {
			students = parsed
		}
	}
	return InboxAlert{ID: r.ID, Kind: r.Kind, Severity: r.Severity, Status: r.Status, At: r.At, Source: r.Source,
		Bus: ref(r.VehicleID, r.BusLabel), Route: ref(r.RouteID, r.RouteCode), TripID: r.TripID,
		Student: ref(r.StudentID, r.StudentName), Students: students, Lat: r.Lat, Lon: r.Lon, Details: d,
		AcknowledgedBy: r.AcknowledgedBy, AcknowledgedAt: r.AcknowledgedAt, ResolvedBy: r.ResolvedBy,
		ResolvedAt: r.ResolvedAt, Resolution: r.Resolution, CanClearUnit: r.CanClearUnit}
}

// list is the inbox: alerts of the caller's scope, newest first (urgent: high/critical first — the portal bell). The
// staff app reads it too (M8R.27).
func list(ctx context.Context, status, kind string, before int64, limit int32, urgent bool) ([]InboxAlert, *int64, error) {
	p, err := auth.Require(ctx, perms.Live, perms.StaffAlerts)
	if err != nil {
		return nil, nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, nil, err
	}
	arg := tenantq.ListAlertsParams{Status: status, Scope: p.Scope(), Lim: limit + 1, UrgentFirst: urgent}
	if kind != "" {
		arg.Kind = &kind
	}
	if before > 0 {
		arg.Before = &before
	}
	rows, err := q.ListAlerts(ctx, arg)
	if err != nil {
		return nil, nil, fmt.Errorf("alerts: list: %w", err)
	}
	var next *int64
	if len(rows) > int(limit) {
		rows = rows[:limit]
		n := rows[limit-1].ID
		next = &n
	}
	out := make([]InboxAlert, 0, len(rows))
	for _, r := range rows {
		out = append(out, fromRow(r))
	}
	return out, next, nil
}

// one reads an alert of the caller's scope as the inbox lists it (any status).
func one(ctx context.Context, q *tenantq.Queries, scope *int64, id int64) (*InboxAlert, error) {
	before := id + 1
	rows, err := q.ListAlerts(ctx, tenantq.ListAlertsParams{Status: "any", Before: &before, Scope: scope, Lim: 1})
	if err != nil {
		return nil, fmt.Errorf("alerts: read: %w", err)
	}
	if len(rows) != 1 || rows[0].ID != id {
		return nil, errNotFound
	}
	a := fromRow(rows[0])
	return &a, nil
}

// inScope locks an alert of the caller's scope (another school's or campus's → 404).
func inScope(ctx context.Context, q *tenantq.Queries, scope *int64, id int64) (tenantq.AlertInScopeRow, error) {
	r, err := q.AlertInScope(ctx, id, scope)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, errNotFound
	}
	if err != nil {
		return r, fmt.Errorf("alerts: lock: %w", err)
	}
	return r, nil
}

// resolve closes an open or acknowledged alert with a resolution (audited); from the portal or the staff app.
func resolve(ctx context.Context, id int64, resolution string) (*InboxAlert, error) {
	p, err := auth.RequireWrite(ctx, perms.Live, perms.StaffAlerts)
	if err != nil {
		return nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	resolution = strings.Join(strings.Fields(resolution), " ")
	if resolution == "" {
		return nil, httpx.NewError(http.StatusUnprocessableEntity, "value_invalid", "Say how it was resolved.")
	}
	r, err := inScope(ctx, q, p.Scope(), id)
	if err != nil {
		return nil, err
	}
	n, err := q.ResolveAlert(ctx, p.UserID, resolution, id)
	if err != nil {
		return nil, fmt.Errorf("alerts: resolve: %w", err)
	}
	if n == 0 {
		return nil, errResolved
	}
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "alert.resolved", Entity: "alert", EntityID: id,
		Summary: "Resolved a " + r.Kind + " alert: " + resolution,
		Changes: map[string]any{"kind": r.Kind, "from": r.Status, "resolution": resolution}}); err != nil {
		return nil, err
	}
	return one(ctx, q, p.Scope(), id)
}

// clearUnit asks the bus's installed unit to clear a unit SOS: ingest queues SOS_CLEAR (docs/05 §7). The alert stays
// as it is otherwise (only Acknowledge stops the siren).
func clearUnit(ctx context.Context, id int64) (*SOSClearRequest, error) {
	p, err := auth.RequireWrite(ctx, perms.Live)
	if err != nil {
		return nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	r, err := inScope(ctx, q, p.Scope(), id)
	if err != nil {
		return nil, err
	}
	var d sosDetails
	_ = json.Unmarshal(r.Details, &d)
	switch {
	case r.Kind != "sos" || r.Source != "unit":
		return nil, errNotUnitSOS
	case d.ClearedAt != nil:
		return nil, errCleared
	case !r.HasUnit:
		return nil, errNoUnit
	}
	c, err := q.RequestSOSClear(ctx, id, p.UserID)
	if err != nil {
		return nil, fmt.Errorf("alerts: clear: %w", err)
	}
	if c.Changed {
		if err := audit.Record(ctx, q, p, audit.Entry{Action: "alert.clear_requested", Entity: "alert", EntityID: id,
			Summary: "Asked the bus unit to clear an SOS"}); err != nil {
			return nil, err
		}
	}
	return &SOSClearRequest{ID: id, ClearRequestedAt: c.ClearRequestedAt}, nil
}
