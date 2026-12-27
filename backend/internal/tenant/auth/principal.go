package auth

import (
	"context"
	"net/netip"
)

// Clients (sessions.client).
const (
	ClientWeb        = "web"
	ClientDriverApp  = "driver_app"
	ClientParentApp  = "parent_app"
	ClientStaffApp   = "staff_app"   // owner, admin, transport manager in the app: alerts inbox and pushes (M8R.27)
	ClientStudentApp = "student_app" // student mobile app (M8R.33, A40)
)

// Principal is who a request is signed in as, from the session row. Handlers read it with FromContext; it is set
// only by the session resolver, never from request input.
type Principal struct {
	SessionID   int64
	TenantID    int64
	Client      string
	UserID      int64 // staff or crew user; 0 for guardian/student
	GuardianID  int64 // parent; 0 for staff/crew/student
	StudentID   int64 // student app; 0 for staff/crew/guardian (M8R.33)
	Role        string
	CampusID    *int64 // campus-scoped staff; nil = all campuses
	Name        string
	AdmissionNo string // populated when StudentID != 0
	ClassName   string // populated when StudentID != 0
	Section     string // populated when StudentID != 0
	// MustChangeSecret: the user still has the PIN an admin set; the app shows only the change-PIN screen until then.
	MustChangeSecret bool
	// ReadOnly: Previa support view or a suspended school. The request transaction is READ ONLY.
	ReadOnly              bool
	TenantCode            string
	TenantName            string
	TenantInstitutionKind string // "school", "university", or "trust" (M8R.32)
	// IP is this request's client address (X-Forwarded-For only from the Nginx hop), for the audit log. It comes
	// from the connection, not the session; nil if it couldn't be read.
	IP *netip.Addr
}

type principalKey struct{}

// FromContext returns the request's principal, or false outside an authenticated request.
func FromContext(ctx context.Context) (*Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(*Principal)
	return p, ok && p != nil
}

func withPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}
