package users

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"slices"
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
	errNotFound       = httpx.NewError(http.StatusNotFound, "not_found", "No such user.")
	errCampusNotFound = httpx.NewError(http.StatusNotFound, "not_found", "No such campus.")
	errChanged        = httpx.NewError(http.StatusConflict, "user_changed",
		"Someone changed this user meanwhile. Reload and try again.")
	errCampusInactive = httpx.NewError(http.StatusConflict, "campus_inactive",
		"That campus is deactivated. Choose an active campus.")
	errDuplicate = httpx.NewError(http.StatusConflict, "duplicate", "Another user already has this mobile number.")
	errLastOwner = httpx.NewError(http.StatusConflict, "last_owner",
		"This is the school's only active owner. Make someone else an owner first.")
	errNoLink = httpx.NewError(http.StatusConflict, "user_kind",
		"Password links are for active owners, admins and transport managers.")
	errNoPIN = httpx.NewError(http.StatusConflict, "user_kind", "PINs are for active drivers and attendants.")
	errValue = httpx.NewError(http.StatusUnprocessableEntity, "value_invalid",
		"One of the values isn't accepted. Check the form and try again.")
	errLicence = httpx.NewError(http.StatusUnprocessableEntity, "licence_required",
		"A driver needs a licence number and expiry. Add them to the crew record (Fleet → Crew) first.")
	errNoTx = errors.New("users: no request transaction")
)

func queries(ctx context.Context) (*tenantq.Queries, error) {
	tx, ok := db.TxFrom(ctx)
	if !ok {
		return nil, errNoTx
	}
	return tenantq.New(tx), nil
}

func actorOf(p *auth.Principal) actor { return actor{ID: p.UserID, Role: p.Role, Campus: p.CampusID} }

func listUsers(ctx context.Context, after int64, limit int32) ([]User, *int64, error) {
	p, err := auth.Require(ctx, perms.Settings)
	if err != nil {
		return nil, nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, nil, err
	}
	rows, err := q.ListUsers(ctx, after, p.Scope(), limit+1)
	if err != nil {
		return nil, nil, fmt.Errorf("users: list: %w", err)
	}
	var next *int64
	if len(rows) > int(limit) {
		rows = rows[:limit]
		n := rows[limit-1].ID
		next = &n
	}
	out := make([]User, 0, len(rows))
	for _, r := range rows {
		out = append(out, from(tenantq.GetUserRow(r)))
	}
	return out, next, nil
}

func getUser(ctx context.Context, id int64) (*User, error) {
	p, err := auth.Require(ctx, perms.Settings)
	if err != nil {
		return nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	u, err := find(ctx, q, p, id)
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// find loads a user in the actor's scope (else 404).
func find(ctx context.Context, q *tenantq.Queries, p *auth.Principal, id int64) (User, error) {
	r, err := q.GetUser(ctx, id, p.Scope())
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, errNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("users: get: %w", err)
	}
	return from(r), nil
}

// lockCampus: a user put on a campus needs it active; FOR SHARE serialises with its deactivation (docs/05 §2).
func lockCampus(ctx context.Context, q *tenantq.Queries, campusID *int64) error {
	if campusID == nil {
		return nil
	}
	active, err := q.LockCampusActive(ctx, *campusID)
	if errors.Is(err, pgx.ErrNoRows) {
		return errCampusNotFound
	}
	if err != nil {
		return fmt.Errorf("users: lock campus: %w", err)
	}
	if !active {
		return errCampusInactive
	}
	return nil
}

func createUser(ctx context.Context, f UserFields) (*Issued, error) {
	p, err := auth.RequireWrite(ctx, perms.Settings)
	if err != nil {
		return nil, err
	}
	f, err = clean(f)
	if err != nil {
		return nil, err
	}
	if err := checkCreate(actorOf(p), shape{Role: f.Role, Campus: f.CampusID, Active: true}); err != nil {
		return nil, err
	}
	// Argon2 first, so the campus lock below isn't held through the hash.
	in := tenantq.CreateUserParams{CampusID: f.CampusID, Name: f.Name, Mobile: f.Mobile, Email: f.Email, Role: f.Role}
	var pin *string
	if isCrew(f.Role) {
		plain, hash, err := auth.NewPIN(ctx)
		if err != nil {
			return nil, err
		}
		pin, in.PinHash = &plain, &hash
	} else {
		hash, err := auth.UnusablePasswordHash(ctx)
		if err != nil {
			return nil, err
		}
		in.PasswordHash = &hash
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	if err := lockCampus(ctx, q, f.CampusID); err != nil {
		return nil, err
	}
	id, err := q.CreateUser(ctx, in)
	if err != nil {
		return nil, dbError(err)
	}
	out := &Issued{PIN: pin}
	if !isCrew(f.Role) {
		if out.Link, err = link(ctx, q, p, id); err != nil {
			return nil, err
		}
	}
	if out.User, err = find(ctx, q, p, id); err != nil {
		return nil, err
	}
	how := "a one-time set-password link"
	if pin != nil {
		how = "a PIN"
	}
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "user.created", Entity: "user", EntityID: id,
		Summary: "Added " + roleName(f.Role) + " " + f.Name + " (issued " + how + ")",
		Changes: map[string]any{"after": snapshot(out.User)}}); err != nil {
		return nil, err
	}
	return out, nil
}

// updateUser saves the form if the user is still at the version it was loaded with. Deactivating ends the user's
// sessions and spends their links; reactivating drops the old secret for a new link or PIN.
func updateUser(ctx context.Context, id int64, b UserUpdate) (*Issued, error) {
	p, err := auth.RequireWrite(ctx, perms.Settings)
	if err != nil {
		return nil, err
	}
	f, err := clean(b.UserFields)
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
	before := shape{Role: old.Role, Campus: old.CampusID, Active: old.IsActive}
	after := shape{Role: f.Role, Campus: f.CampusID, Active: b.IsActive}
	if err := checkUpdate(actorOf(p), id, before, after); err != nil {
		return nil, err
	}
	// A reactivation's new secret is hashed before the campus/owner locks are taken.
	var newPIN, newPINHash, newPwHash string
	if !before.Active && after.Active {
		if isCrew(after.Role) {
			newPIN, newPINHash, err = auth.NewPIN(ctx)
		} else {
			newPwHash, err = auth.UnusablePasswordHash(ctx)
		}
		if err != nil {
			return nil, err
		}
	}
	if after.Active && (!sameCampus(before.Campus, after.Campus) || !before.Active) {
		if err := lockCampus(ctx, q, after.Campus); err != nil {
			return nil, err
		}
	}
	if losesOwner(before, after) {
		owners, err := q.LockActiveOwners(ctx)
		if err != nil {
			return nil, fmt.Errorf("users: lock owners: %w", err)
		}
		// After the lock, a concurrent demotion has committed or not: the list is the truth.
		if slices.Contains(owners, id) && len(owners) <= 1 {
			return nil, errLastOwner
		}
	}
	_, err = q.UpdateUser(ctx, tenantq.UpdateUserParams{CampusID: f.CampusID, Name: f.Name, Mobile: f.Mobile,
		Email: f.Email, Role: f.Role, IsActive: b.IsActive, ID: id, Version: b.Version})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errChanged
	}
	if err != nil {
		return nil, dbError(err)
	}
	// Driver ↔ attendant: the crew record's kind follows (docs/05 §2); a driver needs a licence on it.
	if isCrew(after.Role) && before.Role != after.Role {
		if _, err := q.SyncCrewKind(ctx, after.Role, id); err != nil {
			var pg *pgconn.PgError
			if errors.As(err, &pg) && pg.Code == "23514" {
				return nil, errLicence
			}
			return nil, fmt.Errorf("users: sync crew kind: %w", err)
		}
	}
	out := &Issued{}
	extra := map[string]any{}
	switch {
	case before.Active && !after.Active:
		sessions, err := q.EndUserSessions(ctx, &id)
		if err != nil {
			return nil, fmt.Errorf("users: end sessions: %w", err)
		}
		links, err := q.SpendUserLinks(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("users: spend links: %w", err)
		}
		extra["sessions_revoked"], extra["links_cancelled"] = sessions, links
	case !before.Active && after.Active && isCrew(after.Role):
		if err := q.SetUserPIN(ctx, &newPINHash, id); err != nil {
			return nil, fmt.Errorf("users: set pin: %w", err)
		}
		out.PIN = &newPIN
		extra["issued"] = "pin"
	case !before.Active && after.Active:
		if err := q.ResetUserPassword(ctx, &newPwHash, id); err != nil {
			return nil, fmt.Errorf("users: reset password: %w", err)
		}
		if out.Link, err = link(ctx, q, p, id); err != nil {
			return nil, err
		}
		extra["issued"] = "password_link"
	}
	if out.User, err = find(ctx, q, p, id); err != nil {
		return nil, err
	}
	changes := map[string]any{"before": snapshot(old), "after": snapshot(out.User)}
	for k, v := range extra {
		changes[k] = v
	}
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "user.updated", Entity: "user", EntityID: id,
		Summary: summary(old, out.User), Changes: changes}); err != nil {
		return nil, err
	}
	return out, nil
}

// issueLink replaces a portal user's set-password links with a new one. Only someone at or above the user's role may
// (the link is shown to them).
func issueLink(ctx context.Context, id int64) (*Link, error) {
	p, err := auth.RequireWrite(ctx, perms.Settings)
	if err != nil {
		return nil, err
	}
	q, err := queries(ctx)
	if err != nil {
		return nil, err
	}
	u, err := find(ctx, q, p, id)
	if err != nil {
		return nil, err
	}
	if outranks(u.Role, p.Role) {
		return nil, errForbidden
	}
	if isCrew(u.Role) || !u.IsActive {
		return nil, errNoLink
	}
	l, err := link(ctx, q, p, id)
	if err != nil {
		return nil, err
	}
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "user.password_link_issued", Entity: "user", EntityID: id,
		Summary: "Issued a one-time set-password link for " + u.Name}); err != nil {
		return nil, err
	}
	return l, nil
}

// resetPIN gives a driver/attendant a new PIN and signs them out everywhere.
func resetPIN(ctx context.Context, id int64) (string, error) {
	p, err := auth.RequireWrite(ctx, perms.Settings)
	if err != nil {
		return "", err
	}
	q, err := queries(ctx)
	if err != nil {
		return "", err
	}
	u, err := find(ctx, q, p, id)
	if err != nil {
		return "", err
	}
	if !isCrew(u.Role) || !u.IsActive {
		return "", errNoPIN
	}
	pin, err := setPIN(ctx, q, id)
	if err != nil {
		return "", err
	}
	sessions, err := q.EndUserSessions(ctx, &id)
	if err != nil {
		return "", fmt.Errorf("users: end sessions: %w", err)
	}
	if err := audit.Record(ctx, q, p, audit.Entry{Action: "user.pin_reset", Entity: "user", EntityID: id,
		Summary: "Reset the PIN of " + u.Name, Changes: map[string]any{"sessions_revoked": sessions}}); err != nil {
		return "", err
	}
	return pin, nil
}

func setPIN(ctx context.Context, q *tenantq.Queries, id int64) (string, error) {
	pin, hash, err := auth.NewPIN(ctx)
	if err != nil {
		return "", err
	}
	if err := q.SetUserPIN(ctx, &hash, id); err != nil {
		return "", fmt.Errorf("users: set pin: %w", err)
	}
	return pin, nil
}

// link spends the user's live links and issues a new one (no row → crew or inactive).
func link(ctx context.Context, q *tenantq.Queries, p *auth.Principal, id int64) (*Link, error) {
	l, err := auth.NewSecretLink(ctx, p)
	if err != nil {
		return nil, err
	}
	if _, err := q.SpendUserLinks(ctx, id); err != nil {
		return nil, fmt.Errorf("users: spend links: %w", err)
	}
	exp, err := q.CreateUserLink(ctx, l.TokenHash, auth.LinkHours, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNoLink
	}
	if err != nil {
		return nil, fmt.Errorf("users: create link: %w", err)
	}
	return &Link{URL: l.URL, ExpiresAt: exp}, nil
}

// clean trims the form; a blank email is null.
func clean(f UserFields) (UserFields, error) {
	f.Name = strings.TrimSpace(f.Name)
	if f.Name == "" {
		return f, errValue
	}
	if f.Email != nil {
		e := strings.TrimSpace(*f.Email)
		if e == "" {
			f.Email = nil
			return f, nil
		}
		a, err := mail.ParseAddress(e)
		if err != nil || a.Name != "" || a.Address != e {
			return f, errValue
		}
		f.Email = &e
	}
	return f, nil
}

var roleNames = map[string]string{"owner": "owner", "admin": "admin", "transport_manager": "transport manager",
	"driver": "driver", "attendant": "attendant"}

func roleName(r string) string { return roleNames[r] }

func summary(before, after User) string {
	switch {
	case before.IsActive && !after.IsActive:
		return "Deactivated " + after.Name + " (sessions ended)"
	case !before.IsActive && after.IsActive:
		return "Reactivated " + after.Name + " with a new password link / PIN"
	case before.Role != after.Role:
		return "Changed " + after.Name + " from " + roleName(before.Role) + " to " + roleName(after.Role)
	case !sameCampus(before.CampusID, after.CampusID):
		return "Moved " + after.Name + " to another campus"
	}
	return "Edited " + after.Name
}

// snapshot is the audited view of a user: no secrets.
func snapshot(u User) map[string]any {
	return map[string]any{"campus_id": u.CampusID, "name": u.Name, "mobile": u.Mobile, "email": u.Email,
		"role": u.Role, "is_active": u.IsActive}
}

func from(r tenantq.GetUserRow) User {
	return User{ID: r.ID, UserFields: UserFields{CampusID: r.CampusID, Name: r.Name, Mobile: r.Mobile, Email: r.Email,
		Role: r.Role}, SecretSet: !r.MustChangeSecret, IsActive: r.IsActive, Version: r.Version, CreatedAt: r.CreatedAt}
}

// dbError maps constraint violations to 4xx. Responses never carry PgError.Detail or constraint names.
func dbError(err error) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return fmt.Errorf("users: %w", err)
	}
	switch pg.Code {
	case "23505":
		return errDuplicate
	case "23514":
		return errValue
	}
	return fmt.Errorf("users: sqlstate %s constraint %q", pg.Code, pg.ConstraintName)
}
