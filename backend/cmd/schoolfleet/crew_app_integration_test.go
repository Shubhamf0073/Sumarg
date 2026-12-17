//go:build integration

package main

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
	"testing"

	crewincidents "github.com/Shubhamf0073/previa-school-fleet/backend/internal/driver/incidents"
	crewtoday "github.com/Shubhamf0073/previa-school-fleet/backend/internal/driver/today"
)

func crewMarkPath(trip int64) string { return crewTripPath(trip, "boardings") }

// crewAppSchool adds to crewSchool: two stops on R-01 and its riders — near (stop 1, a guardian), far (stop 2,
// absent today), loose (no stop) — and other (on R-02 only, not on t1's roster).
type crewAppSchool struct {
	crewSchool
	stop1, stop2              int64
	near, far, loose, other   int64
	nearAdm, farAdm, otherAdm string
	guardian                  int64
}

func (e *authEnv) crewAppSchool(t *testing.T, s school) crewAppSchool {
	t.Helper()
	cs := crewAppSchool{crewSchool: e.crewSchool(t, s)}
	campus := e.campusOf(t, s)
	e.q(t, `INSERT INTO stops (tenant_id, route_id, seq, name, lat, lon, planned_offset_s)
		VALUES ($1, $2, 1, 'Gate 1', 23.0, 72.5, 300) RETURNING id`, &cs.stop1, s.id, cs.r1)
	e.q(t, `INSERT INTO stops (tenant_id, route_id, seq, name, lat, lon, planned_offset_s)
		VALUES ($1, $2, 2, 'Gate 2', 23.05, 72.55, 900) RETURNING id`, &cs.stop2, s.id, cs.r1)
	student := func(adm, name string, route int64, stop *int64) int64 {
		var id int64
		e.q(t, `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, section, to_route_id,
			to_stop_id, special_needs_note) VALUES ($1, $2, $3, $4, 'Grade 3', 'B', $5, $6, NULLIF($7, '')) RETURNING id`,
			&id, s.id, campus, adm, name, route, stop, map[bool]string{true: "Asthma inhaler in bag"}[adm == "C-1"])
		return id
	}
	cs.nearAdm, cs.farAdm, cs.otherAdm = "C-1", "C-2", "C-4"
	cs.near = student(cs.nearAdm, "Asha Patel", cs.r1, &cs.stop1)
	cs.far = student(cs.farAdm, "Ravi Shah", cs.r1, &cs.stop2)
	cs.loose = student("C-3", "Meera Joshi", cs.r1, nil)
	cs.other = student(cs.otherAdm, "Kabir Rao", cs.r2, nil)
	cs.guardian = e.guardian(t, s, randomMobile(t), true)
	e.exec(t, `INSERT INTO student_guardians (tenant_id, student_id, guardian_id, relation, is_primary)
		VALUES ($1, $2, $3, 'mother', true)`, s.id, cs.near, cs.guardian)
	e.exec(t, `INSERT INTO absences (tenant_id, student_id, on_date, direction) VALUES
		($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date, 'both')`, s.id, cs.far)
	return cs
}

func keyed(c call, key string) call {
	if c.headers == nil {
		c.headers = map[string]string{}
	}
	c.headers["Idempotency-Key"] = key
	return c
}

// incidentCall is a multipart incident report; photos are sent as image/jpeg parts.
func incidentCall(t *testing.T, tok, install, key string, fields map[string]string, photos ...[]byte) call {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := w.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	for i, p := range photos {
		h := textproto.MIMEHeader{}
		h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="photos"; filename="p%d.jpg"`, i))
		h.Set("Content-Type", "image/jpeg")
		pw, err := w.CreatePart(h)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = pw.Write(p)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	c := bearer(tok, install, crewincidents.Path)
	c.method, c.raw = http.MethodPost, buf.String()
	c.headers["Content-Type"] = w.FormDataContentType()
	c.headers["Idempotency-Key"] = key
	return c
}

func tripsOf(t *testing.T, r resp) map[int64]map[string]any {
	t.Helper()
	out := map[int64]map[string]any{}
	list, _ := r.body["trips"].([]any)
	for _, x := range list {
		m := x.(map[string]any)
		out[int64(m["id"].(float64))] = m
	}
	return out
}

func studentIDs(list any) []int64 {
	var out []int64
	for _, x := range list.([]any) {
		out = append(out, int64(x.(map[string]any)["id"].(float64)))
	}
	return out
}

// TestCrewToday: my trips today (not tomorrow's), stops in order with their riders, absent and off-stop children,
// first names only, role per crew member; the other school's driver sees only theirs; staff → 403.
func TestCrewToday(t *testing.T) {
	e, a, b := newAuthEnv(t)
	ca, cb := e.crewAppSchool(t, a), e.crewAppSchool(t, b)
	install := "install-today-" + strings.ToLower(randomMobile(t))
	tok, tokB := e.pinSession(t, a, install), e.pinSession(t, b, install+"-b")
	r := e.do(t, pinCall(a.code, ca.attendantPhone, driverPIN, install+"-att"))
	wantCode(t, "attendant login", r, http.StatusOK, "")
	attTok, _ := r.body["token"].(string)

	r = e.do(t, bearer(tok, install, crewtoday.Path))
	wantCode(t, "today", r, http.StatusOK, "")
	trips := tripsOf(t, r)
	if len(trips) != 2 || trips[ca.t1] == nil || trips[ca.t2] == nil {
		t.Fatalf("today trips: %s", r.raw)
	}
	t1 := trips[ca.t1]
	if t1["role"] != "driver" || t1["planned_start"] != "07:00" || t1["route"].(map[string]any)["code"] != "R-01" {
		t.Fatalf("t1: %v", t1)
	}
	stops := t1["stops"].([]any)
	if len(stops) != 2 {
		t.Fatalf("t1 stops: %v", stops)
	}
	s1, s2 := stops[0].(map[string]any), stops[1].(map[string]any)
	if got := studentIDs(s1["students"]); len(got) != 1 || got[0] != ca.near {
		t.Fatalf("stop 1 students: %v", s1["students"])
	}
	asha := s1["students"].([]any)[0].(map[string]any)
	if asha["first_name"] != "Asha" || asha["special_needs_note"] != "Asthma inhaler in bag" || asha["absent"] != false {
		t.Fatalf("Asha: %v", asha)
	}
	if strings.Contains(r.raw, "Patel") {
		t.Fatalf("surname sent to the crew: %s", r.raw)
	}
	ravi := s2["students"].([]any)[0].(map[string]any)
	if ravi["absent"] != true {
		t.Fatalf("Ravi absent: %v", ravi)
	}
	if got := studentIDs(t1["off_stop"]); len(got) != 1 || got[0] != ca.loose {
		t.Fatalf("off-stop: %v", t1["off_stop"])
	}
	if got := studentIDs(trips[ca.t2]["off_stop"]); len(got) != 1 || got[0] != ca.other {
		t.Fatalf("t2 roster: %v", trips[ca.t2])
	}

	r = e.do(t, bearer(attTok, install+"-att", crewtoday.Path))
	wantCode(t, "attendant today", r, http.StatusOK, "")
	if tripsOf(t, r)[ca.t1]["role"] != "attendant" {
		t.Fatalf("attendant role: %s", r.raw)
	}
	r = e.do(t, bearer(tokB, install+"-b", crewtoday.Path))
	wantCode(t, "B today", r, http.StatusOK, "")
	if tb := tripsOf(t, r); len(tb) != 2 || tb[cb.t1] == nil || tb[ca.t1] != nil {
		t.Fatalf("B sees: %s", r.raw)
	}
	wantCode(t, "owner on today", e.do(t, schoolCall(e.owner(t, a), http.MethodGet, crewtoday.Path, nil)),
		http.StatusForbidden, "")

	// A trip running since yesterday still shows; a boarding shows as last.
	e.exec(t, `UPDATE trips SET status = 'started', started_at = now() - interval '1 day',
		service_date = service_date + 2 WHERE id = $1`, ca.t3) // not today, but running
	r = e.do(t, bearer(tok, install, crewtoday.Path))
	if tripsOf(t, r)[ca.t3] == nil {
		t.Fatalf("running trip of another day missing: %s", r.raw)
	}
}

// TestCrewManualMark: driver or attendant marks a rider of the running trip by hand or QR; the server decides
// board/duplicate/alight under the tap rule, writes the parent's push in the same tx and audits it; a retry is the
// same boarding; off-roster, other school's QR, other school's trip and a scheduled trip are refused.
func TestCrewManualMark(t *testing.T) {
	e, a, b := newAuthEnv(t)
	ca, cb := e.crewAppSchool(t, a), e.crewAppSchool(t, b)
	install := "install-mark-" + strings.ToLower(randomMobile(t))
	tok, tokB := e.pinSession(t, a, install), e.pinSession(t, b, install+"-b")
	r := e.do(t, pinCall(a.code, ca.attendantPhone, driverPIN, install+"-att"))
	attTok, _ := r.body["token"].(string)
	markAs := func(tk, inst string, trip int64, key string, body map[string]any) resp {
		return e.do(t, keyed(crewPost(tk, inst, crewMarkPath(trip), body), key))
	}
	mark := func(key string, body map[string]any) resp { return markAs(tok, install, ca.t1, key, body) }
	byHand := func(id int64) map[string]any { return map[string]any{"reason": "card_forgotten", "student_id": id} }

	wantCode(t, "scheduled trip", mark("key-sched-1", byHand(ca.near)), http.StatusConflict, "trip_not_started")
	e.exec(t, `UPDATE trips SET status = 'started', started_at = now() - interval '10 minutes', started_by = 'admin'
		WHERE id = ANY($1)`, []int64{ca.t1, cb.t1})

	wantCode(t, "no key", e.do(t, crewPost(tok, install, crewMarkPath(ca.t1), byHand(ca.near))),
		http.StatusBadRequest, "validation_failed")
	wantCode(t, "qr without code", mark("key-noqr-01", map[string]any{"reason": "qr"}),
		http.StatusUnprocessableEntity, "value_invalid")
	wantCode(t, "hand without student", mark("key-nost-01", map[string]any{"reason": "reader_fault"}),
		http.StatusUnprocessableEntity, "value_invalid")
	wantCode(t, "B's driver on A's trip", markAs(tokB, install+"-b", ca.t1, "key-b-0001", byHand(ca.near)),
		http.StatusNotFound, "not_found")
	wantCode(t, "B's student", mark("key-bst-01", byHand(cb.near)), http.StatusUnprocessableEntity, "not_on_roster")
	wantCode(t, "R-02 rider", mark("key-r2-001", byHand(ca.other)), http.StatusUnprocessableEntity, "not_on_roster")
	wantCode(t, "B's QR", mark("key-bqr-01", map[string]any{"reason": "qr", "qr": b.code + ":" + ca.nearAdm}),
		http.StatusUnprocessableEntity, "qr_invalid")
	wantCode(t, "R-02 QR", mark("key-r2qr-1", map[string]any{"reason": "qr", "qr": a.code + ":" + ca.otherAdm}),
		http.StatusUnprocessableEntity, "not_on_roster")
	if n := e.count(t, `SELECT count(*) FROM boardings WHERE tenant_id = $1`, a.id); n != 0 {
		t.Fatalf("refused marks wrote %d boardings", n)
	}

	// Attendant boards Asha by hand at Gate 1: one board, one 'boarded' push, audited.
	body := byHand(ca.near)
	body["lat"], body["lon"] = 23.0001, 72.5001
	r = markAs(attTok, install+"-att", ca.t1, "key-board-1", body)
	wantCode(t, "board", r, http.StatusOK, "")
	bd := r.body["boarding"].(map[string]any)
	if r.body["result"] != "board" || bd["method"] != "manual" || int64(bd["stop_id"].(float64)) != ca.stop1 {
		t.Fatalf("board: %s", r.raw)
	}
	boardID := int64(bd["id"].(float64))
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'boarded'
		AND guardian_id = $2 AND (data->>'boarding_id')::bigint = $3`, a.id, ca.guardian, boardID); n != 1 {
		t.Fatalf("boarded pushes = %d", n)
	}
	if n := e.count(t, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = 'boarding.manual'
		AND entity_id = $2`, a.id, boardID); n != 1 {
		t.Fatalf("audit rows = %d", n)
	}
	var by int64
	e.q(t, `SELECT by_user_id FROM boardings WHERE id = $1`, &by, boardID)
	if by == a.driverID || by == 0 {
		t.Fatalf("by_user_id = %d, want the attendant", by)
	}

	// Retry → the same boarding, nothing new; a second mark within 90 s → duplicate, nothing written.
	r = markAs(attTok, install+"-att", ca.t1, "key-board-1", body)
	wantCode(t, "retry", r, http.StatusOK, "")
	if int64(r.body["boarding"].(map[string]any)["id"].(float64)) != boardID {
		t.Fatalf("retry: %s", r.raw)
	}
	r = mark("key-dup-001", byHand(ca.near))
	wantCode(t, "duplicate", r, http.StatusOK, "")
	if r.body["result"] != "duplicate" || int64(r.body["boarding"].(map[string]any)["id"].(float64)) != boardID {
		t.Fatalf("duplicate: %s", r.raw)
	}
	if n := e.count(t, `SELECT count(*) FROM boardings WHERE tenant_id = $1`, a.id); n != 1 {
		t.Fatalf("boardings = %d, want 1", n)
	}

	// Five minutes later (as if) the driver marks again → alight, off-stop (no position).
	e.exec(t, `UPDATE boardings SET at = at - interval '5 minutes' WHERE id = $1`, boardID)
	r = mark("key-alight-1", byHand(ca.near))
	wantCode(t, "alight", r, http.StatusOK, "")
	if r.body["result"] != "alight" || r.body["boarding"].(map[string]any)["stop_id"] != nil {
		t.Fatalf("alight: %s", r.raw)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'alighted'
		AND guardian_id = $2`, a.id, ca.guardian); n != 1 {
		t.Fatalf("alighted pushes = %d", n)
	}

	// QR of an absent rider (upper-case code as printed) still boards: never block a child.
	r = mark("key-qr-0001", map[string]any{"reason": "qr", "qr": strings.ToUpper(a.code) + ":" + ca.farAdm})
	wantCode(t, "qr board", r, http.StatusOK, "")
	if r.body["result"] != "board" {
		t.Fatalf("qr: %s", r.raw)
	}
	// The today list shows where each child is now.
	r = e.do(t, bearer(tok, install, crewtoday.Path))
	stop1 := tripsOf(t, r)[ca.t1]["stops"].([]any)[0].(map[string]any)
	if last := stop1["students"].([]any)[0].(map[string]any)["last"].(map[string]any); last["kind"] != "alight" ||
		last["method"] != "manual" {
		t.Fatalf("today last: %v", last)
	}
	// B's school is untouched; B's own mark works on B's trip.
	if n := e.count(t, `SELECT count(*) FROM boardings WHERE tenant_id = $1`, b.id); n != 0 {
		t.Fatalf("B boardings = %d", n)
	}
	wantCode(t, "B marks own", markAs(tokB, install+"-b", cb.t1, "key-board-1", byHand(cb.near)), http.StatusOK, "")
}

// TestCrewIncident: a report with a photo on my running trip (none given), the photo as an expiring incident_photo
// file, audited; a retry is the same incident; bad photos, too many and another school's trip are refused.
func TestCrewIncident(t *testing.T) {
	e, a, b := newAuthEnv(t)
	ca, cb := e.crewAppSchool(t, a), e.crewAppSchool(t, b)
	install := "install-inc-" + strings.ToLower(randomMobile(t))
	tok, tokB := e.pinSession(t, a, install), e.pinSession(t, b, install+"-b")
	e.exec(t, `UPDATE trips SET status = 'started', started_at = now(), started_by = 'admin' WHERE id = $1`, ca.t1)
	jpeg := append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, bytes.Repeat([]byte{7}, 2000)...)
	fields := map[string]string{"kind": "breakdown", "description": "Flat tyre near Gate 2"}

	r := e.do(t, incidentCall(t, tok, install, "inc-key-0001", fields, jpeg))
	wantCode(t, "report", r, http.StatusOK, "")
	id := int64(r.body["id"].(float64))
	if int64(r.body["trip_id"].(float64)) != ca.t1 || r.body["photos"].(float64) != 1 || r.body["status"] != "open" {
		t.Fatalf("report: %s", r.raw)
	}
	var bus int64
	e.q(t, `SELECT vehicle_id FROM incidents WHERE id = $1`, &bus, id)
	if bus != ca.bus {
		t.Fatalf("incident bus = %d", bus)
	}
	if n := e.count(t, `SELECT count(*) FROM files f JOIN incidents i ON f.id = ANY(i.photo_file_ids)
		WHERE i.id = $1 AND f.kind = 'incident_photo' AND f.tenant_id = $2 AND f.bytes = $3
		AND f.expires_at > now() + interval '29 days'`, id, a.id, len(jpeg)); n != 1 {
		t.Fatalf("incident photo files = %d", n)
	}
	if n := e.count(t, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = 'incident.reported'
		AND entity_id = $2`, a.id, id); n != 1 {
		t.Fatalf("audit = %d", n)
	}
	r = e.do(t, incidentCall(t, tok, install, "inc-key-0001", fields, jpeg))
	wantCode(t, "retry", r, http.StatusOK, "")
	if int64(r.body["id"].(float64)) != id || e.count(t, `SELECT count(*) FROM files WHERE tenant_id = $1
		AND kind = 'incident_photo'`, a.id) != 1 {
		t.Fatalf("retry made more: %s", r.raw)
	}

	png := []byte("\x89PNG\r\n\x1a\n0000")
	big := append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, bytes.Repeat([]byte{7}, 64<<10)...)
	wantCode(t, "png", e.do(t, incidentCall(t, tok, install, "inc-key-png1", fields, png)),
		http.StatusUnprocessableEntity, "photo_invalid") // labelled image/jpeg: the magic bytes decide
	wantCode(t, "too big", e.do(t, incidentCall(t, tok, install, "inc-key-big1", fields, big)),
		http.StatusUnprocessableEntity, "photo_invalid")
	wantCode(t, "five photos", e.do(t, incidentCall(t, tok, install, "inc-key-five", fields, jpeg, jpeg, jpeg, jpeg,
		jpeg)), http.StatusUnprocessableEntity, "value_invalid")
	wantCode(t, "bad kind", e.do(t, incidentCall(t, tok, install, "inc-key-kind",
		map[string]string{"kind": "fire", "description": "x"})), http.StatusBadRequest, "validation_failed")
	other := map[string]string{"kind": "other", "description": "x", "trip_id": fmt.Sprint(cb.t1)}
	wantCode(t, "B's trip", e.do(t, incidentCall(t, tok, install, "inc-key-bt01", other)), http.StatusNotFound,
		"not_found")

	// B's driver, no photo, B's trip of today not started → today's nearest.
	r = e.do(t, incidentCall(t, tokB, install+"-b", "inc-key-0001", map[string]string{"kind": "traffic",
		"description": "Jam at the junction"}))
	wantCode(t, "B report", r, http.StatusOK, "")
	if e.count(t, `SELECT count(*) FROM incidents WHERE tenant_id = $1`, a.id) != 1 ||
		e.count(t, `SELECT count(*) FROM incidents WHERE tenant_id = $1`, b.id) != 1 {
		t.Fatalf("incidents per school wrong")
	}
}
