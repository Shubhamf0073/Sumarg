//go:build integration

package main

import (
	"crypto/rand"
	"net/http"
	"testing"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/campuses"
)

const newPIN = "731905"

func changePINCall(tok, install, current, next string) call {
	return call{method: http.MethodPost, path: auth.PathCrewPIN,
		headers: map[string]string{"Authorization": "Bearer " + tok, auth.InstallHeader: install},
		body:    map[string]string{"current_pin": current, "new_pin": next}}
}

func changePasswordCall(sid, csrf *http.Cookie, current, next string) call {
	return call{method: http.MethodPost, path: auth.PathMePassword, cookies: []*http.Cookie{sid, csrf},
		headers: map[string]string{"Origin": testOrigin, auth.CSRFHeader: csrf.Value},
		body:    map[string]string{"current_password": current, "new_password": next}}
}

func (e *authEnv) mustChange(t *testing.T, userID int64) bool {
	t.Helper()
	var v bool
	e.q(t, `SELECT must_change_secret FROM users WHERE id = $1`, &v, userID)
	return v
}

func (e *authEnv) auditCount(t *testing.T, tenantID int64, action string) int {
	t.Helper()
	var n int
	e.q(t, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = $2`, &n, tenantID, action)
	return n
}

// A driver on an admin-set PIN reaches only /me, the change and logout; changing it frees the session, clears the
// flag, keeps this session and ends no other school's. School B's driver (same mobile) is untouched throughout.
func TestChangeOwnPIN(t *testing.T) {
	e, a, b := newAuthEnv(t)
	e.exec(t, `UPDATE users SET must_change_secret = true WHERE id IN ($1, $2)`, a.driverID, b.driverID)
	tok := e.pinSession(t, a, installOne)
	tokB := e.pinSession(t, b, installTwo)

	me := e.do(t, meWithBearer(tok, installOne))
	wantCode(t, "me before change", me, http.StatusOK, "")
	if u, _ := me.body["user"].(map[string]any); u["must_change_secret"] != true {
		t.Fatalf("me: %s", me.raw)
	}
	other := meWithBearer(tok, installOne)
	other.path = campuses.Path
	wantCode(t, "other route before change", e.do(t, other), http.StatusForbidden, "secret_change_required")

	wantCode(t, "same pin", e.do(t, changePINCall(tok, installOne, driverPIN, driverPIN)),
		http.StatusUnprocessableEntity, "value_invalid")
	wantCode(t, "bad shape", e.do(t, changePINCall(tok, installOne, driverPIN, "12345")),
		http.StatusBadRequest, "validation_failed")
	before := e.failWindowCount(t, a.driverID)
	wantCode(t, "wrong current", e.do(t, changePINCall(tok, installOne, "000000", newPIN)),
		http.StatusUnprocessableEntity, "current_secret_wrong")
	if n := e.failWindowCount(t, a.driverID); n != before+1 {
		t.Fatalf("wrong current pin not counted: %d → %d", before, n)
	}
	// School B's driver: same PIN, same mobile, nothing counted against them.
	if n := e.failWindowCount(t, b.driverID); n != 0 {
		t.Fatalf("school B counted: %d", n)
	}

	wantCode(t, "change", e.do(t, changePINCall(tok, installOne, driverPIN, newPIN)), http.StatusNoContent, "")
	if e.mustChange(t, a.driverID) || !e.mustChange(t, b.driverID) {
		t.Fatal("must_change_secret: want A cleared, B still set")
	}
	if n := e.failWindowCount(t, a.driverID); n != before+1 {
		t.Fatalf("success changed the counted failure: %d", n)
	}
	wantCode(t, "same session after change", e.do(t, other), http.StatusForbidden, "forbidden")
	if n := e.auditCount(t, a.id, "user.pin_changed"); n != 1 {
		t.Fatalf("audit A = %d", n)
	}
	if n := e.auditCount(t, b.id, "user.pin_changed"); n != 0 {
		t.Fatalf("audit B = %d", n)
	}

	wantCode(t, "old pin", e.do(t, pinCall(a.code, driverMobile, driverPIN, installTwo)), http.StatusUnauthorized,
		"bad_credentials")
	wantCode(t, "school B old pin", e.do(t, meWithBearer(tokB, installTwo)), http.StatusOK, "")
	wantCode(t, "school B still on its pin", e.do(t, pinCall(b.code, driverMobile, driverPIN, installTwo)),
		http.StatusOK, "")

	// The portal can't change a PIN, the app can't change a password.
	sid, csrf := e.portalSession(t, a)
	c := changePINCall("", "", driverPIN, newPIN)
	c.headers = map[string]string{"Origin": testOrigin, auth.CSRFHeader: csrf.Value}
	c.cookies = []*http.Cookie{sid, csrf}
	wantCode(t, "portal changes a pin", e.do(t, c), http.StatusForbidden, "forbidden")
	c = changePasswordCall(sid, csrf, ownerPass, "a new long password")
	delete(c.headers, "Origin")
	c.cookies = nil
	c.headers["Authorization"], c.headers[auth.InstallHeader] = "Bearer "+tok, installOne
	wantCode(t, "app changes a password", e.do(t, c), http.StatusForbidden, "forbidden")
}

// Another session of the user (portal browser) ends; the one that changed it stays.
func TestChangeOwnPasswordEndsOtherSessions(t *testing.T) {
	e, a, b := newAuthEnv(t)
	sid, csrf := e.portalSession(t, a)
	otherSid, _ := e.portalSession(t, a)
	sidB, _ := e.portalSession(t, b)
	e.exec(t, `INSERT INTO user_secret_links (tenant_id, user_id, token_hash, expires_at)
		VALUES ($1, $2, $3, now() + interval '1 day')`, a.id, a.ownerID, []byte(rand.Text()))

	noCSRF := changePasswordCall(sid, csrf, ownerPass, "a new long password")
	delete(noCSRF.headers, auth.CSRFHeader)
	wantCode(t, "no csrf", e.do(t, noCSRF), http.StatusForbidden, "csrf_failed")
	wantCode(t, "short", e.do(t, changePasswordCall(sid, csrf, ownerPass, "short")), http.StatusBadRequest,
		"validation_failed")
	wantCode(t, "wrong current", e.do(t, changePasswordCall(sid, csrf, "not it", "a new long password")),
		http.StatusUnprocessableEntity, "current_secret_wrong")
	// Backoff after the per-user free tries: the right password is refused until the wait passes.
	for range 4 {
		e.do(t, changePasswordCall(sid, csrf, "not it", "a new long password"))
	}
	wantCode(t, "backing off", e.do(t, changePasswordCall(sid, csrf, ownerPass, "a new long password")),
		http.StatusUnprocessableEntity, "current_secret_wrong")
	e.clock.Advance(time.Hour)

	wantCode(t, "change", e.do(t, changePasswordCall(sid, csrf, ownerPass, "a new long password")),
		http.StatusNoContent, "")
	wantCode(t, "this session", e.do(t, meWithCookie(sid)), http.StatusOK, "")
	wantCode(t, "other session", e.do(t, meWithCookie(otherSid)), http.StatusUnauthorized, "unauthenticated")
	wantCode(t, "school B session", e.do(t, meWithCookie(sidB)), http.StatusOK, "")
	var live int
	e.q(t, `SELECT count(*) FROM user_secret_links WHERE user_id = $1 AND used_at IS NULL`, &live, a.ownerID)
	if live != 0 {
		t.Fatalf("unused links left: %d", live)
	}
	wantCode(t, "new password", e.do(t, portalLoginCall(a.code, ownerMobile, "a new long password")),
		http.StatusOK, "")
	wantCode(t, "school B old password", e.do(t, portalLoginCall(b.code, ownerMobile, ownerPass)), http.StatusOK, "")
	if n := e.auditCount(t, a.id, "user.password_changed"); n != 1 {
		t.Fatalf("audit = %d", n)
	}
}

// Past a closed daily cap the signed-in session may still change, at the known-device rate; a read-only session
// can't change anything.
func TestChangeOwnSecretCapAndReadOnly(t *testing.T) {
	e, a, _ := newAuthEnv(t)
	tok := e.pinSession(t, a, installOne)
	e.closeDailyCap(t, a.driverID)
	wantCode(t, "past cap", e.do(t, changePINCall(tok, installOne, driverPIN, newPIN)), http.StatusNoContent, "")
	if n := e.failWindowCount(t, a.driverID); n != 50 {
		t.Fatalf("known-session change touched the count: %d", n)
	}

	e.exec(t, `UPDATE tenants SET status = 'suspended' WHERE id = $1`, a.id)
	sid, csrf := e.portalSession(t, a)
	wantCode(t, "read-only", e.do(t, changePasswordCall(sid, csrf, ownerPass, "a new long password")),
		http.StatusLocked, "tenant_read_only")
}
