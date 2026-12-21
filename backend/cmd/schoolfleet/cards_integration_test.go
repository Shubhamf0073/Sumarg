//go:build integration

package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/campuses"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/routes"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/students"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/vehicles"
)

func cardPath(id int64) string { return studentPath(id) + "/card" }

func (e *authEnv) vehicle(t *testing.T, p portal, campus int64, reg string) int64 {
	t.Helper()
	r := e.do(t, schoolCall(p, http.MethodPost, vehicles.Path, vehicleBody(campus, reg)))
	wantCode(t, "vehicle "+reg, r, http.StatusCreated, "")
	return idOf(r)
}

// routeOnBus adds a route run by vehicle with one stop and returns the route and stop ids.
func (e *authEnv) routeOnBus(t *testing.T, p portal, campus, vehicle int64, code, dir string) (int64, int64) {
	t.Helper()
	r := e.do(t, schoolCall(p, http.MethodPost, routes.Path, with(routeBody(campus, code, dir), "vehicle_id", vehicle)))
	wantCode(t, "route "+code, r, http.StatusCreated, "")
	id := idOf(r)
	r = e.do(t, schoolCall(p, http.MethodPut, stopsPath(id), map[string]any{"version": 1,
		"stops": []stopIn{newStop(code+" stop", 23.01, 72.5)}}))
	wantCode(t, "stops "+code, r, http.StatusOK, "")
	return id, int64(stopsOfResp(t, r)[0].(map[string]any)["id"].(float64))
}

// rosterVer is the vehicle's roster version (0 = never bumped).
func (e *authEnv) rosterVer(t *testing.T, vehicle int64) int64 {
	t.Helper()
	var v int64
	e.q(t, `SELECT coalesce((SELECT ver FROM vehicle_rosters WHERE vehicle_id = $1), 0)`, &v, vehicle)
	return v
}

func issue(p portal, student int64, uid string) call {
	return schoolCall(p, http.MethodPost, cardPath(student), map[string]any{"uid": uid})
}

func revoke(p portal, student int64, reason string) call {
	return schoolCall(p, http.MethodDelete, cardPath(student), map[string]any{"reason": reason})
}

func TestCardsTwoSchools(t *testing.T) {
	e, a, b := newAuthEnv(t)
	oa, ob := e.owner(t, a), e.owner(t, b)
	mainA, mainB := e.campusOf(t, a), e.campusOf(t, b)
	bus1, bus2, bus3 := e.vehicle(t, oa, mainA, "GJ01AB1201"), e.vehicle(t, oa, mainA, "GJ01AB1202"),
		e.vehicle(t, oa, mainA, "GJ01AB1203")
	busB := e.vehicle(t, ob, mainB, "GJ01AB1209")
	am, amStop := e.routeOnBus(t, oa, mainA, bus1, "R-01", "to_school")
	pm, pmStop := e.routeOnBus(t, oa, mainA, bus2, "R-01", "from_school")
	bm, bmStop := e.routeOnBus(t, ob, mainB, busB, "B-01", "to_school")

	r := e.do(t, schoolCall(oa, http.MethodPost, students.Path, with(studentBody(mainA, "A1"),
		"to_route_id", am, "to_stop_id", amStop, "from_route_id", pm, "from_stop_id", pmStop)))
	wantCode(t, "student a1", r, http.StatusCreated, "")
	s1 := idOf(r)
	r = e.do(t, schoolCall(oa, http.MethodPost, students.Path, with(studentBody(mainA, "A2"), "name", "Diya Patel")))
	wantCode(t, "student a2", r, http.StatusCreated, "")
	s2 := idOf(r)
	r = e.do(t, schoolCall(ob, http.MethodPost, students.Path, with(studentBody(mainB, "B1"),
		"to_route_id", bm, "to_stop_id", bmStop)))
	wantCode(t, "student b1", r, http.StatusCreated, "")
	sb := idOf(r)
	if e.rosterVer(t, bus1) != 0 || e.rosterVer(t, busB) != 0 {
		t.Fatal("rosters bumped before any card")
	}

	// Issue as the desk reader typed it: separators dropped, uppercased; both of the student's buses bumped.
	r = e.do(t, issue(oa, s1, " 04:a1:b2:c3 "))
	wantCode(t, "issue", r, http.StatusOK, "")
	if r.body["uid"] != "04A1B2C3" {
		t.Fatalf("issued: %s", r.raw)
	}
	v1, v2 := e.rosterVer(t, bus1), e.rosterVer(t, bus2)
	if v1 == 0 || v2 == 0 || e.rosterVer(t, bus3) != 0 || e.rosterVer(t, busB) != 0 {
		t.Fatalf("roster versions after issue: %d %d %d %d", v1, v2, e.rosterVer(t, bus3), e.rosterVer(t, busB))
	}
	r = e.do(t, schoolCall(oa, http.MethodGet, studentPath(s1), nil))
	if c, _ := r.body["card"].(map[string]any); c == nil || c["uid"] != "04A1B2C3" {
		t.Fatalf("student card: %s", r.raw)
	}
	if n := e.auditCount(t, a.id, "card.issued"); n != 1 {
		t.Fatalf("issue audit rows: %d", n)
	}
	// A second tap at the desk changes nothing.
	wantCode(t, "same uid again", e.do(t, issue(oa, s1, "04A1B2C3")), http.StatusOK, "")
	if e.auditCount(t, a.id, "card.issued") != 1 || e.rosterVer(t, bus1) != v1 {
		t.Fatal("same uid again was recorded")
	}

	for _, bad := range []string{"1234567890", "04A1B2C", "GHIJKLMN", "04A1B2C3D4"} {
		wantCode(t, "uid "+bad, e.do(t, issue(oa, s2, bad)), http.StatusUnprocessableEntity, "uid_invalid")
	}
	wantCode(t, "uid on another student", e.do(t, issue(oa, s2, "04a1b2c3")), http.StatusConflict, "card_in_use")
	wantCode(t, "same uid, other school", e.do(t, issue(ob, sb, "04A1B2C3")), http.StatusOK, "")
	wantCode(t, "other school's student", e.do(t, issue(ob, s1, "0B0B0B0B")), http.StatusNotFound, "not_found")
	wantCode(t, "revoke other school's", e.do(t, revoke(ob, s1, "lost")), http.StatusNotFound, "not_found")
	vB := e.rosterVer(t, busB)
	if vB == 0 {
		t.Fatal("school B's bus not bumped")
	}

	// Replace: the old card is revoked "replaced" and its uid is free again.
	wantCode(t, "replace", e.do(t, issue(oa, s1, "0A1B2C3D4E5F60")), http.StatusOK, "")
	if n := e.count(t, `SELECT count(*) FROM rfid_cards WHERE tenant_id = $1 AND student_id = $2
		AND uid = '04A1B2C3' AND revoke_reason = 'replaced' AND revoked_at IS NOT NULL`, a.id, s1); n != 1 {
		t.Fatalf("replaced rows: %d", n)
	}
	if e.rosterVer(t, bus1) <= v1 {
		t.Fatal("replace didn't bump")
	}
	wantCode(t, "freed uid", e.do(t, issue(oa, s2, "04A1B2C3")), http.StatusOK, "")

	// Revoke with a reason; a second revoke finds no card. The other school's card is untouched.
	wantCode(t, "revoke", e.do(t, revoke(oa, s2, "  lost  on the bus ")), http.StatusNoContent, "")
	wantCode(t, "revoke again", e.do(t, revoke(oa, s2, "lost")), http.StatusNotFound, "not_found")
	if n := e.count(t, `SELECT count(*) FROM rfid_cards WHERE tenant_id = $1 AND student_id = $2
		AND revoke_reason = 'lost on the bus'`, a.id, s2); n != 1 {
		t.Fatalf("revoked rows: %d", n)
	}
	if e.auditCount(t, a.id, "card.revoked") != 1 || e.auditCount(t, b.id, "card.revoked") != 0 {
		t.Fatal("revoke audit")
	}
	if e.count(t, `SELECT count(*) FROM rfid_cards WHERE tenant_id = $1 AND revoked_at IS NULL`, b.id) != 1 ||
		e.rosterVer(t, busB) != vB {
		t.Fatal("school B changed")
	}

	// A carded student's name edit bumps their buses; a stop-free edit of an uncarded one doesn't.
	v1 = e.rosterVer(t, bus1)
	r = e.do(t, schoolCall(oa, http.MethodPatch, studentPath(s1), with(studentBody(mainA, "A1"), "version", 1,
		"name", "Aarav S", "to_route_id", am, "to_stop_id", amStop, "from_route_id", pm, "from_stop_id", pmStop)))
	wantCode(t, "rename carded", r, http.StatusOK, "")
	if c, _ := r.body["card"].(map[string]any); c == nil || c["uid"] != "0A1B2C3D4E5F60" {
		t.Fatalf("update response card: %s", r.raw)
	}
	if e.rosterVer(t, bus1) <= v1 {
		t.Fatal("rename didn't bump")
	}
	v3 := e.rosterVer(t, bus3)
	wantCode(t, "rename uncarded", e.do(t, schoolCall(oa, http.MethodPatch, studentPath(s2),
		with(studentBody(mainA, "A2"), "version", 1, "name", "Diya P"))), http.StatusOK, "")

	// Moving the morning route to bus 3 bumps buses 1 and 3, not bus 2.
	v1, v2 = e.rosterVer(t, bus1), e.rosterVer(t, bus2)
	r = e.do(t, schoolCall(oa, http.MethodGet, routePath(am), nil))
	wantCode(t, "get route", r, http.StatusOK, "")
	wantCode(t, "move route to bus 3", e.do(t, schoolCall(oa, http.MethodPatch, routePath(am),
		with(routeBody(mainA, "R-01", "to_school"), "version", r.body["version"], "vehicle_id", bus3))), http.StatusOK, "")
	if e.rosterVer(t, bus1) <= v1 || e.rosterVer(t, bus3) <= v3 || e.rosterVer(t, bus2) != v2 {
		t.Fatalf("route move bumps: %d→%d, %d→%d, %d→%d", v1, e.rosterVer(t, bus1), v3, e.rosterVer(t, bus3),
			v2, e.rosterVer(t, bus2))
	}

	// Leaving keeps the card but bumps (the roster drops the leaver); a left student gets no new card; coming back
	// puts the same card back on the roster.
	v2 = e.rosterVer(t, bus2)
	left := with(studentBody(mainA, "A1"), "version", 2, "name", "Aarav S", "status", "left", "to_route_id", am,
		"to_stop_id", amStop, "from_route_id", pm, "from_stop_id", pmStop)
	wantCode(t, "left", e.do(t, schoolCall(oa, http.MethodPatch, studentPath(s1), left)), http.StatusOK, "")
	if n := e.count(t, `SELECT count(*) FROM rfid_cards WHERE tenant_id = $1 AND student_id = $2
		AND revoked_at IS NULL`, a.id, s1); n != 1 {
		t.Fatalf("leaver's current cards: %d", n)
	}
	if e.rosterVer(t, bus2) <= v2 {
		t.Fatal("leaving didn't bump")
	}
	wantCode(t, "issue to leaver", e.do(t, issue(oa, s1, "0C0C0C0C")), http.StatusConflict, "student_left")
	v2 = e.rosterVer(t, bus2)
	wantCode(t, "back to active", e.do(t, schoolCall(oa, http.MethodPatch, studentPath(s1),
		with(left, "version", 3, "status", "active"))), http.StatusOK, "")
	if e.rosterVer(t, bus2) <= v2 {
		t.Fatal("coming back didn't bump")
	}
}

// UHF EPC cards (M8R.5): a 96- or 128-bit EPC as a desk reader in keyboard mode types it is stored normalised, per
// school; lengths a unit never accepts are refused; old 13.56 MHz UIDs stay valid next to them (docs/09 V26).
func TestEPCCardsTwoSchools(t *testing.T) {
	e, a, b := newAuthEnv(t)
	oa, ob := e.owner(t, a), e.owner(t, b)
	mainA, mainB := e.campusOf(t, a), e.campusOf(t, b)
	student := func(p portal, campus int64, adm string) int64 {
		t.Helper()
		r := e.do(t, schoolCall(p, http.MethodPost, students.Path, studentBody(campus, adm)))
		wantCode(t, "student "+adm, r, http.StatusCreated, "")
		return idOf(r)
	}
	s1, s2, s3, sb := student(oa, mainA, "U1"), student(oa, mainA, "U2"), student(oa, mainA, "U3"),
		student(ob, mainB, "U1")
	const epc96, epc128 = "E28011700000020A1B2C3D4E", "E28011700000020A1B2C3D4E5F6A7B8C"

	r := e.do(t, issue(oa, s1, "e2 80 11 70 00 00 02 0a 1b 2c 3d 4e\r\n"))
	wantCode(t, "EPC-96 typed by a reader", r, http.StatusOK, "")
	if r.body["uid"] != epc96 {
		t.Fatalf("EPC-96 stored as %s", r.raw)
	}
	wantCode(t, "EPC-128", e.do(t, issue(oa, s2, epc128)), http.StatusOK, "")
	wantCode(t, "old UID next to EPCs", e.do(t, issue(oa, s3, "04A1B2C3D4E5F6")), http.StatusOK, "")
	for _, bad := range []string{"E28011700000020A1B2C3D", "E28011700000020A1B2C3D4E5F", epc128 + "AE",
		"E28011700000020A1B2C3D4G"} {
		wantCode(t, "uid "+bad, e.do(t, issue(oa, s3, bad)), http.StatusUnprocessableEntity, "uid_invalid")
	}
	wantCode(t, "EPC on another student", e.do(t, issue(oa, s3, strings.ToLower(epc96))), http.StatusConflict,
		"card_in_use")
	wantCode(t, "same EPC, other school", e.do(t, issue(ob, sb, epc96)), http.StatusOK, "")
	wantCode(t, "other school's student", e.do(t, issue(ob, s1, epc128)), http.StatusNotFound, "not_found")
	if n := e.count(t, `SELECT count(*) FROM rfid_cards WHERE tenant_id = $1 AND revoked_at IS NULL
		AND uid IN ($2, $3)`, a.id, epc96, epc128); n != 2 {
		t.Fatalf("school A's EPC cards: %d", n)
	}
	if n := e.count(t, `SELECT count(*) FROM rfid_cards WHERE tenant_id = $1 AND uid = $2`, b.id, epc96); n != 1 {
		t.Fatalf("school B's EPC cards: %d", n)
	}
	// The database refuses what the unit never accepts, whoever writes it: a 10- and a 22-character id each hit the
	// CHECK (a DO block, so the refusal doesn't abort the test's connection).
	for _, bad := range []string{"04A1B2C3D4", "E28011700000020A1B2C3D"} {
		e.exec(t, fmt.Sprintf(`DO $$ BEGIN
			INSERT INTO rfid_cards (tenant_id, student_id, uid) VALUES (%d, %d, '%s');
			RAISE EXCEPTION 'rfid_cards accepted %s';
		EXCEPTION WHEN check_violation THEN NULL;
		END $$`, a.id, s3, bad, bad))
	}
}

func TestCardsCampusScopeAndRoles(t *testing.T) {
	e, a, b := newAuthEnv(t)
	oa := e.owner(t, a)
	mainA := e.campusOf(t, a)
	r := e.do(t, schoolCall(oa, http.MethodPost, campuses.Path, campusBody("EAST")))
	wantCode(t, "create campus", r, http.StatusCreated, "")
	east := idOf(r)
	r = e.do(t, schoolCall(oa, http.MethodPost, students.Path, studentBody(mainA, "M1")))
	wantCode(t, "main student", r, http.StatusCreated, "")
	onMain := idOf(r)
	r = e.do(t, schoolCall(oa, http.MethodPost, students.Path, studentBody(east, "E1")))
	wantCode(t, "east student", r, http.StatusCreated, "")
	onEast := idOf(r)
	wantCode(t, "owner issues east", e.do(t, issue(oa, onEast, "0E0E0E0E")), http.StatusOK, "")

	p := e.staffSession(t, a, "transport_manager", &mainA)
	wantCode(t, "scoped issues east", e.do(t, issue(p, onEast, "0F0F0F0F")), http.StatusNotFound, "not_found")
	wantCode(t, "scoped revokes east", e.do(t, revoke(p, onEast, "lost")), http.StatusNotFound, "not_found")
	wantCode(t, "scoped issues main", e.do(t, issue(p, onMain, "0F0F0F0F")), http.StatusOK, "")
	// The uid is taken on the other campus: refused without naming the student.
	r = e.do(t, issue(p, onMain, "0E0E0E0E"))
	wantCode(t, "scoped takes east's uid", r, http.StatusConflict, "card_in_use")

	// Read-only school: no writes.
	e.exec(t, `UPDATE tenants SET status = 'suspended' WHERE id = $1`, a.id)
	wantCode(t, "suspended issues", e.do(t, issue(oa, onMain, "0D0D0D0D")), http.StatusLocked, "tenant_read_only")
	wantCode(t, "suspended revokes", e.do(t, revoke(oa, onMain, "lost")), http.StatusLocked, "tenant_read_only")

	// Parents and crew have no transport permission.
	g := e.guardian(t, b, randomMobile(t), true)
	c := meWithBearer(e.parentToken(t, b, g, installOne), installOne)
	c.method, c.path, c.body = http.MethodPost, cardPath(onMain), map[string]any{"uid": "0A0A0A0A"}
	wantCode(t, "parent issues", e.do(t, c), http.StatusForbidden, "forbidden")
}
