package students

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
	errNotFound       = httpx.NewError(http.StatusNotFound, "not_found", "No such student.")
	errCampusNotFound = httpx.NewError(http.StatusNotFound, "not_found", "No such campus.")
	errRouteNotFound  = httpx.NewError(http.StatusNotFound, "not_found", "No such route.")
	errChanged        = httpx.NewError(http.StatusConflict, "student_changed",
		"Someone changed this student meanwhile. Reload and try again.")
	errCampusInactive = httpx.NewError(http.StatusConflict, "campus_inactive",
		"That campus is deactivated. Choose an active campus.")
	errAssignCampus = httpx.NewError(http.StatusConflict, "assignment_campus",
		"That route belongs to another campus than the student.")
	errAssignInvalid = httpx.NewError(http.StatusConflict, "assignment_invalid",
		"That route or stop is switched off, or the route runs the other way. Choose another.")
	errDuplicate          = httpx.NewError(http.StatusConflict, "duplicate", "Another student already has this admission number.")
	errStudentMobileTaken = httpx.NewError(http.StatusConflict, "duplicate", "Another active student already uses this mobile number for app login.")
	errValue              = httpx.NewError(http.StatusUnprocessableEntity, "value_invalid",
		"One of the values isn't accepted. Check the form and try again.")
	errNoTx       = errors.New("students: no request transaction")
	studentMobile = regexp.MustCompile(`^[6-9][0-9]{9}$`)
)

func queries(ctx context.Context) (*tenantq.Queries, error) {
	tx, ok := db.TxFrom(ctx)
	if !ok {
		return nil, errNoTx
	}
	return tenantq.New(tx), nil
}

func listStudents(ctx context.Context, in listIn) ([]Student, *int64, error) {
	p, err := auth.Require(ctx, perms.Transport)
	if err != nil {
		return nil, nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, nil, err
	}
	arg := tenantq.ListStudentsParams{After: in.After, Scope: p.Scope(), Lim: in.Limit + 1}
	if s := strings.TrimSpace(in.Q); s != "" {
		s = likeEscape(s)
		arg.Q = &s
	}
	if in.RouteID > 0 {
		arg.RouteID = &in.RouteID
	}
	if in.Status != "" {
		arg.Status = &in.Status
	}
	rows, err := q.ListStudents(ctx, arg)
	if err != nil {
		return nil, nil, fmt.Errorf("students: list: %w", err)
	}
	var next *int64
	if len(rows) > int(in.Limit) {
		rows = rows[:in.Limit]
		n := rows[in.Limit-1].ID
		next = &n
	}
	out := make([]Student, 0, len(rows))
	for _, r := range rows {
		out = append(out, from(r))
	}
	return out, next, nil
}

// likeEscape makes a search term match literally inside LIKE/ILIKE (backslash is the default escape).
func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func getStudent(ctx context.Context, id int64) (*Student, error) {
	p, err := auth.Require(ctx, perms.Transport)
	if err != nil {
		return nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	r, err := q.GetStudent(ctx, id, p.Scope())
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("students: get: %w", err)
	}
	s := from(r)
	if s.Card, err = activeCard(ctx, q, id); err != nil {
		return nil, err
	}
	return &s, nil
}

// onCampus checks the student may be put on campusID: inside the user's scope (else 404, as if it didn't exist) and,
// for an active student, an active campus. LockCampusActive's FOR SHARE serialises this with a deactivation (docs/05 §2).
// A left student may stay on (or be recorded on) an inactive campus.
func onCampus(ctx context.Context, q *tenantq.Queries, p *auth.Principal, campusID int64, active bool) error {
	if s := p.Scope(); s != nil && *s != campusID {
		return errCampusNotFound
	}
	isActive, err := q.LockCampusActive(ctx, campusID)
	if errors.Is(err, pgx.ErrNoRows) {
		return errCampusNotFound
	}
	if err != nil {
		return fmt.Errorf("students: lock campus: %w", err)
	}
	if active && !isActive {
		return errCampusInactive
	}
	return nil
}

// assign checks one direction's route + stop for a student on campusID. The route is locked FOR SHARE (a racing
// route edit waits) and then the stop (a stops save retiring it either sees this student → stop_in_use, or commits
// first and this reads is_active = false — docs/04, M2.1a). A left student's stops only have to exist on a route of
// the right campus and direction; for an active one route and stop must be active too.
func assign(ctx context.Context, q *tenantq.Queries, p *auth.Principal, campusID int64, active bool, direction string,
	routeID, stopID *int64) error {
	if routeID == nil {
		return nil
	}
	r, err := q.LockStudentRoute(ctx, *routeID, p.Scope())
	if errors.Is(err, pgx.ErrNoRows) {
		return errRouteNotFound
	}
	if err != nil {
		return fmt.Errorf("students: lock route: %w", err)
	}
	if r.CampusID != campusID {
		return errAssignCampus
	}
	if r.Direction != direction || (active && !r.IsActive) {
		return errAssignInvalid
	}
	stopActive, err := q.LockStudentStop(ctx, *stopID, *routeID)
	if errors.Is(err, pgx.ErrNoRows) {
		return errValue
	}
	if err != nil {
		return fmt.Errorf("students: lock stop: %w", err)
	}
	if active && !stopActive {
		return errAssignInvalid
	}
	return nil
}

// checks says which parts of the row need checking against the database.
type checks struct{ campus, to, from bool }

func (c checks) run(ctx context.Context, q *tenantq.Queries, p *auth.Principal, in tenantq.CreateStudentParams) error {
	active := in.Status == "active"
	if c.campus {
		if err := onCampus(ctx, q, p, in.CampusID, active); err != nil {
			return err
		}
	}
	if c.to {
		if err := assign(ctx, q, p, in.CampusID, active, "to_school", in.ToRouteID, in.ToStopID); err != nil {
			return err
		}
	}
	if c.from {
		if err := assign(ctx, q, p, in.CampusID, active, "from_school", in.FromRouteID, in.FromStopID); err != nil {
			return err
		}
	}
	return nil
}

func createStudent(ctx context.Context, f StudentFields) (*Student, error) {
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
	if err := (checks{campus: true, to: true, from: true}).run(ctx, q, p, in); err != nil {
		return nil, err
	}
	r, err := q.CreateStudent(ctx, in)
	if err != nil {
		return nil, dbError(err)
	}
	s := from(r)
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "student.created", Entity: "student", EntityID: s.ID,
		Summary: "Added student " + s.Name + " (" + s.AdmissionNo + ")",
		Changes: map[string]any{"after": auditFields(s.StudentFields), "has_mobile": s.Mobile != nil}}); err != nil {
		return nil, err
	}
	return &s, nil
}

// updateStudent saves the form if the student is still at the version it was loaded with. The campus and each
// direction's route + stop are checked when they changed, all of them when the student moves campus or comes back
// from left. A campus user can't move a student off their campus (→ 404).
func updateStudent(ctx context.Context, id int64, b StudentUpdate) (*Student, error) {
	p, err := auth.RequireWrite(ctx, perms.Transport)
	if err != nil {
		return nil, err
	}
	in, err := params(b.StudentFields)
	if err != nil {
		return nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	old, err := q.GetStudent(ctx, id, p.Scope())
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("students: get: %w", err)
	}
	// Everything when the campus changes or a left student comes back; otherwise only the direction that changed.
	all := old.CampusID != in.CampusID || (old.Status != "active" && in.Status == "active")
	c := checks{campus: all,
		to:   all || !same(old.ToRouteID, in.ToRouteID) || !same(old.ToStopID, in.ToStopID),
		from: all || !same(old.FromRouteID, in.FromRouteID) || !same(old.FromStopID, in.FromStopID)}
	if err := c.run(ctx, q, p, in); err != nil {
		return nil, err
	}
	r, err := q.UpdateStudent(ctx, tenantq.UpdateStudentParams{CampusID: in.CampusID, AdmissionNo: in.AdmissionNo,
		Name: in.Name, ClassName: in.ClassName, Section: in.Section, Transport: in.Transport,
		ToRouteID: in.ToRouteID, ToStopID: in.ToStopID, FromRouteID: in.FromRouteID, FromStopID: in.FromStopID,
		SpecialNeedsNote: in.SpecialNeedsNote, Status: in.Status, LeftOn: in.LeftOn,
		Mobile: in.Mobile, AppAccess: in.AppAccess, Language: in.Language,
		ID: id, Version: b.Version})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errChanged
	}
	if err != nil {
		return nil, dbError(err)
	}
	// Instant revocation (M8R.33): mobile changed, app_access off, transport off, or student no longer active.
	if !sameStr(old.Mobile, r.Mobile) || !r.AppAccess || !r.Transport || r.Status != "active" {
		if err := q.RevokeStudentSessions(ctx, &id); err != nil {
			return nil, fmt.Errorf("students: revoke sessions: %w", err)
		}
	}
	before, after := from(old), from(r)
	// Mobiles stay out of the append-only audit trail (docs/07 §3, matching guardians/service.go).
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "student.updated", Entity: "student", EntityID: id,
		Summary: summary(before, after), Changes: map[string]any{
			"before": auditFields(before.StudentFields), "after": auditFields(after.StudentFields),
			"mobile_changed": !sameStr(old.Mobile, r.Mobile),
		}}); err != nil {
		return nil, err
	}
	if err := afterStudentEdit(ctx, q, old, r); err != nil {
		return nil, err
	}
	if after.Card, err = activeCard(ctx, q, id); err != nil {
		return nil, err
	}
	return &after, nil
}

func same(a, b *int64) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

func sameStr(a, b *string) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

func auditFields(f StudentFields) StudentFields {
	f.Mobile = nil
	return f
}

func summary(before, after Student) string {
	switch {
	case before.Status != after.Status && after.Status == "left":
		return "Student " + after.Name + " (" + after.AdmissionNo + ") left"
	case before.Status != after.Status:
		return "Student " + after.Name + " (" + after.AdmissionNo + ") back to active"
	case before.CampusID != after.CampusID:
		return "Moved student " + after.Name + " (" + after.AdmissionNo + ") to another campus"
	case !same(before.ToStopID, after.ToStopID) || !same(before.FromStopID, after.FromStopID) ||
		!same(before.ToRouteID, after.ToRouteID) || !same(before.FromRouteID, after.FromRouteID):
		return "Changed the stops of " + after.Name + " (" + after.AdmissionNo + ")"
	}
	return "Edited student " + after.Name + " (" + after.AdmissionNo + ")"
}

// params turns the form into the stored values: trimmed text, admission no uppercased, blank note → null, each
// direction's route + stop both or neither, no stops without transport, left_on only for a left student,
// student login mobile/app_access/language validated (M8R.33).
func params(f StudentFields) (tenantq.CreateStudentParams, error) {
	lang := strings.TrimSpace(f.Language)
	if lang == "" {
		lang = "en"
	}
	switch lang {
	case "en", "gu", "hi":
	default:
		return tenantq.CreateStudentParams{}, errValue
	}
	mobile := optText(f.Mobile)
	if mobile != nil && !studentMobile.MatchString(*mobile) {
		return tenantq.CreateStudentParams{}, errValue
	}
	if f.AppAccess && mobile == nil {
		return tenantq.CreateStudentParams{}, errValue
	}
	out := tenantq.CreateStudentParams{CampusID: f.CampusID,
		AdmissionNo: strings.ToUpper(strings.TrimSpace(f.AdmissionNo)), Name: strings.Join(strings.Fields(f.Name), " "),
		ClassName: strings.TrimSpace(f.ClassName), Section: strings.TrimSpace(f.Section), Transport: f.Transport,
		ToRouteID: f.ToRouteID, ToStopID: f.ToStopID, FromRouteID: f.FromRouteID, FromStopID: f.FromStopID,
		SpecialNeedsNote: optText(f.SpecialNeedsNote), Status: f.Status,
		Mobile: mobile, AppAccess: f.AppAccess, Language: lang}
	if (out.ToRouteID == nil) != (out.ToStopID == nil) || (out.FromRouteID == nil) != (out.FromStopID == nil) {
		return out, errValue
	}
	if !out.Transport {
		out.ToRouteID, out.ToStopID, out.FromRouteID, out.FromStopID = nil, nil, nil, nil
	}
	if out.Status == "left" && f.LeftOn != nil && *f.LeftOn != "" {
		t, err := time.Parse(time.DateOnly, *f.LeftOn)
		if err != nil {
			return out, errValue
		}
		out.LeftOn = pgtype.Date{Time: t, Valid: true}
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

func dateOut(d pgtype.Date) *string {
	if !d.Valid {
		return nil
	}
	s := d.Time.Format(time.DateOnly)
	return &s
}

func from(r tenantq.Student) Student {
	return Student{ID: r.ID, StudentFields: StudentFields{CampusID: r.CampusID, AdmissionNo: r.AdmissionNo,
		Name: r.Name, ClassName: r.ClassName, Section: r.Section, Transport: r.Transport, ToRouteID: r.ToRouteID,
		ToStopID: r.ToStopID, FromRouteID: r.FromRouteID, FromStopID: r.FromStopID,
		SpecialNeedsNote: r.SpecialNeedsNote, Status: r.Status, LeftOn: dateOut(r.LeftOn),
		Mobile: r.Mobile, AppAccess: r.AppAccess, Language: r.Language},
		Version: r.Version, CreatedAt: r.CreatedAt}
}

// dbError maps constraint violations to 4xx (request validation and the checks above catch most first; Postgres is
// the backstop). Responses never carry PgError.Detail or constraint names.
func dbError(err error) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return fmt.Errorf("students: %w", err)
	}
	switch pg.Code {
	case "23505":
		if pg.ConstraintName == "students_active_login_mobile" {
			return errStudentMobileTaken
		}
		return errDuplicate
	case "23514", "23503":
		return errValue
	}
	return fmt.Errorf("students: sqlstate %s constraint %q", pg.Code, pg.ConstraintName)
}
