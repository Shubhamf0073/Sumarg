//go:build integration

package main

import (
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/campuses"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/crew"
)

func crewPath(id int64) string { return fmt.Sprintf("%s/%d", crew.Path, id) }

func driverRecord(user int64) map[string]any {
	return map[string]any{"user_id": user, "licence_no": "gj01 2011-0012345", "licence_expiry": "2030-04-01",
		"badge_no": "B-77", "police_verified_on": "2026-06-01", "status": "active"}
}

func crewPatch(rec map[string]any, version int) map[string]any {
	out := map[string]any{"version": version}
	for k, v := range rec {
		if k != "user_id" {
			out[k] = v
		}
	}
	return out
}

// crewUser adds a driver/attendant on campus (nil = all campuses) straight in the database.
func (e *authEnv) crewUser(t *testing.T, s school, role string, campus *int64) int64 {
	t.Helper()
	var id int64
	e.q(t, `INSERT INTO users (tenant_id, campus_id, name, mobile, role, pin_hash) VALUES ($1, $2, $3, $4, $5, 'x')
		RETURNING id`, &id, s.id, campus, "Crew "+role, randomMobile(t), role)
	return id
}

// crewUserIDs are the list's user ids; recordOf is the list row's record for user (nil if none).
func crewUserIDs(t *testing.T, r resp) []int64 {
	t.Helper()
	items, _ := r.body["items"].([]any)
	var ids []int64
	for _, it := range items {
		ids = append(ids, int64(it.(map[string]any)["user_id"].(float64)))
	}
	return ids
}

func recordOf(r resp, user int64) map[string]any {
	items, _ := r.body["items"].([]any)
	for _, it := range items {
		m := it.(map[string]any)
		if int64(m["user_id"].(float64)) == user {
			rec, _ := m["record"].(map[string]any)
			return rec
		}
	}
	return nil
}

func recID(r resp) int64 {
	rec, _ := r.body["record"].(map[string]any)
	v, _ := rec["id"].(float64)
	return int64(v)
}

func TestCrewTwoSchools(t *testing.T) {
	e, a, b := newAuthEnv(t)
	oa, ob := e.owner(t, a), e.owner(t, b)

	// The seeded driver is listed without a record until one is added.
	l := e.do(t, schoolCall(oa, http.MethodGet, crew.Path, nil))
	wantCode(t, "list", l, http.StatusOK, "")
	if ids := crewUserIDs(t, l); !slices.Equal(ids, []int64{a.driverID}) || recordOf(l, a.driverID) != nil {
		t.Fatalf("A lists %s", l.raw)
	}

	// A driver needs a licence number and expiry.
	noLic := driverRecord(a.driverID)
	delete(noLic, "licence_no")
	wantCode(t, "driver without licence", e.do(t, schoolCall(oa, http.MethodPost, crew.Path, noLic)),
		http.StatusUnprocessableEntity, "value_invalid")
	noExp := driverRecord(a.driverID)
	delete(noExp, "licence_expiry")
	wantCode(t, "driver without expiry", e.do(t, schoolCall(oa, http.MethodPost, crew.Path, noExp)),
		http.StatusUnprocessableEntity, "value_invalid")

	// Add: the licence is normalised, kind is the role, audited.
	body := driverRecord(a.driverID)
	r := e.do(t, schoolCall(oa, http.MethodPost, crew.Path, body))
	wantCode(t, "create", r, http.StatusCreated, "")
	rec, _ := r.body["record"].(map[string]any)
	if rec["licence_no"] != "GJ0120110012345" || rec["kind"] != "driver" || rec["version"].(float64) != 1 ||
		rec["medical_checked_on"] != nil || r.body["name"] != "Driver" {
		t.Fatalf("created: %s", r.raw)
	}
	c1 := recID(r)
	var n int
	e.q(t, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = 'crew.created' AND entity_id = $2
		AND user_id = $3 AND changes->'after'->>'licence_no' = 'GJ0120110012345'`, &n, a.id, c1, a.ownerID)
	if n != 1 {
		t.Fatalf("create audit rows: %d", n)
	}
	wantCode(t, "second record", e.do(t, schoolCall(oa, http.MethodPost, crew.Path, body)),
		http.StatusConflict, "duplicate")
	wantCode(t, "portal user", e.do(t, schoolCall(oa, http.MethodPost, crew.Path, driverRecord(a.ownerID))),
		http.StatusConflict, "user_kind")
	wantCode(t, "no such user", e.do(t, schoolCall(oa, http.MethodPost, crew.Path, driverRecord(1<<40))),
		http.StatusNotFound, "not_found")
	if got := recordOf(e.do(t, schoolCall(oa, http.MethodGet, crew.Path, nil)), a.driverID); got == nil ||
		int64(got["id"].(float64)) != c1 {
		t.Fatalf("list record %v", got)
	}

	// The other school's driver and record don't exist for B; B's list has only its own driver.
	wantCode(t, "B adds for A's driver", e.do(t, schoolCall(ob, http.MethodPost, crew.Path, driverRecord(a.driverID))),
		http.StatusNotFound, "not_found")
	wantCode(t, "B gets A's record", e.do(t, schoolCall(ob, http.MethodGet, crewPath(c1), nil)),
		http.StatusNotFound, "not_found")
	wantCode(t, "B edits A's record", e.do(t, schoolCall(ob, http.MethodPatch, crewPath(c1), crewPatch(body, 1))),
		http.StatusNotFound, "not_found")
	if ids := crewUserIDs(t, e.do(t, schoolCall(ob, http.MethodGet, crew.Path, nil))); !slices.Equal(ids, []int64{b.driverID}) {
		t.Fatalf("B lists %v", ids)
	}
	wantCode(t, "B adds its own", e.do(t, schoolCall(ob, http.MethodPost, crew.Path, driverRecord(b.driverID))),
		http.StatusCreated, "")

	// Edit at the loaded version; stale is refused; a driver can't lose the licence.
	body["status"], body["medical_checked_on"] = "on_leave", "2026-11-01"
	r = e.do(t, schoolCall(oa, http.MethodPatch, crewPath(c1), crewPatch(body, 1)))
	wantCode(t, "edit", r, http.StatusOK, "")
	if rec, _ := r.body["record"].(map[string]any); rec["status"] != "on_leave" || rec["version"].(float64) != 2 ||
		rec["medical_checked_on"] != "2026-11-01" {
		t.Fatalf("edited: %s", r.raw)
	}
	e.q(t, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = 'crew.updated' AND entity_id = $2
		AND changes->'before'->>'status' = 'active' AND changes->'after'->>'status' = 'on_leave'`, &n, a.id, c1)
	if n != 1 {
		t.Fatalf("edit audit rows: %d", n)
	}
	wantCode(t, "stale edit", e.do(t, schoolCall(oa, http.MethodPatch, crewPath(c1), crewPatch(body, 1))),
		http.StatusConflict, "crew_changed")
	body["licence_no"] = " "
	wantCode(t, "drop licence", e.do(t, schoolCall(oa, http.MethodPatch, crewPath(c1), crewPatch(body, 2))),
		http.StatusUnprocessableEntity, "value_invalid")

	for name, edit := range map[string]func(map[string]any){
		"bad status":   func(m map[string]any) { m["status"] = "fired" },
		"bad date":     func(m map[string]any) { m["licence_expiry"] = "01-04-2030" },
		"long licence": func(m map[string]any) { m["licence_no"] = "GJ01201100123450000000000000000" },
	} {
		m := driverRecord(a.driverID)
		edit(m)
		wantCode(t, name, e.do(t, schoolCall(oa, http.MethodPost, crew.Path, m)), http.StatusBadRequest, "validation_failed")
	}
}

// Driver ↔ attendant on the user moves the record's kind; an attendant without a licence can't become a driver.
func TestCrewKindFollowsRole(t *testing.T) {
	e, a, _ := newAuthEnv(t)
	oa := e.owner(t, a)
	mainA := e.campusOf(t, a)
	att := e.crewUser(t, a, "attendant", &mainA)
	r := e.do(t, schoolCall(oa, http.MethodPost, crew.Path, map[string]any{"user_id": att, "status": "active"}))
	wantCode(t, "attendant record", r, http.StatusCreated, "")
	rid := recID(r)

	var mobile string
	var v int
	e.q(t, `SELECT mobile FROM users WHERE id = $1`, &mobile, att)
	toRole := func(role string) resp {
		e.q(t, `SELECT version FROM users WHERE id = $1`, &v, att)
		return e.do(t, schoolCall(oa, http.MethodPatch, userPath(att),
			userPatch(map[string]any{"name": "Crew attendant", "mobile": mobile, "role": role, "campus_id": mainA}, v, true)))
	}
	wantCode(t, "to driver without licence", toRole("driver"), http.StatusUnprocessableEntity, "licence_required")
	var role, kind string
	e.q(t, `SELECT role FROM users WHERE id = $1`, &role, att)
	e.q(t, `SELECT kind FROM crew WHERE id = $1`, &kind, rid)
	if role != "attendant" || kind != "attendant" {
		t.Fatalf("refused change left role %s kind %s", role, kind)
	}

	wantCode(t, "add licence", e.do(t, schoolCall(oa, http.MethodPatch, crewPath(rid), map[string]any{"version": 1,
		"licence_no": "GJ0120110099999", "licence_expiry": "2029-01-01", "status": "active"})), http.StatusOK, "")
	wantCode(t, "to driver", toRole("driver"), http.StatusOK, "")
	if r := e.do(t, schoolCall(oa, http.MethodGet, crewPath(rid), nil)); r.body["role"] != "driver" ||
		r.body["record"].(map[string]any)["kind"] != "driver" {
		t.Fatalf("after promotion: %s", r.raw)
	}
	wantCode(t, "back to attendant", toRole("attendant"), http.StatusOK, "")
	e.q(t, `SELECT kind FROM crew WHERE id = $1`, &kind, rid)
	if kind != "attendant" {
		t.Fatalf("kind %s", kind)
	}
}

func TestCrewRoles(t *testing.T) {
	e, a, b := newAuthEnv(t)
	oa := e.owner(t, a)
	mainA := e.campusOf(t, a)
	r := e.do(t, schoolCall(oa, http.MethodPost, campuses.Path, campusBody("EAST")))
	wantCode(t, "create campus", r, http.StatusCreated, "")
	east := idOf(r)
	onEast := e.crewUser(t, a, "attendant", &east)
	allCampus := e.crewUser(t, a, "attendant", nil)
	r = e.do(t, schoolCall(oa, http.MethodPost, crew.Path, map[string]any{"user_id": onEast, "status": "active"}))
	wantCode(t, "record on east", r, http.StatusCreated, "")
	eastRec := recID(r)

	// All-campus admin and transport manager see every crew user and add records anywhere.
	for _, role := range []string{"admin", "transport_manager"} {
		p := e.staffSession(t, a, role, nil)
		if ids := crewUserIDs(t, e.do(t, schoolCall(p, http.MethodGet, crew.Path, nil))); !slices.Equal(ids,
			[]int64{a.driverID, onEast, allCampus}) {
			t.Fatalf("%s lists %v", role, ids)
		}
	}
	tm := e.staffSession(t, a, "transport_manager", nil)
	wantCode(t, "tm adds for all-campus crew", e.do(t, schoolCall(tm, http.MethodPost, crew.Path,
		map[string]any{"user_id": allCampus, "status": "active"})), http.StatusCreated, "")

	// A campus-scoped transport manager (or admin) reaches only MAIN's crew.
	for _, role := range []string{"transport_manager", "admin"} {
		p := e.staffSession(t, a, role, &mainA)
		if ids := crewUserIDs(t, e.do(t, schoolCall(p, http.MethodGet, crew.Path, nil))); !slices.Equal(ids,
			[]int64{a.driverID}) {
			t.Fatalf("scoped %s lists %v", role, ids)
		}
		wantCode(t, role+" gets east's record", e.do(t, schoolCall(p, http.MethodGet, crewPath(eastRec), nil)),
			http.StatusNotFound, "not_found")
		wantCode(t, role+" edits east's record", e.do(t, schoolCall(p, http.MethodPatch, crewPath(eastRec),
			map[string]any{"version": 1, "status": "left"})), http.StatusNotFound, "not_found")
		wantCode(t, role+" adds for all-campus crew", e.do(t, schoolCall(p, http.MethodPost, crew.Path,
			map[string]any{"user_id": e.crewUser(t, a, "attendant", nil), "status": "active"})),
			http.StatusNotFound, "not_found")
	}
	sc := e.staffSession(t, a, "transport_manager", &mainA)
	wantCode(t, "scoped adds on own campus", e.do(t, schoolCall(sc, http.MethodPost, crew.Path,
		driverRecord(a.driverID))), http.StatusCreated, "")

	// The driver app and parents have no crew-record access.
	tok := e.pinSession(t, a, installOne)
	c := meWithBearer(tok, installOne)
	c.path = crew.Path
	wantCode(t, "driver lists", e.do(t, c), http.StatusForbidden, "forbidden")
	g := e.guardian(t, b, randomMobile(t), true)
	c = meWithBearer(e.parentToken(t, b, g, installOne), installOne)
	c.path = crew.Path
	wantCode(t, "parent lists", e.do(t, c), http.StatusForbidden, "forbidden")

	// A suspended school reads but changes nothing.
	e.exec(t, `UPDATE tenants SET status = 'suspended' WHERE id = $1`, a.id)
	wantCode(t, "suspended lists", e.do(t, schoolCall(oa, http.MethodGet, crew.Path, nil)), http.StatusOK, "")
	wantCode(t, "suspended edits", e.do(t, schoolCall(oa, http.MethodPatch, crewPath(eastRec),
		map[string]any{"version": 1, "status": "left"})), http.StatusLocked, "tenant_read_only")
	var st string
	e.q(t, `SELECT status FROM crew WHERE id = $1`, &st, eastRec)
	if st != "active" {
		t.Fatalf("read-only edit changed status to %s", st)
	}
}
