//go:build integration

package main

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/reports"
)

// reportsSchool adds to inboxSchool an east-campus route with today's completed trip (bus 2 already runs one) and a boarding (board, then a
// voided alight) of an east student whose name looks like a spreadsheet formula.
type reportsSchool struct {
	inboxSchool
	eastRoute, eastTrip, eastStudent int64
	today                            string
}

func (e *authEnv) reportsSchool(t *testing.T, s school) reportsSchool {
	t.Helper()
	rs := reportsSchool{inboxSchool: e.inboxSchool(t, s)}
	e.q(t, `SELECT (now() AT TIME ZONE 'Asia/Kolkata')::date::text`, &rs.today)
	e.q(t, `INSERT INTO routes (tenant_id, campus_id, code, name, direction, vehicle_id, planned_start)
		VALUES ($1, $2, 'E-01', 'East 1', 'to_school', $3, '07:30') RETURNING id`, &rs.eastRoute, s.id, rs.campus2, rs.bus2)
	e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, status, started_at, started_by, ended_at,
		                   ended_by, distance_m)
		VALUES ($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date, $3, 'completed', now() - interval '1 hour', 'unit', now(),
		        'driver_app', 12345) RETURNING id`,
		&rs.eastTrip, s.id, rs.eastRoute, rs.bus2)
	e.q(t, `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, to_route_id)
		VALUES ($1, $2, 'E/001', '=HYPERLINK("x")', 'Grade 1', $3) RETURNING id`, &rs.eastStudent, s.id, rs.campus2, rs.eastRoute)
	e.exec(t, `INSERT INTO boardings (tenant_id, trip_id, student_id, kind, method, at, source_key, voided_at, void_reason)
		VALUES ($1, $2, $3, 'board', 'rfid', now(), 'rep-b:' || $3::bigint, NULL, NULL),
		       ($1, $2, $3, 'alight', 'rfid', now(), 'rep-a:' || $3::bigint, now(), 'wrong child')`,
		s.id, rs.eastTrip, rs.eastStudent)
	return rs
}

// csvRows parses a CSV download (BOM stripped) into its header and rows.
func csvRows(t *testing.T, r resp) ([]string, [][]string) {
	t.Helper()
	if !strings.HasPrefix(r.header.Get("Content-Type"), "text/csv") ||
		!strings.HasPrefix(r.header.Get("Content-Disposition"), "attachment; filename=") {
		t.Fatalf("not a CSV download: %v", r.header)
	}
	all, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(r.raw, "\xef\xbb\xbf"))).ReadAll()
	if err != nil || len(all) == 0 {
		t.Fatalf("csv: %v %q", err, r.raw)
	}
	return all[0], all[1:]
}

// col is one column of rows by header name.
func col(t *testing.T, header []string, rows [][]string, name string) []string {
	t.Helper()
	i := slices.Index(header, name)
	if i < 0 {
		t.Fatalf("no column %q in %v", name, header)
	}
	out := make([]string, len(rows))
	for j, r := range rows {
		out[j] = r[i]
	}
	slices.Sort(out)
	return out
}

func ids(ns ...int64) []string {
	out := make([]string, len(ns))
	for i, n := range ns {
		out[i] = fmt.Sprint(n)
	}
	slices.Sort(out)
	return out
}

// TestReports: M6.2 — CSV reports, a student's audited data export and the audit trail. Each school sees only its
// own rows; a campus user sees only their campus's rows and their campus's users' audit entries.
func TestReports(t *testing.T) {
	e, a, b := newAuthEnv(t)
	ra, rb := e.reportsSchool(t, a), e.reportsSchool(t, b)
	oa, ob := e.owner(t, a), e.owner(t, b)
	tmMain := e.staffSession(t, a, "transport_manager", &ra.campus1)
	tmEast := e.staffSession(t, a, "transport_manager", &ra.campus2)
	day := ra.today
	report := func(p portal, kind, q string) resp {
		t.Helper()
		return e.do(t, schoolCall(p, http.MethodGet, strings.Replace(reports.PathReport, "{kind}", kind, 1)+q, nil))
	}
	csvOf := func(p portal, kind, q string) ([]string, [][]string) {
		t.Helper()
		r := report(p, kind, q)
		wantCode(t, kind+q, r, http.StatusOK, "")
		return csvRows(t, r)
	}
	today := "?from=" + day + "&to=" + day

	// ── Boardings: scope by the route's campus; voids included; formula cells neutralised ──
	h, rows := csvOf(oa, "boardings", today)
	if got := col(t, h, rows, "trip_id"); !slices.Equal(got, ids(ra.trip, ra.trip, ra.eastTrip, ra.eastTrip)) {
		t.Fatalf("owner A boardings trips %v (header %v)", got, h)
	}
	if got := col(t, h, rows, "student"); !slices.Contains(got, `'=HYPERLINK("x")`) || slices.Contains(got, `=HYPERLINK("x")`) {
		t.Fatalf("formula not neutralised: %v", got)
	}
	if got := col(t, h, rows, "void_reason"); !slices.Contains(got, "wrong child") {
		t.Fatalf("void not reported: %v", got)
	}
	if _, rows := csvOf(ob, "boardings", today); slices.ContainsFunc(rows, func(r []string) bool {
		return slices.Contains(r, fmt.Sprint(ra.trip)) || slices.Contains(r, fmt.Sprint(ra.eastTrip))
	}) {
		t.Fatal("school B sees school A's boardings")
	}
	if h, rows := csvOf(tmMain, "boardings", today); !slices.Equal(col(t, h, rows, "trip_id"), ids(ra.trip, ra.trip)) {
		t.Fatalf("main boardings %v", rows)
	}
	if h, rows := csvOf(tmEast, "boardings", today); !slices.Equal(col(t, h, rows, "admission_no"), []string{"E/001", "E/001"}) {
		t.Fatalf("east boardings %v", rows)
	}
	if h, rows := csvOf(oa, "boardings", today+fmt.Sprintf("&route=%d", ra.eastRoute)); !slices.Equal(col(t, h, rows, "trip_id"), ids(ra.eastTrip, ra.eastTrip)) {
		t.Fatalf("route filter %v", rows)
	}
	wantCode(t, "B's route", report(oa, "boardings", today+fmt.Sprintf("&route=%d", rb.route)), http.StatusNotFound, "not_found")
	wantCode(t, "east route for main", report(tmMain, "boardings", today+fmt.Sprintf("&route=%d", ra.eastRoute)), http.StatusNotFound, "not_found")

	// ── Trips: boarded counts, km, scope ──
	h, rows = csvOf(oa, "trips", today)
	if got := col(t, h, rows, "route"); !slices.Equal(got, []string{"E-01", "R-01", "R-02"}) {
		t.Fatalf("owner A trips %v", got)
	}
	for _, r := range rows {
		if r[slices.Index(h, "route")] == "E-01" && (r[slices.Index(h, "km")] != "12.3" || r[slices.Index(h, "boarded")] != "1") {
			t.Fatalf("east trip row %v", r)
		}
		if r[slices.Index(h, "route")] == "R-01" && r[slices.Index(h, "boarded")] != "2" {
			t.Fatalf("R-01 trip row %v", r)
		}
	}
	if h, rows := csvOf(tmEast, "trips", today); !slices.Equal(col(t, h, rows, "route"), []string{"E-01"}) {
		t.Fatalf("east trips %v", rows)
	}

	// ── Alerts and incidents: scope as the inbox ──
	if h, rows := csvOf(oa, "alerts", today); !slices.Equal(col(t, h, rows, "id"), ids(ra.overspeed, ra.sosEast, ra.sosMain, ra.loose)) {
		t.Fatalf("owner A alerts %v", rows)
	}
	if h, rows := csvOf(tmEast, "alerts", today); !slices.Equal(col(t, h, rows, "id"), ids(ra.sosEast)) {
		t.Fatalf("east alerts %v", rows)
	}
	if h, rows := csvOf(oa, "alerts", today+fmt.Sprintf("&route=%d", ra.route)); !slices.Equal(col(t, h, rows, "id"), ids(ra.overspeed)) {
		t.Fatalf("alerts on R-01 %v", rows)
	}
	if h, rows := csvOf(oa, "incidents", today); !slices.Equal(col(t, h, rows, "id"), ids(ra.incMain, ra.incEast)) {
		t.Fatalf("owner A incidents %v", rows)
	}
	if h, rows := csvOf(tmMain, "incidents", today); !slices.Equal(col(t, h, rows, "id"), ids(ra.incMain)) {
		t.Fatalf("main incidents %v", rows)
	}
	if h, rows := csvOf(ob, "incidents", today); slices.Contains(col(t, h, rows, "id"), fmt.Sprint(ra.incMain)) {
		t.Fatal("school B sees school A's incidents")
	}

	// ── Range and kind checks ──
	wantCode(t, "to before from", report(oa, "trips", "?from=2026-12-10&to=2026-12-09"), http.StatusUnprocessableEntity, "date_invalid")
	wantCode(t, "93 days", report(oa, "trips", "?from=2026-01-01&to=2026-04-04"), http.StatusUnprocessableEntity, "date_invalid")
	wantCode(t, "no from", report(oa, "trips", "?to="+day), http.StatusBadRequest, "validation_failed")
	wantCode(t, "unknown kind", report(oa, "payroll", today), http.StatusBadRequest, "validation_failed")
	if r := report(oa, "trips", today); r.header.Get("Content-Disposition") != `attachment; filename="trips_`+day+`_`+day+`.csv"` {
		t.Fatalf("filename %q", r.header.Get("Content-Disposition"))
	}

	// ── Student export: scope, audited ──
	export := func(p portal, id int64) resp {
		return e.do(t, schoolCall(p, http.MethodPost, idPath(reports.PathExport, id), nil))
	}
	r := export(oa, ra.student)
	wantCode(t, "export", r, http.StatusOK, "")
	if h, rows := csvRows(t, r); len(rows) != 1 || rows[0][slices.Index(h, "trip_id")] != fmt.Sprint(ra.trip) ||
		rows[0][slices.Index(h, "trip_status")] != "started" || rows[0][slices.Index(h, "stop")] != "Gate 1" {
		t.Fatalf("export rows %v", rows)
	}
	wantCode(t, "export B's student", export(oa, rb.student), http.StatusNotFound, "not_found")
	wantCode(t, "export main student from east", export(tmEast, ra.student), http.StatusNotFound, "not_found")
	r = export(tmEast, ra.eastStudent)
	wantCode(t, "east export", r, http.StatusOK, "")
	if r.header.Get("Content-Disposition") != `attachment; filename="student_E_001.csv"` {
		t.Fatalf("east filename %q", r.header.Get("Content-Disposition"))
	}
	if r := e.do(t, call{method: http.MethodPost, path: idPath(reports.PathExport, ra.student), cookies: []*http.Cookie{oa.sid, oa.csrf}}); r.code != http.StatusForbidden {
		t.Fatalf("export without CSRF: %d", r.code)
	}

	// ── Audit trail ──
	audit := func(p portal, q string) resp {
		t.Helper()
		r := e.do(t, schoolCall(p, http.MethodGet, reports.PathAudit+q, nil))
		wantCode(t, "audit"+q, r, http.StatusOK, "")
		return r
	}
	r = audit(oa, fmt.Sprintf("?entity=student&entity_id=%d", ra.student))
	items, _ := r.body["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("owner A audit for the student: %s", r.raw)
	}
	it := items[0].(map[string]any)
	if it["action"] != "student.exported" || it["actor"].(map[string]any)["kind"] != "user" ||
		it["changes"].(map[string]any)["rows"] != float64(1) {
		t.Fatalf("export audit entry %v", it)
	}
	if got := listIDs(t, audit(oa, "?action=student.exported")); len(got) != 2 {
		t.Fatalf("owner A sees both exports: %v", got)
	}
	if got := listIDs(t, audit(tmEast, "?action=student.exported")); len(got) != 1 {
		t.Fatalf("east sees only its own campus's users' entries: %v", got)
	}
	if got := listIDs(t, audit(tmMain, "?action=student.exported")); len(got) != 0 {
		t.Fatalf("main sees east's or the owner's entries: %v", got)
	}
	if got := listIDs(t, audit(ob, "?action=student.exported")); len(got) != 0 {
		t.Fatalf("school B sees school A's audit: %v", got)
	}
	r = audit(oa, "?action=student.exported&limit=1")
	next := int64(num(r, "next"))
	if p2 := listIDs(t, audit(oa, fmt.Sprintf("?action=student.exported&limit=1&before=%d", next))); next == 0 || len(p2) != 1 || p2[0] >= next {
		t.Fatalf("paging: next %d page 2 %v", next, p2)
	}
}
