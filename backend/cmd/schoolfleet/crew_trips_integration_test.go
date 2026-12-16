//go:build integration

package main

import (
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	crewtrips "github.com/Shubhamf0073/previa-school-fleet/backend/internal/driver/trips"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/ingest"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/trips"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/worker"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/argon2id"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
)

func crewTripPath(id int64, action string) string {
	return strings.Replace(crewtrips.Path, "{id}", fmt.Sprint(id), 1) + "/" + action
}

func crewPost(tok, install, path string, body any) call {
	c := bearer(tok, install, path)
	c.method, c.body = http.MethodPost, body
	return c
}

func inspectionBody(fail ...string) map[string]any {
	items := map[string]any{}
	for _, k := range []string{"tyres", "brakes", "lights", "emkit", "fire", "firstaid", "other"} {
		items[k] = "ok"
	}
	for _, k := range fail {
		items[k] = "fail"
	}
	return map[string]any{"items": items, "notes": "checked at the depot"}
}

// crewSchool is one school's fixture for the driver app's trip actions: the school's driver on two routes of bus 1
// (today's trips t1 on R-01, t2 on R-02, and t3 tomorrow) with an attendant who can sign in, and an installed unit.
type crewSchool struct {
	school
	bus, r1, r2    int64
	t1, t2, t3     int64
	unit           int64
	attendantPhone string
}

func (e *authEnv) crewSchool(t *testing.T, s school) crewSchool {
	t.Helper()
	cs := crewSchool{school: s, attendantPhone: randomMobile(t)}
	campus := e.campusOf(t, s)
	e.q(t, `SELECT id FROM vehicles WHERE tenant_id = $1`, &cs.bus, s.id)
	var driverCrew, attendantUser, attendantCrew int64
	e.q(t, `INSERT INTO crew (tenant_id, user_id, kind, licence_no, licence_expiry)
		VALUES ($1, $2, 'driver', 'GJ0120200001', current_date + 365) RETURNING id`, &driverCrew, s.id, s.driverID)
	pinHash, err := argon2id.Hash(driverPIN)
	if err != nil {
		t.Fatal(err)
	}
	e.q(t, `INSERT INTO users (tenant_id, campus_id, name, mobile, role, pin_hash, must_change_secret)
		VALUES ($1, $2, 'Attendant', $3, 'attendant', $4, false) RETURNING id`,
		&attendantUser, s.id, campus, cs.attendantPhone, pinHash)
	e.q(t, `INSERT INTO crew (tenant_id, user_id, kind) VALUES ($1, $2, 'attendant') RETURNING id`,
		&attendantCrew, s.id, attendantUser)
	route := func(code string) int64 {
		var id int64
		e.q(t, `INSERT INTO routes (tenant_id, campus_id, code, name, direction, vehicle_id, driver_crew_id,
			attendant_crew_id, planned_start) VALUES ($1, $2, $3, $3, 'to_school', $4, $5, $6, '07:00') RETURNING id`,
			&id, s.id, campus, code, cs.bus, driverCrew, attendantCrew)
		return id
	}
	cs.r1, cs.r2 = route("R-01"), route("R-02")
	trip := func(route int64, plusDays int) int64 {
		var id int64
		e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, driver_crew_id, attendant_crew_id)
			VALUES ($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date + $3::int, $4, $5, $6) RETURNING id`,
			&id, s.id, route, plusDays, cs.bus, driverCrew, attendantCrew)
		return id
	}
	cs.t1, cs.t2, cs.t3 = trip(cs.r1, 0), trip(cs.r2, 0), trip(cs.r1, 1)
	e.q(t, `INSERT INTO bus_units (uid, hw_rev, secret_hash, tenant_id, vehicle_id, status, allocated_at, installed_at)
		VALUES ($1, 'C1', 'x', $2, $3, 'installed', now() - interval '1 day', now() - interval '1 day') RETURNING id`,
		&cs.unit, randomUID(t), s.id, cs.bus)
	return cs
}

func (e *authEnv) tripRow(t *testing.T, id int64) (status, startedBy, endedBy string) {
	t.Helper()
	e.q(t, `SELECT status || '|' || coalesce(started_by, '') || '|' || coalesce(ended_by, '') FROM trips WHERE id = $1`,
		&status, id)
	p := strings.Split(status, "|")
	return p[0], p[1], p[2]
}

// TestDriverTripActions: inspection, start and end in the driver app, and the school's override, scoped per school
// and to the trip's driver; a start on a busy bus asks first; ingest then queues one TRIP_START/TRIP_END per trip
// for the bus's unit (docs/04, docs/05 §1).
func TestDriverTripActions(t *testing.T) {
	e, a, b := newAuthEnv(t)
	ca, cb := e.crewSchool(t, a), e.crewSchool(t, b)
	install := "install-crew-" + strings.ToLower(randomMobile(t))
	tok := e.pinSession(t, a, install)
	tokB := e.pinSession(t, b, install+"-b")

	// The attendant (same trip), the other school's driver and a portal user can't act on A's trip.
	r := e.do(t, pinCall(a.code, ca.attendantPhone, driverPIN, install+"-att"))
	wantCode(t, "attendant login", r, http.StatusOK, "")
	attTok, _ := r.body["token"].(string)
	wantCode(t, "attendant start", e.do(t, crewPost(attTok, install+"-att", crewTripPath(ca.t1, "start"), nil)),
		http.StatusNotFound, "not_found")
	wantCode(t, "attendant inspection",
		e.do(t, crewPost(attTok, install+"-att", crewTripPath(ca.t1, "inspection"), inspectionBody())),
		http.StatusNotFound, "not_found")
	wantCode(t, "other school's driver", e.do(t, crewPost(tokB, install+"-b", crewTripPath(ca.t1, "start"), nil)),
		http.StatusNotFound, "not_found")
	oa := e.owner(t, a)
	wantCode(t, "owner on crew start", e.do(t, schoolCall(oa, http.MethodPost, crewTripPath(ca.t1, "start"), nil)),
		http.StatusForbidden, "")

	// No inspection → refused; a failed one raises one alert and still refuses.
	start := func(id int64, body any) resp { return e.do(t, crewPost(tok, install, crewTripPath(id, "start"), body)) }
	wantCode(t, "start before inspection", start(ca.t1, nil), http.StatusConflict, "inspection_required")
	r = e.do(t, crewPost(tok, install, crewTripPath(ca.t1, "inspection"), inspectionBody("brakes", "fire")))
	wantCode(t, "failed inspection", r, http.StatusOK, "")
	if r.body["inspection_ok"] != false || r.body["status"] != "scheduled" {
		t.Fatalf("failed inspection: %s", r.raw)
	}
	wantCode(t, "re-check fails again",
		e.do(t, crewPost(tok, install, crewTripPath(ca.t1, "inspection"), inspectionBody("brakes"))), http.StatusOK, "")
	alerts := `SELECT count(*) FROM alerts WHERE tenant_id = $1 AND trip_id = $2 AND kind = 'inspection_failed'`
	if n := e.count(t, alerts+` AND status = 'open'`, a.id, ca.t1); n != 1 {
		t.Fatalf("inspection_failed alerts = %d, want 1", n)
	}
	// M4.3b: raised → one staff push per active owner/admin/transport manager who sees the bus's campus; a second
	// failure while it is open pushes nothing more.
	staffA := e.count(t, `SELECT count(*) FROM users u JOIN trips t ON t.tenant_id = u.tenant_id AND t.id = $2
		JOIN routes r ON r.tenant_id = t.tenant_id AND r.id = t.route_id
		WHERE u.tenant_id = $1 AND u.is_active AND u.role IN ('owner','admin','transport_manager')
		  AND (u.campus_id IS NULL OR u.campus_id = r.campus_id)`, a.id, ca.t1)
	inspPushes := `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'alert' AND user_id IS NOT NULL
		AND data->>'kind' = 'inspection_failed' AND (data->>'trip_id')::bigint = $2`
	if n := e.count(t, inspPushes, a.id, ca.t1); staffA == 0 || n != staffA {
		t.Fatalf("inspection staff pushes = %d, want %d", n, staffA)
	}
	wantCode(t, "start after failed inspection", start(ca.t1, nil), http.StatusConflict, "inspection_failed")
	wantCode(t, "tomorrow's inspection",
		e.do(t, crewPost(tok, install, crewTripPath(ca.t3, "inspection"), inspectionBody())),
		http.StatusConflict, "trip_not_today")
	wantCode(t, "bad item", e.do(t, crewPost(tok, install, crewTripPath(ca.t1, "inspection"),
		map[string]any{"items": map[string]any{"tyres": "meh"}})), http.StatusBadRequest, "validation_failed")

	// The school allows it: version-checked, once; the alert is resolved.
	overridePath := fmt.Sprintf("%s/%d/inspection-override", trips.Path, ca.t1)
	var ver int32
	e.q(t, `SELECT version FROM trips WHERE id = $1`, &ver, ca.t1)
	wantCode(t, "stale override", e.do(t, schoolCall(oa, http.MethodPost, overridePath,
		map[string]any{"version": ver - 1, "reason": "spare bus unavailable"})), http.StatusConflict, "trip_changed")
	wantCode(t, "other school overrides", e.do(t, schoolCall(e.owner(t, b), http.MethodPost, overridePath,
		map[string]any{"version": ver, "reason": "x"})), http.StatusNotFound, "not_found")
	r = e.do(t, schoolCall(oa, http.MethodPost, overridePath,
		map[string]any{"version": ver, "reason": "  brakes  checked by the mechanic "}))
	wantCode(t, "override", r, http.StatusOK, "")
	if r.body["inspection_override_reason"] != "brakes checked by the mechanic" {
		t.Fatalf("override: %s", r.raw)
	}
	if n := e.count(t, alerts+` AND status = 'resolved'`, a.id, ca.t1); n != 1 {
		t.Fatalf("resolved inspection alerts = %d, want 1", n)
	}
	wantCode(t, "second override", e.do(t, schoolCall(oa, http.MethodPost, overridePath,
		map[string]any{"version": ver + 1, "reason": "again"})), http.StatusConflict, "inspection_not_failed")

	// A new failing inspection after the override ends it and reopens the alert: the school decides again.
	wantCode(t, "fails again after the override",
		e.do(t, crewPost(tok, install, crewTripPath(ca.t1, "inspection"), inspectionBody("lights"))), http.StatusOK, "")
	wantCode(t, "start after a new failure", start(ca.t1, nil), http.StatusConflict, "inspection_failed")
	if n := e.count(t, alerts+` AND status = 'open' AND details->'failed' = '["lights"]'`, a.id, ca.t1); n != 1 {
		t.Fatalf("reopened inspection_failed alerts = %d, want 1", n)
	}
	if n := e.count(t, inspPushes, a.id, ca.t1); n != 2*staffA { // a reopen pushes again (human decision 2026-12-16)
		t.Fatalf("inspection staff pushes after the reopen = %d, want %d", n, 2*staffA)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'alert'`, b.id); n != 0 {
		t.Fatalf("B staff pushes = %d", n)
	}
	e.q(t, `SELECT version FROM trips WHERE id = $1`, &ver, ca.t1)
	wantCode(t, "override again", e.do(t, schoolCall(oa, http.MethodPost, overridePath,
		map[string]any{"version": ver, "reason": "spare lamp fitted"})), http.StatusOK, "")

	// Start, twice (a retry answers the same); tomorrow's trip can't start.
	r = start(ca.t1, nil)
	wantCode(t, "start", r, http.StatusOK, "")
	if r.body["status"] != "started" || r.body["started_by"] != "driver_app" || r.body["inspection_overridden"] != true {
		t.Fatalf("start: %s", r.raw)
	}
	wantCode(t, "start retried", start(ca.t1, nil), http.StatusOK, "")
	// Ingest's follow-up runs on the start's NOTIFY (here: by hand).
	f := ingest.NewTripFollowUp(ingest.InPlatform(e.plat), clock.System{}, slog.New(slog.DiscardHandler), nil)
	if _, err := f.Round(t.Context()); err != nil {
		t.Fatal(err)
	}
	wantCode(t, "tomorrow's start", start(ca.t3, nil), http.StatusConflict, "trip_not_today")

	// The bus is busy: a second trip needs the driver's confirmation, then ends the first (auto).
	wantCode(t, "t2 inspection", e.do(t, crewPost(tok, install, crewTripPath(ca.t2, "inspection"), inspectionBody())),
		http.StatusOK, "")
	r = start(ca.t2, map[string]any{})
	wantCode(t, "start on a busy bus", r, http.StatusConflict, "trip_running")
	if msg, _ := r.body["message"].(string); !strings.Contains(msg, "R-01") {
		t.Fatalf("trip_running names the running route: %s", r.raw)
	}
	wantCode(t, "start confirmed", start(ca.t2, map[string]any{"end_running": true}), http.StatusOK, "")
	if _, err := f.Round(t.Context()); err != nil {
		t.Fatal(err)
	}
	if st, _, by := e.tripRow(t, ca.t1); st != "completed" || by != "auto" {
		t.Fatalf("t1 after the confirmed start: %s ended_by %s", st, by)
	}

	// End, twice; the auto-ended trip can't be ended again.
	r = e.do(t, crewPost(tok, install, crewTripPath(ca.t2, "end"), nil))
	wantCode(t, "end", r, http.StatusOK, "")
	if r.body["status"] != "completed" || r.body["ended_by"] != "driver_app" {
		t.Fatalf("end: %s", r.raw)
	}
	wantCode(t, "end retried", e.do(t, crewPost(tok, install, crewTripPath(ca.t2, "end"), nil)), http.StatusOK, "")
	wantCode(t, "end of an auto-ended trip", e.do(t, crewPost(tok, install, crewTripPath(ca.t1, "end"), nil)),
		http.StatusConflict, "trip_not_started")

	// School B is untouched; its own driver starts its own trip.
	if st, _, _ := e.tripRow(t, cb.t1); st != "scheduled" {
		t.Fatalf("school B trip changed: %s", st)
	}
	wantCode(t, "B inspection", e.do(t, crewPost(tokB, install+"-b", crewTripPath(cb.t1, "inspection"), inspectionBody())),
		http.StatusOK, "")
	wantCode(t, "B start", e.do(t, crewPost(tokB, install+"-b", crewTripPath(cb.t1, "start"), nil)), http.StatusOK, "")

	// Audit: start, end and the override are recorded in the school's own log.
	if n := e.count(t, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND entity = 'trip' AND entity_id = ANY($2)
		AND action IN ('trip.started','trip.ended','trip.inspection_overridden','trip.inspected')`,
		a.id, []int64{ca.t1, ca.t2}); n < 7 {
		t.Fatalf("audit entries = %d", n)
	}

	// Ingest queues one TRIP_START/TRIP_END per unit and trip, for its own school's unit only; a second round none.
	if _, err := f.Round(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Round(t.Context()); err != nil {
		t.Fatal(err)
	}
	cmds := `SELECT count(*) FROM unit_commands WHERE unit_id = $1 AND cmd->>'type' = $2 AND cmd->'p'->>'trip' = $3::bigint::text
		AND status = 'queued' AND (cmd->>'exp')::bigint > extract(epoch FROM now())`
	for _, c := range []struct {
		unit, trip int64
		typ        string
		want       int
	}{
		{ca.unit, ca.t1, "TRIP_START", 1}, {ca.unit, ca.t1, "TRIP_END", 1},
		{ca.unit, ca.t2, "TRIP_START", 1}, {ca.unit, ca.t2, "TRIP_END", 1},
		{cb.unit, cb.t1, "TRIP_START", 1}, {cb.unit, cb.t1, "TRIP_END", 0},
		{cb.unit, ca.t1, "TRIP_START", 0},
	} {
		if n := e.count(t, cmds, c.unit, c.typ, c.trip); n != c.want {
			t.Fatalf("unit %d %s trip %d: %d commands, want %d", c.unit, c.typ, c.trip, n, c.want)
		}
	}
	var route string
	e.q(t, `SELECT cmd->'p'->>'route' FROM unit_commands WHERE unit_id = $1 AND cmd->>'type' = 'TRIP_START'
		AND cmd->'p'->>'trip' = $2::bigint::text`, &route, ca.unit, ca.t2)
	if route != fmt.Sprint(ca.r2) {
		t.Fatalf("TRIP_START route = %s, want %d", route, ca.r2)
	}
}

// TestUnitTripEventsAndRecheck: the unit's TRIP_START/TRIP_END start and end its own bus's trip at the event's time
// (another bus's or a stale id is ignored), a new start ends the bus's running trip, and the follow-up takes the
// bus's no_trip taps that the started trip's window holds — boarding and notices once — while another school's
// taps and taps before the window stay no_trip. The worker ends trips of earlier days left running.
func TestUnitTripEventsAndRecheck(t *testing.T) {
	e, a, b := newAuthEnv(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	ist := now.In(clock.IST)
	planned := ist.Add(-10 * time.Minute).Format("15:04") // window opens 40 min ago (IST day of now)
	if ist.Hour() == 0 && ist.Minute() < 45 {
		t.Skip("too close to IST midnight for a same-day window")
	}

	type side struct {
		s                  school
		bus, route, route2 int64
		t1, t2             int64
		student, early     int64
		card, card2        string
		unit               ingest.Unit
	}
	setup := func(s school, card, card2 string) side {
		t.Helper()
		x := side{s: s, card: card, card2: card2}
		campus := e.campusOf(t, s)
		e.q(t, `SELECT id FROM vehicles WHERE tenant_id = $1`, &x.bus, s.id)
		for _, rt := range []struct {
			dst  *int64
			code string
		}{{&x.route, "R-01"}, {&x.route2, "R-02"}} {
			e.q(t, `INSERT INTO routes (tenant_id, campus_id, code, name, direction, vehicle_id, planned_start)
				VALUES ($1, $2, $3, $3, 'to_school', $4, $5::time) RETURNING id`, rt.dst, s.id, campus, rt.code, x.bus,
				planned)
		}
		for _, tr := range []struct {
			dst   *int64
			route int64
		}{{&x.t1, x.route}, {&x.t2, x.route2}} {
			e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id)
				VALUES ($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date, $3) RETURNING id`, tr.dst, s.id, tr.route, x.bus)
		}
		student := func(adm, name, uid string) int64 {
			var id int64
			e.q(t, `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, to_route_id)
				VALUES ($1, $2, $3, $4, 'Grade 4', $5) RETURNING id`, &id, s.id, campus, adm, name, x.route)
			e.exec(t, `INSERT INTO rfid_cards (tenant_id, student_id, uid, issued_at) VALUES ($1, $2, $3, now() - interval '1 day')`,
				s.id, id, uid)
			g := e.guardian(t, s, randomMobile(t), true)
			e.exec(t, `INSERT INTO student_guardians (tenant_id, student_id, guardian_id, relation, is_primary)
				VALUES ($1, $2, $3, 'mother', true)`, s.id, id, g)
			return id
		}
		x.student, x.early = student("U-1", "Kabir Rao", card), student("U-2", "Isha Rao", card2)
		x.unit = ingest.Unit{UID: randomUID(t), TenantID: s.id, VehicleID: &x.bus, Status: "installed"}
		e.q(t, `INSERT INTO bus_units (uid, hw_rev, secret_hash, tenant_id, vehicle_id, status, allocated_at, installed_at)
			VALUES ($1, 'C1', 'x', $2, $3, 'installed', now() - interval '1 day', now() - interval '1 day') RETURNING id`,
			&x.unit.ID, x.unit.UID, s.id, x.bus)
		return x
	}
	A, B := setup(a, "04AA000000000A", "04AA000000000B"), setup(b, "04BB000000000A", "04BB000000000B")

	p := ingest.NewPipeline(ingest.DBPipeline{DB: ingest.InPlatform(e.plat), FilesDir: t.TempDir()}, clock.System{},
		slog.New(slog.DiscardHandler))
	send := func(u ingest.Unit, evs ...string) {
		t.Helper()
		m := ingest.Message{Unit: u, Channel: ingest.ChanTelemetry, Received: now, Payload: []byte(fmt.Sprintf(
			`{"v":1,"did":%q,"fw":"0.1.0","recs":[],"evs":[%s]}`, u.UID, strings.Join(evs, ",")))}
		if err := p.Handle(ctx, m); err != nil {
			t.Fatalf("%s: %v", u.UID, err)
		}
	}
	tap := func(seq int64, at time.Time, uid string) string {
		return fmt.Sprintf(`{"s":%d,"t":%d,"k":"TAP","la":23.01,"lo":72.5,"d":{"uid":%q,"r":"N"}}`, seq, at.Unix(), uid)
	}
	tripEv := func(seq int64, kind string, at time.Time, trip int64) string {
		return fmt.Sprintf(`{"s":%d,"t":%d,"k":%q,"d":{"trip":%d,"by":"btn"}}`, seq, at.Unix(), kind, trip)
	}
	result := func(u ingest.Unit, seq int64) string {
		t.Helper()
		var r string
		e.q(t, `SELECT coalesce(result, '') FROM unit_events WHERE tenant_id = $1 AND source_key = $2`, &r, u.TenantID,
			fmt.Sprintf("%s:%d", u.UID, seq))
		return r
	}
	boardings := func(s side, student int64) int {
		return e.count(t, `SELECT count(*) FROM boardings WHERE tenant_id = $1 AND student_id = $2 AND trip_id = $3`,
			s.s.id, student, s.t1)
	}

	// Taps with no trip: one 20 min ago (inside the window to come), one 50 min ago (before it). B the same.
	for _, x := range []side{A, B} {
		send(x.unit, tap(1, now.Add(-50*time.Minute), x.card2), tap(2, now.Add(-20*time.Minute), x.card))
		if result(x.unit, 1) != "no_trip" || result(x.unit, 2) != "no_trip" {
			t.Fatalf("taps before any trip: %s %s", result(x.unit, 1), result(x.unit, 2))
		}
	}

	// The photo of A's tap 2 is filed now (its TAP is the school's), with no boarding to attach to yet.
	photo := append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, make([]byte, 200)...)
	if err := p.Handle(ctx, ingest.Message{Unit: A.unit, Channel: ingest.ChanPhoto, PhotoSeq: 2, Payload: photo,
		Received: now}); err != nil {
		t.Fatal(err)
	}

	// A's unit: another school's trip id and a trip of its own bus that doesn't exist → ignored; then its own trip.
	send(A.unit, tripEv(3, "TRIP_START", now.Add(-6*time.Minute), B.t1), tripEv(4, "TRIP_START", now.Add(-6*time.Minute), A.t1+1_000_000),
		tripEv(5, "TRIP_START", now.Add(-5*time.Minute), A.t1))
	if result(A.unit, 3) != "ignored" || result(A.unit, 4) != "ignored" || result(A.unit, 5) != "trip_start" {
		t.Fatalf("unit TRIP_START results: %s %s %s", result(A.unit, 3), result(A.unit, 4), result(A.unit, 5))
	}
	if st, by, _ := e.tripRow(t, A.t1); st != "started" || by != "unit" {
		t.Fatalf("A t1: %s by %s", st, by)
	}
	if st, _, _ := e.tripRow(t, B.t1); st != "scheduled" {
		t.Fatalf("B's trip moved by A's unit: %s", st)
	}
	var startedAt time.Time
	e.q(t, `SELECT started_at FROM trips WHERE id = $1`, &startedAt, A.t1)
	if !startedAt.Equal(now.Add(-5 * time.Minute)) {
		t.Fatalf("started_at = %v, want the event's time", startedAt)
	}

	// The follow-up takes A's tap from 20 min ago (in the window), not the one from 50 min ago, nor B's.
	f := ingest.NewTripFollowUp(ingest.InPlatform(e.plat), clock.System{}, slog.New(slog.DiscardHandler), nil)
	if _, err := f.Round(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Round(ctx); err != nil { // a second round changes nothing
		t.Fatal(err)
	}
	if result(A.unit, 2) != "board" || boardings(A, A.student) != 1 {
		t.Fatalf("A's tap in the window: %s, %d boardings", result(A.unit, 2), boardings(A, A.student))
	}
	if n := e.count(t, `SELECT count(*) FROM boardings WHERE tenant_id = $1 AND student_id = $2
		AND photo_file_id IS NOT NULL`, a.id, A.student); n != 1 {
		t.Fatalf("re-checked boarding without its photo (%d)", n)
	}
	if result(A.unit, 1) != "no_trip" || boardings(A, A.early) != 0 {
		t.Fatalf("A's tap before the window: %s", result(A.unit, 1))
	}
	if result(B.unit, 2) != "no_trip" || e.count(t, `SELECT count(*) FROM boardings WHERE tenant_id = $1`, b.id) != 0 {
		t.Fatalf("B's taps taken by A's trip: %s", result(B.unit, 2))
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'boarded'
		AND (data->>'student_id')::bigint = $2`, a.id, A.student); n != 1 {
		t.Fatalf("boarded notices = %d, want 1", n)
	}
	if n := e.count(t, `SELECT count(*) FROM unit_commands WHERE unit_id = $1`, A.unit.ID); n != 0 {
		t.Fatalf("a unit-started trip queued %d commands", n)
	}

	// A start of the bus's second trip ends the first at its time (auto); TRIP_END ends the second; a repeat and an
	// end before the start are ignored.
	send(A.unit, tripEv(6, "TRIP_START", now.Add(-2*time.Minute), A.t2))
	if st, _, by := e.tripRow(t, A.t1); st != "completed" || by != "auto" {
		t.Fatalf("t1 after t2's start: %s by %s", st, by)
	}
	send(A.unit, tripEv(7, "TRIP_END", now.Add(-3*time.Minute), A.t2), tripEv(8, "TRIP_END", now.Add(-time.Minute), A.t2),
		tripEv(9, "TRIP_END", now, A.t2))
	if result(A.unit, 7) != "ignored" || result(A.unit, 8) != "trip_end" || result(A.unit, 9) != "ignored" {
		t.Fatalf("TRIP_END results: %s %s %s", result(A.unit, 7), result(A.unit, 8), result(A.unit, 9))
	}
	if st, _, by := e.tripRow(t, A.t2); st != "completed" || by != "unit" {
		t.Fatalf("t2: %s by %s", st, by)
	}

	// Worker: B's trip started yesterday and left running ends at its last moving fix on the trip; A's today's
	// trips are not touched.
	var stale int64
	e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, status, started_at, started_by)
		VALUES ($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date - 1, $3, 'started', now() - interval '20 hours', 'unit')
		RETURNING id`, &stale, b.id, B.route, B.bus)
	e.exec(t, `SELECT ensure_position_partitions(1)`)
	e.exec(t, `INSERT INTO positions (tenant_id, unit_id, vehicle_id, trip_id, seq, at, lat, lon, speed_kmh) VALUES
		($1, $2, $3, $4, 1, now() - interval '19 hours', 23.0, 72.5, 30),
		($1, $2, $3, $4, 2, now() - interval '18 hours', 23.1, 72.5, 0)`, b.id, B.unit.ID, B.bus, stale)
	w := worker.TripPlanner{DB: e.plat, Log: slog.New(slog.DiscardHandler), Clock: clock.System{}}
	if _, err := w.EndStale(ctx, time.Now()); err != nil {
		t.Fatal(err)
	}
	var endedAgo int
	e.q(t, `SELECT round(extract(epoch FROM now() - ended_at) / 3600)::int FROM trips WHERE id = $1 AND status = 'completed'
		AND ended_by = 'auto'`, &endedAgo, stale)
	if endedAgo != 19 {
		t.Fatalf("stale trip ended %d h ago, want 19 (last moving fix)", endedAgo)
	}
}
