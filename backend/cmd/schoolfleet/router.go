package main

import (
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/admin/adminauth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/admin/schools"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/admin/units"
	crewincidents "github.com/Shubhamf0073/previa-school-fleet/backend/internal/driver/incidents"
	crewmarks "github.com/Shubhamf0073/previa-school-fleet/backend/internal/driver/marks"
	crewpositions "github.com/Shubhamf0073/previa-school-fleet/backend/internal/driver/positions"
	crewsos "github.com/Shubhamf0073/previa-school-fleet/backend/internal/driver/sos"
	crewtoday "github.com/Shubhamf0073/previa-school-fleet/backend/internal/driver/today"
	crewtrips "github.com/Shubhamf0073/previa-school-fleet/backend/internal/driver/trips"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/parent/actions"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/parent/family"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/features"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/live"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/student"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/absences"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/alerts"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/announcements"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/calendar"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/campuses"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/crew"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/dashboard"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/guardians"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/incidents"
	livesvc "github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/live"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/reports"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/requests"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/routes"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/settings"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/students"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/trips"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/users"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/vehicles"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

// registerAPI registers every huma operation. `schoolfleet openapi` calls it too, on a throwaway router, so it
// must not need a database or config: services get their pools from request context, not from here.
// M1.3+: register internal/{tenant,parent,driver}/* and internal/admin/* modules here.
func registerAPI(api huma.API) {
	auth.Register(api)
	campuses.Register(api)
	vehicles.Register(api)
	crew.Register(api)
	routes.Register(api)
	students.Register(api)
	guardians.Register(api)
	users.Register(api)
	calendar.Register(api)
	trips.Register(api)
	livesvc.Register(api)
	family.Register(api)
	actions.Register(api)
	student.Register(api)
	settings.Register(api)
	crewtrips.Register(api)
	crewsos.Register(api)
	crewtoday.Register(api)
	crewmarks.Register(api)
	crewpositions.Register(api)
	crewincidents.Register(api)
	alerts.Register(api)
	dashboard.Register(api)
	incidents.Register(api)
	absences.Register(api)
	requests.Register(api)
	announcements.Register(api)
	reports.Register(api)
	adminauth.Register(api)
	schools.Register(api)
	units.Register(api)
}

// mountAPI serves registerAPI's operations on r. main and the isolation walker both use it, so the walker tests
// the real middleware. rt is the Routes API client and maps browser key (zero = not configured: stops save without a
// path). lm is the api's live map (nil = empty: no positions). files is FILES_DIR (incident photos; "" = refused).
//
// Every operation runs signed in, inside one tenant transaction (db.RequestTx with the session resolver), unless
// it is listed in gate: a new route is protected by default. /api/admin/* never gets a tenant transaction: it runs
// behind the admin passkey session instead (adminauth.Middleware), and its services use the platform pool.
// sw are the product switches (config SOS_ENABLED, LIVE_LOCATION_ENABLED, BOARDING_PHOTOS_ENABLED): /api/me and
// /api/admin/me report them, and POST /api/crew/sos refuses while SOS is off.
func mountAPI(r chi.Router, d auth.Deps, a adminauth.Deps, rt routes.Deps, lm *live.Map, files string, sw features.Switches) {
	r.Group(func(r chi.Router) {
		r.Use(auth.Provide(d), routes.Provide(rt), livesvc.Provide(lm), crewincidents.Provide(files), crewpositions.Provide(nil), crewsos.Provide(sw.SOS), features.Provide(sw), gate(d, d.DB.RequestTx(d.Resolve), adminauth.Middleware(a)))
		registerAPI(httpx.NewAPI(r, apiTitle, apiVersion))
	})
}

// gate picks what runs in front of each operation. Sign-in (portal, PIN, parent OTP) resolves its own tenant from
// the school code, and set-password from its one-time link; logout needs the session but not the request transaction
// (a read-only session must still be able to end itself), and so does changing one's own PIN/password (a wrong guess
// stays counted against the daily cap although the request fails).
func gate(d auth.Deps, requestTx, admin func(http.Handler) http.Handler) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		signedIn, sessionOnly, asAdmin := requestTx(next), d.SessionOnly(next), admin(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, adminauth.PathPrefix) {
				asAdmin.ServeHTTP(w, r)
				return
			}
			switch r.URL.Path {
			case auth.PathAuthConfig, auth.PathLogin, auth.PathPIN, auth.PathStaffApp, auth.PathOTP, auth.PathOTPVerify,
				auth.PathStudentOTPSend, auth.PathStudentOTPVerify, auth.PathSetPassword:
				next.ServeHTTP(w, r)
			case auth.PathLogout, auth.PathCrewPIN, auth.PathMePassword:
				sessionOnly.ServeHTTP(w, r)
			default:
				signedIn.ServeHTTP(w, r)
			}
		})
	}
}
