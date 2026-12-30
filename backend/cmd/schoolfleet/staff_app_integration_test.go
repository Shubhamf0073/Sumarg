//go:build integration

package main

import (
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/absences"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/alerts"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/dashboard"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/requests"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/worker"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/argon2id"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

// Staff in the app (M8R.27, docs/02 A36): owners, admins and transport managers sign in to the app with their portal
// password; the session is bound to the install, lasts 7 days without renewal (human decision 2026-12-21) and
// reaches the alerts inbox only (perms.StaffAlerts).

func staffAppCall(code, mobile, pass, install string) call {
	return call{method: http.MethodPost, path: auth.PathStaffApp,
		body: map[string]string{"school_code": code, "mobile": mobile, "password": pass, "install_id": install}}
}

// staffAppSession signs mobile of s in to the staff app on install and returns the token.
func (e *authEnv) staffAppSession(t *testing.T, s school, mobile, install string) string {
	t.Helper()
	r := e.do(t, staffAppCall(s.code, mobile, ownerPass, install))
	if r.code != http.StatusOK {
		t.Fatalf("staff app login: %d %s", r.code, r.raw)
	}
	tok, _ := r.body["token"].(string)
	if tok == "" {
		t.Fatalf("staff app login: no token in %s", r.raw)
	}
	return tok
}

// staffAppUser adds a portal user (role, campus nil = all campuses) with ownerPass to s and returns their mobile.
func (e *authEnv) staffAppUser(t *testing.T, s school, role string, campus *int64) string {
	t.Helper()
	mobile := randomMobile(t)
	pw, err := argon2id.Hash(ownerPass)
	if err != nil {
		t.Fatal(err)
	}
	e.exec(t, `INSERT INTO users (tenant_id, campus_id, name, mobile, role, password_hash, must_change_secret)
		VALUES ($1, $2, $3, $4, $5, $6, false)`, s.id, campus, role, mobile, role, pw)
	return mobile
}

// ownPasswords marks the seeded owners as having set their own password (the set-password link clears
// must_change_secret; the seed keeps the column's default, true, which the staff app refuses).
func (e *authEnv) ownPasswords(t *testing.T, schools ...school) {
	t.Helper()
	for _, s := range schools {
		e.exec(t, `UPDATE users SET must_change_secret = false WHERE id = $1`, s.ownerID)
	}
}

func appCall(tok, install, method, path string, body any) call {
	c := bearer(tok, install, path)
	c.method, c.body = method, body
	return c
}

func TestStaffAppSignIn(t *testing.T) {
	e, a, b := newAuthEnv(t)
	e.ownPasswords(t, a, b)
	r := e.do(t, staffAppCall(a.code, ownerMobile, ownerPass, installOne))
	wantCode(t, "staff app", r, http.StatusOK, "")
	tok, _ := r.body["token"].(string)
	user, _ := r.body["user"].(map[string]any)
	perms, _ := r.body["permissions"].([]any)
	if !strings.HasPrefix(tok, fmt.Sprint(a.id)+".") || user["role"] != "owner" || r.body["client"] != "staff_app" ||
		len(perms) != 1 || perms[0] != "staff_alerts" {
		t.Fatalf("staff app login: %s", r.raw)
	}
	if len(r.cookies) != 0 {
		t.Fatal("app login set cookies")
	}

	// Bound to the install like the crew's session.
	wantCode(t, "bearer + install", e.do(t, meWithBearer(tok, installOne)), http.StatusOK, "")
	wantCode(t, "no install header", e.do(t, meWithBearer(tok, "")), http.StatusUnauthorized, "unauthenticated")
	wantCode(t, "other install", e.do(t, meWithBearer(tok, installTwo)), http.StatusUnauthorized, "unauthenticated")
	wantCode(t, "app token as cookie", e.do(t, meWithCookie(&http.Cookie{Name: auth.SessionCookie, Value: tok})),
		http.StatusUnauthorized, "unauthenticated")

	// Wrong secret, a driver with their PIN, an unknown mobile: one 401.
	for name, c := range map[string]call{
		"wrong password": staffAppCall(a.code, ownerMobile, "not the password", installOne),
		"driver":         staffAppCall(a.code, driverMobile, driverPIN, installOne),
		"unknown mobile": staffAppCall(a.code, "9899999999", ownerPass, installOne),
		"other school":   staffAppCall("no-such-school", ownerMobile, ownerPass, installOne),
	} {
		c.remote = "203.0.113.9" // its own backoff key: these failures don't slow the logins below
		wantCode(t, name, e.do(t, c), http.StatusUnauthorized, "bad_credentials")
	}

	// One staff app session per user: a new phone logs the old one out. The portal session and the same mobile's
	// account in school B are untouched.
	sid, _ := e.portalSession(t, a)
	otherSchool := e.staffAppSession(t, b, ownerMobile, installOne)
	second := e.staffAppSession(t, a, ownerMobile, installTwo)
	wantCode(t, "old phone", e.do(t, meWithBearer(tok, installOne)), http.StatusUnauthorized, "unauthenticated")
	wantCode(t, "new phone", e.do(t, meWithBearer(second, installTwo)), http.StatusOK, "")
	wantCode(t, "portal", e.do(t, meWithCookie(sid)), http.StatusOK, "")
	wantCode(t, "school B", e.do(t, meWithBearer(otherSchool, installOne)), http.StatusOK, "")

	// 7 days, not renewed on use (the portal's absolute end).
	days := func() float64 {
		var d float64
		e.q(t, `SELECT extract(epoch FROM expires_at - now()) / 86400 FROM sessions
			WHERE tenant_id = $1 AND user_id = $2 AND client = 'staff_app' AND revoked_at IS NULL`, &d, a.id, a.ownerID)
		return d
	}
	if d := days(); d < 6.99 || d > 7.01 {
		t.Fatalf("staff app session ends in %.2f days, want 7", d)
	}
	e.exec(t, `UPDATE sessions SET last_seen_at = now() - interval '2 days', expires_at = now() + interval '5 days'
		WHERE tenant_id = $1 AND user_id = $2 AND client = 'staff_app' AND revoked_at IS NULL`, a.id, a.ownerID)
	wantCode(t, "me", e.do(t, meWithBearer(second, installTwo)), http.StatusOK, "")
	if d := days(); d > 5.01 {
		t.Fatalf("staff app session renewed on use: ends in %.2f days", d)
	}
	e.exec(t, `UPDATE sessions SET expires_at = now() - interval '1 second'
		WHERE tenant_id = $1 AND user_id = $2 AND client = 'staff_app' AND revoked_at IS NULL`, a.id, a.ownerID)
	wantCode(t, "expired", e.do(t, meWithBearer(second, installTwo)), http.StatusUnauthorized, "unauthenticated")

	// A password an admin set (must_change_secret): the right password gets no session, a live one only /me and
	// logout.
	live := e.staffAppSession(t, b, ownerMobile, installTwo)
	e.exec(t, `UPDATE users SET must_change_secret = true WHERE id = $1`, b.ownerID)
	var before int
	e.q(t, `SELECT count(*) FROM sessions WHERE tenant_id = $1 AND user_id = $2`, &before, b.id, b.ownerID)
	wantCode(t, "admin-set password", e.do(t, staffAppCall(b.code, ownerMobile, ownerPass, installOne)),
		http.StatusForbidden, "secret_change_required")
	var after int
	e.q(t, `SELECT count(*) FROM sessions WHERE tenant_id = $1 AND user_id = $2`, &after, b.id, b.ownerID)
	if after != before {
		t.Fatalf("admin-set password made a session (%d → %d)", before, after)
	}
	if n := e.failWindowCount(t, b.ownerID); n != 0 {
		t.Fatalf("a right password counted as a failure: %d", n)
	}
	wantCode(t, "me while must change", e.do(t, meWithBearer(live, installTwo)), http.StatusOK, "")
	wantCode(t, "alerts while must change", e.do(t, bearer(live, installTwo, alerts.PathList)),
		http.StatusForbidden, "secret_change_required")
	// A wrong password still gets the plain 401 (no hint that the account is waiting for a new password).
	c := staffAppCall(b.code, ownerMobile, "not the password", installOne)
	c.remote = "203.0.113.10"
	wantCode(t, "wrong password, must change", e.do(t, c), http.StatusUnauthorized, "bad_credentials")
}

// The daily cap is shared with the portal (one count per user), and the user's own staff app install keeps trying
// past it, as a crew install does.
func TestStaffAppKnownInstallPastDailyCap(t *testing.T) {
	e, a, _ := newAuthEnv(t)
	e.ownPasswords(t, a)
	tok := e.staffAppSession(t, a, ownerMobile, installOne)
	wantCode(t, "logout", e.do(t, appCall(tok, installOne, http.MethodPost, auth.PathLogout, nil)),
		http.StatusNoContent, "")
	e.closeDailyCap(t, a.ownerID)

	stranger := staffAppCall(a.code, ownerMobile, ownerPass, installTwo)
	wantCode(t, "unknown install past the cap", e.do(t, stranger), http.StatusUnauthorized, "bad_credentials")
	portal := portalLoginCall(a.code, ownerMobile, ownerPass)
	wantCode(t, "portal past the cap", e.do(t, portal), http.StatusUnauthorized, "bad_credentials")
	// A crew install for the same user id doesn't count: only a staff app session on this install does.
	wantCode(t, "own install past the cap", e.do(t, staffAppCall(a.code, ownerMobile, ownerPass, installOne)),
		http.StatusOK, "")
}

// TestStaffAppAlerts: the inbox from the app, two schools and campus scope; everything else of the portal is refused;
// the install's push token gets the alert pushes.
func TestStaffAppAlerts(t *testing.T) {
	e, a, b := newAuthEnv(t)
	e.ownPasswords(t, a, b)
	ia, ib := e.inboxSchool(t, a), e.inboxSchool(t, b)
	const inst = "install-staff-alerts-1"
	ownerA := e.staffAppSession(t, a, ownerMobile, inst)
	ownerB := e.staffAppSession(t, b, ownerMobile, inst)
	tmEast := e.staffAppSession(t, a, e.staffAppUser(t, a, "transport_manager", &ia.campus2), inst)

	get := func(tok, path string) resp {
		t.Helper()
		r := e.do(t, bearer(tok, inst, path))
		wantCode(t, "GET "+path, r, http.StatusOK, "")
		return r
	}
	post := func(tok, path string, body any) resp {
		return e.do(t, appCall(tok, inst, http.MethodPost, path, body))
	}

	if got, want := listIDs(t, get(ownerA, alerts.PathList)), []int64{ia.loose, ia.sosMain, ia.sosEast, ia.overspeed}; !slices.Equal(got, want) {
		t.Fatalf("owner A alerts %v, want %v", got, want)
	}
	if got := listIDs(t, get(ownerB, alerts.PathList)); slices.Contains(got, ia.overspeed) ||
		!slices.Contains(got, ib.overspeed) {
		t.Fatalf("owner B alerts %v", got)
	}
	if got := listIDs(t, get(tmEast, alerts.PathList)); !slices.Equal(got, []int64{ia.sosEast}) {
		t.Fatalf("east alerts %v", got)
	}

	// Acknowledge and resolve: another school's or campus's alert is 404, as if it didn't exist.
	ack := func(id int64) string { return idPath(alerts.PathAck, id) }
	res := func(id int64) string { return idPath(alerts.PathResolve, id) }
	note := map[string]string{"resolution": "Driver called, bus back on road"}
	wantCode(t, "B acks A's", post(ownerB, ack(ia.overspeed), nil), http.StatusNotFound, "not_found")
	wantCode(t, "east acks main", post(tmEast, ack(ia.overspeed), nil), http.StatusNotFound, "not_found")
	wantCode(t, "B resolves A's", post(ownerB, res(ia.overspeed), note), http.StatusNotFound, "not_found")
	r := post(ownerA, ack(ia.overspeed), nil)
	wantCode(t, "ack", r, http.StatusOK, "")
	if r.body["status"] != "acknowledged" {
		t.Fatalf("ack: %s", r.raw)
	}
	wantCode(t, "east acks own", post(tmEast, ack(ia.sosEast), nil), http.StatusOK, "")
	r = post(ownerA, res(ia.overspeed), note)
	wantCode(t, "resolve", r, http.StatusOK, "")
	if r.body["status"] != "resolved" || r.body["resolution"] != note["resolution"] || r.body["resolved_by"] != "Owner" {
		t.Fatalf("resolve: %s", r.raw)
	}
	var audited int
	e.q(t, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND entity = 'alert' AND entity_id = $2`, &audited,
		a.id, ia.overspeed)
	if audited != 2 {
		t.Fatalf("audit entries for the app's ack + resolve: %d", audited)
	}
	var bStatus string
	e.q(t, `SELECT status FROM alerts WHERE id = $1`, &bStatus, ib.overspeed)
	if bStatus != "open" {
		t.Fatalf("school B's alert changed: %s", bStatus)
	}

	// The rest of the portal is the portal's: the app's session gets 403 even where the role has it.
	for _, c := range []call{
		bearer(ownerA, inst, dashboard.Path),
		bearer(ownerA, inst, alerts.PathSOS),
		appCall(ownerA, inst, http.MethodPost, idPath(alerts.PathClear, ia.sosEast), nil),
		bearer(ownerA, inst, absences.Path),
		bearer(ownerA, inst, requests.Path),
	} {
		wantCode(t, c.method+" "+c.path, e.do(t, c), http.StatusForbidden, "forbidden")
	}

	// Push: the install registers its token; the staff push for a high alert reaches it, and not school B's owner.
	wantCode(t, "push token", post(ownerA, auth.PathPushToken, map[string]string{
		"platform": "android", "fcm_token": "staff-app-token-" + randomUID(t), "app_version": "1.4.0"}),
		http.StatusNoContent, "")
	var tokA string
	e.q(t, `SELECT p.fcm_token FROM push_tokens p JOIN sessions s ON s.id = p.session_id
		WHERE s.tenant_id = $1 AND s.user_id = $2 AND s.client = 'staff_app'`, &tokA, a.id, a.ownerID)
	e.exec(t, `INSERT INTO notifications (tenant_id, user_id, event, channel, title, body, data, dedupe_key)
		VALUES ($1, $2, 'alert', 'push', 'Bus off route', 'Bus 1 at 08:10',
		        jsonb_build_object('screen', 'alert', 'alert_id', $3::bigint, 'kind', 'route_deviation'), $4)`,
		a.id, a.ownerID, ia.overspeed, "staff-app-"+randomUID(t))
	fake := &fakePush{sent: map[string][]worker.PushMessage{}}
	w := worker.PushWorker{DB: e.plat, Push: fake, Log: slog.New(slog.DiscardHandler), Clock: clock.System{}}
	if err := w.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := fake.to(tokA); len(got) != 1 || got[0].Data["screen"] != "alert" ||
		got[0].Data["alert_id"] != fmt.Sprint(ia.overspeed) {
		t.Fatalf("staff app pushes: %+v", got)
	}
}

// staffAppAllowed: the only operations a staff app session may get past the permission check on (M8R.27).
var staffAppAllowed = map[string]bool{
	"GET " + auth.PathAuthConfig:        true,
	"GET " + auth.PathMe:                true,
	"POST " + auth.PathLogout:           true,
	"POST " + auth.PathPushToken:        true,
	"GET " + alerts.PathList:            true,
	"POST " + alerts.PathAck:            true,
	"POST " + alerts.PathResolve:        true,
	"POST " + auth.PathLogin:            true, // sign-in: no session needed
	"POST " + auth.PathPIN:              true,
	"POST " + auth.PathStaffApp:         true,
	"POST " + auth.PathOTP:              true,
	"POST " + auth.PathOTPVerify:        true,
	"POST " + auth.PathStudentOTPSend:   true,
	"POST " + auth.PathStudentOTPVerify: true,
	"POST " + auth.PathSetPassword:      true,
}

var pathParam = regexp.MustCompile(`\{[^}]+\}`)

// TestStaffAppReachesOnlyAlerts walks every registered operation as a staff app owner of school A, ids pointing at
// rows of school A, and wants each one outside staffAppAllowed refused: 401/403, or 400/422 when the empty request
// body fails validation before any handler runs (most writes, 2026-12-21: 52 answer 403, 22 admin ones 401, 35
// writes 400). For those writes the refusal rests on perms: a staff app session holds only staff_alerts
// (perms_test.go), which only the alerts list, acknowledge and resolve accept. A read or id route a staff phone
// could reach fails here.
func TestStaffAppReachesOnlyAlerts(t *testing.T) {
	e, a, _ := newAuthEnv(t)
	e.ownPasswords(t, a)
	ia := e.inboxSchool(t, a)
	const inst = "install-staff-walk-01"
	tok := e.staffAppSession(t, a, ownerMobile, inst)

	api := httpx.NewSpecAPI(apiTitle, apiVersion)
	registerAPI(api)
	doc := api.OpenAPI()
	refused := map[int]bool{http.StatusBadRequest: true, http.StatusUnauthorized: true, http.StatusForbidden: true,
		http.StatusUnprocessableEntity: true}
	walked := 0
	for _, p := range slices.Sorted(maps.Keys(doc.Paths)) {
		item := doc.Paths[p]
		for method, op := range map[string]*huma.Operation{http.MethodGet: item.Get, http.MethodPost: item.Post,
			http.MethodPut: item.Put, http.MethodPatch: item.Patch, http.MethodDelete: item.Delete} {
			if op == nil || staffAppAllowed[method+" "+p] {
				continue
			}
			path := pathParam.ReplaceAllString(p, fmt.Sprint(ia.overspeed))
			body := any(nil)
			if method != http.MethodGet && method != http.MethodDelete {
				body = map[string]any{}
			}
			r := e.do(t, appCall(tok, inst, method, path, body))
			walked++
			if !refused[r.code] {
				t.Errorf("%s %s as the staff app: %d %s", method, p, r.code, r.raw)
			}
		}
	}
	if walked < 50 {
		t.Fatalf("walked %d operations: the spec looks empty", walked)
	}
	// Positive control: the same session does reach the inbox.
	wantCode(t, "inbox", e.do(t, bearer(tok, inst, alerts.PathList)), http.StatusOK, "")
}

// A staff app session ends with the user's others: a password change on the portal, or deactivation (docs/05 §10).
func TestStaffAppSessionEndsWithTheUser(t *testing.T) {
	e, a, b := newAuthEnv(t)
	e.ownPasswords(t, a, b)
	app := e.staffAppSession(t, a, ownerMobile, installOne)
	other := e.staffAppSession(t, b, ownerMobile, installOne)
	sid, csrf := e.portalSession(t, a)
	wantCode(t, "change on the portal", e.do(t, changePasswordCall(sid, csrf, ownerPass, "a brand new portal pass")),
		http.StatusNoContent, "")
	wantCode(t, "app after the change", e.do(t, meWithBearer(app, installOne)), http.StatusUnauthorized,
		"unauthenticated")
	wantCode(t, "school B untouched", e.do(t, meWithBearer(other, installOne)), http.StatusOK, "")

	e.exec(t, `UPDATE users SET is_active = false WHERE id = $1`, b.ownerID)
	wantCode(t, "app of an inactive user", e.do(t, meWithBearer(other, installOne)), http.StatusUnauthorized,
		"unauthenticated")
}
