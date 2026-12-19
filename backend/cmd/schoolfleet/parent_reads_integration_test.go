//go:build integration

package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/parent/family"
)

func idPath(p string, id int64) string { return strings.Replace(p, "{id}", fmt.Sprint(id), 1) }

// parentReadsSchool adds to liveSchool: a second guardian of the child, two stops with the child's on the to-school
// route (one reached), a kept photo on the child's board, an absence today (from school) and tomorrow, another
// family's child on the same route with its own boarding, announcements (school-wide, the child's route, another
// route) and pushes for both guardians.
type parentReadsSchool struct {
	liveSchool
	student, otherGuardian, otherStudent int64
	stop1, stop2, board, otherBoard      int64
	push1, push2                         int64
}

func (e *authEnv) parentReadsSchool(t *testing.T, s school) parentReadsSchool {
	t.Helper()
	ps := parentReadsSchool{liveSchool: e.liveSchool(t, s)}
	e.q(t, `SELECT student_id FROM student_guardians WHERE guardian_id = $1`, &ps.student, ps.guardian)
	second := e.guardian(t, s, randomMobile(t), true)
	e.exec(t, `UPDATE guardians SET name = 'Second Parent' WHERE id = $1`, second)
	e.exec(t, `INSERT INTO student_guardians (tenant_id, student_id, guardian_id, relation) VALUES ($1, $2, $3, 'mother')`,
		s.id, ps.student, second)
	e.q(t, `INSERT INTO stops (tenant_id, route_id, seq, name, lat, lon, planned_offset_s)
		VALUES ($1, $2, 1, 'Gate 1', 23.0, 72.5, 300) RETURNING id`, &ps.stop1, s.id, ps.route)
	e.q(t, `INSERT INTO stops (tenant_id, route_id, seq, name, lat, lon, planned_offset_s)
		VALUES ($1, $2, 2, 'Gate 2', 23.01, 72.51, 900) RETURNING id`, &ps.stop2, s.id, ps.route)
	e.exec(t, `UPDATE students SET to_stop_id = $2 WHERE id = $1`, ps.student, ps.stop1)
	e.exec(t, `INSERT INTO trip_stops (tenant_id, trip_id, stop_id, arrived_at, departed_at)
		VALUES ($1, $2, $3, now() - interval '5 minutes', now() - interval '4 minutes')`, s.id, ps.trip, ps.stop1)
	e.q(t, `WITH f AS (INSERT INTO files (tenant_id, kind, storage_key, content_type, bytes, sha256, expires_at)
			VALUES ($1, 'boarding_photo', format('%s/boarding_photo/reads/%s.jpg', $1::bigint, $2::bigint),
			        'image/jpeg', 1, '\x00', now() + interval '30 days') RETURNING id)
		INSERT INTO boardings (tenant_id, trip_id, student_id, kind, method, at, stop_id, photo_file_id, source_key)
		VALUES ($1, $3, $2, 'board', 'rfid', now() - interval '5 minutes', $4, (SELECT id FROM f), 'reads:' || $2::bigint)
		RETURNING id`, &ps.board, s.id, ps.student, ps.trip, ps.stop1)
	e.exec(t, `INSERT INTO absences (tenant_id, student_id, on_date, direction, guardian_id) VALUES
		($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date, 'from_school', $3),
		($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date + 1, 'both', $3)`, s.id, ps.student, ps.guardian)

	// another family on the same route
	campus := e.campusOf(t, s)
	e.q(t, `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, to_route_id)
		VALUES ($1, $2, 'L-002', 'Other Child', 'Grade 4', $3) RETURNING id`, &ps.otherStudent, s.id, campus, ps.route)
	ps.otherGuardian = e.guardian(t, s, randomMobile(t), true)
	e.exec(t, `INSERT INTO student_guardians (tenant_id, student_id, guardian_id, relation, is_primary)
		VALUES ($1, $2, $3, 'father', true)`, s.id, ps.otherStudent, ps.otherGuardian)
	e.q(t, `INSERT INTO boardings (tenant_id, trip_id, student_id, kind, method, at, source_key)
		VALUES ($1, $2, $3, 'board', 'rfid', now(), 'reads-other:' || $3::bigint) RETURNING id`,
		&ps.otherBoard, s.id, ps.trip, ps.otherStudent)

	e.exec(t, `INSERT INTO announcements (tenant_id, campus_id, route_id, title, body, created_by) VALUES
		($1, NULL, NULL, 'School closed Friday', 'b', $2),
		($1, NULL, $3, 'Route R-01 late', 'b', $2),
		($1, NULL, $4, 'Route R-02 only', 'b', $2)`, s.id, s.ownerID, ps.route, ps.otherRoute)
	e.exec(t, `INSERT INTO announcements (tenant_id, title, body, created_by, created_at)
		VALUES ($1, 'Too old', 'b', $2, now() - interval '31 days')`, s.id, s.ownerID)

	push := func(g int64, key string) int64 {
		var id int64
		e.q(t, `INSERT INTO notifications (tenant_id, guardian_id, event, channel, title, body, data, dedupe_key, status)
			VALUES ($1, $2, 'boarded', 'push', 'Boarded', 'b', '{"screen":"trip","trip_id":1}', $3, 'sent') RETURNING id`,
			&id, s.id, g, key+fmt.Sprint(g))
		return id
	}
	ps.push1, ps.push2 = push(ps.guardian, "reads-1:"), push(ps.guardian, "reads-2:")
	push(ps.otherGuardian, "reads-other:")
	e.exec(t, `INSERT INTO notifications (tenant_id, guardian_id, event, channel, title, body, dedupe_key, created_at)
		VALUES ($1, $2, 'boarded', 'push', 'Old', 'b', 'reads-old:' || $2::bigint, now() - interval '31 days')`,
		s.id, ps.guardian)
	return ps
}

func TestParentReads(t *testing.T) {
	e, a, b := newAuthEnv(t)
	e.schoolFeaturesOn(t, a, b)
	pa, pb := e.parentReadsSchool(t, a), e.parentReadsSchool(t, b)

	install := "install-reads-" + strings.ToLower(randomMobile(t))
	tok, err := otpSignIn(t.Context(), e.h, e.keys, e.plat, a.id, pa.guardian, install)
	if err != nil {
		t.Fatal(err)
	}
	get := func(path string) resp { return e.do(t, bearer(tok, install, path)) }

	// ── Home ──
	r := get(family.PathHome)
	wantCode(t, "home", r, http.StatusOK, "")
	kids, _ := r.body["children"].([]any)
	if len(kids) != 1 {
		t.Fatalf("home: want only my child: %s", r.raw)
	}
	kid := kids[0].(map[string]any)
	trips, _ := kid["trips"].([]any)
	if kid["id"] != float64(pa.student) || len(trips) != 2 {
		t.Fatalf("home child: %s", r.raw)
	}
	to, from := trips[0].(map[string]any), trips[1].(map[string]any)
	if to["direction"] != "to_school" || to["trip_id"] != float64(pa.trip) || to["status"] != "started" ||
		to["boarded_at"] == nil || to["alighted_at"] != nil || to["absent"] != false || to["planned_start"] != "07:00" {
		t.Fatalf("home to-school leg: %v", to)
	}
	if stop, _ := to["stop"].(map[string]any); stop["id"] != float64(pa.stop1) {
		t.Fatalf("home to-school stop: %v", to)
	}
	if from["direction"] != "from_school" || from["status"] != "none" || from["trip_id"] != nil || from["absent"] != true {
		t.Fatalf("home from-school leg (no trip, absent today): %v", from)
	}
	titles := []string{}
	for _, x := range r.body["announcements"].([]any) {
		titles = append(titles, x.(map[string]any)["title"].(string))
	}
	if strings.Join(titles, "|") != "Route R-01 late|School closed Friday" &&
		strings.Join(titles, "|") != "School closed Friday|Route R-01 late" {
		t.Fatalf("home announcements = %v (want school-wide and my child's route, not R-02, not 31 days old, not school B's)", titles)
	}

	// ── Child card ──
	r = get(idPath(family.PathChild, pa.student))
	wantCode(t, "child", r, http.StatusOK, "")
	gs, _ := r.body["guardians"].([]any)
	if len(gs) != 1 || gs[0].(map[string]any)["name"] != "Second Parent" || strings.Contains(r.raw, "mobile") {
		t.Fatalf("child guardians (others, names only): %s", r.raw)
	}
	if routes, _ := r.body["routes"].([]any); len(routes) != 2 {
		t.Fatalf("child routes: %s", r.raw)
	}
	if abs, _ := r.body["absences"].([]any); len(abs) != 2 {
		t.Fatalf("child absences (today and tomorrow): %s", r.raw)
	}
	bs, _ := r.body["boardings"].([]any)
	if len(bs) != 1 || bs[0].(map[string]any)["id"] != float64(pa.board) || bs[0].(map[string]any)["has_photo"] != true ||
		bs[0].(map[string]any)["stop_name"] != "Gate 1" {
		t.Fatalf("child boardings: %s", r.raw)
	}
	wantCode(t, "child: same school, another family's", get(idPath(family.PathChild, pa.otherStudent)), http.StatusNotFound, "not_found")
	wantCode(t, "child: other school's", get(idPath(family.PathChild, pb.student)), http.StatusNotFound, "not_found")

	// ── Trip timeline ──
	r = get(idPath(family.PathTrip, pa.trip))
	wantCode(t, "trip", r, http.StatusOK, "")
	stops, _ := r.body["stops"].([]any)
	if len(stops) != 2 || stops[0].(map[string]any)["arrived_at"] == nil || stops[1].(map[string]any)["arrived_at"] != nil {
		t.Fatalf("trip stops: %s", r.raw)
	}
	tk, _ := r.body["children"].([]any)
	if len(tk) != 1 || tk[0].(map[string]any)["id"] != float64(pa.student) {
		t.Fatalf("trip children: want only mine: %s", r.raw)
	}
	if ev, _ := tk[0].(map[string]any)["events"].([]any); len(ev) != 1 || ev[0].(map[string]any)["has_photo"] != true {
		t.Fatalf("trip events: %s", r.raw)
	}
	if strings.Contains(r.raw, "Other Child") {
		t.Fatalf("trip shows another family's child: %s", r.raw)
	}
	wantCode(t, "trip: a route without my child", get(idPath(family.PathTrip, pa.otherTrip)), http.StatusNotFound, "not_found")
	wantCode(t, "trip: other school's", get(idPath(family.PathTrip, pb.trip)), http.StatusNotFound, "not_found")
	e.exec(t, `UPDATE trips SET service_date = service_date - 16 WHERE id = $1`, pa.scheduledTrip) // tomorrow − 16 = 15 days ago
	wantCode(t, "trip: older than 14 days", get(idPath(family.PathTrip, pa.scheduledTrip)), http.StatusNotFound, "not_found")

	// ── Photo ──
	r = get(idPath(family.PathPhoto, pa.board))
	wantCode(t, "photo", r, http.StatusOK, "")
	if x := r.header.Get("X-Accel-Redirect"); x != fmt.Sprintf("/_files/%d/boarding_photo/reads/%d.jpg", a.id, pa.student) ||
		r.header.Get("Content-Type") != "image/jpeg" {
		t.Fatalf("photo headers: %v", r.header)
	}
	wantCode(t, "photo: another family's", get(idPath(family.PathPhoto, pa.otherBoard)), http.StatusNotFound, "not_found")
	wantCode(t, "photo: other school's", get(idPath(family.PathPhoto, pb.board)), http.StatusNotFound, "not_found")
	e.exec(t, `UPDATE files SET expires_at = now() - interval '1 minute'
		WHERE id = (SELECT photo_file_id FROM boardings WHERE id = $1)`, pa.board)
	wantCode(t, "photo: expired", get(idPath(family.PathPhoto, pa.board)), http.StatusNotFound, "not_found")

	// ── Notifications ──
	r = get(family.PathNotifications + "?limit=1")
	wantCode(t, "notifications", r, http.StatusOK, "")
	items, _ := r.body["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["id"] != float64(pa.push2) || r.body["next"] != float64(pa.push2) {
		t.Fatalf("notifications page 1: %s", r.raw)
	}
	if d, _ := items[0].(map[string]any)["data"].(map[string]any); d["screen"] != "trip" {
		t.Fatalf("notifications data: %s", r.raw)
	}
	r = get(fmt.Sprintf("%s?limit=1&after=%d", family.PathNotifications, pa.push2))
	items, _ = r.body["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["id"] != float64(pa.push1) || r.body["next"] != nil {
		t.Fatalf("notifications page 2 (not B's, not 31 days old): %s", r.raw)
	}

	// ── Who may call ──
	for _, p := range []string{family.PathHome, family.PathNotifications} {
		wantCode(t, "owner on "+p, e.do(t, schoolCall(e.owner(t, a), http.MethodGet, p, nil)), http.StatusForbidden, "")
		dinstall := "install-reads-drv-" + strings.ToLower(randomMobile(t))
		wantCode(t, "driver on "+p, e.do(t, bearer(e.pinSession(t, a, dinstall), dinstall, p)), http.StatusForbidden, "")
	}
}
