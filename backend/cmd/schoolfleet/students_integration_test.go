//go:build integration

package main

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/campuses"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/routes"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/students"
)

func studentPath(id int64) string { return fmt.Sprintf("%s/%d", students.Path, id) }

func studentBody(campus int64, adm string) map[string]any {
	return map[string]any{"campus_id": campus, "admission_no": adm, "name": "Aarav Shah", "class_name": "Grade 5",
		"section": "B", "transport": true, "status": "active"}
}

// routeWithStops adds a route on campus with stops named after code and returns its id and stop ids in order.
func (e *authEnv) routeWithStops(t *testing.T, p portal, campus int64, code, dir string, n int) (int64, []int64) {
	t.Helper()
	r := e.do(t, schoolCall(p, http.MethodPost, routes.Path, routeBody(campus, code, dir)))
	wantCode(t, "route "+code, r, http.StatusCreated, "")
	id := idOf(r)
	var in []stopIn
	for i := range n {
		in = append(in, newStop(fmt.Sprintf("%s stop %d", code, i+1), 23.0+float64(i)/100, 72.5))
	}
	r = e.do(t, schoolCall(p, http.MethodPut, stopsPath(id), map[string]any{"version": 1, "stops": in}))
	wantCode(t, "stops "+code, r, http.StatusOK, "")
	var ids []int64
	for _, s := range stopsOfResp(t, r) {
		ids = append(ids, int64(s.(map[string]any)["id"].(float64)))
	}
	return id, ids
}

func (e *authEnv) istToday(t *testing.T) string {
	t.Helper()
	var d string
	e.q(t, `SELECT ((now() AT TIME ZONE 'Asia/Kolkata')::date)::text`, &d)
	return d
}

func TestStudentsTwoSchools(t *testing.T) {
	e, a, b := newAuthEnv(t)
	oa, ob := e.owner(t, a), e.owner(t, b)
	mainA, mainB := e.campusOf(t, a), e.campusOf(t, b)
	am, amStops := e.routeWithStops(t, oa, mainA, "R-01", "to_school", 2)
	pm, pmStops := e.routeWithStops(t, oa, mainA, "R-01", "from_school", 1)
	bm, bmStops := e.routeWithStops(t, ob, mainB, "B-01", "to_school", 1)

	// Add a student with both stops; the admission no is uppercased; audited.
	body := with(studentBody(mainA, "adm/2024-01"), "to_route_id", am, "to_stop_id", amStops[1],
		"from_route_id", pm, "from_stop_id", pmStops[0], "special_needs_note", "  needs help on the step ")
	r := e.do(t, schoolCall(oa, http.MethodPost, students.Path, body))
	wantCode(t, "create", r, http.StatusCreated, "")
	s1 := idOf(r)
	if r.body["admission_no"] != "ADM/2024-01" || r.body["special_needs_note"] != "needs help on the step" ||
		r.body["version"].(float64) != 1 || r.body["left_on"] != nil {
		t.Fatalf("created: %s", r.raw)
	}
	if n := e.count(t, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = 'student.created'
		AND entity_id = $2 AND changes->'after'->>'admission_no' = 'ADM/2024-01'`, a.id, s1); n != 1 {
		t.Fatalf("create audit rows: %d", n)
	}
	wantCode(t, "duplicate admission", e.do(t, schoolCall(oa, http.MethodPost, students.Path,
		studentBody(mainA, "ADM/2024-01"))), http.StatusConflict, "duplicate")
	wantCode(t, "same admission, other school", e.do(t, schoolCall(ob, http.MethodPost, students.Path,
		studentBody(mainB, "ADM/2024-01"))), http.StatusCreated, "")
	r = e.do(t, schoolCall(oa, http.MethodPost, students.Path, with(studentBody(mainA, "ADM-2"), "name", "Diya  Patel")))
	wantCode(t, "no stops", r, http.StatusCreated, "")
	s2 := idOf(r)

	// Lists: own school only; search, route and status filters; paging.
	if ids := listIDs(t, e.do(t, schoolCall(oa, http.MethodGet, students.Path, nil))); !slices.Equal(ids, []int64{s1, s2}) {
		t.Fatalf("A lists %v", ids)
	}
	if ids := listIDs(t, e.do(t, schoolCall(ob, http.MethodGet, students.Path, nil))); len(ids) != 1 || slices.Contains(ids, s1) {
		t.Fatalf("B lists %v", ids)
	}
	for q, want := range map[string][]int64{
		"?q=diya":                            {s2},
		"?q=adm/":                            {s1},
		"?q=%25":                             nil, // a literal %, not a wildcard
		fmt.Sprintf("?route_id=%d", pm):      {s1},
		"?status=left":                       nil,
		fmt.Sprintf("?route_id=%d", bm):      nil, // B's route: nothing of A's on it
		fmt.Sprintf("?limit=1&after=%d", s1): {s2},
	} {
		r := e.do(t, schoolCall(oa, http.MethodGet, students.Path+q, nil))
		wantCode(t, "list "+q, r, http.StatusOK, "")
		if ids := listIDs(t, r); !slices.Equal(ids, want) {
			t.Fatalf("list %s: %v, want %v", q, ids, want)
		}
	}

	// The other school's student, route and campus don't exist for B (and the other way round).
	wantCode(t, "B gets A's student", e.do(t, schoolCall(ob, http.MethodGet, studentPath(s1), nil)),
		http.StatusNotFound, "not_found")
	wantCode(t, "B edits A's student", e.do(t, schoolCall(ob, http.MethodPatch, studentPath(s1),
		with(studentBody(mainB, "X1"), "version", 1))), http.StatusNotFound, "not_found")
	wantCode(t, "B adds on A's campus", e.do(t, schoolCall(ob, http.MethodPost, students.Path,
		studentBody(mainA, "X2"))), http.StatusNotFound, "not_found")
	wantCode(t, "A uses B's route", e.do(t, schoolCall(oa, http.MethodPost, students.Path,
		with(studentBody(mainA, "X3"), "to_route_id", bm, "to_stop_id", bmStops[0]))), http.StatusNotFound, "not_found")
	wantCode(t, "A uses B's stop", e.do(t, schoolCall(oa, http.MethodPost, students.Path,
		with(studentBody(mainA, "X4"), "to_route_id", am, "to_stop_id", bmStops[0]))),
		http.StatusUnprocessableEntity, "value_invalid")

	// Edit at the loaded version; stale is refused.
	edit := with(body, "version", 1, "to_stop_id", amStops[0])
	r = e.do(t, schoolCall(oa, http.MethodPatch, studentPath(s1), edit))
	wantCode(t, "move stop", r, http.StatusOK, "")
	if r.body["version"].(float64) != 2 || r.body["to_stop_id"].(float64) != float64(amStops[0]) {
		t.Fatalf("edited: %s", r.raw)
	}
	if n := e.count(t, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = 'student.updated'
		AND entity_id = $2 AND (changes->'before'->>'to_stop_id')::bigint = $3`, a.id, s1, amStops[1]); n != 1 {
		t.Fatalf("edit audit rows: %d", n)
	}
	wantCode(t, "stale", e.do(t, schoolCall(oa, http.MethodPatch, studentPath(s1), edit)),
		http.StatusConflict, "student_changed")

	// No transport drops both stops.
	r = e.do(t, schoolCall(oa, http.MethodPatch, studentPath(s2), with(studentBody(mainA, "ADM-2"), "version", 1,
		"transport", false, "to_route_id", am, "to_stop_id", amStops[0])))
	wantCode(t, "no transport", r, http.StatusOK, "")
	if r.body["to_route_id"] != nil || r.body["to_stop_id"] != nil {
		t.Fatalf("no transport kept stops: %s", r.raw)
	}

	// Request validation.
	for name, m := range map[string]map[string]any{
		"blank name":   with(studentBody(mainA, "V1"), "name", "  "),
		"spaced adm":   with(studentBody(mainA, "V 1")),
		"bad status":   with(studentBody(mainA, "V1"), "status", "graduated"),
		"long note":    with(studentBody(mainA, "V1"), "special_needs_note", string(make([]byte, 301))),
		"bad status q": nil,
	} {
		if m == nil {
			wantCode(t, name, e.do(t, schoolCall(oa, http.MethodGet, students.Path+"?status=gone", nil)),
				http.StatusBadRequest, "validation_failed")
			continue
		}
		wantCode(t, name, e.do(t, schoolCall(oa, http.MethodPost, students.Path, m)),
			http.StatusBadRequest, "validation_failed")
	}
}

// Stop assignment: the route must be on the student's campus, run that way and be active; the stop must be an
// active stop of that route; route and stop come together. A stops save can't remove a stop an active student is on.
func TestStudentsStopAssignment(t *testing.T) {
	e, a, _ := newAuthEnv(t)
	oa := e.owner(t, a)
	mainA := e.campusOf(t, a)
	r := e.do(t, schoolCall(oa, http.MethodPost, campuses.Path, campusBody("EAST")))
	wantCode(t, "create campus", r, http.StatusCreated, "")
	east := idOf(r)
	am, amStops := e.routeWithStops(t, oa, mainA, "R-01", "to_school", 3)
	pm, pmStops := e.routeWithStops(t, oa, mainA, "R-01", "from_school", 1)
	eastAM, eastStops := e.routeWithStops(t, oa, east, "E-01", "to_school", 1)
	off, offStops := e.routeWithStops(t, oa, mainA, "R-OFF", "to_school", 1)
	wantCode(t, "switch route off", e.do(t, schoolCall(oa, http.MethodPatch, routePath(off),
		with(routeBody(mainA, "R-OFF", "to_school"), "version", 2, "is_active", false))), http.StatusOK, "")

	for name, c := range map[string]struct {
		kv     []any
		status int
		code   string
	}{
		"route without stop":    {[]any{"to_route_id", am}, http.StatusUnprocessableEntity, "value_invalid"},
		"stop without route":    {[]any{"from_stop_id", pmStops[0]}, http.StatusUnprocessableEntity, "value_invalid"},
		"stop of another route": {[]any{"to_route_id", am, "to_stop_id", pmStops[0]}, http.StatusUnprocessableEntity, "value_invalid"},
		"wrong direction":       {[]any{"to_route_id", pm, "to_stop_id", pmStops[0]}, http.StatusConflict, "assignment_invalid"},
		"other campus's route":  {[]any{"to_route_id", eastAM, "to_stop_id", eastStops[0]}, http.StatusConflict, "assignment_campus"},
		"inactive route":        {[]any{"to_route_id", off, "to_stop_id", offStops[0]}, http.StatusConflict, "assignment_invalid"},
		"unknown route":         {[]any{"to_route_id", am + 1000, "to_stop_id", amStops[0]}, http.StatusNotFound, "not_found"},
	} {
		wantCode(t, name, e.do(t, schoolCall(oa, http.MethodPost, students.Path,
			with(studentBody(mainA, "BAD"), c.kv...))), c.status, c.code)
	}
	if n := e.count(t, `SELECT count(*) FROM students WHERE tenant_id = $1`, a.id); n != 0 {
		t.Fatalf("refused adds stored %d students", n)
	}

	r = e.do(t, schoolCall(oa, http.MethodPost, students.Path, with(studentBody(mainA, "S1"),
		"to_route_id", am, "to_stop_id", amStops[2])))
	wantCode(t, "on stop 3", r, http.StatusCreated, "")
	s1 := idOf(r)

	// Removing stop 3 is refused while S1 is on it; once S1 has left it goes (left_on defaults to today).
	stops := e.do(t, schoolCall(oa, http.MethodGet, stopsPath(am), nil))
	two := keepAll(t, stops)[:2]
	wantCode(t, "remove stop in use", e.do(t, schoolCall(oa, http.MethodPut, stopsPath(am),
		map[string]any{"version": version(stops), "stops": two})), http.StatusConflict, "stop_in_use")
	left := with(studentBody(mainA, "S1"), "version", 1, "to_route_id", am, "to_stop_id", amStops[2], "status", "left")
	r = e.do(t, schoolCall(oa, http.MethodPatch, studentPath(s1), left))
	wantCode(t, "left", r, http.StatusOK, "")
	if r.body["left_on"] != e.istToday(t) {
		t.Fatalf("left_on: %s", r.raw)
	}
	wantCode(t, "remove stop after leaving", e.do(t, schoolCall(oa, http.MethodPut, stopsPath(am),
		map[string]any{"version": version(stops), "stops": two})), http.StatusOK, "")

	// A left student keeps the retired stop (edits of other fields go through), but can't come back on it.
	r = e.do(t, schoolCall(oa, http.MethodPatch, studentPath(s1), with(left, "version", 2, "class_name", "Grade 6",
		"left_on", "2099-01-01")))
	wantCode(t, "edit left student", r, http.StatusOK, "")
	if r.body["left_on"] != e.istToday(t) {
		t.Fatalf("future left_on not capped: %s", r.raw)
	}
	back := with(left, "version", 3, "status", "active")
	wantCode(t, "back on a retired stop", e.do(t, schoolCall(oa, http.MethodPatch, studentPath(s1), back)),
		http.StatusConflict, "assignment_invalid")
	r = e.do(t, schoolCall(oa, http.MethodPatch, studentPath(s1), with(back, "to_stop_id", amStops[0])))
	wantCode(t, "back on stop 1", r, http.StatusOK, "")
	if r.body["left_on"] != nil || r.body["status"] != "active" {
		t.Fatalf("back: %s", r.raw)
	}
	// Even a left student's stops must be on a route of their campus.
	wantCode(t, "left student, east route", e.do(t, schoolCall(oa, http.MethodPost, students.Path,
		with(studentBody(mainA, "S2"), "status", "left", "to_route_id", eastAM, "to_stop_id", eastStops[0]))),
		http.StatusConflict, "assignment_campus")

	// Moving the student to EAST re-checks the unchanged stops against the new campus.
	wantCode(t, "move campus, keep main stop", e.do(t, schoolCall(oa, http.MethodPatch, studentPath(s1),
		with(back, "version", 4, "to_stop_id", amStops[0], "campus_id", east))), http.StatusConflict, "assignment_campus")
	wantCode(t, "move campus with east stop", e.do(t, schoolCall(oa, http.MethodPatch, studentPath(s1),
		with(back, "version", 4, "campus_id", east, "to_route_id", eastAM, "to_stop_id", eastStops[0]))),
		http.StatusOK, "")
}

// The stop lock: a stops save retiring the stop holds its row lock; the assignment waits on its FOR SHARE and then
// reads is_active = false.
func TestStudentsStopRace(t *testing.T) {
	e, a, _ := newAuthEnv(t)
	oa := e.owner(t, a)
	mainA := e.campusOf(t, a)
	am, amStops := e.routeWithStops(t, oa, mainA, "R-01", "to_school", 2)

	ctx := context.Background()
	got := make(chan resp, 1)
	err := e.plat(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE stops SET is_active = false, seq = 101 WHERE id = $1`, amStops[1]); err != nil {
			return err
		}
		go func() {
			got <- e.do(t, schoolCall(oa, http.MethodPost, students.Path,
				with(studentBody(mainA, "RACE"), "to_route_id", am, "to_stop_id", amStops[1])))
		}()
		for deadline := time.Now().Add(10 * time.Second); ; {
			var waiting int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM pg_locks
				WHERE NOT granted AND pg_backend_pid() = ANY (pg_blocking_pids(pid))`).Scan(&waiting); err != nil {
				return err
			}
			if waiting > 0 {
				return nil
			}
			select {
			case r := <-got:
				return fmt.Errorf("assignment didn't wait for the stop lock: %d %s", r.code, r.raw)
			default:
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("assignment never waited on the stop lock")
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	wantCode(t, "assign racing retire", <-got, http.StatusConflict, "assignment_invalid")
}

// Route edits vs students: while an active student rides a route (either way), it can't move campus, flip direction
// or be switched off (409 route_in_use, nothing saved); other edits go through. Left students don't hold it, and
// another school's students never count.
func TestStudentsRouteInUse(t *testing.T) {
	e, a, b := newAuthEnv(t)
	oa, ob := e.owner(t, a), e.owner(t, b)
	mainA, mainB := e.campusOf(t, a), e.campusOf(t, b)
	r := e.do(t, schoolCall(oa, http.MethodPost, campuses.Path, campusBody("EAST")))
	wantCode(t, "create campus", r, http.StatusCreated, "")
	east := idOf(r)
	am, amStops := e.routeWithStops(t, oa, mainA, "R-01", "to_school", 1)
	pm, pmStops := e.routeWithStops(t, oa, mainA, "R-01", "from_school", 1)
	spare, spareStops := e.routeWithStops(t, oa, mainA, "R-02", "to_school", 1)
	bm, bmStops := e.routeWithStops(t, ob, mainB, "B-01", "to_school", 1)

	wantCode(t, "S1 both ways", e.do(t, schoolCall(oa, http.MethodPost, students.Path, with(studentBody(mainA, "S1"),
		"to_route_id", am, "to_stop_id", amStops[0], "from_route_id", pm, "from_stop_id", pmStops[0]))),
		http.StatusCreated, "")
	wantCode(t, "S2 left on spare", e.do(t, schoolCall(oa, http.MethodPost, students.Path, with(studentBody(mainA, "S2"),
		"status", "left", "to_route_id", spare, "to_stop_id", spareStops[0]))), http.StatusCreated, "")
	wantCode(t, "B's student", e.do(t, schoolCall(ob, http.MethodPost, students.Path, with(studentBody(mainB, "S1"),
		"to_route_id", bm, "to_stop_id", bmStops[0]))), http.StatusCreated, "")

	amBody := with(routeBody(mainA, "R-01", "to_school"), "version", 2)
	pmBody := with(routeBody(mainA, "R-01", "from_school"), "version", 2)
	for name, c := range map[string]struct {
		id   int64
		body map[string]any
	}{
		"move campus":    {am, with(amBody, "campus_id", east)},
		"flip direction": {am, with(amBody, "direction", "from_school", "code", "R-01X")},
		"switch off":     {am, with(amBody, "is_active", false)},
		"switch off pm":  {pm, with(pmBody, "is_active", false)},
	} {
		wantCode(t, name, e.do(t, schoolCall(oa, http.MethodPatch, routePath(c.id), c.body)),
			http.StatusConflict, "route_in_use")
	}
	if n := e.count(t, `SELECT count(*) FROM routes WHERE tenant_id = $1 AND id = ANY ($2) AND version = 2
		AND campus_id = $3 AND is_active`, a.id, []int64{am, pm}, mainA); n != 2 {
		t.Fatalf("refused edits saved: %d routes unchanged", n)
	}
	if n := e.count(t, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = 'route.updated'`, a.id); n != 0 {
		t.Fatalf("refused edits audited: %d", n)
	}

	// A rename on a busy route goes through; a left student doesn't hold a route; B's student doesn't hold A's.
	wantCode(t, "rename busy route", e.do(t, schoolCall(oa, http.MethodPatch, routePath(am),
		with(amBody, "name", "Morning loop"))), http.StatusOK, "")
	wantCode(t, "switch off spare", e.do(t, schoolCall(oa, http.MethodPatch, routePath(spare),
		with(routeBody(mainA, "R-02", "to_school"), "version", 2, "is_active", false))), http.StatusOK, "")
	wantCode(t, "B can't touch A's route", e.do(t, schoolCall(ob, http.MethodPatch, routePath(am),
		with(routeBody(mainB, "R-01", "to_school"), "version", 3, "is_active", false))), http.StatusNotFound, "not_found")
	wantCode(t, "B's busy route", e.do(t, schoolCall(ob, http.MethodPatch, routePath(bm),
		with(routeBody(mainB, "B-01", "to_school"), "version", 2, "is_active", false))), http.StatusConflict, "route_in_use")
}

// The route lock: an assignment holding the route FOR SHARE makes the route edit wait, and the edit then sees the
// student it committed (the check runs after the route row is locked, not before).
func TestStudentsRouteRace(t *testing.T) {
	e, a, _ := newAuthEnv(t)
	oa := e.owner(t, a)
	mainA := e.campusOf(t, a)
	am, amStops := e.routeWithStops(t, oa, mainA, "R-01", "to_school", 1)
	r := e.do(t, schoolCall(oa, http.MethodPost, students.Path, with(studentBody(mainA, "S1"),
		"status", "left", "to_route_id", am, "to_stop_id", amStops[0])))
	wantCode(t, "left student", r, http.StatusCreated, "")
	s1 := idOf(r)

	ctx := context.Background()
	got := make(chan resp, 1)
	err := e.plat(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM routes WHERE id = $1 FOR SHARE`, am); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE students SET status = 'active', left_on = NULL WHERE id = $1`, s1); err != nil {
			return err
		}
		go func() {
			got <- e.do(t, schoolCall(oa, http.MethodPatch, routePath(am),
				with(routeBody(mainA, "R-01", "to_school"), "version", 2, "is_active", false)))
		}()
		for deadline := time.Now().Add(10 * time.Second); ; {
			var waiting int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM pg_locks
				WHERE NOT granted AND pg_backend_pid() = ANY (pg_blocking_pids(pid))`).Scan(&waiting); err != nil {
				return err
			}
			if waiting > 0 {
				return nil
			}
			select {
			case r := <-got:
				return fmt.Errorf("route edit didn't wait for the assignment's lock: %d %s", r.code, r.raw)
			default:
			}
			if time.Now().After(deadline) {
				return fmt.Errorf("route edit never waited on the route lock")
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	wantCode(t, "switch off racing assignment", <-got, http.StatusConflict, "route_in_use")
}

func TestStudentsRolesAndScope(t *testing.T) {
	e, a, b := newAuthEnv(t)
	oa := e.owner(t, a)
	mainA := e.campusOf(t, a)
	r := e.do(t, schoolCall(oa, http.MethodPost, campuses.Path, campusBody("EAST")))
	wantCode(t, "create campus", r, http.StatusCreated, "")
	east := idOf(r)
	am, amStops := e.routeWithStops(t, oa, mainA, "R-01", "to_school", 1)
	eastAM, eastStops := e.routeWithStops(t, oa, east, "E-01", "to_school", 1)
	r = e.do(t, schoolCall(oa, http.MethodPost, students.Path, studentBody(mainA, "M1")))
	wantCode(t, "main student", r, http.StatusCreated, "")
	onMain := idOf(r)
	r = e.do(t, schoolCall(oa, http.MethodPost, students.Path, studentBody(east, "E1")))
	wantCode(t, "east student", r, http.StatusCreated, "")
	onEast := idOf(r)

	for _, role := range []string{"admin", "transport_manager"} {
		p := e.staffSession(t, a, role, nil)
		if ids := listIDs(t, e.do(t, schoolCall(p, http.MethodGet, students.Path, nil))); !slices.Contains(ids, onMain) ||
			!slices.Contains(ids, onEast) {
			t.Fatalf("%s lists %v", role, ids)
		}
		wantCode(t, role+" adds on east", e.do(t, schoolCall(p, http.MethodPost, students.Path,
			with(studentBody(east, "E-"+role[:2]), "to_route_id", eastAM, "to_stop_id", eastStops[0]))), http.StatusCreated, "")
	}

	// A campus-scoped transport manager reaches only MAIN's students and routes, and can't move a student away.
	p := e.staffSession(t, a, "transport_manager", &mainA)
	if ids := listIDs(t, e.do(t, schoolCall(p, http.MethodGet, students.Path, nil))); !slices.Equal(ids, []int64{onMain}) {
		t.Fatalf("scoped lists %v", ids)
	}
	wantCode(t, "scoped gets east student", e.do(t, schoolCall(p, http.MethodGet, studentPath(onEast), nil)),
		http.StatusNotFound, "not_found")
	wantCode(t, "scoped edits east student", e.do(t, schoolCall(p, http.MethodPatch, studentPath(onEast),
		with(studentBody(mainA, "E1"), "version", 1))), http.StatusNotFound, "not_found")
	wantCode(t, "scoped adds on east", e.do(t, schoolCall(p, http.MethodPost, students.Path, studentBody(east, "E9"))),
		http.StatusNotFound, "not_found")
	wantCode(t, "scoped moves own student away", e.do(t, schoolCall(p, http.MethodPatch, studentPath(onMain),
		with(studentBody(east, "M1"), "version", 1))), http.StatusNotFound, "not_found")
	wantCode(t, "scoped uses east route", e.do(t, schoolCall(p, http.MethodPatch, studentPath(onMain),
		with(studentBody(mainA, "M1"), "version", 1, "to_route_id", eastAM, "to_stop_id", eastStops[0]))),
		http.StatusNotFound, "not_found")
	wantCode(t, "scoped assigns main stop", e.do(t, schoolCall(p, http.MethodPatch, studentPath(onMain),
		with(studentBody(mainA, "M1"), "version", 1, "to_route_id", am, "to_stop_id", amStops[0]))), http.StatusOK, "")

	// Read-only (suspended school): reads work, writes don't.
	e.exec(t, `UPDATE tenants SET status = 'suspended' WHERE id = $1`, a.id)
	wantCode(t, "suspended lists", e.do(t, schoolCall(oa, http.MethodGet, students.Path, nil)), http.StatusOK, "")
	wantCode(t, "suspended adds", e.do(t, schoolCall(oa, http.MethodPost, students.Path, studentBody(mainA, "Z1"))),
		http.StatusLocked, "tenant_read_only")

	// Parents and crew have no transport permission.
	g := e.guardian(t, b, randomMobile(t), true)
	c := meWithBearer(e.parentToken(t, b, g, installOne), installOne)
	c.path = students.Path
	wantCode(t, "parent lists students", e.do(t, c), http.StatusForbidden, "forbidden")
	c = meWithBearer(e.pinSession(t, b, installTwo), installTwo)
	c.path = students.Path
	wantCode(t, "driver lists students", e.do(t, c), http.StatusForbidden, "forbidden")
}
