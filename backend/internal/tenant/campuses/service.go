package campuses

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/audit"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/perms"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

var (
	errNotFound = httpx.NewError(http.StatusNotFound, "not_found", "No such campus.")
	errChanged  = httpx.NewError(http.StatusConflict, "campus_changed",
		"Someone changed this campus meanwhile. Reload and try again.")
	errInUse = httpx.NewError(http.StatusConflict, "campus_in_use",
		"This campus still has active users, vehicles, routes or students. Move or deactivate them first.")
	errDuplicate = httpx.NewError(http.StatusConflict, "duplicate", "Another campus already uses this code.")
	errValue     = httpx.NewError(http.StatusUnprocessableEntity, "value_invalid",
		"One of the values isn't accepted. Check the form and try again.")
	errNoTx = errors.New("campuses: no request transaction")
)

// readers: anyone who manages the school or its transport sees campuses (a campus user only their own).
var readers = []string{perms.Settings, perms.Transport}

func queries(ctx context.Context) (*tenantq.Queries, error) {
	tx, ok := db.TxFrom(ctx)
	if !ok {
		return nil, errNoTx
	}
	return tenantq.New(tx), nil
}

func listCampuses(ctx context.Context, after int64, limit int32) ([]Campus, *int64, error) {
	p, err := auth.Require(ctx, readers...)
	if err != nil {
		return nil, nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, nil, err
	}
	rows, err := q.ListCampuses(ctx, after, p.Scope(), limit+1)
	if err != nil {
		return nil, nil, fmt.Errorf("campuses: list: %w", err)
	}
	var next *int64
	if len(rows) > int(limit) {
		rows = rows[:limit]
		n := rows[limit-1].ID
		next = &n
	}
	out := make([]Campus, 0, len(rows))
	for _, r := range rows {
		out = append(out, from(r))
	}
	return out, next, nil
}

func getCampus(ctx context.Context, id int64) (*Campus, error) {
	p, err := auth.Require(ctx, readers...)
	if err != nil {
		return nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	r, err := q.GetCampus(ctx, id, p.Scope())
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("campuses: get: %w", err)
	}
	c := from(r)
	return &c, nil
}

// writer: campuses belong to the school as a whole, so only an all-campus settings user adds or edits them.
func writer(ctx context.Context) (*auth.Principal, error) {
	p, err := auth.RequireWrite(ctx, perms.Settings)
	if err != nil {
		return nil, err
	}
	if err := p.RequireAllCampuses(); err != nil {
		return nil, err
	}
	return p, nil
}

func createCampus(ctx context.Context, f CampusFields) (*Campus, error) {
	p, err := writer(ctx)
	if err != nil {
		return nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	r, err := q.CreateCampus(ctx, tenantq.CreateCampusParams{Code: f.Code, Name: f.Name, Address: f.Address,
		Lat: f.Lat, Lon: f.Lon, GeofenceM: f.GeofenceM})
	if err != nil {
		return nil, dbError(err)
	}
	c := from(r)
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "campus.created", Entity: "campus", EntityID: c.ID,
		Summary: "Added campus " + c.Code + " (" + c.Name + ")", Changes: map[string]any{"after": c.CampusFields}}); err != nil {
		return nil, err
	}
	return &c, nil
}

// updateCampus saves the form if the campus is still at the version it was loaded with. Deactivating is refused
// while anything active is on the campus (checked after the update, with the row locked; docs/05 §2).
func updateCampus(ctx context.Context, id int64, b CampusUpdate) (*Campus, error) {
	p, err := writer(ctx)
	if err != nil {
		return nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	// The row as it was, for the audit "before" and the deactivation check. If the version still matches below, this
	// is exactly the row being replaced; if it doesn't, the update refuses with 409.
	old, err := q.GetCampus(ctx, id, nil)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("campuses: get: %w", err)
	}
	f := b.CampusFields
	r, err := q.UpdateCampus(ctx, tenantq.UpdateCampusParams{Code: f.Code, Name: f.Name, Address: f.Address,
		Lat: f.Lat, Lon: f.Lon, GeofenceM: f.GeofenceM, IsActive: b.IsActive, ID: id, Version: b.Version})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errChanged
	}
	if err != nil {
		return nil, dbError(err)
	}
	if old.IsActive && !r.IsActive {
		inUse, err := q.CampusInUse(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("campuses: in use: %w", err)
		}
		if inUse == nil || *inUse {
			return nil, errInUse // the error status rolls the update back
		}
	}
	// A moved campus is the end (to_school) or start (from_school) of its routes' stored paths (M2.1a).
	var cleared int32
	if old.Lat != r.Lat || old.Lon != r.Lon {
		if cleared, err = q.ClearCampusRoutePaths(ctx, id); err != nil {
			return nil, fmt.Errorf("campuses: clear route paths: %w", err)
		}
	}
	before, after := from(old), from(r)
	changes := map[string]any{
		"before": state{CampusFields: before.CampusFields, IsActive: before.IsActive},
		"after":  state{CampusFields: after.CampusFields, IsActive: after.IsActive},
	}
	if cleared > 0 {
		changes["paths_cleared"] = cleared
	}
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "campus.updated", Entity: "campus", EntityID: id,
		Summary: summary(before, after), Changes: changes}); err != nil {
		return nil, err
	}
	return &after, nil
}

type state struct {
	CampusFields
	IsActive bool `json:"is_active"`
}

func summary(before, after Campus) string {
	switch {
	case before.IsActive && !after.IsActive:
		return "Deactivated campus " + after.Code
	case !before.IsActive && after.IsActive:
		return "Reactivated campus " + after.Code
	case before.Code != after.Code:
		return "Edited campus " + before.Code + " (code now " + after.Code + ")"
	}
	return "Edited campus " + after.Code
}

func from(r tenantq.Campuse) Campus {
	return Campus{ID: r.ID, CampusFields: CampusFields{Code: r.Code, Name: r.Name, Address: r.Address, Lat: r.Lat, Lon: r.Lon,
		GeofenceM: r.GeofenceM}, IsActive: r.IsActive, Version: r.Version, CreatedAt: r.CreatedAt}
}

// dbError maps constraint violations to 4xx (request validation catches most first; Postgres is the backstop).
// Responses never carry PgError.Detail or constraint names.
func dbError(err error) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return fmt.Errorf("campuses: %w", err)
	}
	switch pg.Code {
	case "23505":
		return errDuplicate
	case "23514":
		return errValue
	}
	return fmt.Errorf("campuses: sqlstate %s constraint %q", pg.Code, pg.ConstraintName)
}
