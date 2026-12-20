//go:build integration

package main

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/admin/adminauth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/admin/schools"
)

// M8R.11b: the school page sets a school's halves of the parent features — conditional on what the admin saw,
// audited, the other school untouched; a school without a settings row gets one; roles as for other school writes.
func TestSchoolSwitchesTwoSchools(t *testing.T) {
	e, _, _ := newAuthEnv(t)
	sup := e.adminAs(t, adminauth.RoleSupport)
	a := e.do(t, adminCall(sup, http.MethodPost, schools.PathSchools, wizardBody(newCode())))
	b := e.do(t, adminCall(sup, http.MethodPost, schools.PathSchools, wizardBody(newCode())))
	for _, r := range []resp{a, b} {
		if r.code != http.StatusCreated {
			t.Fatalf("create: %d %s", r.code, r.raw)
		}
	}
	sw := func(live, photo bool) map[string]any {
		return map[string]any{"live_location": live, "photo_on_tap": photo}
	}
	set := func(c adminCookies, school int64, from, to map[string]any) resp {
		body := map[string]any{"from": from}
		for k, v := range to {
			body[k] = v
		}
		return e.do(t, adminCall(c, http.MethodPatch, schoolPath(school, "/switches"), body))
	}
	stored := func(school int64) (live, photo bool) {
		var v string
		e.q(t, `SELECT live_location::text || ',' || photo_on_tap::text FROM tenant_settings WHERE tenant_id = $1`,
			&v, school)
		return v[:strings.Index(v, ",")] == "true", strings.HasSuffix(v, ",true")
	}
	audits := func(school int64) (n int) {
		e.q(t, `SELECT count(*) FROM platform_audit_log WHERE tenant_id = $1 AND action = 'school.switches_changed'`,
			&n, school)
		return
	}

	// The school page shows both off (the wizard's defaults).
	g := e.do(t, adminCall(sup, http.MethodGet, schoolPath(id(a), ""), nil))
	if g.code != http.StatusOK {
		t.Fatalf("get: %d %s", g.code, g.raw)
	}
	if s, _ := g.body["switches"].(map[string]any); s["live_location"] != false || s["photo_on_tap"] != false {
		t.Fatalf("switches on a new school: %s", g.raw)
	}

	if r := set(sup, id(a), sw(false, false), sw(true, false)); r.code != http.StatusOK ||
		r.body["live_location"] != true || r.body["photo_on_tap"] != false {
		t.Fatalf("live on: %d %s", r.code, r.raw)
	}
	if l, p := stored(id(a)); !l || p {
		t.Fatalf("school A stored %v %v, want live only", l, p)
	}
	if l, p := stored(id(b)); l || p {
		t.Fatalf("school B changed: %v %v", l, p)
	}
	var changes string
	e.q(t, `SELECT changes::text FROM platform_audit_log WHERE tenant_id = $1 AND action = 'school.switches_changed'`,
		&changes, id(a))
	if changes != `{"after": {"photo_on_tap": false, "live_location": true}, "before": {"photo_on_tap": false, "live_location": false}}` {
		t.Fatalf("audit changes: %s", changes)
	}

	// Stale from → 409, nothing written.
	if r := set(sup, id(a), sw(false, false), sw(false, true)); r.code != http.StatusConflict ||
		r.body["code"] != "switches_changed" {
		t.Fatalf("stale from: %d %s", r.code, r.raw)
	}
	// The same values again: 200, no audit row.
	if r := set(sup, id(a), sw(true, false), sw(true, false)); r.code != http.StatusOK {
		t.Fatalf("no change: %d %s", r.code, r.raw)
	}
	if n := audits(id(a)); n != 1 {
		t.Fatalf("audit rows = %d, want 1", n)
	}
	if n := audits(id(b)); n != 0 {
		t.Fatalf("school B audit rows = %d", n)
	}
	g = e.do(t, adminCall(sup, http.MethodGet, schoolPath(id(a), ""), nil))
	if s, _ := g.body["switches"].(map[string]any); s["live_location"] != true || s["photo_on_tap"] != false {
		t.Fatalf("switches after the save: %s", g.raw)
	}

	// A school without a settings row reads as off and gets one on save (the rest at their defaults).
	e.exec(t, `DELETE FROM tenant_settings WHERE tenant_id = $1`, id(b))
	if r := set(sup, id(b), sw(false, false), sw(false, true)); r.code != http.StatusOK {
		t.Fatalf("no settings row: %d %s", r.code, r.raw)
	}
	if l, p := stored(id(b)); l || !p {
		t.Fatalf("school B stored %v %v, want photos only", l, p)
	}

	if r := set(sup, 999999999, sw(false, false), sw(true, true)); r.code != http.StatusNotFound {
		t.Fatalf("unknown school: %d %s", r.code, r.raw)
	}

	// Roles: superadmin writes; billing and installers read only; signed out → 401.
	if r := set(e.adminAs(t, adminauth.RoleSuperadmin), id(a), sw(true, false), sw(false, false)); r.code != http.StatusOK {
		t.Fatalf("superadmin: %d %s", r.code, r.raw)
	}
	for _, role := range []string{adminauth.RoleBilling, adminauth.RoleInstaller} {
		if r := set(e.adminAs(t, role), id(a), sw(false, false), sw(true, true)); r.code != http.StatusForbidden {
			t.Fatalf("%s: %d", role, r.code)
		}
	}
	if r := e.do(t, call{method: http.MethodPatch, path: schoolPath(id(a), "/switches"),
		headers: map[string]string{"Origin": testOrigin}, body: map[string]any{"from": sw(false, false)}}); r.code !=
		http.StatusUnauthorized {
		t.Fatalf("signed out: %d", r.code)
	}
	if l, p := stored(id(a)); l || p {
		t.Fatalf("school A after the role checks: %v %v", l, p)
	}
}
