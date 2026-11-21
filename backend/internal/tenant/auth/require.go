package auth

import (
	"context"
	"net/http"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/perms"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

var (
	// ErrForbidden: signed in, but the role doesn't hold the permission (docs/05 §2).
	ErrForbidden = httpx.NewError(http.StatusForbidden, "forbidden", "You don't have access to this.")
	// ErrAllCampuses: the action is on the school as a whole and needs a user who covers every campus.
	ErrAllCampuses = httpx.NewError(http.StatusForbidden, "forbidden",
		"Only a user who covers every campus can do this.")
)

// Require returns the request's principal if it holds any of anyOf (perms.*), else 403; 401 outside a signed-in
// request. Services call it first, before any query.
func Require(ctx context.Context, anyOf ...string) (*Principal, error) {
	p, ok := FromContext(ctx)
	if !ok {
		return nil, ErrUnauthenticated
	}
	for _, perm := range anyOf {
		if perms.Has(p.Role, p.Client, perm) {
			return p, nil
		}
	}
	return nil, ErrForbidden
}

// ErrReadOnly: a suspended school's or support-view session tried to change something (docs/04).
var ErrReadOnly = httpx.NewError(http.StatusLocked, "tenant_read_only", "This account is read-only.")

// RequireWrite is Require for a service that changes data: a read-only session is refused with 423 before any
// query (its READ ONLY transaction would otherwise fail the write as a 500).
func RequireWrite(ctx context.Context, anyOf ...string) (*Principal, error) {
	p, err := Require(ctx, anyOf...)
	if err != nil {
		return nil, err
	}
	if p.ReadOnly {
		return nil, ErrReadOnly
	}
	return p, nil
}

// Scope is the campus a campus-scoped user is limited to, or nil for a user who covers every campus. Queries take it
// as a filter, and a row outside it is reported as 404, as if it didn't exist (docs/05 §2).
func (p *Principal) Scope() *int64 { return p.CampusID }

// RequireAllCampuses refuses a campus-scoped user (e.g. adding a campus).
func (p *Principal) RequireAllCampuses() error {
	if p.CampusID != nil {
		return ErrAllCampuses
	}
	return nil
}

// Permissions is what p holds (GET /api/me).
func (p *Principal) Permissions() []string { return perms.Of(p.Role, p.Client) }
