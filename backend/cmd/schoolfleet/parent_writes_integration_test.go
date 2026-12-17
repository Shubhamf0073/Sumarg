//go:build integration

package main

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/parent/actions"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/parent/family"
)

// TestParentWrites (docs/04 "Parent app", docs/05 §8, M5.1b): absences with their cutoffs and absence_ack pushes,
// requests (one open per child per kind, visible to every guardian of the child), language, announcement reads —
// each scoped to my own active children, school A against school B.
func TestParentWrites(t *testing.T) {
	e, a, b := newAuthEnv(t)
	pa, pb := e.parentReadsSchool(t, a), e.parentReadsSchool(t, b)
	var second int64 // the child's second guardian (fixture: "Second Parent")
	e.q(t, `SELECT guardian_id FROM student_guardians WHERE student_id = $1 AND guardian_id <> $2`, &second, pa.student, pa.guardian)
	e.exec(t, `UPDATE guardians SET name = 'First Parent' WHERE id = $1`, pa.guardian)

	signIn := func(g int64) func(method, path string, body any) resp {
		install := "install-writes-" + strings.ToLower(randomMobile(t))
		tok, err := otpSignIn(t.Context(), e.h, e.keys, e.plat, a.id, g, install)
		if err != nil {
			t.Fatal(err)
		}
		return func(method, path string, body any) resp {
			c := bearer(tok, install, path)
			c.method, c.body = method, body
			return e.do(t, c)
		}
	}
	me, co, other := signIn(pa.guardian), signIn(second), signIn(pa.otherGuardian)

	// The database's IST clock decides the cutoffs (as the service does).
	var today time.Time
	var hour int
	e.q(t, `SELECT (now() AT TIME ZONE 'Asia/Kolkata')::date`, &today)
	e.q(t, `SELECT extract(hour FROM now() AT TIME ZONE 'Asia/Kolkata')::int`, &hour)
	day := func(n int) string { return today.AddDate(0, 0, n).Format(time.DateOnly) }
	absence := func(student int64, date, dir string) map[string]any {
		return map[string]any{"student_id": student, "date": date, "direction": dir, "reason": " fever "}
	}

	// ── Absences ──
	r := me(http.MethodPost, actions.PathAbsences, absence(pa.student, day(2), "to_school"))
	wantCode(t, "absence", r, http.StatusCreated, "")
	if r.body["on_date"] != day(2) || r.body["direction"] != "to_school" || r.body["reason"] != "fever" {
		t.Fatalf("absence body: %s", r.raw)
	}
	abs := int64(r.body["id"].(float64))
	wantCode(t, "absence: both over to_school", me(http.MethodPost, actions.PathAbsences, absence(pa.student, day(2), "both")),
		http.StatusConflict, "absence_exists")
	wantCode(t, "absence: co-guardian, same day/direction", co(http.MethodPost, actions.PathAbsences,
		absence(pa.student, day(2), "to_school")), http.StatusConflict, "absence_exists")
	wantCode(t, "absence: from_school beside to_school", me(http.MethodPost, actions.PathAbsences,
		absence(pa.student, day(2), "from_school")), http.StatusCreated, "")
	wantCode(t, "absence: tomorrow's 'both' stands", me(http.MethodPost, actions.PathAbsences,
		absence(pa.student, day(1), "from_school")), http.StatusConflict, "absence_exists")
	wantCode(t, "absence: yesterday", me(http.MethodPost, actions.PathAbsences, absence(pa.student, day(-1), "from_school")),
		http.StatusConflict, "absence_cutoff")
	wantCode(t, "absence: today + 30", me(http.MethodPost, actions.PathAbsences, absence(pa.student, day(30), "both")),
		http.StatusCreated, "")
	wantCode(t, "absence: today + 31", me(http.MethodPost, actions.PathAbsences, absence(pa.student, day(31), "both")),
		http.StatusUnprocessableEntity, "date_invalid")
	r = me(http.MethodPost, actions.PathAbsences, absence(pa.student, day(0), "to_school"))
	if hour < 6 {
		wantCode(t, "absence: today to school before 06:00", r, http.StatusCreated, "")
	} else {
		wantCode(t, "absence: today to school after 06:00", r, http.StatusConflict, "absence_cutoff")
	}
	wantCode(t, "absence: another family's child", me(http.MethodPost, actions.PathAbsences,
		absence(pa.otherStudent, day(2), "both")), http.StatusNotFound, "not_found")
	wantCode(t, "absence: other school's child", me(http.MethodPost, actions.PathAbsences,
		absence(pb.student, day(2), "both")), http.StatusNotFound, "not_found")
	wantCode(t, "absence: bad direction", me(http.MethodPost, actions.PathAbsences, absence(pa.student, day(3), "sideways")),
		http.StatusBadRequest, "validation_failed")

	// absence_ack to both guardians of the child, in the same transaction; audited
	var acks int
	var body string
	e.q(t, `SELECT count(*) FROM notifications WHERE event = 'absence_ack' AND dedupe_key LIKE 'absence_ack:' || $1::bigint || ':%'
		AND guardian_id IN ($2, $3) AND data->>'student_id' = $4::bigint::text`, &acks, abs, pa.guardian, second, pa.student)
	if acks != 2 {
		t.Fatalf("absence_ack rows = %d, want 2 (both guardians)", acks)
	}
	e.q(t, `SELECT body FROM notifications WHERE dedupe_key = 'absence_ack:' || $1::bigint || ':' || $2::bigint`, &body, abs, second)
	if want := "Noted: Child won't take the bus to school on " + today.AddDate(0, 0, 2).Format("2 Jan"); body != want {
		t.Fatalf("absence_ack body = %q, want %q", body, want)
	}
	var audited int
	e.q(t, `SELECT count(*) FROM audit_log WHERE action = 'absence.created' AND entity_id = $1 AND guardian_id = $2`,
		&audited, abs, pa.guardian)
	if audited != 1 {
		t.Fatalf("absence.created audit rows = %d", audited)
	}

	// cancel
	wantCode(t, "cancel: other school's", me(http.MethodDelete, idPath(actions.PathAbsence, pbAbsence(t, e, pb)), nil),
		http.StatusNotFound, "not_found")
	wantCode(t, "cancel: another family can't", other(http.MethodDelete, idPath(actions.PathAbsence, abs), nil),
		http.StatusNotFound, "not_found")
	wantCode(t, "cancel by the co-guardian", co(http.MethodDelete, idPath(actions.PathAbsence, abs), nil), http.StatusNoContent, "")
	wantCode(t, "cancel again", me(http.MethodDelete, idPath(actions.PathAbsence, abs), nil), http.StatusNotFound, "not_found")
	var cancelled bool
	e.q(t, `SELECT cancelled_at IS NOT NULL FROM absences WHERE id = $1`, &cancelled, abs)
	e.q(t, `SELECT count(*) FROM audit_log WHERE action = 'absence.cancelled' AND entity_id = $1 AND guardian_id = $2`,
		&audited, abs, second)
	if !cancelled || audited != 1 {
		t.Fatalf("cancel: kept row cancelled = %v, audit rows = %d", cancelled, audited)
	}
	var todayFrom int64 // the fixture's absence for today, from school
	e.q(t, `SELECT id FROM absences WHERE student_id = $1 AND direction = 'from_school' AND on_date = $2`, &todayFrom,
		pa.student, today)
	r = me(http.MethodDelete, idPath(actions.PathAbsence, todayFrom), nil)
	if hour < 12 {
		wantCode(t, "cancel today's from-school before 12:00", r, http.StatusNoContent, "")
	} else {
		wantCode(t, "cancel today's from-school after 12:00", r, http.StatusConflict, "absence_cutoff")
	}

	// ── Stops a child may ask for (M5.1c picker): active stops on active routes of the child's campus ──
	e.exec(t, `INSERT INTO stops (tenant_id, route_id, seq, name, lat, lon, planned_offset_s, is_active)
		VALUES ($1, $2, 3, 'Closed Gate', 23.02, 72.52, 1200, false)`, a.id, pa.route)
	stopNames := func(call func(string, string, any) resp, student, route int64) (string, int) {
		r := call(http.MethodGet, idPath(family.PathChildStops, student), nil)
		if r.code != http.StatusOK {
			return "", r.code
		}
		for _, it := range r.body["items"].([]any) {
			m := it.(map[string]any)
			if int64(m["route"].(map[string]any)["id"].(float64)) != route {
				continue
			}
			var names []string
			for _, st := range m["stops"].([]any) {
				names = append(names, st.(map[string]any)["name"].(string))
			}
			return m["direction"].(string) + ":" + strings.Join(names, "|"), r.code
		}
		return "", r.code
	}
	if got, code := stopNames(me, pa.student, pa.route); got != "to_school:Gate 1|Gate 2" {
		t.Fatalf("child stops: %q (%d)", got, code)
	}
	if got, code := stopNames(co, pa.student, pa.route); got != "to_school:Gate 1|Gate 2" {
		t.Fatalf("child stops (co-guardian): %q (%d)", got, code)
	}
	wantCode(t, "child stops: another family's child", me(http.MethodGet, idPath(family.PathChildStops, pa.otherStudent), nil),
		http.StatusNotFound, "not_found")
	wantCode(t, "child stops: other school's child", me(http.MethodGet, idPath(family.PathChildStops, pb.student), nil),
		http.StatusNotFound, "not_found")

	// ── Requests ──
	stopChange := map[string]any{"student_id": pa.student, "kind": "stop_change",
		"details": map[string]any{"direction": "to_school", "stop_id": pa.stop2, "note": "moved house"}}
	r = me(http.MethodPost, actions.PathRequests, stopChange)
	wantCode(t, "request", r, http.StatusCreated, "")
	if d, _ := r.body["details"].(map[string]any); d["stop_name"] != "Gate 2" || r.body["status"] != "open" ||
		r.body["sent_by"] != "First Parent" {
		t.Fatalf("request body: %s", r.raw)
	}
	reqID := r.body["id"].(float64)
	wantCode(t, "request: co-guardian, same kind open", co(http.MethodPost, actions.PathRequests, stopChange),
		http.StatusConflict, "request_open")
	r = co(http.MethodGet, actions.PathRequests, nil)
	wantCode(t, "requests (co-guardian)", r, http.StatusOK, "")
	items, _ := r.body["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["id"] != reqID || items[0].(map[string]any)["sent_by"] != "First Parent" {
		t.Fatalf("co-guardian sees the open request that blocks theirs: %s", r.raw)
	}
	pickup := map[string]any{"student_id": pa.student, "kind": "pickup_person",
		"details": map[string]any{"name": "Uncle", "mobile": "9876543210", "relation": "other"}}
	wantCode(t, "request: pickup person", me(http.MethodPost, actions.PathRequests, pickup), http.StatusCreated, "")
	wantCode(t, "request: pickup person without a name", me(http.MethodPost, actions.PathRequests,
		map[string]any{"student_id": pa.student, "kind": "pickup_person",
			"details": map[string]any{"mobile": "9876543210", "relation": "other"}}),
		http.StatusUnprocessableEntity, "value_invalid")
	wantCode(t, "request: contact without a note", me(http.MethodPost, actions.PathRequests,
		map[string]any{"student_id": pa.student, "kind": "contact", "details": map[string]any{}}),
		http.StatusUnprocessableEntity, "value_invalid")
	wantCode(t, "request: other school's stop", me(http.MethodPost, actions.PathRequests,
		map[string]any{"student_id": pa.student, "kind": "stop_change",
			"details": map[string]any{"direction": "to_school", "stop_id": pb.stop1}}), http.StatusUnprocessableEntity, "value_invalid")
	wantCode(t, "request: another family's child", me(http.MethodPost, actions.PathRequests,
		map[string]any{"student_id": pa.otherStudent, "kind": "other", "details": map[string]any{"note": "x"}}),
		http.StatusNotFound, "not_found")
	wantCode(t, "request: other school's child", me(http.MethodPost, actions.PathRequests,
		map[string]any{"student_id": pb.student, "kind": "other", "details": map[string]any{"note": "x"}}),
		http.StatusNotFound, "not_found")
	r = other(http.MethodGet, actions.PathRequests, nil)
	if items, _ := r.body["items"].([]any); r.code != http.StatusOK || len(items) != 0 {
		t.Fatalf("another family sees none of ours: %s", r.raw)
	}
	e.q(t, `SELECT count(*) FROM audit_log WHERE action = 'request.created' AND guardian_id = $1`, &audited, pa.guardian)
	if audited != 2 {
		t.Fatalf("request.created audit rows = %d", audited)
	}

	// ── Settings ──
	lang := func(g int64) (l string) { e.q(t, `SELECT language FROM guardians WHERE id = $1`, &l, g); return l }
	wantCode(t, "language", me(http.MethodPatch, actions.PathSettings, map[string]any{"language": "gu"}), http.StatusNoContent, "")
	wantCode(t, "language again", me(http.MethodPatch, actions.PathSettings, map[string]any{"language": "gu"}),
		http.StatusNoContent, "")
	wantCode(t, "language unknown", me(http.MethodPatch, actions.PathSettings, map[string]any{"language": "fr"}),
		http.StatusBadRequest, "validation_failed")
	e.q(t, `SELECT count(*) FROM audit_log WHERE action = 'guardian.language_changed' AND guardian_id = $1`, &audited, pa.guardian)
	if lang(pa.guardian) != "gu" || lang(second) != "en" || lang(pa.otherGuardian) != "en" || audited != 1 {
		t.Fatalf("language: me %s, co %s, other %s, audit rows %d", lang(pa.guardian), lang(second), lang(pa.otherGuardian), audited)
	}
	// Home carries my own language (M5.1c: the app applies it on every phone), not a co-guardian's.
	homeLang := func(call func(string, string, any) resp) any {
		return call(http.MethodGet, family.PathHome, nil).body["language"]
	}
	if me, c, o := homeLang(me), homeLang(co), homeLang(other); me != "gu" || c != "en" || o != "en" {
		t.Fatalf("home language: me %v, co %v, other %v", me, c, o)
	}

	// ── Announcement reads ──
	ann := func(tenant int64, title string) (id int64) {
		e.q(t, `SELECT id FROM announcements WHERE tenant_id = $1 AND title = $2`, &id, tenant, title)
		return id
	}
	titles := func(call func(string, string, any) resp) string {
		r := call(http.MethodGet, family.PathHome, nil)
		wantCode(t, "home", r, http.StatusOK, "")
		var out []string
		for _, x := range r.body["announcements"].([]any) {
			out = append(out, x.(map[string]any)["title"].(string))
		}
		return strings.Join(out, "|")
	}
	read := func(id int64) string { return idPath(actions.PathAnnouncementRead, id) }
	wantCode(t, "read", me(http.MethodPost, read(ann(a.id, "Route R-01 late")), nil), http.StatusNoContent, "")
	wantCode(t, "read again", me(http.MethodPost, read(ann(a.id, "Route R-01 late")), nil), http.StatusNoContent, "")
	wantCode(t, "read: a route without my child", me(http.MethodPost, read(ann(a.id, "Route R-02 only")), nil),
		http.StatusNotFound, "not_found")
	wantCode(t, "read: other school's", me(http.MethodPost, read(ann(b.id, "School closed Friday")), nil),
		http.StatusNotFound, "not_found")
	if got := titles(me); got != "School closed Friday" {
		t.Fatalf("home after read = %q", got)
	}
	if got := titles(co); got != "Route R-01 late|School closed Friday" && got != "School closed Friday|Route R-01 late" {
		t.Fatalf("co-guardian's reads are their own: %q", got)
	}

	// ── Who may call ──
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{http.MethodPost, actions.PathAbsences, absence(pa.student, day(2), "both")},
		{http.MethodPost, actions.PathRequests, map[string]any{"student_id": pa.student, "kind": "other",
			"details": map[string]any{"note": "x"}}},
		{http.MethodGet, actions.PathRequests, nil},
		{http.MethodPatch, actions.PathSettings, map[string]any{"language": "hi"}},
	} {
		wantCode(t, "owner on "+c.method+" "+c.path, e.do(t, schoolCall(e.owner(t, a), c.method, c.path, c.body)),
			http.StatusForbidden, "")
		dinstall := "install-writes-drv-" + strings.ToLower(randomMobile(t))
		dc := bearer(e.pinSession(t, a, dinstall), dinstall, c.path)
		dc.method, dc.body = c.method, c.body
		wantCode(t, "driver on "+c.method+" "+c.path, e.do(t, dc), http.StatusForbidden, "")
	}
}

// pbAbsence is school B's fixture absence for tomorrow.
func pbAbsence(t *testing.T, e *authEnv, pb parentReadsSchool) int64 {
	t.Helper()
	var id int64
	e.q(t, `SELECT id FROM absences WHERE student_id = $1 AND direction = 'both'`, &id, pb.student)
	return id
}
