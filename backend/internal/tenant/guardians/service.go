package guardians

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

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
	errNotFound        = httpx.NewError(http.StatusNotFound, "not_found", "No such guardian.")
	errStudentNotFound = httpx.NewError(http.StatusNotFound, "not_found", "No such student.")
	errChanged         = httpx.NewError(http.StatusConflict, "guardian_changed",
		"Someone changed this guardian meanwhile. Reload and try again.")
	errShared = httpx.NewError(http.StatusForbidden, "forbidden",
		"This guardian also has children on another campus. Ask a school-wide admin to change their mobile or app access.")
	errDuplicate = httpx.NewError(http.StatusConflict, "duplicate", "Another guardian already has this mobile number.")
	errValue     = httpx.NewError(http.StatusUnprocessableEntity, "value_invalid",
		"One of the values isn't accepted. Check the form and try again.")
	errTwoMobiles = httpx.NewError(http.StatusUnprocessableEntity, "value_invalid",
		"The same mobile number is listed twice.")
	errTwoPrimary = httpx.NewError(http.StatusUnprocessableEntity, "value_invalid",
		"Only one guardian can be the primary contact.")
	errAppOff = httpx.NewError(http.StatusConflict, "app_disabled",
		"This guardian can't sign in to the app. Turn app access on before inviting them.")
	errNoTx = errors.New("guardians: no request transaction")
)

func queries(ctx context.Context) (*tenantq.Queries, error) {
	tx, ok := db.TxFrom(ctx)
	if !ok {
		return nil, errNoTx
	}
	return tenantq.New(tx), nil
}

func listGuardians(ctx context.Context, in listIn) ([]GuardianListItem, *int64, error) {
	p, err := auth.Require(ctx, perms.Transport)
	if err != nil {
		return nil, nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, nil, err
	}
	var search *string
	if s := strings.TrimSpace(in.Q); s != "" {
		s = likeEscape(s)
		search = &s
	}
	rows, err := q.ListGuardians(ctx, p.Scope(), in.After, search, in.Limit+1)
	if err != nil {
		return nil, nil, fmt.Errorf("guardians: list: %w", err)
	}
	var next *int64
	if len(rows) > int(in.Limit) {
		rows = rows[:in.Limit]
		n := rows[in.Limit-1].ID
		next = &n
	}
	out := make([]GuardianListItem, 0, len(rows))
	for _, r := range rows {
		out = append(out, GuardianListItem{Guardian: Guardian{ID: r.ID, GuardianFields: GuardianFields{Name: r.Name,
			Mobile: r.Mobile, Language: r.Language, AppEnabled: r.AppEnabled}, Version: r.Version,
			CreatedAt: r.CreatedAt}, Children: r.Children})
	}
	return out, next, nil
}

// likeEscape makes a search term match literally inside LIKE/ILIKE (backslash is the default escape).
func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func getGuardian(ctx context.Context, id int64) (*GuardianDetail, error) {
	p, err := auth.Require(ctx, perms.Transport)
	if err != nil {
		return nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	r, err := q.GetGuardian(ctx, id, p.Scope())
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("guardians: get: %w", err)
	}
	kids, err := q.GuardianChildren(ctx, id, p.Scope())
	if err != nil {
		return nil, fmt.Errorf("guardians: children: %w", err)
	}
	d := GuardianDetail{Guardian: Guardian{ID: r.ID, GuardianFields: GuardianFields{Name: r.Name, Mobile: r.Mobile,
		Language: r.Language, AppEnabled: r.AppEnabled}, Version: r.Version, CreatedAt: r.CreatedAt},
		Children: make([]GuardianChild, 0, len(kids))}
	for _, k := range kids {
		d.Children = append(d.Children, GuardianChild{StudentID: k.StudentID, Name: k.Name, AdmissionNo: k.AdmissionNo,
			Relation: k.Relation, IsPrimary: k.IsPrimary, CanPickup: k.CanPickup})
	}
	return &d, nil
}

// updateGuardian saves the form if the guardian is still at the version it was loaded with. A new mobile (the
// parent-app login) or switching the app off ends the guardian's sessions in the same transaction.
func updateGuardian(ctx context.Context, id int64, b GuardianUpdate) (*Guardian, error) {
	p, err := auth.RequireWrite(ctx, perms.Transport)
	if err != nil {
		return nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	old, err := q.GetGuardian(ctx, id, p.Scope())
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("guardians: get: %w", err)
	}
	// A campus user may change a guardian's login (mobile, app access) only while the guardian has no current link
	// on another campus; UpdateGuardian repeats the rule, so a link made meanwhile can't slip past it.
	login := b.Mobile != old.Mobile || b.AppEnabled != old.AppEnabled
	shared := func() (bool, error) {
		if !login || p.Scope() == nil {
			return false, nil
		}
		v, err := q.GuardianLinkedElsewhere(ctx, id, *p.Scope())
		if err != nil {
			return false, fmt.Errorf("guardians: linked elsewhere: %w", err)
		}
		return v, nil
	}
	if sh, err := shared(); err != nil {
		return nil, err
	} else if sh {
		return nil, errShared
	}
	r, err := q.UpdateGuardian(ctx, tenantq.UpdateGuardianParams{Name: cleanName(b.Name), Mobile: b.Mobile,
		Language: b.Language, AppEnabled: b.AppEnabled, ID: id, Version: b.Version, Scope: p.Scope()})
	if errors.Is(err, pgx.ErrNoRows) {
		if sh, err := shared(); err != nil {
			return nil, err
		} else if sh {
			return nil, errShared
		}
		return nil, errChanged
	}
	if err != nil {
		return nil, dbError(err)
	}
	ended := int64(0)
	if r.Mobile != old.Mobile || (old.AppEnabled && !r.AppEnabled) {
		if ended, err = q.EndGuardianSessions(ctx, &id); err != nil {
			return nil, fmt.Errorf("guardians: end sessions: %w", err)
		}
	}
	// Mobiles stay out of the audit trail (docs/07 §3); a changed mobile is recorded as a flag.
	type view struct {
		Name       string `json:"name"`
		Language   string `json:"language"`
		AppEnabled bool   `json:"app_enabled"`
	}
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "guardian.updated", Entity: "guardian", EntityID: id,
		Summary: "Edited guardian " + r.Name, Changes: map[string]any{
			"before":         view{old.Name, old.Language, old.AppEnabled},
			"after":          view{r.Name, r.Language, r.AppEnabled},
			"mobile_changed": r.Mobile != old.Mobile, "sessions_ended": ended,
		}}); err != nil {
		return nil, err
	}
	g := Guardian{ID: r.ID, GuardianFields: GuardianFields{Name: r.Name, Mobile: r.Mobile, Language: r.Language,
		AppEnabled: r.AppEnabled}, Version: r.Version, CreatedAt: r.CreatedAt}
	return &g, nil
}

// inviteGuardian queues the invite SMS for a guardian in scope who may use the app. The link and QR carry only the
// school code (no per-guardian token); the SMS is deduplicated per guardian per IST day in the outbox.
func inviteGuardian(ctx context.Context, id int64) (*Invite, error) {
	p, err := auth.RequireWrite(ctx, perms.Transport)
	if err != nil {
		return nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	g, err := q.GetGuardian(ctx, id, p.Scope())
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("guardians: get: %w", err)
	}
	if !g.AppEnabled {
		return nil, errAppOff
	}
	n, err := q.QueueInviteSMS(ctx, &id)
	if err != nil {
		return nil, fmt.Errorf("guardians: queue invite: %w", err)
	}
	if n == 1 {
		if err := audit.Record(ctx, q, p, audit.Entry{Action: "guardian.invited", Entity: "guardian", EntityID: id,
			Summary: "Sent the app invite to " + g.Name}); err != nil {
			return nil, err
		}
	}
	return &Invite{Path: "/i/" + p.TenantCode, Queued: n == 1}, nil
}

func studentLinks(ctx context.Context, studentID int64) ([]StudentGuardian, error) {
	p, err := auth.Require(ctx, perms.Transport)
	if err != nil {
		return nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := q.GetStudent(ctx, studentID, p.Scope()); errors.Is(err, pgx.ErrNoRows) {
		return nil, errStudentNotFound
	} else if err != nil {
		return nil, fmt.Errorf("guardians: student: %w", err)
	}
	return links(ctx, q, studentID)
}

func links(ctx context.Context, q *tenantq.Queries, studentID int64) ([]StudentGuardian, error) {
	rows, err := q.StudentGuardians(ctx, studentID)
	if err != nil {
		return nil, fmt.Errorf("guardians: student links: %w", err)
	}
	out := make([]StudentGuardian, 0, len(rows))
	for _, r := range rows {
		out = append(out, StudentGuardian{Guardian: GuardianSummary{ID: r.ID, Name: r.Name, Mobile: r.Mobile,
			Language: r.Language, AppEnabled: r.AppEnabled}, Relation: r.Relation, IsPrimary: r.IsPrimary,
			CanPickup: r.CanPickup})
	}
	return out, nil
}

// setStudentLinks replaces a student's guardians. The student row is locked first, so two saves of the same
// student run one after the other. Each mobile resolves to the school's guardian (made if new, else linked as
// stored); guardians left out are unlinked (is_active false — sf_app has no DELETE).
func setStudentLinks(ctx context.Context, studentID int64, in []StudentGuardianIn) ([]StudentGuardian, error) {
	p, err := auth.RequireWrite(ctx, perms.Transport)
	if err != nil {
		return nil, err
	}
	if err := validate(in); err != nil {
		return nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	st, err := q.LockStudentForGuardians(ctx, studentID, p.Scope())
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errStudentNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("guardians: lock student: %w", err)
	}
	before, err := links(ctx, q, studentID)
	if err != nil {
		return nil, err
	}
	if err := confirmKnown(ctx, q, studentID, in); err != nil {
		return nil, err
	}
	ids := make([]int64, len(in))
	for i, l := range in {
		if ids[i], err = resolve(ctx, q, l); err != nil {
			return nil, err
		}
	}
	if err := q.ResetStudentGuardians(ctx, ids, studentID); err != nil {
		return nil, fmt.Errorf("guardians: reset links: %w", err)
	}
	for i, l := range in {
		if err := q.UpsertStudentGuardian(ctx, tenantq.UpsertStudentGuardianParams{StudentID: studentID,
			GuardianID: ids[i], Relation: l.Relation, IsPrimary: l.IsPrimary, CanPickup: l.CanPickup}); err != nil {
			return nil, dbError(err)
		}
	}
	after, err := links(ctx, q, studentID)
	if err != nil {
		return nil, err
	}
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "student.guardians_set", Entity: "student",
		EntityID: studentID, Summary: "Set the guardians of " + st.Name + " (" + st.AdmissionNo + ")",
		Changes: map[string]any{"before": auditLinks(before), "after": auditLinks(after)}}); err != nil {
		return nil, err
	}
	return after, nil
}

// validate checks the save as a whole: distinct mobiles, at most one primary.
func validate(in []StudentGuardianIn) error {
	seen := make(map[string]bool, len(in))
	primary := 0
	for _, l := range in {
		if seen[l.Mobile] {
			return errTwoMobiles
		}
		seen[l.Mobile] = true
		if l.IsPrimary {
			primary++
		}
	}
	if primary > 1 {
		return errTwoPrimary
	}
	return nil
}

// confirmKnown refuses (409 guardian_exists) a mobile the school already has, not yet linked to this student, whose
// stored name differs from the typed one, unless the entry says link_existing: a one-digit typo matching another
// family's number would otherwise give that parent this child. The message names each stored guardian (the accepted
// in-school disclosure, docs/04) so the portal can ask and resend.
func confirmKnown(ctx context.Context, q *tenantq.Queries, studentID int64, in []StudentGuardianIn) error {
	if len(in) == 0 {
		return nil
	}
	mobiles := make([]string, len(in))
	for i, l := range in {
		mobiles[i] = l.Mobile
	}
	known, err := q.KnownGuardians(ctx, studentID, mobiles)
	if err != nil {
		return fmt.Errorf("guardians: known: %w", err)
	}
	byMobile := make(map[string]tenantq.KnownGuardiansRow, len(known))
	for _, k := range known {
		byMobile[k.Mobile] = k
	}
	var clash []string
	for _, l := range in {
		k, ok := byMobile[l.Mobile]
		if !ok || k.Linked || l.LinkExisting || sameName(k.Name, l.Name) {
			continue
		}
		clash = append(clash, l.Mobile+" is "+k.Name)
	}
	if len(clash) == 0 {
		return nil
	}
	return httpx.NewError(http.StatusConflict, "guardian_exists", "The school already has "+
		strings.Join(clash, "; ")+". Check the number, or confirm to link them as they are.")
}

// sameName compares names ignoring case and spacing.
func sameName(a, b string) bool { return strings.EqualFold(cleanName(a), cleanName(b)) }

// resolve returns the school's guardian for l.Mobile, making one with l's name and language if the mobile is new.
func resolve(ctx context.Context, q *tenantq.Queries, l StudentGuardianIn) (int64, error) {
	lang := l.Language
	if lang == "" {
		lang = "en"
	}
	made, err := q.CreateGuardianIfNew(ctx, cleanName(l.Name), l.Mobile, lang)
	if err != nil {
		return 0, dbError(err)
	}
	if len(made) == 1 {
		return made[0], nil
	}
	id, err := q.GuardianByMobile(ctx, l.Mobile)
	if err != nil {
		return 0, fmt.Errorf("guardians: by mobile: %w", err)
	}
	return id, nil
}

// auditLinks keeps guardian ids and flags; names and mobiles stay out of the audit trail.
func auditLinks(ls []StudentGuardian) []map[string]any {
	out := make([]map[string]any, 0, len(ls))
	for _, l := range ls {
		out = append(out, map[string]any{"guardian_id": l.Guardian.ID, "relation": l.Relation,
			"is_primary": l.IsPrimary, "can_pickup": l.CanPickup})
	}
	return out
}

func cleanName(s string) string { return strings.Join(strings.Fields(s), " ") }

// dbError maps constraint violations to 4xx (validation catches most first; Postgres is the backstop). Responses
// never carry PgError.GuardianDetail or constraint names.
func dbError(err error) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return fmt.Errorf("guardians: %w", err)
	}
	switch pg.Code {
	case "23505":
		if pg.ConstraintName == "student_guardians_one_primary" {
			return errTwoPrimary
		}
		return errDuplicate
	case "23514", "23503":
		return errValue
	}
	return fmt.Errorf("guardians: sqlstate %s constraint %q", pg.Code, pg.ConstraintName)
}
