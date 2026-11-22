//go:build integration

package main

import (
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/campuses"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/guardians"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/students"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/config"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
)

func guardianPath(id int64) string { return fmt.Sprintf("%s/%d", guardians.Path, id) }

func studentGuardiansPath(id int64) string { return fmt.Sprintf("%s/%d/guardians", students.Path, id) }

func linkBody(mobile, name, relation string, primary, pickup bool) map[string]any {
	return map[string]any{"mobile": mobile, "name": name, "language": "gu", "relation": relation,
		"is_primary": primary, "can_pickup": pickup}
}

func setGuardians(links ...map[string]any) map[string]any {
	if links == nil {
		links = []map[string]any{}
	}
	return map[string]any{"guardians": links}
}

// linkedIDs returns the guardian ids of a student-guardians response, in order.
func linkedIDs(t *testing.T, r resp) []int64 {
	t.Helper()
	items, _ := r.body["items"].([]any)
	var ids []int64
	for _, it := range items {
		ids = append(ids, int64(it.(map[string]any)["guardian"].(map[string]any)["id"].(float64)))
	}
	return ids
}

func TestGuardiansTwoSchools(t *testing.T) {
	e, a, b := newAuthEnv(t)
	oa, ob := e.owner(t, a), e.owner(t, b)
	mainA, mainB := e.campusOf(t, a), e.campusOf(t, b)
	r := e.do(t, schoolCall(oa, http.MethodPost, campuses.Path, campusBody("EAST")))
	wantCode(t, "second campus", r, http.StatusCreated, "")
	eastA := idOf(r)

	newStudent := func(p portal, campus int64, adm string) int64 {
		r := e.do(t, schoolCall(p, http.MethodPost, students.Path, studentBody(campus, adm)))
		wantCode(t, "student "+adm, r, http.StatusCreated, "")
		return idOf(r)
	}
	s1, s2, sEast := newStudent(oa, mainA, "A1"), newStudent(oa, mainA, "A2"), newStudent(oa, eastA, "E1")
	sB := newStudent(ob, mainB, "B1")

	// Set s1's guardians: both new; primary first in the answer; pickup flags kept; audited without mobiles.
	r = e.do(t, schoolCall(oa, http.MethodPut, studentGuardiansPath(s1), setGuardians(
		linkBody("9876500001", "  Meera   Shah ", "mother", false, true),
		linkBody("9876500002", "Raj Shah", "father", true, false))))
	wantCode(t, "set s1", r, http.StatusOK, "")
	ids := linkedIDs(t, r)
	if len(ids) != 2 {
		t.Fatalf("set s1: %s", r.raw)
	}
	father, mother := ids[0], ids[1]
	first := r.body["items"].([]any)[0].(map[string]any)
	second := r.body["items"].([]any)[1].(map[string]any)
	if first["is_primary"] != true || first["can_pickup"] != false || second["can_pickup"] != true ||
		second["guardian"].(map[string]any)["name"] != "Meera Shah" ||
		second["guardian"].(map[string]any)["language"] != "gu" {
		t.Fatalf("set s1 answer: %s", r.raw)
	}
	if n := e.count(t, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = 'student.guardians_set'
		AND entity_id = $2 AND jsonb_array_length(changes->'after') = 2 AND changes::text NOT LIKE '%98765%'`,
		a.id, s1); n != 1 {
		t.Fatalf("set audit rows: %d", n)
	}

	// A sibling: a known mobile with another name is refused until confirmed (a typo matching another family's
	// number mustn't link silently); the message names the stored guardian; nothing is saved.
	r = e.do(t, schoolCall(oa, http.MethodPut, studentGuardiansPath(s2), setGuardians(
		linkBody("9876500001", "Someone Else", "mother", true, true))))
	wantCode(t, "known mobile, other name", r, http.StatusConflict, "guardian_exists")
	if msg, _ := r.body["message"].(string); !strings.Contains(msg, "9876500001 is Meera Shah") {
		t.Fatalf("guardian_exists message: %s", r.raw)
	}
	if n := e.count(t, `SELECT count(*) FROM student_guardians WHERE tenant_id = $1 AND student_id = $2`, a.id, s2); n != 0 {
		t.Fatalf("refused save linked %d", n)
	}
	// The same name (any case and spacing) links without asking.
	wantCode(t, "known mobile, same name", e.do(t, schoolCall(oa, http.MethodPut, studentGuardiansPath(s2),
		setGuardians(linkBody("9876500001", " meera  SHAH", "mother", true, true)))), http.StatusOK, "")
	wantCode(t, "unlink s2 again", e.do(t, schoolCall(oa, http.MethodPut, studentGuardiansPath(s2), setGuardians())),
		http.StatusOK, "")
	// Confirmed: linked as stored (the sent name is ignored).
	r = e.do(t, schoolCall(oa, http.MethodPut, studentGuardiansPath(s2), setGuardians(
		with(linkBody("9876500001", "Someone Else", "mother", true, true), "link_existing", true))))
	wantCode(t, "set s2", r, http.StatusOK, "")
	if ids := linkedIDs(t, r); !slices.Equal(ids, []int64{mother}) ||
		r.body["items"].([]any)[0].(map[string]any)["guardian"].(map[string]any)["name"] != "Meera Shah" {
		t.Fatalf("set s2: %s", r.raw)
	}
	if n := e.count(t, `SELECT count(*) FROM guardians WHERE tenant_id = $1`, a.id); n != 2 {
		t.Fatalf("A guardians: %d", n)
	}

	// The same mobile in the other school is another guardian there.
	r = e.do(t, schoolCall(ob, http.MethodPut, studentGuardiansPath(sB), setGuardians(
		linkBody("9876500001", "Other Meera", "mother", true, true))))
	wantCode(t, "set B", r, http.StatusOK, "")
	gB := linkedIDs(t, r)[0]
	if gB == mother {
		t.Fatal("B linked A's guardian")
	}

	// Whole-save checks: repeated mobile, two primaries → 422 value_invalid; bad mobile, more than 6 → 400
	// validation_failed; nothing saved.
	seven := []map[string]any{}
	for i := range 7 {
		seven = append(seven, linkBody(fmt.Sprintf("98765000%d", 11+i), "X", "other", false, true))
	}
	for name, c := range map[string]struct {
		body   map[string]any
		status int
		code   string
	}{
		"repeated mobile": {setGuardians(linkBody("9876500003", "X", "other", false, true),
			linkBody("9876500003", "Y", "other", false, true)), http.StatusUnprocessableEntity, "value_invalid"},
		"two primaries": {setGuardians(linkBody("9876500003", "X", "other", true, true),
			linkBody("9876500004", "Y", "other", true, true)), http.StatusUnprocessableEntity, "value_invalid"},
		"bad mobile": {setGuardians(linkBody("1234567890", "X", "other", false, true)), http.StatusBadRequest,
			"validation_failed"},
		"seven": {setGuardians(seven...), http.StatusBadRequest, "validation_failed"},
	} {
		wantCode(t, name, e.do(t, schoolCall(oa, http.MethodPut, studentGuardiansPath(s1), c.body)), c.status, c.code)
	}
	if n := e.count(t, `SELECT count(*) FROM guardians WHERE tenant_id = $1`, a.id); n != 2 {
		t.Fatalf("A guardians after refused saves: %d", n)
	}

	// Moving the primary between the two kept guardians works (step 1 clears the flags first).
	r = e.do(t, schoolCall(oa, http.MethodPut, studentGuardiansPath(s1), setGuardians(
		linkBody("9876500001", "Meera Shah", "mother", true, true),
		linkBody("9876500002", "Raj Shah", "father", false, true))))
	wantCode(t, "swap primary", r, http.StatusOK, "")
	if ids := linkedIDs(t, r); !slices.Equal(ids, []int64{mother, father}) {
		t.Fatalf("swap primary: %s", r.raw)
	}

	// Unlink the father: the row stays, inactive; he drops out of the list and his guardian detail.
	r = e.do(t, schoolCall(oa, http.MethodPut, studentGuardiansPath(s1), setGuardians(
		linkBody("9876500001", "Meera Shah", "mother", true, true))))
	wantCode(t, "unlink", r, http.StatusOK, "")
	if n := e.count(t, `SELECT count(*) FROM student_guardians WHERE tenant_id = $1 AND guardian_id = $2
		AND NOT is_active AND NOT is_primary`, a.id, father); n != 1 {
		t.Fatalf("unlinked rows: %d", n)
	}
	r = e.do(t, schoolCall(oa, http.MethodGet, guardianPath(father), nil))
	wantCode(t, "father detail", r, http.StatusOK, "")
	if kids, _ := r.body["children"].([]any); len(kids) != 0 {
		t.Fatalf("father children: %s", r.raw)
	}
	// Relinking reactivates the same row.
	wantCode(t, "relink", e.do(t, schoolCall(oa, http.MethodPut, studentGuardiansPath(s1), setGuardians(
		linkBody("9876500001", "Meera Shah", "mother", true, true),
		linkBody("9876500002", "Raj Shah", "father", false, false)))), http.StatusOK, "")
	if n := e.count(t, `SELECT count(*) FROM student_guardians WHERE tenant_id = $1 AND student_id = $2`, a.id, s1); n != 2 {
		t.Fatalf("s1 link rows: %d", n)
	}

	// Lists: own school only; children counts; search by name and mobile prefix.
	r = e.do(t, schoolCall(oa, http.MethodGet, guardians.Path, nil))
	wantCode(t, "list", r, http.StatusOK, "")
	if ids := listIDs(t, r); !slices.Equal(ids, []int64{mother, father}) ||
		r.body["items"].([]any)[0].(map[string]any)["children"].(float64) != 2 {
		t.Fatalf("A list: %s", r.raw)
	}
	for q, want := range map[string][]int64{"?q=meera": {mother}, "?q=98765000": {mother, father},
		"?q=%25": nil, fmt.Sprintf("?limit=1&after=%d", mother): {father}} {
		if ids := listIDs(t, e.do(t, schoolCall(oa, http.MethodGet, guardians.Path+q, nil))); !slices.Equal(ids, want) {
			t.Fatalf("list %s: %v, want %v", q, ids, want)
		}
	}
	if ids := listIDs(t, e.do(t, schoolCall(ob, http.MethodGet, guardians.Path, nil))); !slices.Equal(ids, []int64{gB}) {
		t.Fatalf("B list: %v", ids)
	}

	// The other school's guardian and student don't exist.
	wantCode(t, "B gets A's guardian", e.do(t, schoolCall(ob, http.MethodGet, guardianPath(mother), nil)),
		http.StatusNotFound, "not_found")
	wantCode(t, "B edits A's guardian", e.do(t, schoolCall(ob, http.MethodPatch, guardianPath(mother),
		map[string]any{"version": 1, "name": "X", "mobile": "9876500009", "language": "en", "app_enabled": true})),
		http.StatusNotFound, "not_found")
	wantCode(t, "B reads A's student guardians", e.do(t, schoolCall(ob, http.MethodGet, studentGuardiansPath(s1), nil)),
		http.StatusNotFound, "not_found")
	wantCode(t, "B sets A's student guardians", e.do(t, schoolCall(ob, http.MethodPut, studentGuardiansPath(s1),
		setGuardians())), http.StatusNotFound, "not_found")

	// Campus scope: an East transport manager sees East's students' guardians only.
	tm := e.staffSession(t, a, "transport_manager", &eastA)
	wantCode(t, "east reads main student", e.do(t, schoolCall(tm, http.MethodGet, studentGuardiansPath(s1), nil)),
		http.StatusNotFound, "not_found")
	wantCode(t, "east sets main student", e.do(t, schoolCall(tm, http.MethodPut, studentGuardiansPath(s1),
		setGuardians())), http.StatusNotFound, "not_found")
	wantCode(t, "east gets main guardian", e.do(t, schoolCall(tm, http.MethodGet, guardianPath(father), nil)),
		http.StatusNotFound, "not_found")
	if ids := listIDs(t, e.do(t, schoolCall(tm, http.MethodGet, guardians.Path, nil))); len(ids) != 0 {
		t.Fatalf("east list before: %v", ids)
	}
	wantCode(t, "east, blank name", e.do(t, schoolCall(tm, http.MethodPut, studentGuardiansPath(sEast), setGuardians(
		linkBody("9876500001", "", "mother", false, true)))), http.StatusBadRequest, "validation_failed") // name required
	wantCode(t, "east links mother", e.do(t, schoolCall(tm, http.MethodPut, studentGuardiansPath(sEast), setGuardians(
		with(linkBody("9876500001", "Meera", "mother", false, true), "link_existing", true)))), http.StatusOK, "")
	r = e.do(t, schoolCall(tm, http.MethodGet, guardianPath(mother), nil))
	wantCode(t, "east gets mother", r, http.StatusOK, "")
	if kids := r.body["children"].([]any); len(kids) != 1 || int64(kids[0].(map[string]any)["student_id"].(float64)) != sEast {
		t.Fatalf("east sees mother's children: %s", r.raw)
	}

	// The mother is linked on Main too: the East user can't take over her login (new mobile → sign in as her) or
	// switch her app off; a rename is fine. A school-wide user can do both (below).
	takeover := map[string]any{"version": 1, "name": "Meera Shah", "mobile": "9876500099", "language": "gu",
		"app_enabled": true}
	wantCode(t, "east moves shared mobile", e.do(t, schoolCall(tm, http.MethodPatch, guardianPath(mother), takeover)),
		http.StatusForbidden, "forbidden")
	wantCode(t, "east switches shared app off", e.do(t, schoolCall(tm, http.MethodPatch, guardianPath(mother),
		with(takeover, "mobile", "9876500001", "app_enabled", false))), http.StatusForbidden, "forbidden")
	wantCode(t, "east renames shared", e.do(t, schoolCall(tm, http.MethodPatch, guardianPath(mother),
		with(takeover, "mobile", "9876500001", "name", "Meera R Shah"))), http.StatusOK, "")
	if n := e.count(t, `SELECT count(*) FROM guardians WHERE id = $1 AND mobile = '9876500001' AND app_enabled
		AND version = 2`, mother); n != 1 {
		t.Fatal("shared guardian's login changed by a campus user")
	}

	// Edit: version lock, duplicate mobile, sessions end on a new mobile / app off, not on a rename.
	e.parentToken(t, a, father, "install-father-1")
	live := func() int {
		return e.count(t, `SELECT count(*) FROM sessions WHERE guardian_id = $1 AND revoked_at IS NULL`, father)
	}
	if live() != 1 {
		t.Fatal("father has no session")
	}
	edit := map[string]any{"version": 1, "name": "Raj K Shah", "mobile": "9876500002", "language": "hi",
		"app_enabled": true}
	r = e.do(t, schoolCall(oa, http.MethodPatch, guardianPath(father), edit))
	wantCode(t, "rename", r, http.StatusOK, "")
	if r.body["version"].(float64) != 2 || r.body["language"] != "hi" || live() != 1 {
		t.Fatalf("rename: %s (sessions %d)", r.raw, live())
	}
	wantCode(t, "stale", e.do(t, schoolCall(oa, http.MethodPatch, guardianPath(father), edit)),
		http.StatusConflict, "guardian_changed")
	wantCode(t, "taken mobile", e.do(t, schoolCall(oa, http.MethodPatch, guardianPath(father),
		with(edit, "version", 2, "mobile", "9876500001"))), http.StatusConflict, "duplicate")
	wantCode(t, "app off", e.do(t, schoolCall(oa, http.MethodPatch, guardianPath(father),
		with(edit, "version", 2, "app_enabled", false))), http.StatusOK, "")
	if live() != 0 {
		t.Fatal("app off kept the session")
	}
	e.parentToken(t, a, mother, "install-mother-1")
	wantCode(t, "new mobile", e.do(t, schoolCall(oa, http.MethodPatch, guardianPath(mother),
		map[string]any{"version": 2, "name": "Meera Shah", "mobile": "9876500055", "language": "gu",
			"app_enabled": true})), http.StatusOK, "")
	if n := e.count(t, `SELECT count(*) FROM sessions WHERE guardian_id = $1 AND revoked_at IS NULL`, mother); n != 0 {
		t.Fatal("new mobile kept the session")
	}
	if n := e.count(t, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = 'guardian.updated'
		AND changes::text NOT LIKE '%98765%'`, a.id); n != 4 {
		t.Fatalf("guardian audit rows: %d", n)
	}

	// Parent and driver sessions have no transport permission.
	g := e.guardian(t, b, randomMobile(t), true)
	c := meWithBearer(e.parentToken(t, b, g, installOne), installOne)
	c.path = guardians.Path
	wantCode(t, "parent lists guardians", e.do(t, c), http.StatusForbidden, "forbidden")
	c = meWithBearer(e.pinSession(t, b, installTwo), installTwo)
	c.path = studentGuardiansPath(sB)
	wantCode(t, "driver reads student guardians", e.do(t, c), http.StatusForbidden, "forbidden")
}

// TestGuardianUnlinkHidesChild: the parent app's queries (sf_app, under RLS) read current links only, so an
// unlinked guardian no longer sees the child.
func TestGuardianUnlinkHidesChild(t *testing.T) {
	appURL := os.Getenv("TEST_APP_URL")
	if appURL == "" {
		t.Skip("TEST_APP_URL not set")
	}
	app, err := db.OpenApp(t.Context(), config.Secret(appURL), db.Options{Name: "test-guardian-unlink", MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	e, a, _ := newAuthEnv(t)
	oa := e.owner(t, a)
	r := e.do(t, schoolCall(oa, http.MethodPost, students.Path, studentBody(e.campusOf(t, a), "U1")))
	wantCode(t, "student", r, http.StatusCreated, "")
	s := idOf(r)
	r = e.do(t, schoolCall(oa, http.MethodPut, studentGuardiansPath(s), setGuardians(
		linkBody("9876500021", "Asha", "mother", true, true))))
	wantCode(t, "link", r, http.StatusOK, "")
	g := linkedIDs(t, r)[0]
	children := func() int {
		var n int
		if err := db.InTenantReadOnly(t.Context(), app, a.id, func(tx pgx.Tx) error {
			rows, err := tenantq.New(tx).MyChildren(t.Context(), g)
			n = len(rows)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if children() != 1 {
		t.Fatal("linked guardian doesn't see the child")
	}
	wantCode(t, "unlink", e.do(t, schoolCall(oa, http.MethodPut, studentGuardiansPath(s), setGuardians())),
		http.StatusOK, "")
	if children() != 0 {
		t.Fatal("unlinked guardian still sees the child")
	}
}
