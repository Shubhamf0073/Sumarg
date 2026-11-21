package vehicles

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/audit"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/perms"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

var (
	errNotFound       = httpx.NewError(http.StatusNotFound, "not_found", "No such vehicle.")
	errCampusNotFound = httpx.NewError(http.StatusNotFound, "not_found", "No such campus.")
	errChanged        = httpx.NewError(http.StatusConflict, "vehicle_changed",
		"Someone changed this vehicle meanwhile. Reload and try again.")
	errCampusInactive = httpx.NewError(http.StatusConflict, "campus_inactive",
		"That campus is deactivated. Choose an active campus.")
	errDuplicate = httpx.NewError(http.StatusConflict, "duplicate", "Another vehicle already has this registration number.")
	errValue     = httpx.NewError(http.StatusUnprocessableEntity, "value_invalid",
		"One of the values isn't accepted. Check the form and try again.")
	errNoTx = errors.New("vehicles: no request transaction")
)

func queries(ctx context.Context) (*tenantq.Queries, error) {
	tx, ok := db.TxFrom(ctx)
	if !ok {
		return nil, errNoTx
	}
	return tenantq.New(tx), nil
}

func listVehicles(ctx context.Context, after int64, limit int32) ([]Vehicle, *int64, error) {
	p, err := auth.Require(ctx, perms.Transport)
	if err != nil {
		return nil, nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, nil, err
	}
	rows, err := q.ListVehicles(ctx, after, p.Scope(), limit+1)
	if err != nil {
		return nil, nil, fmt.Errorf("vehicles: list: %w", err)
	}
	var next *int64
	if len(rows) > int(limit) {
		rows = rows[:limit]
		n := rows[limit-1].ID
		next = &n
	}
	out := make([]Vehicle, 0, len(rows))
	for _, r := range rows {
		out = append(out, from(r))
	}
	return out, next, nil
}

func getVehicle(ctx context.Context, id int64) (*Vehicle, error) {
	p, err := auth.Require(ctx, perms.Transport)
	if err != nil {
		return nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	r, err := q.GetVehicle(ctx, id, p.Scope())
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("vehicles: get: %w", err)
	}
	v := from(r)
	return &v, nil
}

// onCampus checks the vehicle may be put on campusID: inside the user's scope (else 404, as if it didn't exist) and
// active. LockCampusActive's FOR SHARE serialises this with a deactivation of the campus (docs/05 §2).
func onCampus(ctx context.Context, q *tenantq.Queries, p *auth.Principal, campusID int64) error {
	if s := p.Scope(); s != nil && *s != campusID {
		return errCampusNotFound
	}
	active, err := q.LockCampusActive(ctx, campusID)
	if errors.Is(err, pgx.ErrNoRows) {
		return errCampusNotFound
	}
	if err != nil {
		return fmt.Errorf("vehicles: lock campus: %w", err)
	}
	if !active {
		return errCampusInactive
	}
	return nil
}

func createVehicle(ctx context.Context, f VehicleFields) (*Vehicle, error) {
	p, err := auth.RequireWrite(ctx, perms.Transport)
	if err != nil {
		return nil, err
	}
	in, err := params(f)
	if err != nil {
		return nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	if err := onCampus(ctx, q, p, in.CampusID); err != nil {
		return nil, err
	}
	r, err := q.CreateVehicle(ctx, in)
	if err != nil {
		return nil, dbError(err)
	}
	v := from(r)
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "vehicle.created", Entity: "vehicle", EntityID: v.ID,
		Summary: "Added vehicle " + v.RegNo + " (" + v.Label + ")", Changes: map[string]any{"after": v.VehicleFields}}); err != nil {
		return nil, err
	}
	return &v, nil
}

// updateVehicle saves the form if the vehicle is still at the version it was loaded with. Moving it to another
// campus, or keeping/making it active, needs an active campus in the user's scope.
func updateVehicle(ctx context.Context, id int64, b VehicleUpdate) (*Vehicle, error) {
	p, err := auth.RequireWrite(ctx, perms.Transport)
	if err != nil {
		return nil, err
	}
	in, err := params(b.VehicleFields)
	if err != nil {
		return nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	// The row as it was, for the audit "before" (if the version still matches below, it's the row being replaced).
	old, err := q.GetVehicle(ctx, id, p.Scope())
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("vehicles: get: %w", err)
	}
	if in.CampusID != old.CampusID || in.Status == "active" {
		if err := onCampus(ctx, q, p, in.CampusID); err != nil {
			return nil, err
		}
	}
	r, err := q.UpdateVehicle(ctx, tenantq.UpdateVehicleParams{CampusID: in.CampusID, RegNo: in.RegNo, Label: in.Label,
		MakeModel: in.MakeModel, Seats: in.Seats, Ownership: in.Ownership, ContractorName: in.ContractorName,
		FitnessExpiry: in.FitnessExpiry, InsuranceExpiry: in.InsuranceExpiry, PermitExpiry: in.PermitExpiry,
		PucExpiry: in.PucExpiry, VltdVendor: in.VltdVendor, Status: in.Status, ID: id, Version: b.Version})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errChanged
	}
	if err != nil {
		return nil, dbError(err)
	}
	before, after := from(old), from(r)
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "vehicle.updated", Entity: "vehicle", EntityID: id,
		Summary: summary(before, after), Changes: map[string]any{
			"before": before.VehicleFields, "after": after.VehicleFields,
		}}); err != nil {
		return nil, err
	}
	return &after, nil
}

func summary(before, after Vehicle) string {
	switch {
	case before.Status != after.Status:
		return "Vehicle " + after.RegNo + " " + before.Status + " → " + after.Status
	case before.CampusID != after.CampusID:
		return "Moved vehicle " + after.RegNo + " to another campus"
	case before.RegNo != after.RegNo:
		return "Edited vehicle " + before.RegNo + " (registration now " + after.RegNo + ")"
	}
	return "Edited vehicle " + after.RegNo
}

// params turns the form into the stored values: blanks → null, a school bus has no contractor, a contractor's
// bus needs one, dates are YYYY-MM-DD.
func params(f VehicleFields) (tenantq.CreateVehicleParams, error) {
	out := tenantq.CreateVehicleParams{CampusID: f.CampusID, RegNo: f.RegNo, Label: strings.TrimSpace(f.Label),
		MakeModel: strings.TrimSpace(f.MakeModel), Seats: f.Seats, Ownership: f.Ownership,
		ContractorName: optText(f.ContractorName), VltdVendor: optText(f.VltdVendor), Status: f.Status}
	switch f.Ownership {
	case "school":
		out.ContractorName = nil
	case "contractor":
		if out.ContractorName == nil {
			return out, errValue
		}
	}
	var err error
	for _, d := range []struct {
		in  *string
		out *pgtype.Date
	}{{f.FitnessExpiry, &out.FitnessExpiry}, {f.InsuranceExpiry, &out.InsuranceExpiry},
		{f.PermitExpiry, &out.PermitExpiry}, {f.PucExpiry, &out.PucExpiry}} {
		if *d.out, err = optDate(d.in); err != nil {
			return out, err
		}
	}
	return out, nil
}

func optText(s *string) *string {
	if s == nil {
		return nil
	}
	t := strings.TrimSpace(*s)
	if t == "" {
		return nil
	}
	return &t
}

func optDate(s *string) (pgtype.Date, error) {
	if s == nil || *s == "" {
		return pgtype.Date{}, nil
	}
	t, err := time.Parse(time.DateOnly, *s)
	if err != nil {
		return pgtype.Date{}, errValue
	}
	return pgtype.Date{Time: t, Valid: true}, nil
}

func dateOut(d pgtype.Date) *string {
	if !d.Valid {
		return nil
	}
	s := d.Time.Format(time.DateOnly)
	return &s
}

func from(r tenantq.Vehicle) Vehicle {
	return Vehicle{ID: r.ID, VehicleFields: VehicleFields{CampusID: r.CampusID, RegNo: r.RegNo, Label: r.Label,
		MakeModel: r.MakeModel, Seats: r.Seats, Ownership: r.Ownership, ContractorName: r.ContractorName,
		FitnessExpiry: dateOut(r.FitnessExpiry), InsuranceExpiry: dateOut(r.InsuranceExpiry),
		PermitExpiry: dateOut(r.PermitExpiry), PucExpiry: dateOut(r.PucExpiry), VltdVendor: r.VltdVendor,
		Status: r.Status}, Version: r.Version, CreatedAt: r.CreatedAt}
}

// dbError maps constraint violations to 4xx (request validation catches most first; Postgres is the backstop).
// Responses never carry PgError.Detail or constraint names.
func dbError(err error) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return fmt.Errorf("vehicles: %w", err)
	}
	switch pg.Code {
	case "23505":
		return errDuplicate
	case "23514":
		return errValue
	}
	return fmt.Errorf("vehicles: sqlstate %s constraint %q", pg.Code, pg.ConstraintName)
}
