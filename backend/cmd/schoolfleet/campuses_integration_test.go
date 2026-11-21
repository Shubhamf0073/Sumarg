//go:build integration

package main

import (
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/campuses"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/argon2id"
)

// portal is a signed-in school-portal user's cookies.
type portal struct{ sid, csrf *http.Cookie }

// staffSession adds a portal user (role, campus nil = all campuses) to s and signs them in.
func (e *authEnv) staffSession(t *testing.T, s school, role string, campus *int64) portal {
	t.Helper()
	mobile := randomMobile(t)
	pw, err := argon2id.Hash(ownerPass)
	if err != nil {
		t.Fatal(err)
	}
	e.exec(t, `INSERT INTO users (tenant_id, campus_id, name, mobile, role, password_hash)
		VALUES ($1, $2, $3, $4, $5, $6)`, s.id, campus, role, mobile, role, pw)
	r := e.do(t, portalLoginCall(s.code, mobile, ownerPass))
	if r.code != http.StatusOK {
		t.Fatalf("%s login: %d %s", role, r.code, r.raw)
	}
	return portal{sid: cookie(t, r, auth.SessionCookie), csrf: cookie(t, r, auth.CSRFCookie)}
}

func (e *authEnv) owner(t *testing.T, s school) portal {
	t.Helper()
	sid, csrf := e.portalSession(t, s)
	return portal{sid: sid, csrf: csrf}
}

// schoolCall is a portal request with the session, and for writes Origin + the CSRF header.
func schoolCall(p portal, method, path string, body any) call {
	h := map[string]string{}
	if method != http.MethodGet {
		h["Origin"], h[auth.CSRFHeader] = testOrigin, p.csrf.Value
	}
	return call{method: method, path: path, body: body, headers: h, cookies: []*http.Cookie{p.sid, p.csrf}}
}

func campusPath(id int64) string { return fmt.Sprintf("%s/%d", campuses.Path, id) }

func campusBody(code string) map[string]any {
	return map[string]any{"code": code, "name": "Campus " + code, "address": "Road 1", "lat": 23.05, "lon": 72.62,
		"geofence_m": 200}
}

func patchBody(c map[string]any, version int, active bool) map[string]any {
	out := map[string]any{"version": version, "is_active": active}
	for _, k := range []string{"code", "name", "address", "lat", "lon", "geofence_m"} {
		out[k] = c[k]
	}
	return out
}

func listIDs(t *testing.T, r resp) []int64 {
	t.Helper()
	items, _ := r.body["items"].([]any)
	var ids []int64
	for _, it := range items {
		ids = append(ids, int64(it.(map[string]any)["id"].(float64)))
	}
	return ids
}

func idOf(r resp) int64 { v, _ := r.body["id"].(float64); return int64(v) }

func (e *authEnv) campusOf(t *testing.T, s school) int64 {
	t.Helper()
	var id int64
	e.q(t, `SELECT id FROM campuses WHERE tenant_id = $1 AND code = 'MAIN'`, &id, s.id)
	return id
}

func TestCampusesTwoSchools(t *testing.T) {
	e, a, b := newAuthEnv(t)
	oa, ob := e.owner(t, a), e.owner(t, b)
	mainA, mainB := e.campusOf(t, a), e.campusOf(t, b)

	// /api/me carries the permission set the portal menu uses.
	me := e.do(t, meWithCookie(oa.sid))
	if got := fmt.Sprint(me.body["permissions"]); got != "[live reports settings transport]" {
		t.Fatalf("owner permissions: %s", got)
	}

	// Add a campus; it's audited with who, IP and request id.
	r := e.do(t, schoolCall(oa, http.MethodPost, campuses.Path, campusBody("EAST")))
	wantCode(t, "create", r, http.StatusCreated, "")
	east := idOf(r)
	if r.body["version"].(float64) != 1 || r.body["is_active"] != true {
		t.Fatalf("created: %s", r.raw)
	}
	var n int
	e.q(t, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = 'campus.created' AND entity_id = $2
		AND user_id = $3 AND ip IS NOT NULL AND request_id IS NOT NULL AND changes->'after'->>'code' = 'EAST'`,
		&n, a.id, east, a.ownerID)
	if n != 1 {
		t.Fatalf("create audit rows: %d", n)
	}
	wantCode(t, "duplicate code", e.do(t, schoolCall(oa, http.MethodPost, campuses.Path, campusBody("EAST"))),
		http.StatusConflict, "duplicate")
	// The same code in the other school is fine (unique per school).
	wantCode(t, "same code, other school", e.do(t, schoolCall(ob, http.MethodPost, campuses.Path, campusBody("EAST"))),
		http.StatusCreated, "")

	// Each school lists only its own.
	la := e.do(t, schoolCall(oa, http.MethodGet, campuses.Path, nil))
	wantCode(t, "list A", la, http.StatusOK, "")
	if ids := listIDs(t, la); !slices.Equal(ids, []int64{mainA, east}) {
		t.Fatalf("A lists %v, want %v", ids, []int64{mainA, east})
	}
	if ids := listIDs(t, e.do(t, schoolCall(ob, http.MethodGet, campuses.Path, nil))); slices.Contains(ids, east) ||
		slices.Contains(ids, mainA) || !slices.Contains(ids, mainB) {
		t.Fatalf("B lists %v", ids)
	}
	// Paging: limit+1, next cursor.
	p1 := e.do(t, schoolCall(oa, http.MethodGet, campuses.Path+"?limit=1", nil))
	if ids := listIDs(t, p1); !slices.Equal(ids, []int64{mainA}) || p1.body["next"] == nil {
		t.Fatalf("page 1: %s", p1.raw)
	}
	p2 := e.do(t, schoolCall(oa, http.MethodGet, fmt.Sprintf("%s?limit=1&after=%d", campuses.Path, mainA), nil))
	if ids := listIDs(t, p2); !slices.Equal(ids, []int64{east}) || p2.body["next"] != nil {
		t.Fatalf("page 2: %s", p2.raw)
	}

	// The other school's campus doesn't exist for B.
	wantCode(t, "B gets A's campus", e.do(t, schoolCall(ob, http.MethodGet, campusPath(east), nil)),
		http.StatusNotFound, "not_found")
	wantCode(t, "B edits A's campus", e.do(t, schoolCall(ob, http.MethodPatch, campusPath(east),
		patchBody(campusBody("EAST"), 1, true))), http.StatusNotFound, "not_found")

	// Edit with the version it was loaded at; a stale version is refused; the code can change.
	body := campusBody("WEST")
	r = e.do(t, schoolCall(oa, http.MethodPatch, campusPath(east), patchBody(body, 1, true)))
	wantCode(t, "edit", r, http.StatusOK, "")
	if r.body["code"] != "WEST" || r.body["version"].(float64) != 2 {
		t.Fatalf("edited: %s", r.raw)
	}
	wantCode(t, "stale edit", e.do(t, schoolCall(oa, http.MethodPatch, campusPath(east), patchBody(body, 1, true))),
		http.StatusConflict, "campus_changed")
	wantCode(t, "code taken", e.do(t, schoolCall(oa, http.MethodPatch, campusPath(east),
		patchBody(campusBody("MAIN"), 2, true))), http.StatusConflict, "duplicate")

	// MAIN has an active driver and vehicle: it can't be deactivated, and nothing changes.
	wantCode(t, "deactivate in use", e.do(t, schoolCall(oa, http.MethodPatch, campusPath(mainA),
		patchBody(campusBody("MAIN"), 1, false))), http.StatusConflict, "campus_in_use")
	var v int
	e.q(t, `SELECT version FROM campuses WHERE id = $1`, &v, mainA)
	if v != 1 {
		t.Fatalf("refused deactivation changed the row: version %d", v)
	}
	// WEST has nothing on it.
	r = e.do(t, schoolCall(oa, http.MethodPatch, campusPath(east), patchBody(body, 2, false)))
	wantCode(t, "deactivate", r, http.StatusOK, "")
	e.q(t, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND entity = 'campus' AND entity_id = $2
		AND action = 'campus.updated' AND changes->'before'->>'is_active' = 'true'
		AND changes->'after'->>'is_active' = 'false' AND summary = 'Deactivated campus WEST'`, &n, a.id, east)
	if n != 1 {
		t.Fatalf("deactivate audit rows: %d", n)
	}

	// Each kind of active row keeps a campus on; inactive ones don't.
	for _, tc := range []struct{ code, active, inactive string }{
		{"VEH", `INSERT INTO vehicles (tenant_id, campus_id, reg_no, label, seats) VALUES ($1, $2, 'GJ01ZZ9001', 'B', 40)`,
			`UPDATE vehicles SET status = 'retired' WHERE campus_id = $2 AND tenant_id = $1`},
		{"RTE", `INSERT INTO routes (tenant_id, campus_id, code, name, direction, planned_start)
			VALUES ($1, $2, 'R-99', 'R', 'to_school', '07:00')`,
			`UPDATE routes SET is_active = false WHERE campus_id = $2 AND tenant_id = $1`},
		{"STU", `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name)
			VALUES ($1, $2, 'A-99', 'Asha', 'Grade 5')`,
			`UPDATE students SET status = 'left' WHERE campus_id = $2 AND tenant_id = $1`},
		{"USR", `INSERT INTO users (tenant_id, campus_id, name, mobile, role, pin_hash)
			VALUES ($1, $2, 'D', '9877777777', 'driver', 'x')`,
			`UPDATE users SET is_active = false WHERE campus_id = $2 AND tenant_id = $1`},
	} {
		cb := campusBody(tc.code)
		r := e.do(t, schoolCall(oa, http.MethodPost, campuses.Path, cb))
		wantCode(t, "create "+tc.code, r, http.StatusCreated, "")
		id := idOf(r)
		e.exec(t, tc.active, a.id, id)
		wantCode(t, tc.code+" in use", e.do(t, schoolCall(oa, http.MethodPatch, campusPath(id), patchBody(cb, 1, false))),
			http.StatusConflict, "campus_in_use")
		e.exec(t, tc.inactive, a.id, id)
		wantCode(t, tc.code+" free", e.do(t, schoolCall(oa, http.MethodPatch, campusPath(id), patchBody(cb, 1, false))),
			http.StatusOK, "")
	}

	// Request validation.
	blank := campusBody("BLANK")
	blank["name"] = "   "
	wantCode(t, "blank name", e.do(t, schoolCall(oa, http.MethodPost, campuses.Path, blank)),
		http.StatusBadRequest, "validation_failed")
	bad := campusBody("lower")
	wantCode(t, "bad code", e.do(t, schoolCall(oa, http.MethodPost, campuses.Path, bad)),
		http.StatusBadRequest, "validation_failed")
	bad = campusBody("NORTH")
	bad["geofence_m"] = 5
	wantCode(t, "bad geofence", e.do(t, schoolCall(oa, http.MethodPost, campuses.Path, bad)),
		http.StatusBadRequest, "validation_failed")
}

func TestCampusesRoles(t *testing.T) {
	e, a, _ := newAuthEnv(t)
	oa := e.owner(t, a)
	mainA := e.campusOf(t, a)
	r := e.do(t, schoolCall(oa, http.MethodPost, campuses.Path, campusBody("EAST")))
	wantCode(t, "create", r, http.StatusCreated, "")
	east := idOf(r)

	// An all-campus admin may do everything an owner may.
	admin := e.staffSession(t, a, "admin", nil)
	wantCode(t, "admin edit", e.do(t, schoolCall(admin, http.MethodPatch, campusPath(east),
		patchBody(campusBody("EAST"), 1, true))), http.StatusOK, "")

	// A campus-scoped admin and a transport manager see only their campus and change nothing.
	scopedAdmin := e.staffSession(t, a, "admin", &mainA)
	tm := e.staffSession(t, a, "transport_manager", &mainA)
	for name, p := range map[string]portal{"scoped admin": scopedAdmin, "transport manager": tm} {
		if ids := listIDs(t, e.do(t, schoolCall(p, http.MethodGet, campuses.Path, nil))); !slices.Equal(ids,
			[]int64{mainA}) {
			t.Fatalf("%s lists %v", name, ids)
		}
		wantCode(t, name+" gets own", e.do(t, schoolCall(p, http.MethodGet, campusPath(mainA), nil)), http.StatusOK, "")
		wantCode(t, name+" gets other campus", e.do(t, schoolCall(p, http.MethodGet, campusPath(east), nil)),
			http.StatusNotFound, "not_found")
		wantCode(t, name+" creates", e.do(t, schoolCall(p, http.MethodPost, campuses.Path, campusBody("NORTH"))),
			http.StatusForbidden, "forbidden")
		wantCode(t, name+" edits own", e.do(t, schoolCall(p, http.MethodPatch, campusPath(mainA),
			patchBody(campusBody("MAIN"), 1, true))), http.StatusForbidden, "forbidden")
	}
	me := e.do(t, meWithCookie(tm.sid))
	if got := fmt.Sprint(me.body["permissions"]); got != "[live reports transport]" {
		t.Fatalf("tm permissions: %s", got)
	}

	// The driver app has no school-portal permissions.
	tok := e.pinSession(t, a, installOne)
	c := meWithBearer(tok, installOne)
	c.path = campuses.Path
	wantCode(t, "driver lists", e.do(t, c), http.StatusForbidden, "forbidden")
	me = e.do(t, meWithBearer(tok, installOne))
	if got := fmt.Sprint(me.body["permissions"]); got != "[crew_trips]" {
		t.Fatalf("driver permissions: %s", got)
	}

	// Writes need the CSRF header like every portal write.
	noCSRF := schoolCall(oa, http.MethodPost, campuses.Path, campusBody("SOUTH"))
	delete(noCSRF.headers, auth.CSRFHeader)
	wantCode(t, "no csrf", e.do(t, noCSRF), http.StatusForbidden, "csrf_failed")
}

// A suspended school's portal session is read-only: campus writes are refused with a clean 423, nothing changes, and
// the other school is unaffected. A parent session has only the children permission and no /school access.
func TestCampusesReadOnlyAndParent(t *testing.T) {
	e, a, b := newAuthEnv(t)
	oa, ob := e.owner(t, a), e.owner(t, b)
	mainA := e.campusOf(t, a)
	e.exec(t, `UPDATE tenants SET status = 'suspended' WHERE id = $1`, a.id)

	wantCode(t, "suspended lists", e.do(t, schoolCall(oa, http.MethodGet, campuses.Path, nil)), http.StatusOK, "")
	wantCode(t, "suspended creates", e.do(t, schoolCall(oa, http.MethodPost, campuses.Path, campusBody("EAST"))),
		http.StatusLocked, "tenant_read_only")
	wantCode(t, "suspended edits", e.do(t, schoolCall(oa, http.MethodPatch, campusPath(mainA),
		patchBody(campusBody("MAIN"), 1, true))), http.StatusLocked, "tenant_read_only")
	var n, v int
	e.q(t, `SELECT count(*) FROM campuses WHERE tenant_id = $1`, &n, a.id)
	e.q(t, `SELECT version FROM campuses WHERE id = $1`, &v, mainA)
	if n != 1 || v != 1 {
		t.Fatalf("read-only writes changed A: %d campuses, version %d", n, v)
	}
	e.q(t, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND entity = 'campus'`, &n, a.id)
	if n != 0 {
		t.Fatalf("read-only writes audited: %d rows", n)
	}
	wantCode(t, "B still writes", e.do(t, schoolCall(ob, http.MethodPost, campuses.Path, campusBody("EAST"))),
		http.StatusCreated, "")

	g := e.guardian(t, b, randomMobile(t), true)
	tok := e.parentToken(t, b, g, installOne)
	me := e.do(t, meWithBearer(tok, installOne))
	wantCode(t, "parent me", me, http.StatusOK, "")
	if got := fmt.Sprint(me.body["permissions"]); got != "[children]" {
		t.Fatalf("parent permissions: %s", got)
	}
	c := meWithBearer(tok, installOne)
	c.path = campuses.Path
	wantCode(t, "parent lists campuses", e.do(t, c), http.StatusForbidden, "forbidden")
	c.method, c.body = http.MethodPost, campusBody("PARENT")
	wantCode(t, "parent creates campus", e.do(t, c), http.StatusForbidden, "forbidden")
}
