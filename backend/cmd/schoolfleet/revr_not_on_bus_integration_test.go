//go:build integration

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/ingest"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/notonbus"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/alerts"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
	baseconfig "github.com/Shubhamf0073/previa-school-fleet/backend/platform/config"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db/platformdb"
)

// TestRevRNotOnBusTwoSchools exercises M8R.14 ("not on the bus", V22) across two schools sharing UHF EPCs:
//   - To-school judgment: boarded on Bus 1, absent in absences, and no_trip unit DOOR/SCAN on Bus 2 are excluded;
//     cross-tenant reads on School B never count; only the missing student enters trip_not_boarded and triggers 1
//     high not_on_bus alert with campus staff pushes (0 parent pushes, 0 crew pushes). Silent and overnight
//     stale-ended trips raise 0 alerts.
//   - From-school judgment: pre-trip camp scan attaches via TripFollowUp; morning to_school boarding does not
//     count as found for afternoon from_school; 3 departure scans (camp, camp, dep) and < 3 camp/dep + post-dep
//     moving scan fallback both trigger not_on_bus.
//   - Clearance: empty-bus scan (why=empty) and cross-school reads do not clear; a later unit DOOR/SCAN on Bus 2
//     and a crew manual mark (POST /api/crew/trips/{id}/boardings) on Bus 2 both clear trip_not_boarded, move
//     the student to alerts.details.cleared, and auto-resolve the alert ("Read on another bus").
//   - API & isolation: GET /api/school/trips/{id}/scans and GET /api/school/alerts?kind=not_on_bus; School B gets
//     404 on School A's trip scans and sees none of School A's alerts.
func TestRevRNotOnBusTwoSchools(t *testing.T) {
	platURL := os.Getenv("TEST_PLATFORM_URL")
	e, a, b := newAuthEnv(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	t0 := now.Add(-20 * time.Minute)
	cards := []string{
		"E2801160600002084A1B2E01",
		"E2801160600002084A1B2E02",
		"E2801160600002084A1B2E03",
		"E2801160600002084A1B2E04",
	}

	oa, ob := e.owner(t, a), e.owner(t, b)
	campusA := e.campusOf(t, a)
	campusB := e.campusOf(t, b)
	var campusA2 int64
	e.q(t, `INSERT INTO campuses (tenant_id, code, name, lat, lon) VALUES ($1, 'WEST', 'West', 23.02, 72.52)
		RETURNING id`, &campusA2, a.id)

	tm1P := e.staffSession(t, a, "transport_manager", &campusA)
	tm2P := e.staffSession(t, a, "transport_manager", &campusA2)
	var tmA, tmA2 int64
	e.q(t, `SELECT id FROM users WHERE tenant_id = $1 AND campus_id = $2 AND role = 'transport_manager'`,
		&tmA, a.id, campusA)
	e.q(t, `SELECT id FROM users WHERE tenant_id = $1 AND campus_id = $2 AND role = 'transport_manager'`,
		&tmA2, a.id, campusA2)

	// School A buses, units, crew, routes, students (bus2A & r2FromA sit on campusA2 to exercise cross-campus masking).
	bus1A := e.vehicle(t, oa, campusA, "GJ01NB0001")
	bus2A := e.vehicle(t, oa, campusA2, "GJ01NB0002")
	bus3A := e.vehicle(t, oa, campusA, "GJ01NB0003")
	e.exec(t, `UPDATE vehicles SET label = 'Bus-2A' WHERE tenant_id = $1 AND id = $2`, a.id, bus2A)

	att1A := e.crewWithUser(t, a, "attendant", &campusA)
	drv1A := e.crewWithUser(t, a, "driver", &campusA)
	var att1UserA, drv1UserA int64
	e.q(t, `SELECT user_id FROM crew WHERE tenant_id = $1 AND id = $2`, &att1UserA, a.id, att1A)
	e.q(t, `SELECT user_id FROM crew WHERE tenant_id = $1 AND id = $2`, &drv1UserA, a.id, drv1A)
	drv2A := e.crewRecord(t, a, a.driverID, "driver")

	mkUnit := func(s school, bus int64) ingest.Unit {
		t.Helper()
		u := ingest.Unit{UID: randomUID(t), TenantID: s.id, VehicleID: &bus, Status: "installed"}
		e.q(t, `INSERT INTO bus_units (uid, hw_rev, secret_hash, tenant_id, vehicle_id, status, allocated_at, installed_at)
			VALUES ($1, 'R', 'x', $2, $3, 'installed', now() - interval '2 hours', now() - interval '2 hours')
			RETURNING id`, &u.ID, u.UID, s.id, bus)
		return u
	}
	u1A := mkUnit(a, bus1A)
	u2A := mkUnit(a, bus2A)
	u3A := mkUnit(a, bus3A)

	mkRoute := func(p portal, s school, campus, bus int64, code, dir string, planned time.Time) int64 {
		t.Helper()
		r, _ := e.routeOnBus(t, p, campus, bus, code, dir)
		e.exec(t, `UPDATE routes SET planned_start = (($1::timestamptz) AT TIME ZONE 'Asia/Kolkata')::time
			WHERE tenant_id = $2 AND id = $3`, planned, s.id, r)
		return r
	}
	r1ToA := mkRoute(oa, a, campusA, bus1A, "R1-TO", "to_school", t0)
	r1FromA := mkRoute(oa, a, campusA, bus1A, "R1-FR", "from_school", t0.Add(5*time.Minute))
	r2FromA := mkRoute(oa, a, campusA2, bus2A, "R2-FR", "from_school", t0.Add(6*time.Minute))
	rSilentA := mkRoute(oa, a, campusA, bus3A, "R3-SL", "to_school", t0)
	rStaleA := mkRoute(oa, a, campusA, bus3A, "R3-ST", "to_school", t0)
	rPartialA := mkRoute(oa, a, campusA, bus3A, "R3-PT", "to_school", t0)

	mkStudent := func(s school, campus int64, adm, name, card string, toRoute, fromRoute *int64) int64 {
		t.Helper()
		var id int64
		e.q(t, `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, to_route_id, from_route_id)
			VALUES ($1, $2, $3, $4, 'Grade 5', $5, $6) RETURNING id`,
			&id, s.id, campus, adm, name, toRoute, fromRoute)
		e.exec(t, `INSERT INTO rfid_cards (tenant_id, student_id, uid, issued_at)
			VALUES ($1, $2, $3, now() - interval '1 day')`, s.id, id, card)
		g := e.guardian(t, s, randomMobile(t), true)
		e.exec(t, `INSERT INTO student_guardians (tenant_id, student_id, guardian_id, relation, is_primary)
			VALUES ($1, $2, $3, 'mother', true)`, s.id, id, g)
		return id
	}
	// S1..S4 on R1-TO; S1 & S2 also on R1-FR.
	s1 := mkStudent(a, campusA, "NB-1", "Aarav One", cards[0], &r1ToA, &r1FromA)
	s2 := mkStudent(a, campusA, "NB-2", "Diya Two", cards[1], &r1ToA, &r1FromA)
	_ = mkStudent(a, campusA, "NB-3", "Kabir Three", cards[2], &r1ToA, nil)
	s4 := mkStudent(a, campusA, "NB-4", "Meera Four", cards[3], &r1ToA, nil)
	_ = mkStudent(a, campusA, "NB-5", "Silent Rider", "E2801160600002084A1B2E91", &rSilentA, nil)
	_ = mkStudent(a, campusA, "NB-6", "Stale Rider", "E2801160600002084A1B2E92", &rStaleA, nil)
	_ = mkStudent(a, campusA, "NB-7", "Partial Rider", "E2801160600002084A1B2E93", &rPartialA, nil)

	// S2 declared absent for to_school today.
	e.exec(t, `INSERT INTO absences (tenant_id, student_id, on_date, direction)
		VALUES ($1, $2, ($3::timestamptz AT TIME ZONE 'Asia/Kolkata')::date, 'to_school')`, a.id, s2, t0)

	// Trips for School A: morning to_school (started), silent to_school (completed, 0 scans/boardings),
	// overnight stale-ended to_school (service_date yesterday IST, ended_at today IST, with scan evidence).
	var t1ToA, tSilentA, tStaleA int64
	e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, driver_crew_id, attendant_crew_id,
		status, started_at, started_by)
		VALUES ($1, $2, ($4::timestamptz AT TIME ZONE 'Asia/Kolkata')::date, $3, $5, $6, 'started', $4, 'admin')
		RETURNING id`, &t1ToA, a.id, r1ToA, bus1A, t0.Add(-5*time.Minute), drv1A, att1A)
	e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, status, started_at, started_by,
		ended_at, ended_by)
		VALUES ($1, $2, ($4::timestamptz AT TIME ZONE 'Asia/Kolkata')::date, $3, 'completed', $4, 'admin', $5, 'admin')
		RETURNING id`, &tSilentA, a.id, rSilentA, bus3A, t0.Add(-5*time.Minute), t0.Add(120*time.Second))
	e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, status, started_at, started_by,
		ended_at, ended_by)
		VALUES ($1, $2, ($4::timestamptz AT TIME ZONE 'Asia/Kolkata')::date - 1, $3, 'completed', $4, 'admin', $5, 'admin')
		RETURNING id`, &tStaleA, a.id, rStaleA, bus3A, now.Add(-15*time.Minute), now.Add(-1*time.Minute))
	var staleEvID, partialEvID int64
	e.q(t, `INSERT INTO unit_events (tenant_id, unit_id, vehicle_id, trip_id, seq, at, received_at, kind, result, source_key)
		VALUES ($1, $2, $3, $4, 1, $5, $5, 'SCAN', 'scan', $6) RETURNING id`,
		&staleEvID, a.id, u3A.ID, bus3A, tStaleA, now.Add(-2*time.Minute), fmt.Sprintf("stale:%d:1", u3A.ID))
	e.exec(t, `INSERT INTO trip_scan_lists (tenant_id, trip_id, kind, event_id, at, known, student_ids, unknown_cards)
		VALUES ($1, $2, 'arrived', $3, $4, true, '{}', 0)`, a.id, tStaleA, staleEvID, now.Add(-2*time.Minute))

	// SEV-1.2b: completed to_school trip with 0 boardings and only an unknown-pv empty partial scan (known=false, {}).
	var tPartialA int64
	e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, status, started_at, started_by,
		ended_at, ended_by)
		VALUES ($1, $2, ($4::timestamptz AT TIME ZONE 'Asia/Kolkata')::date, $3, 'completed', $4, 'admin', $5, 'admin')
		RETURNING id`, &tPartialA, a.id, rPartialA, bus3A, t0.Add(-5*time.Minute), t0.Add(120*time.Second))
	e.q(t, `INSERT INTO unit_events (tenant_id, unit_id, vehicle_id, trip_id, seq, at, received_at, kind, result, source_key)
		VALUES ($1, $2, $3, $4, 2, $5, $5, 'SCAN', 'scan', $6) RETURNING id`,
		&partialEvID, a.id, u3A.ID, bus3A, tPartialA, t0.Add(90*time.Second), fmt.Sprintf("partial:%d:1", u3A.ID))
	e.exec(t, `INSERT INTO trip_scan_lists (tenant_id, trip_id, kind, event_id, at, known, student_ids, unknown_cards)
		VALUES ($1, $2, 'arrived', $3, $4, false, '{}', 0)`, a.id, tPartialA, partialEvID, t0.Add(90*time.Second))

	// School B setup: shared card[3] boards on School B's Bus 1; plus from_school routes for <3 camp/dep fallback
	// (bus1B) and 3x camp without dep (bus2B, SEV-1.2a).
	bus1B := e.vehicle(t, ob, campusB, "GJ01NB0101")
	bus2B := e.vehicle(t, ob, campusB, "GJ01NB0102")
	u1B := mkUnit(b, bus1B)
	u2B := mkUnit(b, bus2B)
	r1ToB := mkRoute(ob, b, campusB, bus1B, "B1-TO", "to_school", t0)
	r1FromB := mkRoute(ob, b, campusB, bus1B, "B1-FR", "from_school", t0.Add(5*time.Minute))
	r2FromB := mkRoute(ob, b, campusB, bus2B, "B2-FR", "from_school", t0.Add(6*time.Minute))
	_ = mkStudent(b, campusB, "BNB-1", "B-Boarded", cards[3], &r1ToB, &r1FromB)
	_ = mkStudent(b, campusB, "BNB-2", "B-Missing", cards[0], nil, &r1FromB)
	_ = mkStudent(b, campusB, "BNB-3", "B-CampWait", cards[1], nil, &r2FromB)
	var t1ToB int64
	e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, status, started_at, started_by)
		VALUES ($1, $2, ($4::timestamptz AT TIME ZONE 'Asia/Kolkata')::date, $3, 'started', $4, 'admin')
		RETURNING id`, &t1ToB, b.id, r1ToB, bus1B, t0.Add(-5*time.Minute))

	plat, err := platformdb.Open(ctx, baseconfig.Secret(platURL), db.Options{Name: "test-revr-not-on-bus", MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(plat.Close)
	store := ingest.DBPipeline{DB: func(ctx2 context.Context, fn func(pgx.Tx) error) error {
		return platformdb.InPlatform(ctx2, plat, fn)
	}, FilesDir: t.TempDir()}
	p := ingest.NewPipeline(store, clock.System{}, slog.New(slog.DiscardHandler))
	row := func(sql string, args []any, dst ...any) {
		t.Helper()
		if err := e.plat(ctx, func(tx pgx.Tx) error { return tx.QueryRow(ctx, sql, args...).Scan(dst...) }); err != nil {
			t.Fatalf("query %q: %v", sql, err)
		}
	}
	handle := func(u ingest.Unit, evs ...string) {
		t.Helper()
		body := fmt.Sprintf(`{"v":1,"did":%q,"fw":"0.2.0","recs":[],"evs":[%s]}`, u.UID, strings.Join(evs, ","))
		if err := p.Handle(ctx, ingest.Message{Unit: u, Channel: ingest.ChanTelemetry, Payload: []byte(body),
			Received: now}); err != nil {
			t.Fatalf("%s: %v", u.UID, err)
		}
	}
	ev := func(seq int64, dt int, k, d string) string {
		return fmt.Sprintf(`{"s":%d,"t":%d,"k":%q,"d":%s}`, seq, t0.Add(time.Duration(dt)*time.Second).Unix(), k, d)
	}
	list := func(c ...string) string {
		if len(c) == 0 {
			return `[]`
		}
		return `["` + strings.Join(c, `","`) + `"]`
	}

	// ─── 1. To-school judgment ──────────────────────────────────────────────────
	// School A Bus 1: S1 boards. School A Bus 2 (no_trip): S3 read by unit DOOR & SCAN.
	// School B Bus 1: card[3] (same EPC as School A's S4) boards on School B.
	handle(u1A,
		ev(1, 0, "STOPPED", `{}`),
		ev(2, 5, "DOOR", fmt.Sprintf(`{"uid":%q,"r":"I"}`, cards[0])),
		ev(3, 30, "MOVING", `{}`),
		ev(4, 60, "SCAN", fmt.Sprintf(`{"id":1,"why":"stop","in":%s,"n":1}`, list(cards[0]))),
	)
	handle(u2A,
		ev(1, 55, "DOOR", fmt.Sprintf(`{"uid":%q,"r":"I"}`, cards[2])),
		ev(2, 65, "SCAN", fmt.Sprintf(`{"id":1,"why":"stop","in":%s,"n":1}`, list(cards[2]))),
	)
	handle(u1B,
		ev(1, 0, "STOPPED", `{}`),
		ev(2, 5, "DOOR", fmt.Sprintf(`{"uid":%q,"r":"I"}`, cards[3])),
		ev(3, 30, "MOVING", `{}`),
		ev(4, 60, "SCAN", fmt.Sprintf(`{"id":1,"why":"stop","in":%s,"n":1}`, list(cards[3]))),
	)

	// Complete School A's to_school trip on the same IST day.
	e.exec(t, `UPDATE trips SET status = 'completed', ended_at = $1, ended_by = 'admin' WHERE tenant_id = $2 AND id = $3`,
		t0.Add(120*time.Second), a.id, t1ToA)
	e.exec(t, `UPDATE trips SET status = 'completed', ended_at = $1, ended_by = 'admin' WHERE tenant_id = $2 AND id = $3`,
		t0.Add(120*time.Second), b.id, t1ToB)

	f := ingest.NewTripFollowUp(ingest.InPlatform(e.plat), clock.System{}, slog.New(slog.DiscardHandler), nil)
	fr, err := f.Round(ctx)
	if err != nil {
		t.Fatalf("follow-up round: %v", err)
	}
	if fr.NotOnBus != 1 {
		t.Fatalf("follow-up NotOnBus = %d, want 1 (only School A t1ToA)", fr.NotOnBus)
	}
	if fr2, err := f.Round(ctx); err != nil || fr2.NotOnBus != 0 {
		t.Fatalf("second follow-up round = %+v, %v; want 0 new alerts", fr2, err)
	}

	// Only S4 is in trip_not_boarded for t1ToA.
	var nbStudent int64
	if n := e.count(t, `SELECT count(*) FROM trip_not_boarded WHERE tenant_id = $1 AND trip_id = $2`, a.id, t1ToA); n != 1 {
		t.Fatalf("t1ToA trip_not_boarded count = %d, want 1", n)
	}
	e.q(t, `SELECT student_id FROM trip_not_boarded WHERE tenant_id = $1 AND trip_id = $2`, &nbStudent, a.id, t1ToA)
	if nbStudent != s4 {
		t.Fatalf("t1ToA trip_not_boarded student = %d, want S4 (%d)", nbStudent, s4)
	}
	if n := e.count(t, `SELECT count(*) FROM trip_not_boarded WHERE tenant_id = $1 AND trip_id IN ($2, $3, $4)`,
		a.id, tSilentA, tStaleA, tPartialA); n != 0 {
		t.Fatalf("silent/stale/partial trips wrote %d trip_not_boarded rows", n)
	}
	// SEV-1.1 & SEV-1.2b: judged trips (both missing-rider t1ToA and clean t1ToB) stamp not_on_bus_judged_at;
	// unknown-pv empty partial trip tPartialA does not.
	var judgedToA, judgedToB, judgedPartialA *time.Time
	e.q(t, `SELECT not_on_bus_judged_at FROM trips WHERE tenant_id = $1 AND id = $2`, &judgedToA, a.id, t1ToA)
	e.q(t, `SELECT not_on_bus_judged_at FROM trips WHERE tenant_id = $1 AND id = $2`, &judgedToB, b.id, t1ToB)
	e.q(t, `SELECT not_on_bus_judged_at FROM trips WHERE tenant_id = $1 AND id = $2`, &judgedPartialA, a.id, tPartialA)
	if judgedToA == nil || judgedToB == nil {
		t.Fatalf("not_on_bus_judged_at not stamped: t1ToA=%v t1ToB=%v", judgedToA, judgedToB)
	}
	if judgedPartialA != nil {
		t.Fatalf("partial unknown-pv trip tPartialA stamped not_on_bus_judged_at=%v", judgedPartialA)
	}

	// Exactly 1 high not_on_bus alert for School A, campus staff pushed, 0 parent/crew pushes, 0 alerts for School B.
	if n := e.count(t, `SELECT count(*) FROM alerts WHERE tenant_id = $1 AND kind = 'not_on_bus'`, a.id); n != 1 {
		t.Fatalf("School A not_on_bus alerts = %d, want 1", n)
	}
	if n := e.count(t, `SELECT count(*) FROM alerts WHERE tenant_id = $1 AND kind = 'not_on_bus'`, b.id); n != 0 {
		t.Fatalf("School B not_on_bus alerts = %d, want 0", n)
	}
	var alertToID, alertStudentID int64
	var sev, status string
	var detailsRaw []byte
	row(`SELECT id, severity, status, student_id, details FROM alerts
		WHERE tenant_id = $1 AND trip_id = $2 AND kind = 'not_on_bus'`,
		[]any{a.id, t1ToA}, &alertToID, &sev, &status, &alertStudentID, &detailsRaw)
	if sev != "high" || status != "open" || alertStudentID != s4 {
		t.Fatalf("alert: sev=%s status=%s student=%d, want high/open/%d", sev, status, alertStudentID, s4)
	}
	var det notonbus.Details
	if err := json.Unmarshal(detailsRaw, &det); err != nil {
		t.Fatal(err)
	}
	if det.Direction != "to_school" || len(det.StudentIDs) != 1 || det.StudentIDs[0] != s4 || len(det.Cleared) != 0 {
		t.Fatalf("alert details = %+v", det)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'alert'
		AND data->>'kind' = 'not_on_bus' AND user_id = $2`, a.id, tmA); n != 1 {
		t.Fatalf("campus 1 TM push = %d, want 1", n)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'alert'
		AND data->>'kind' = 'not_on_bus' AND user_id = $2`, a.id, tmA2); n != 0 {
		t.Fatalf("campus 2 TM push = %d, want 0", n)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'alert'
		AND data->>'kind' = 'not_on_bus' AND guardian_id IS NOT NULL`, a.id); n != 0 {
		t.Fatalf("parent pushes = %d, want 0", n)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'alert'
		AND data->>'kind' = 'not_on_bus' AND user_id IN ($2, $3)`, a.id, att1UserA, drv1UserA); n != 0 {
		t.Fatalf("crew pushes = %d, want 0", n)
	}

	// ─── 2. From-school judgment ────────────────────────────────────────────────
	// Pre-trip camp scan before t1FromA starts -> attached by TripFollowUp.Round; then camp + dep.
	// S1 boarded in the morning (to_school) and is NOT found in afternoon from_school -> marked not_on_bus.
	handle(u1A, ev(5, 280, "SCAN", fmt.Sprintf(`{"id":2,"why":"camp","in":%s,"n":1}`, list(cards[1]))))
	var t1FromA int64
	e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, driver_crew_id, attendant_crew_id,
		status, started_at, started_by)
		VALUES ($1, $2, ($4::timestamptz AT TIME ZONE 'Asia/Kolkata')::date, $3, $5, $6, 'started', $4, 'admin')
		RETURNING id`, &t1FromA, a.id, r1FromA, bus1A, t0.Add(300*time.Second), drv1A, att1A)

	fr, err = f.Round(ctx)
	if err != nil || fr.Campus < 1 {
		t.Fatalf("attach camp scan: %+v, %v", fr, err)
	}
	if n := e.count(t, `SELECT count(*) FROM alerts WHERE tenant_id = $1 AND trip_id = $2 AND kind = 'not_on_bus'`,
		a.id, t1FromA); n != 0 {
		t.Fatal("from_school judged after only 1 camp scan")
	}

	// 2nd camp + dep (3 departure scans total) -> immediate judgment while t1FromA is still started.
	handle(u1A,
		ev(6, 330, "SCAN", `{"id":3,"why":"camp","pv":2,"in":[],"n":1}`),
		ev(7, 350, "MOVING", `{}`),
		ev(8, 360, "SCAN", `{"id":4,"why":"dep","pv":3,"in":[],"n":1}`),
	)
	if n := e.count(t, `SELECT count(*) FROM trip_not_boarded WHERE tenant_id = $1 AND trip_id = $2`,
		a.id, t1FromA); n != 1 {
		t.Fatalf("t1FromA trip_not_boarded count = %d, want 1", n)
	}
	e.q(t, `SELECT student_id FROM trip_not_boarded WHERE tenant_id = $1 AND trip_id = $2`, &nbStudent, a.id, t1FromA)
	if nbStudent != s1 {
		t.Fatalf("t1FromA trip_not_boarded student = %d, want S1 (%d) despite morning boarding", nbStudent, s1)
	}
	if n := e.count(t, `SELECT count(*) FROM alerts WHERE tenant_id = $1 AND trip_id = $2 AND kind = 'not_on_bus'
		AND severity = 'high' AND status = 'open' AND student_id = $3`, a.id, t1FromA, s1); n != 1 {
		t.Fatalf("t1FromA not_on_bus alert missing (n=%d)", n)
	}

	// School B from_school: < 3 departure scans (camp + dep only), then post-dep moving cabin scan triggers fallback.
	var t1FromB int64
	e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, status, started_at, started_by)
		VALUES ($1, $2, ($4::timestamptz AT TIME ZONE 'Asia/Kolkata')::date, $3, 'started', $4, 'admin')
		RETURNING id`, &t1FromB, b.id, r1FromB, bus1B, t0.Add(300*time.Second))
	handle(u1B,
		ev(5, 310, "SCAN", fmt.Sprintf(`{"id":2,"why":"camp","in":%s,"n":1}`, list(cards[3]))),
		ev(6, 340, "MOVING", `{}`),
		ev(7, 360, "SCAN", `{"id":3,"why":"dep","pv":2,"in":[],"n":1}`),
	)
	if n := e.count(t, `SELECT count(*) FROM alerts WHERE tenant_id = $1 AND trip_id = $2 AND kind = 'not_on_bus'`,
		b.id, t1FromB); n != 0 {
		t.Fatal("School B judged after only 2 camp/dep scans without post-dep moving scan")
	}
	handle(u1B, ev(8, 390, "SCAN", `{"id":4,"why":"stop","pv":3,"in":[],"n":1}`))
	if n := e.count(t, `SELECT count(*) FROM alerts WHERE tenant_id = $1 AND trip_id = $2 AND kind = 'not_on_bus'
		AND severity = 'high' AND status = 'open'`, b.id, t1FromB); n != 1 {
		t.Fatalf("School B post-dep moving scan fallback did not raise not_on_bus (n=%d)", n)
	}

	// SEV-1.2a: 3x camp scans without dep (e.g. campus cranking reboots) must NOT judge until dep arrives.
	var t2FromB int64
	e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, status, started_at, started_by)
		VALUES ($1, $2, ($4::timestamptz AT TIME ZONE 'Asia/Kolkata')::date, $3, 'started', $4, 'admin')
		RETURNING id`, &t2FromB, b.id, r2FromB, bus2B, t0.Add(300*time.Second))
	handle(u2B,
		ev(1, 310, "SCAN", `{"id":1,"why":"camp","in":[],"n":0}`),
		ev(2, 330, "SCAN", `{"id":2,"why":"camp","pv":1,"in":[],"n":0}`),
		ev(3, 350, "SCAN", `{"id":3,"why":"camp","pv":2,"in":[],"n":0}`),
	)
	if _, err := f.Round(ctx); err != nil {
		t.Fatalf("follow-up after 3x camp: %v", err)
	}
	var judged2FromB *time.Time
	e.q(t, `SELECT not_on_bus_judged_at FROM trips WHERE tenant_id = $1 AND id = $2`, &judged2FromB, b.id, t2FromB)
	if judged2FromB != nil || e.count(t, `SELECT count(*) FROM alerts WHERE tenant_id = $1 AND trip_id = $2
		AND kind = 'not_on_bus'`, b.id, t2FromB) != 0 {
		t.Fatalf("3x camp without dep judged prematurely (judged_at=%v)", judged2FromB)
	}
	handle(u2B,
		ev(4, 365, "MOVING", `{}`),
		ev(5, 380, "SCAN", `{"id":4,"why":"dep","pv":3,"in":[],"n":0}`),
	)
	e.q(t, `SELECT not_on_bus_judged_at FROM trips WHERE tenant_id = $1 AND id = $2`, &judged2FromB, b.id, t2FromB)
	if judged2FromB == nil || e.count(t, `SELECT count(*) FROM alerts WHERE tenant_id = $1 AND trip_id = $2
		AND kind = 'not_on_bus' AND severity = 'high' AND status = 'open'`, b.id, t2FromB) != 1 {
		t.Fatalf("t2FromB not judged once dep arrived (judged_at=%v)", judged2FromB)
	}

	// ─── 3. Empty-bus / cross-school non-clearance + Portal isolation before clearance ───
	// Empty-bus scan on Bus 2 finding S4 raises left_on_bus only, does NOT clear t1ToA not_on_bus.
	handle(u2A, ev(3, 420, "SCAN", fmt.Sprintf(`{"id":2,"why":"empty","in":%s,"n":1}`, list(cards[3]))))
	if n := e.count(t, `SELECT count(*) FROM alerts WHERE tenant_id = $1 AND kind = 'left_on_bus'`, a.id); n != 1 {
		t.Fatalf("School A left_on_bus after empty scan = %d, want 1", n)
	}
	// School B reading card[3] does NOT clear School A's trip_not_boarded.
	handle(u1B,
		ev(9, 440, "DOOR", fmt.Sprintf(`{"uid":%q,"r":"I"}`, cards[3])),
		ev(10, 450, "SCAN", fmt.Sprintf(`{"id":5,"why":"stop","pv":4,"in":%s,"n":1}`, list(cards[3]))),
	)
	if n := e.count(t, `SELECT count(*) FROM trip_not_boarded WHERE tenant_id = $1 AND trip_id = $2
		AND cleared_at IS NULL`, a.id, t1ToA); n != 1 {
		t.Fatal("empty-bus or School B read cleared School A's trip_not_boarded")
	}

	// Portal reads before clearance + cross-school 404 isolation.
	r := e.do(t, schoolCall(oa, http.MethodGet, tripPath(t1ToA)+"/scans", nil))
	wantCode(t, "A scans before clear", r, http.StatusOK, "")
	nbItems, _ := r.body["not_boarded"].([]any)
	if len(nbItems) != 1 {
		t.Fatalf("A not_boarded before clear = %s", r.raw)
	}
	nb0 := nbItems[0].(map[string]any)
	if int64(nb0["student_id"].(float64)) != s4 || nb0["cleared_at"] != nil || nb0["cleared_bus_label"] != nil {
		t.Fatalf("A not_boarded[0] before clear = %v", nb0)
	}
	wantCode(t, "B reads A's trip scans", e.do(t, schoolCall(ob, http.MethodGet, tripPath(t1ToA)+"/scans", nil)),
		http.StatusNotFound, "not_found")
	// Intra-school Campus 2 (tmA2) 404 isolation & empty not_on_bus inbox.
	wantCode(t, "tmA2 reads Campus 1 trip scans",
		e.do(t, schoolCall(tm2P, http.MethodGet, tripPath(t1ToA)+"/scans", nil)), http.StatusNotFound, "not_found")
	wantCode(t, "tmA2 acks Campus 1 alert",
		e.do(t, schoolCall(tm2P, http.MethodPost, strings.Replace(alerts.PathAck, "{id}", fmt.Sprint(alertToID), 1), nil)),
		http.StatusNotFound, "not_found")
	r = e.do(t, schoolCall(tm2P, http.MethodGet, alerts.PathList+"?kind=not_on_bus", nil))
	wantCode(t, "tmA2 not_on_bus inbox", r, http.StatusOK, "")
	if items, _ := r.body["items"].([]any); len(items) != 0 {
		t.Fatalf("tmA2 not_on_bus alerts = %s, want 0", r.raw)
	}
	r = e.do(t, schoolCall(ob, http.MethodGet, alerts.PathList+"?kind=not_on_bus", nil))
	wantCode(t, "B alerts", r, http.StatusOK, "")
	bAlerts, _ := r.body["items"].([]any)
	if len(bAlerts) != 2 {
		t.Fatalf("B alerts = %s, want 2 (t1FromB + t2FromB)", r.raw)
	}

	// ─── 4. Clearance via out-of-order journal DOOR/SCAN on Bus 2 & Crew manual mark on Bus 2 ───
	// SEV-2.2: out-of-order journal replay on Bus 2 (no_trip) with e.At = t0+90s (< alerts.at = t0+120s)
	// clears t1ToA and auto-resolves its alert with resolved_at >= alerts.at (non-negative duration).
	handle(u2A,
		ev(4, 90, "DOOR", fmt.Sprintf(`{"uid":%q,"r":"I"}`, cards[3])),
		ev(5, 95, "SCAN", fmt.Sprintf(`{"id":3,"why":"stop","in":%s,"n":1}`, list(cards[3]))),
	)
	var clearedVehicle, clearedTrip *int64
	var clearedAt, alertAt, resolvedAt *time.Time
	row(`SELECT cleared_at, cleared_vehicle_id, cleared_trip_id FROM trip_not_boarded
		WHERE tenant_id = $1 AND trip_id = $2 AND student_id = $3`,
		[]any{a.id, t1ToA, s4}, &clearedAt, &clearedVehicle, &clearedTrip)
	if clearedAt == nil || clearedVehicle == nil || *clearedVehicle != bus2A || clearedTrip != nil {
		t.Fatalf("t1ToA clearance = at:%v veh:%v trip:%v", clearedAt, clearedVehicle, clearedTrip)
	}
	var resText *string
	var resStudent *int64
	row(`SELECT status, resolution, student_id, details, at, resolved_at FROM alerts WHERE id = $1`,
		[]any{alertToID}, &status, &resText, &resStudent, &detailsRaw, &alertAt, &resolvedAt)
	if status != "resolved" || resText == nil || *resText != notonbus.ResolutionAuto || resStudent != nil {
		t.Fatalf("t1ToA alert after unit clear = status:%s res:%v student:%v", status, resText, resStudent)
	}
	if alertAt == nil || resolvedAt == nil || !clearedAt.Before(*alertAt) || resolvedAt.Before(*alertAt) {
		t.Fatalf("SEV-2.2 out-of-order timestamps: cleared_at=%v alert.at=%v resolved_at=%v",
			clearedAt, alertAt, resolvedAt)
	}
	if err := json.Unmarshal(detailsRaw, &det); err != nil {
		t.Fatal(err)
	}
	if len(det.StudentIDs) != 0 || len(det.Cleared) != 1 || det.Cleared[0].StudentID != s4 ||
		det.Cleared[0].VehicleID != bus2A {
		t.Fatalf("t1ToA alert details after unit clear = %+v", det)
	}

	// Crew manual mark on Bus 2 (from_school trip t2FromA) clears t1FromA (S1) and auto-resolves its alert.
	e.exec(t, `UPDATE students SET from_route_id = $1 WHERE tenant_id = $2 AND id = $3`, r2FromA, a.id, s1)
	var t2FromA int64
	e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, driver_crew_id, status, started_at,
		started_by)
		VALUES ($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date, $3, $4, 'started', now() - interval '1 minute',
		'admin') RETURNING id`, &t2FromA, a.id, r2FromA, bus2A, drv2A)
	install := "install-nb-" + strings.ToLower(randomMobile(t))
	tokA := e.pinSession(t, a, install)
	r = e.do(t, keyed(crewPost(tokA, install, crewTripPath(t2FromA, "boardings"),
		map[string]any{"reason": "card_forgotten", "student_id": s1}), "nb-manual-clear-1"))
	wantCode(t, "crew manual mark on Bus 2", r, http.StatusOK, "")
	if r.body["result"] != "board" {
		t.Fatalf("manual mark result = %s", r.raw)
	}

	row(`SELECT cleared_at, cleared_vehicle_id, cleared_trip_id FROM trip_not_boarded
		WHERE tenant_id = $1 AND trip_id = $2 AND student_id = $3`,
		[]any{a.id, t1FromA, s1}, &clearedAt, &clearedVehicle, &clearedTrip)
	if clearedAt == nil || clearedVehicle == nil || *clearedVehicle != bus2A ||
		clearedTrip == nil || *clearedTrip != t2FromA {
		t.Fatalf("t1FromA clearance = at:%v veh:%v trip:%v, want bus2A/%d", clearedAt, clearedVehicle, clearedTrip, t2FromA)
	}
	row(`SELECT status, resolution, student_id, details FROM alerts
		WHERE tenant_id = $1 AND trip_id = $2 AND kind = 'not_on_bus'`,
		[]any{a.id, t1FromA}, &status, &resText, &resStudent, &detailsRaw)
	if status != "resolved" || resText == nil || *resText != notonbus.ResolutionAuto || resStudent != nil {
		t.Fatalf("t1FromA alert after manual clear = status:%s res:%v student:%v", status, resText, resStudent)
	}
	if err := json.Unmarshal(detailsRaw, &det); err != nil {
		t.Fatal(err)
	}
	if len(det.StudentIDs) != 0 || len(det.Cleared) != 1 || det.Cleared[0].StudentID != s1 ||
		det.Cleared[0].VehicleID != bus2A || det.Cleared[0].TripID == nil || *det.Cleared[0].TripID != t2FromA {
		t.Fatalf("t1FromA alert details after manual clear = %+v", det)
	}

	// Portal reads after clearance + cross-school resolved alerts isolation.
	r = e.do(t, schoolCall(oa, http.MethodGet, tripPath(t1ToA)+"/scans", nil))
	wantCode(t, "A t1ToA scans after clear", r, http.StatusOK, "")
	nb0 = r.body["not_boarded"].([]any)[0].(map[string]any)
	if nb0["cleared_at"] == nil || int64(nb0["cleared_vehicle_id"].(float64)) != bus2A ||
		nb0["cleared_bus_label"] != "Bus-2A" {
		t.Fatalf("A t1ToA not_boarded[0] after clear = %v", nb0)
	}
	r = e.do(t, schoolCall(oa, http.MethodGet, tripPath(t1FromA)+"/scans", nil))
	wantCode(t, "A t1FromA scans after clear", r, http.StatusOK, "")
	nb0 = r.body["not_boarded"].([]any)[0].(map[string]any)
	if nb0["cleared_at"] == nil || int64(nb0["cleared_vehicle_id"].(float64)) != bus2A ||
		nb0["cleared_bus_label"] != "Bus-2A" || int64(nb0["cleared_trip_id"].(float64)) != t2FromA {
		t.Fatalf("A t1FromA not_boarded[0] after clear = %v", nb0)
	}
	// Cross-campus cleared_* masking: tmA (Campus 1) sees cleared_at, while Campus 2 bus/trip fields are nil.
	for _, tc := range []struct {
		name   string
		tripID int64
	}{
		{"tmA t1ToA scans", t1ToA},
		{"tmA t1FromA scans", t1FromA},
	} {
		r = e.do(t, schoolCall(tm1P, http.MethodGet, tripPath(tc.tripID)+"/scans", nil))
		wantCode(t, tc.name, r, http.StatusOK, "")
		nb0 = r.body["not_boarded"].([]any)[0].(map[string]any)
		if nb0["cleared_at"] == nil || nb0["cleared_vehicle_id"] != nil ||
			nb0["cleared_bus_label"] != nil || nb0["cleared_trip_id"] != nil {
			t.Fatalf("%s cross-campus cleared_* not masked: %v", tc.name, nb0)
		}
	}
	// sf_app least-privilege grant (MEDIUM-1): INSERT into trip_not_boarded on sf_app must fail with 42501.
	err = e.appDB.InTenant(ctx, a.id, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO trip_not_boarded (tenant_id, trip_id, student_id, at)
			VALUES ($1, $2, $3, now())`, a.id, t1ToA, s1)
		return err
	})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Fatalf("sf_app INSERT INTO trip_not_boarded = %v, want SQLSTATE 42501", err)
	}
	r = e.do(t, schoolCall(oa, http.MethodGet, alerts.PathList+"?kind=not_on_bus&status=resolved", nil))
	wantCode(t, "A resolved alerts", r, http.StatusOK, "")
	if items, _ := r.body["items"].([]any); len(items) != 2 {
		t.Fatalf("A resolved not_on_bus alerts = %s, want 2", r.raw)
	}
	r = e.do(t, schoolCall(ob, http.MethodGet, alerts.PathList+"?kind=not_on_bus&status=resolved", nil))
	wantCode(t, "B resolved alerts", r, http.StatusOK, "")
	if items, _ := r.body["items"].([]any); len(items) != 0 {
		t.Fatalf("B resolved not_on_bus alerts = %s, want 0", r.raw)
	}
}
