//go:build integration

package main

import (
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"testing"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/ingest"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/absences"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/alerts"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/announcements"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/dashboard"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/incidents"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/requests"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
)

// inboxSchool adds to parentReadsSchool: alerts (overspeed on the running trip — main campus; a unit SOS on bus 2 —
// east campus, with an installed unit; a unit SOS on bus 1, which has no unit; a delay with no bus or trip), an
// incident per campus, and two open requests for the child.
type inboxSchool struct {
	parentReadsSchool
	campus1                            int64
	overspeed, sosEast, sosMain, loose int64
	incMain, incEast                   int64
	reqStop, reqOther                  int64
	unit2                              int64
}

func (e *authEnv) inboxSchool(t *testing.T, s school) inboxSchool {
	t.Helper()
	is := inboxSchool{parentReadsSchool: e.parentReadsSchool(t, s), campus1: e.campusOf(t, s)}
	alert := func(kind, sev string, vehicle, trip *int64, source string) int64 {
		var id int64
		e.q(t, `INSERT INTO alerts (tenant_id, kind, severity, vehicle_id, trip_id, at, source)
			VALUES ($1, $2, $3, $4, $5, now(), $6) RETURNING id`, &id, s.id, kind, sev, vehicle, trip, source)
		return id
	}
	is.overspeed = alert("overspeed", "high", &is.bus1, &is.trip, "system")
	is.sosEast = alert("sos", "critical", &is.bus2, nil, "unit")
	is.sosMain = alert("sos", "critical", &is.bus1, nil, "unit")
	is.loose = alert("delay", "normal", nil, nil, "system")
	e.q(t, `INSERT INTO bus_units (uid, hw_rev, secret_hash, tenant_id, vehicle_id, status, allocated_at, installed_at)
		VALUES ($1, 'C1', 'x', $2, $3, 'installed', now() - interval '1 day', now() - interval '1 day') RETURNING id`,
		&is.unit2, randomUID(t), s.id, is.bus2)
	e.q(t, `INSERT INTO incidents (tenant_id, trip_id, vehicle_id, kind, description, reported_by)
		VALUES ($1, $2, $3, 'breakdown', 'Flat tyre', $4) RETURNING id`, &is.incMain, s.id, is.trip, is.bus1, s.driverID)
	e.q(t, `INSERT INTO incidents (tenant_id, vehicle_id, kind, description, reported_by)
		VALUES ($1, $2, 'traffic', 'Jam at the bridge', $3) RETURNING id`, &is.incEast, s.id, is.bus2, s.driverID)
	req := func(kind string) int64 {
		var id int64
		e.q(t, `INSERT INTO requests (tenant_id, student_id, guardian_id, kind, details)
			VALUES ($1, $2, $3, $4, '{"note":"please"}') RETURNING id`, &id, s.id, is.student, is.guardian, kind)
		return id
	}
	is.reqStop, is.reqOther = req("stop_change"), req("other")
	return is
}

func num(r resp, path ...string) float64 {
	var cur any = r.body
	for _, p := range path {
		m, _ := cur.(map[string]any)
		cur = m[p]
	}
	f, _ := cur.(float64)
	return f
}

// TestPortalInbox: the M6.1 portal inbox — dashboard counts, alerts (list, resolve, clear at the unit → ingest
// queues SOS_CLEAR), incidents, absences, parent requests (approve/reject → request_update pushes) and announcements
// (owner/admin only → announcement pushes). Every school on its own data; a campus user sees only their campus's.
func TestPortalInbox(t *testing.T) {
	e, a, b := newAuthEnv(t)
	ia, ib := e.inboxSchool(t, a), e.inboxSchool(t, b)
	oa, ob := e.owner(t, a), e.owner(t, b)
	tmMain := e.staffSession(t, a, "transport_manager", &ia.campus1)
	tmEast := e.staffSession(t, a, "transport_manager", &ia.campus2)
	adminEast := e.staffSession(t, a, "admin", &ia.campus2)
	get := func(p portal, path string) resp {
		t.Helper()
		r := e.do(t, schoolCall(p, http.MethodGet, path, nil))
		wantCode(t, "GET "+path, r, http.StatusOK, "")
		return r
	}
	post := func(p portal, path string, body any) resp { return e.do(t, schoolCall(p, http.MethodPost, path, body)) }

	// ── Dashboard ──
	// Online = the bus's installed unit is connected (M8R.12; no fix needed): A's bus 2 unit is, B's has never
	// reported.
	e.exec(t, `UPDATE bus_units SET last_status = '{"v":1,"online":true}' WHERE id = $1`, ia.unit2)
	d := get(oa, dashboard.Path)
	for _, c := range []struct {
		path []string
		want float64
	}{
		{[]string{"alerts", "open"}, 4}, {[]string{"alerts", "critical"}, 2}, {[]string{"alerts", "high"}, 1},
		{[]string{"trips", "started"}, 2}, {[]string{"buses", "active"}, 2}, {[]string{"buses", "online"}, 1},
		{[]string{"incidents_open"}, 2},
		{[]string{"requests_open"}, 2}, {[]string{"absences_today"}, 1},
	} {
		if got := num(d, c.path...); got != c.want {
			t.Errorf("owner dashboard %v = %v, want %v", c.path, got, c.want)
		}
	}
	d = get(tmEast, dashboard.Path)
	if num(d, "alerts", "open") != 1 || num(d, "incidents_open") != 1 || num(d, "requests_open") != 0 ||
		num(d, "absences_today") != 0 || num(d, "trips", "started") != 0 || num(d, "buses", "active") != 1 ||
		num(d, "buses", "online") != 1 {
		t.Errorf("east dashboard: %s", d.raw)
	}
	if d = get(tmMain, dashboard.Path); num(d, "buses", "online") != 0 {
		t.Errorf("main campus dashboard online: %s", d.raw)
	}
	if d = get(ob, dashboard.Path); num(d, "buses", "active") != 2 || num(d, "buses", "online") != 0 {
		t.Errorf("owner B dashboard buses: %s", d.raw)
	}

	// ── Alerts: lists by scope, newest first ──
	alertIDs := func(p portal, q string) []int64 { return listIDs(t, get(p, alerts.PathList+q)) }
	if got, want := alertIDs(oa, ""), []int64{ia.loose, ia.sosMain, ia.sosEast, ia.overspeed}; !slices.Equal(got, want) {
		t.Fatalf("owner A alerts %v, want %v", got, want)
	}
	if got := alertIDs(ob, ""); slices.Contains(got, ia.overspeed) || len(got) != 4 {
		t.Fatalf("owner B alerts %v", got)
	}
	if got := alertIDs(tmMain, ""); !slices.Equal(got, []int64{ia.sosMain, ia.overspeed}) {
		t.Fatalf("main alerts %v", got)
	}
	if got := alertIDs(tmEast, ""); !slices.Equal(got, []int64{ia.sosEast}) {
		t.Fatalf("east alerts %v", got)
	}
	if got := alertIDs(oa, "?kind=sos&limit=1"); !slices.Equal(got, []int64{ia.sosMain}) {
		t.Fatalf("sos page 1 %v", got)
	}
	r := get(oa, alerts.PathList+"?kind=sos&limit=1")
	if next := int64(num(r, "next")); next != ia.sosMain {
		t.Fatalf("next = %d", next)
	} else if got := alertIDs(oa, fmt.Sprintf("?kind=sos&limit=1&before=%d", next)); !slices.Equal(got, []int64{ia.sosEast}) {
		t.Fatalf("sos page 2 %v", got)
	}
	// urgent_first (the bell, M8R.28a): high/critical before the newer normal one; one page only.
	if got, want := alertIDs(oa, "?status=open&urgent_first=true"), []int64{ia.sosMain, ia.sosEast, ia.overspeed, ia.loose}; !slices.Equal(got, want) {
		t.Fatalf("owner A urgent first %v, want %v", got, want)
	}
	if got, want := alertIDs(ob, "?status=open&urgent_first=true&limit=3"), []int64{ib.sosMain, ib.sosEast, ib.overspeed}; !slices.Equal(got, want) {
		t.Fatalf("owner B urgent first %v, want %v", got, want)
	}
	if r := get(oa, alerts.PathList+"?urgent_first=true&limit=3"); r.body["next"] == nil {
		t.Fatalf("urgent first: more remain but next is null: %s", r.raw)
	}
	wantCode(t, "urgent first, paged", e.do(t, schoolCall(oa, http.MethodGet,
		fmt.Sprintf("%s?urgent_first=true&before=%d", alerts.PathList, ia.loose), nil)), http.StatusUnprocessableEntity, "value_invalid")
	for _, it := range get(oa, alerts.PathList+"?kind=delay").body["items"].([]any) {
		if m := it.(map[string]any); m["bus"] != nil || m["route"] != nil || m["student"] != nil {
			t.Fatalf("alert with no bus/route/student: %v", m)
		}
	}
	canClear := map[int64]bool{}
	for _, it := range get(oa, alerts.PathList).body["items"].([]any) {
		m := it.(map[string]any)
		canClear[int64(m["id"].(float64))] = m["can_clear_unit"].(bool)
	}
	if !canClear[ia.sosEast] || canClear[ia.sosMain] || canClear[ia.overspeed] {
		t.Fatalf("can_clear_unit %v", canClear)
	}

	// ── Resolve ──
	resolvePath := idPath(alerts.PathResolve, ia.overspeed)
	wantCode(t, "resolve, other school", post(ob, resolvePath, map[string]any{"resolution": "x"}), http.StatusNotFound, "not_found")
	wantCode(t, "resolve, other campus", post(tmEast, resolvePath, map[string]any{"resolution": "x"}), http.StatusNotFound, "not_found")
	wantCode(t, "resolve, blank", post(tmMain, resolvePath, map[string]any{"resolution": "   "}), http.StatusUnprocessableEntity, "")
	r = post(tmMain, resolvePath, map[string]any{"resolution": "Driver  warned"})
	wantCode(t, "resolve", r, http.StatusOK, "")
	if r.body["status"] != "resolved" || r.body["resolution"] != "Driver warned" || r.body["acknowledged_at"] == nil ||
		r.body["resolved_by"] == nil {
		t.Fatalf("resolved: %s", r.raw)
	}
	wantCode(t, "resolve again", post(tmMain, resolvePath, map[string]any{"resolution": "x"}), http.StatusConflict, "alert_resolved")
	if n := e.auditCount(t, a.id, "alert.resolved"); n != 1 {
		t.Fatalf("alert.resolved audits %d", n)
	}
	if got := alertIDs(tmMain, "?status=resolved"); !slices.Equal(got, []int64{ia.overspeed}) {
		t.Fatalf("resolved list %v", got)
	}
	if got := alertIDs(tmMain, ""); slices.Contains(got, ia.overspeed) {
		t.Fatalf("resolved still active: %v", got)
	}

	// ── Clear at the unit ──
	clearPath := func(id int64) string { return idPath(alerts.PathClear, id) }
	wantCode(t, "clear, not an SOS", post(oa, clearPath(ia.loose), nil), http.StatusConflict, "not_unit_sos")
	wantCode(t, "clear, no unit", post(oa, clearPath(ia.sosMain), nil), http.StatusConflict, "no_unit")
	wantCode(t, "clear, other school", post(ob, clearPath(ia.sosEast), nil), http.StatusNotFound, "not_found")
	wantCode(t, "clear, other campus", post(tmMain, clearPath(ia.sosEast), nil), http.StatusNotFound, "not_found")
	wantCode(t, "clear", post(tmEast, clearPath(ia.sosEast), nil), http.StatusAccepted, "")
	wantCode(t, "clear again (not queued yet)", post(tmEast, clearPath(ia.sosEast), nil), http.StatusAccepted, "")
	if n := e.auditCount(t, a.id, "alert.clear_requested"); n != 1 {
		t.Fatalf("clear audits %d", n)
	}
	var st string
	e.q(t, `SELECT status FROM alerts WHERE id = $1`, &st, ia.sosEast)
	if st != "open" {
		t.Fatalf("clearing acknowledged the SOS: %s", st)
	}
	follow := ingest.NewTripFollowUp(ingest.InPlatform(e.plat), clock.System{}, slog.New(slog.DiscardHandler), nil)
	for range 2 { // a second round queues nothing more
		if _, err := follow.Round(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if n := e.count(t, `SELECT count(*) FROM unit_commands WHERE unit_id = $1 AND cmd->>'type' = 'SOS_CLEAR'
		AND (cmd->>'exp')::bigint > extract(epoch FROM now())`, ia.unit2); n != 1 {
		t.Fatalf("SOS_CLEAR commands for A's unit: %d", n)
	}
	if n := e.count(t, `SELECT count(*) FROM unit_commands WHERE unit_id = $1`, ib.unit2); n != 0 {
		t.Fatalf("B's unit got %d commands", n)
	}
	if n := e.count(t, `SELECT count(*) FROM alerts a JOIN unit_commands c ON c.id = (a.details->>'clear_cmd_id')::bigint
		WHERE a.id = $1`, ia.sosEast); n != 1 {
		t.Fatal("clear_cmd_id not on the alert")
	}
	e.exec(t, `UPDATE alerts SET details = details || '{"cleared_at":"2026-12-17T10:00:00Z"}' WHERE id = $1`, ia.sosEast)
	wantCode(t, "clear, already cleared", post(tmEast, clearPath(ia.sosEast), nil), http.StatusConflict, "sos_cleared")

	// ── Incidents ──
	incIDs := func(p portal, q string) []int64 { return listIDs(t, get(p, incidents.Path+q)) }
	if got := incIDs(oa, ""); !slices.Equal(got, []int64{ia.incEast, ia.incMain}) {
		t.Fatalf("owner incidents %v", got)
	}
	if got := incIDs(tmEast, ""); !slices.Equal(got, []int64{ia.incEast}) {
		t.Fatalf("east incidents %v", got)
	}
	incPath := idPath(incidents.Path+"/{id}", ia.incMain)
	patch := func(p portal, path string, body map[string]any) resp {
		return e.do(t, schoolCall(p, http.MethodPatch, path, body))
	}
	move := map[string]any{"from_status": "open", "status": "in_progress"}
	wantCode(t, "incident, other school", patch(ob, incPath, move), http.StatusNotFound, "not_found")
	wantCode(t, "incident, other campus", patch(tmEast, incPath, move), http.StatusNotFound, "not_found")
	wantCode(t, "incident → in progress", patch(tmMain, incPath, move), http.StatusOK, "")
	wantCode(t, "incident, stale", patch(tmMain, incPath, move), http.StatusConflict, "incident_changed")
	wantCode(t, "incident resolved, no resolution", patch(tmMain, incPath,
		map[string]any{"from_status": "in_progress", "status": "resolved"}), http.StatusUnprocessableEntity, "value_invalid")
	r = patch(tmMain, incPath, map[string]any{"from_status": "in_progress", "status": "resolved", "resolution": "Tyre changed"})
	wantCode(t, "incident resolved", r, http.StatusOK, "")
	if r.body["status"] != "resolved" || r.body["resolution"] != "Tyre changed" {
		t.Fatalf("incident: %s", r.raw)
	}
	wantCode(t, "incident reopened", patch(tmMain, incPath, map[string]any{"from_status": "resolved", "status": "in_progress"}),
		http.StatusUnprocessableEntity, "status_transition")
	if n := e.auditCount(t, a.id, "incident.status"); n != 2 {
		t.Fatalf("incident audits %d", n)
	}
	if got := incIDs(oa, "?status=resolved"); !slices.Equal(got, []int64{ia.incMain}) {
		t.Fatalf("resolved incidents %v", got)
	}

	// ── Absences ──
	abs := get(oa, absences.Path)
	if items, _ := abs.body["items"].([]any); len(items) != 2 {
		t.Fatalf("owner absences: %s", abs.raw)
	}
	if items, _ := get(tmEast, absences.Path).body["items"].([]any); len(items) != 0 {
		t.Fatalf("east sees %d absences", len(items))
	}
	if items, _ := get(ob, absences.Path).body["items"].([]any); len(items) != 2 {
		t.Fatalf("B absences %d", len(items))
	}
	p1 := get(oa, absences.Path+"?limit=1")
	next, _ := p1.body["next"].(string)
	p2 := get(oa, absences.Path+"?limit=1&after="+next)
	if next == "" || listIDs(t, p2)[0] == listIDs(t, p1)[0] || p2.body["next"] != nil {
		t.Fatalf("absence pages: %s / %s", p1.raw, p2.raw)
	}
	today := e.istToday(t)
	wantCode(t, "absences, to before from", e.do(t, schoolCall(oa, http.MethodGet,
		absences.Path+"?from="+today+"&to=2020-01-01", nil)), http.StatusUnprocessableEntity, "date_invalid")
	wantCode(t, "absences, bad cursor", e.do(t, schoolCall(oa, http.MethodGet, absences.Path+"?after=x", nil)),
		http.StatusUnprocessableEntity, "value_invalid")

	// ── Requests ──
	if got := listIDs(t, get(oa, requests.Path)); !slices.Equal(got, []int64{ia.reqOther, ia.reqStop}) {
		t.Fatalf("owner requests %v", got)
	}
	if got := listIDs(t, get(tmEast, requests.Path)); len(got) != 0 {
		t.Fatalf("east requests %v", got)
	}
	rejectPath, approvePath := idPath(requests.PathReject, ia.reqStop), idPath(requests.PathApprove, ia.reqOther)
	wantCode(t, "reject, no reason", post(tmMain, rejectPath, map[string]any{"response": " "}), http.StatusUnprocessableEntity, "value_invalid")
	wantCode(t, "reject, other school", post(ob, rejectPath, map[string]any{"response": "No"}), http.StatusNotFound, "not_found")
	wantCode(t, "reject, other campus", post(tmEast, rejectPath, map[string]any{"response": "No"}), http.StatusNotFound, "not_found")
	r = post(tmMain, rejectPath, map[string]any{"response": "No seats on R-02"})
	wantCode(t, "reject", r, http.StatusOK, "")
	if r.body["status"] != "rejected" || r.body["response"] != "No seats on R-02" || r.body["handled_by"] == nil {
		t.Fatalf("rejected: %s", r.raw)
	}
	wantCode(t, "approve a rejected one", post(tmMain, idPath(requests.PathApprove, ia.reqStop), map[string]any{}),
		http.StatusConflict, "request_handled")
	wantCode(t, "approve, no response", post(oa, approvePath, map[string]any{}), http.StatusOK, "")
	guardians := e.count(t, `SELECT count(*) FROM student_guardians WHERE student_id = $1 AND is_active`, ia.student)
	if guardians != 2 {
		t.Fatalf("fixture guardians %d", guardians)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'request_update'
		AND body = 'The school declined the stop change request for Child.' AND data->>'screen' = 'requests'`,
		a.id); n != guardians {
		t.Fatalf("reject pushes %d, want %d", n, guardians)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'request_update'
		AND title = 'Request approved' AND body = 'The school approved the request for Child.'`, a.id); n != guardians {
		t.Fatalf("approve pushes %d", n)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'request_update'`, b.id); n != 0 {
		t.Fatalf("B pushed %d", n)
	}
	if e.auditCount(t, a.id, "request.rejected") != 1 || e.auditCount(t, a.id, "request.approved") != 1 {
		t.Fatal("request audits")
	}
	if got := listIDs(t, get(oa, requests.Path+"?status=handled")); !slices.Equal(got, []int64{ia.reqOther, ia.reqStop}) {
		t.Fatalf("handled requests %v", got)
	}
	if got := listIDs(t, get(oa, requests.Path)); len(got) != 0 {
		t.Fatalf("open requests left %v", got)
	}

	// ── Announcements ──
	ann := func(p portal, body map[string]any) resp { return post(p, announcements.Path, body) }
	msg := func(extra map[string]any) map[string]any {
		m := map[string]any{"title": "Bus late", "body": "Buses run 15 min late tomorrow."}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	wantCode(t, "announce, transport manager", ann(tmMain, msg(nil)), http.StatusForbidden, "")
	wantCode(t, "announce, campus admin school-wide", ann(adminEast, msg(nil)), http.StatusForbidden, "campus_scope")
	wantCode(t, "announce, campus admin other campus's route", ann(adminEast, msg(map[string]any{"route_id": ia.route})),
		http.StatusNotFound, "not_found")
	wantCode(t, "announce, other school's route", ann(ob, msg(map[string]any{"route_id": ia.route})),
		http.StatusNotFound, "not_found")
	wantCode(t, "announce, both", ann(oa, msg(map[string]any{"route_id": ia.route, "campus_id": ia.campus1})),
		http.StatusUnprocessableEntity, "value_invalid")
	recipients := func(r resp) float64 { return num(r, "recipients") }
	r = ann(adminEast, msg(map[string]any{"campus_id": ia.campus2}))
	wantCode(t, "announce, east campus", r, http.StatusCreated, "")
	if recipients(r) != 0 {
		t.Fatalf("east campus recipients %v", recipients(r))
	}
	eastAnn := idOf(r)
	// The route's riders' guardians: the child's two and the other family's one.
	r = ann(oa, msg(map[string]any{"route_id": ia.route}))
	wantCode(t, "announce, route", r, http.StatusCreated, "")
	if recipients(r) != 3 {
		t.Fatalf("route recipients %v: %s", recipients(r), r.raw)
	}
	routeAnn := idOf(r)
	r = ann(oa, msg(nil))
	wantCode(t, "announce, school", r, http.StatusCreated, "")
	if recipients(r) != 3 {
		t.Fatalf("school recipients %v", recipients(r))
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'announcement'
		AND dedupe_key LIKE 'announcement:' || $2::bigint || ':%' AND title = 'Bus late'`, a.id, routeAnn); n != 3 {
		t.Fatalf("route announcement pushes %d", n)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'announcement'`, b.id); n != 0 {
		t.Fatalf("B pushed %d", n)
	}
	if n := e.auditCount(t, a.id, "announcement.created"); n != 3 {
		t.Fatalf("announcement audits %d", n)
	}
	if got := listIDs(t, get(tmEast, announcements.Path)); !slices.Equal(got, []int64{eastAnn}) {
		t.Fatalf("east announcements %v", got)
	}
	ownerList := listIDs(t, get(oa, announcements.Path))
	if len(ownerList) != 7 || ownerList[1] != routeAnn { // 4 from the fixture + 3
		t.Fatalf("owner announcements %v", ownerList)
	}
	e.exec(t, `INSERT INTO campuses (tenant_id, code, name, lat, lon, is_active) VALUES ($1, 'OLD', 'Old', 23, 72, false)`, a.id)
	var old int64
	e.q(t, `SELECT id FROM campuses WHERE tenant_id = $1 AND code = 'OLD'`, &old, a.id)
	wantCode(t, "announce, inactive campus", ann(oa, msg(map[string]any{"campus_id": old})), http.StatusConflict, "campus_inactive")

}
