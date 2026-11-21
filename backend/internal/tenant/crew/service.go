package crew

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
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
	errNotFound     = httpx.NewError(http.StatusNotFound, "not_found", "No such crew record.")
	errUserNotFound = httpx.NewError(http.StatusNotFound, "not_found", "No such user.")
	errChanged      = httpx.NewError(http.StatusConflict, "crew_changed",
		"Someone changed this crew record meanwhile. Reload and try again.")
	errNotCrew   = httpx.NewError(http.StatusConflict, "user_kind", "Crew records are for drivers and attendants.")
	errDuplicate = httpx.NewError(http.StatusConflict, "duplicate", "This person already has a crew record.")
	errValue     = httpx.NewError(http.StatusUnprocessableEntity, "value_invalid",
		"One of the values isn't accepted. A driver needs a licence number and expiry. Check the form and try again.")
	errNoTx = errors.New("crew: no request transaction")

	licenceRe   = regexp.MustCompile(`^[A-Z0-9]{6,20}$`)
	licenceDrop = strings.NewReplacer(" ", "", "-", "")
)

func queries(ctx context.Context) (*tenantq.Queries, error) {
	tx, ok := db.TxFrom(ctx)
	if !ok {
		return nil, errNoTx
	}
	return tenantq.New(tx), nil
}

func listCrew(ctx context.Context, after int64, limit int32) ([]CrewMember, *int64, error) {
	p, err := auth.Require(ctx, perms.Transport)
	if err != nil {
		return nil, nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, nil, err
	}
	rows, err := q.ListCrew(ctx, after, p.Scope(), limit+1)
	if err != nil {
		return nil, nil, fmt.Errorf("crew: list: %w", err)
	}
	var next *int64
	if len(rows) > int(limit) {
		rows = rows[:limit]
		n := rows[limit-1].UserID
		next = &n
	}
	out := make([]CrewMember, 0, len(rows))
	for _, r := range rows {
		out = append(out, fromList(r))
	}
	return out, next, nil
}

func getCrew(ctx context.Context, id int64) (*CrewMember, error) {
	p, err := auth.Require(ctx, perms.Transport)
	if err != nil {
		return nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	m, err := find(ctx, q, p, id)
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func find(ctx context.Context, q *tenantq.Queries, p *auth.Principal, id int64) (CrewMember, error) {
	r, err := q.GetCrew(ctx, id, p.Scope())
	if errors.Is(err, pgx.ErrNoRows) {
		return CrewMember{}, errNotFound
	}
	if err != nil {
		return CrewMember{}, fmt.Errorf("crew: get: %w", err)
	}
	return from(r), nil
}

// createCrew adds the record for a driver/attendant in the user's scope. The user row is locked FOR SHARE so a
// racing driver ↔ attendant change waits and then moves kind with it (users PATCH, SyncCrewKind).
func createCrew(ctx context.Context, b CrewRecordCreate) (*CrewMember, error) {
	p, err := auth.RequireWrite(ctx, perms.Transport)
	if err != nil {
		return nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	role, err := q.LockCrewUser(ctx, b.UserID, p.Scope())
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errUserNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("crew: lock user: %w", err)
	}
	if role != "driver" && role != "attendant" {
		return nil, errNotCrew
	}
	in, err := params(role, b.CrewRecordFields)
	if err != nil {
		return nil, err
	}
	id, err := q.CreateCrew(ctx, tenantq.CreateCrewParams{UserID: b.UserID, Kind: role, LicenceNo: in.LicenceNo,
		LicenceExpiry: in.LicenceExpiry, BadgeNo: in.BadgeNo, PoliceVerifiedOn: in.PoliceVerifiedOn,
		MedicalCheckedOn: in.MedicalCheckedOn, Status: in.Status})
	if err != nil {
		return nil, dbError(err)
	}
	m, err := find(ctx, q, p, id)
	if err != nil {
		return nil, err
	}
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "crew.created", Entity: "crew", EntityID: id,
		Summary: "Added crew record for " + m.Name, Changes: map[string]any{"after": m.Record.CrewRecordFields}}); err != nil {
		return nil, err
	}
	return &m, nil
}

// updateCrew saves the form if the record is still at the version it was loaded with.
func updateCrew(ctx context.Context, id int64, b CrewRecordUpdate) (*CrewMember, error) {
	p, err := auth.RequireWrite(ctx, perms.Transport)
	if err != nil {
		return nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	old, err := find(ctx, q, p, id)
	if err != nil {
		return nil, err
	}
	in, err := params(old.Record.Kind, b.CrewRecordFields)
	if err != nil {
		return nil, err
	}
	_, err = q.UpdateCrew(ctx, tenantq.UpdateCrewParams{LicenceNo: in.LicenceNo, LicenceExpiry: in.LicenceExpiry,
		BadgeNo: in.BadgeNo, PoliceVerifiedOn: in.PoliceVerifiedOn, MedicalCheckedOn: in.MedicalCheckedOn,
		Status: in.Status, ID: id, Version: b.Version})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errChanged
	}
	if err != nil {
		return nil, dbError(err)
	}
	m, err := find(ctx, q, p, id)
	if err != nil {
		return nil, err
	}
	summary := "Edited crew record for " + m.Name
	if old.Record.Status != m.Record.Status {
		summary = "Crew " + m.Name + " " + old.Record.Status + " → " + m.Record.Status
	}
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "crew.updated", Entity: "crew", EntityID: id,
		Summary: summary, Changes: map[string]any{
			"before": old.Record.CrewRecordFields, "after": m.Record.CrewRecordFields,
		}}); err != nil {
		return nil, err
	}
	return &m, nil
}

// stored is the record as written: blanks → null, licence normalised, dates parsed.
type stored struct {
	LicenceNo, BadgeNo                                *string
	LicenceExpiry, PoliceVerifiedOn, MedicalCheckedOn pgtype.Date
	Status                                            string
}

// params turns the form into stored values. The licence is uppercased with spaces/hyphens dropped; a driver needs
// a licence number and expiry (crew_driver_licence is the backstop).
func params(kind string, f CrewRecordFields) (stored, error) {
	out := stored{BadgeNo: optText(f.BadgeNo), Status: f.Status}
	if l := optText(f.LicenceNo); l != nil {
		n := strings.ToUpper(licenceDrop.Replace(*l))
		if !licenceRe.MatchString(n) {
			return out, errValue
		}
		out.LicenceNo = &n
	}
	var err error
	for _, d := range []struct {
		in  *string
		out *pgtype.Date
	}{{f.LicenceExpiry, &out.LicenceExpiry}, {f.PoliceVerifiedOn, &out.PoliceVerifiedOn},
		{f.MedicalCheckedOn, &out.MedicalCheckedOn}} {
		if *d.out, err = optDate(d.in); err != nil {
			return out, err
		}
	}
	if kind == "driver" && (out.LicenceNo == nil || !out.LicenceExpiry.Valid) {
		return out, errValue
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

func from(r tenantq.GetCrewRow) CrewMember {
	return CrewMember{UserID: r.UserID, CampusID: r.CampusID, Name: r.Name, Mobile: r.Mobile, Role: r.Role,
		UserActive: r.UserActive, Record: &CrewRecord{ID: r.CrewID, Kind: r.Kind, CrewRecordFields: CrewRecordFields{
			LicenceNo: r.LicenceNo, LicenceExpiry: dateOut(r.LicenceExpiry), BadgeNo: r.BadgeNo,
			PoliceVerifiedOn: dateOut(r.PoliceVerifiedOn), MedicalCheckedOn: dateOut(r.MedicalCheckedOn),
			Status: r.Status}, Version: r.Version, CreatedAt: r.CreatedAt}}
}

func fromList(r tenantq.ListCrewRow) CrewMember {
	m := CrewMember{UserID: r.UserID, CampusID: r.CampusID, Name: r.Name, Mobile: r.Mobile, Role: r.Role,
		UserActive: r.UserActive}
	if r.CrewID != nil && r.Kind != nil && r.Status != nil && r.Version != nil && r.CreatedAt != nil {
		m.Record = &CrewRecord{ID: *r.CrewID, Kind: *r.Kind, CrewRecordFields: CrewRecordFields{
			LicenceNo: r.LicenceNo, LicenceExpiry: dateOut(r.LicenceExpiry), BadgeNo: r.BadgeNo,
			PoliceVerifiedOn: dateOut(r.PoliceVerifiedOn), MedicalCheckedOn: dateOut(r.MedicalCheckedOn),
			Status: *r.Status}, Version: *r.Version, CreatedAt: *r.CreatedAt}
	}
	return m
}

// dbError maps constraint violations to 4xx (validation catches most first; Postgres is the backstop). Responses
// never carry PgError.Detail or constraint names.
func dbError(err error) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return fmt.Errorf("crew: %w", err)
	}
	switch pg.Code {
	case "23505":
		return errDuplicate
	case "23514":
		return errValue
	}
	return fmt.Errorf("crew: sqlstate %s constraint %q", pg.Code, pg.ConstraintName)
}
