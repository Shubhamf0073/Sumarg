//go:build integration

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/ingest"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/platformq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
	baseconfig "github.com/Shubhamf0073/previa-school-fleet/backend/platform/config"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db/platformdb"
)

// TestRevRAutoStartTwoSchools exercises M8R.26 (docs/09 V37, automatic trip start) across two schools:
//   - Guards: unknown card DOOR, 0-card SCAN, why='empty' SCAN, stale (> 2h) scheduled trips, and cross-school EPC
//     reads on School B never auto-start School A's scheduled trip.
//   - Inline auto-start (to_school): active student DOOR at ev.At >= planned_start starts a scheduled trip even with
//     an un-overridden failed inspection, boards the student, queues boarded + trip_started pushes (excluding an
//     absent student), and TripFollowUp.Round queues TRIP_START.
//   - Periodic auto-start + Rev R no_trip recheck: pre-start DOOR + moving SCAN stay no_trip before planned_start;
//     at planned_start, TripFollowUp.Round auto-starts the trip (started_at = planned_start), queues TRIP_START +
//     trip_started pushes, and re-decides both the DOOR (door board) and moving SCAN (scan board + arrived list).
//   - Multi-trip disambiguation & auto-end: once the afternoon from_school window arrives, a card read auto-ends the
//     older running to_school trip (ended_by = 'auto') and auto-starts the afternoon trip (started_by = 'auto').
//   - Single-batch journal replay: DOOR -> IGN_OFF -> empty SCAN auto-starts the scheduled trip inline, links the
//     left_on_bus alert's trip_id, and pushes the trip's attendant + desk staff.
func TestRevRAutoStartTwoSchools(t *testing.T) {
	platURL := os.Getenv("TEST_PLATFORM_URL")
	e, a, b := newAuthEnv(t)
	ctx := t.Context()

	// Fixed 10:00 IST on today's IST date keeps all trip windows and partitions on the same IST day.
	ist := time.FixedZone("IST", 5*3600+1800)
	nowIST := time.Now().In(ist)
	t0 := time.Date(nowIST.Year(), nowIST.Month(), nowIST.Day(), 10, 0, 0, 0, ist).UTC()
	clk := clock.NewFake(t0)

	cards := []string{
		"E2801160600002084A1B2F01",
		"E2801160600002084A1B2F02",
		"E2801160600002084A1B2F03",
		"E2801160600002084A1B2F04",
		"E2801160600002084A1B2F05",
		"E2801160600002084A1B2F06",
	}
	const unknownCard = "E2801160600002084A1B2FFF"

	oa, ob := e.owner(t, a), e.owner(t, b)
	campusA := e.campusOf(t, a)
	campusB := e.campusOf(t, b)

	bus1A := e.vehicle(t, oa, campusA, "GJ01AS0001") // inline auto-start + multi-trip afternoon auto-end/start
	bus2A := e.vehicle(t, oa, campusA, "GJ01AS0002") // periodic auto-start + DOOR/SCAN recheck
	bus3A := e.vehicle(t, oa, campusA, "GJ01AS0003") // guard refusals (unknown, 0-card, empty, cross-school)
	bus4A := e.vehicle(t, oa, campusA, "GJ01AS0004") // stale > 2h scheduled trip
	bus5A := e.vehicle(t, oa, campusA, "GJ01AS0005") // SEV-1.2: pre-window running-trip auto-end + camp attach
	bus6A := e.vehicle(t, oa, campusA, "GJ01AS0006") // SEV-1.3 & SEV-2.1: overlap exclusion + unit_id swap refresh

	mkUnit := func(s school, bus int64) ingest.Unit {
		t.Helper()
		u := ingest.Unit{UID: randomUID(t), TenantID: s.id, VehicleID: &bus, Status: "installed"}
		e.q(t, `INSERT INTO bus_units (uid, hw_rev, secret_hash, tenant_id, vehicle_id, status, allocated_at, installed_at)
			VALUES ($1, 'R', 'x', $2, $3, 'installed', $4, $4) RETURNING id`,
			&u.ID, u.UID, s.id, bus, t0.Add(-4*time.Hour))
		return u
	}
	u1A := mkUnit(a, bus1A)
	u2A := mkUnit(a, bus2A)
	u3A := mkUnit(a, bus3A)
	u4A := mkUnit(a, bus4A)
	u5A := mkUnit(a, bus5A)
	u6A := mkUnit(a, bus6A)

	mkRoute := func(p portal, s school, campus, bus int64, code, dir string, planned time.Time) int64 {
		t.Helper()
		r, _ := e.routeOnBus(t, p, campus, bus, code, dir)
		e.exec(t, `UPDATE routes SET planned_start = (($1::timestamptz) AT TIME ZONE 'Asia/Kolkata')::time
			WHERE tenant_id = $2 AND id = $3`, planned, s.id, r)
		return r
	}
	r1ToA := mkRoute(oa, a, campusA, bus1A, "A1-TO", "to_school", t0)
	r1FromA := mkRoute(oa, a, campusA, bus1A, "A1-FR", "from_school", t0.Add(time.Hour))
	r2ToA := mkRoute(oa, a, campusA, bus2A, "A2-TO", "to_school", t0.Add(5*time.Minute))
	r3ToA := mkRoute(oa, a, campusA, bus3A, "A3-TO", "to_school", t0)
	r4ToA := mkRoute(oa, a, campusA, bus4A, "A4-TO", "to_school", t0.Add(-3*time.Hour))
	r5ToA := mkRoute(oa, a, campusA, bus5A, "A5-TO", "to_school", t0.Add(-4*time.Hour))
	r5FromA := mkRoute(oa, a, campusA, bus5A, "A5-FR", "from_school", t0.Add(10*time.Minute))
	r6EarlyA := mkRoute(oa, a, campusA, bus6A, "A6-ER", "to_school", t0.Add(-time.Hour))
	r6LateA := mkRoute(oa, a, campusA, bus6A, "A6-LT", "from_school", t0.Add(10*time.Minute))

	mkStudent := func(s school, campus int64, adm, name, card string, toRoute, fromRoute *int64) (int64, int64) {
		t.Helper()
		var id int64
		e.q(t, `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, to_route_id, from_route_id)
			VALUES ($1, $2, $3, $4, 'Grade 5', $5, $6) RETURNING id`,
			&id, s.id, campus, adm, name, toRoute, fromRoute)
		e.exec(t, `INSERT INTO rfid_cards (tenant_id, student_id, uid, issued_at) VALUES ($1, $2, $3, $4)`,
			s.id, id, card, t0.Add(-24*time.Hour))
		g := e.guardian(t, s, randomMobile(t), true)
		e.exec(t, `INSERT INTO student_guardians (tenant_id, student_id, guardian_id, relation, is_primary)
			VALUES ($1, $2, $3, 'mother', true)`, s.id, id, g)
		return id, g
	}
	sA1, gA1 := mkStudent(a, campusA, "AS-1", "Asha One", cards[0], &r1ToA, &r1FromA)
	sA2, gA2 := mkStudent(a, campusA, "AS-2", "Ravi Absent", cards[1], &r1ToA, nil)
	sA3, _ := mkStudent(a, campusA, "AS-3", "Meera Two", cards[2], &r2ToA, nil)
	sA4, _ := mkStudent(a, campusA, "AS-4", "Kabir Missed", cards[3], &r2ToA, nil)
	sA5, _ := mkStudent(a, campusA, "AS-5", "PreWindow Rider", cards[4], &r5ToA, &r5FromA)
	_, _ = mkStudent(a, campusA, "AS-6", "Overlap Swap", cards[5], &r6EarlyA, &r6LateA)

	// Mark sA2 absent on to_school today so trip_started push excludes gA2.
	e.exec(t, `INSERT INTO absences (tenant_id, student_id, on_date, direction)
		VALUES ($1, $2, ($3::timestamptz AT TIME ZONE 'Asia/Kolkata')::date, 'to_school')`, a.id, sA2, t0)

	mkScheduledTrip := func(s school, route, bus int64, att, drv *int64) int64 {
		t.Helper()
		var id int64
		e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, attendant_crew_id, driver_crew_id)
			VALUES ($1, $2, ($3::timestamptz AT TIME ZONE 'Asia/Kolkata')::date, $4, $5, $6) RETURNING id`,
			&id, s.id, route, t0, bus, att, drv)
		return id
	}
	t1ToA := mkScheduledTrip(a, r1ToA, bus1A, nil, nil)
	t1FromA := mkScheduledTrip(a, r1FromA, bus1A, nil, nil)
	t2ToA := mkScheduledTrip(a, r2ToA, bus2A, nil, nil)
	t3ToA := mkScheduledTrip(a, r3ToA, bus3A, nil, nil)
	t4ToA := mkScheduledTrip(a, r4ToA, bus4A, nil, nil)
	var t5ToA int64
	e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, status, started_at, started_by)
		VALUES ($1, $2, ($4::timestamptz AT TIME ZONE 'Asia/Kolkata')::date, $3, 'started', $5, 'auto')
		RETURNING id`, &t5ToA, a.id, r5ToA, bus5A, t0, t0.Add(-4*time.Hour))
	t5FromA := mkScheduledTrip(a, r5FromA, bus5A, nil, nil)
	t6LateA := mkScheduledTrip(a, r6LateA, bus6A, nil, nil)

	// Un-overridden failed inspection on t1ToA: must NOT block M8R.26 auto-start.
	e.exec(t, `INSERT INTO inspections (tenant_id, trip_id, crew_id, items, passed, at)
		VALUES ($1, $2, $3, '{"brakes":"fail"}', false, $4)`,
		a.id, t1ToA, e.crewRecord(t, a, a.driverID, "driver"), t0.Add(-10*time.Minute))
	e.exec(t, `UPDATE trips SET inspection_ok = false WHERE tenant_id = $1 AND id = $2`, a.id, t1ToA)

	// School B setup: shared card[0] for cross-school isolation, plus Bus 1B with attendant + driver for
	// single-batch offline replay left_on_bus crew push.
	bus1B := e.vehicle(t, ob, campusB, "GJ01AS0101")
	bus2B := e.vehicle(t, ob, campusB, "GJ01AS0102")
	u1B := mkUnit(b, bus1B)
	u2B := mkUnit(b, bus2B)
	att1B := e.crewWithUser(t, b, "attendant", &campusB)
	drv1B := e.crewWithUser(t, b, "driver", &campusB)
	var att1UserB int64
	e.q(t, `SELECT user_id FROM crew WHERE tenant_id = $1 AND id = $2`, &att1UserB, b.id, att1B)

	r1ToB := mkRoute(ob, b, campusB, bus1B, "B1-TO", "to_school", t0)
	r2ToB := mkRoute(ob, b, campusB, bus2B, "B2-TO", "to_school", t0)
	_, _ = mkStudent(b, campusB, "BS-1", "B-Rider", cards[1], &r1ToB, nil)
	_, _ = mkStudent(b, campusB, "BS-2", "B-Shared", cards[0], &r2ToB, nil)
	t1ToB := mkScheduledTrip(b, r1ToB, bus1B, &att1B, &drv1B)
	t2ToB := mkScheduledTrip(b, r2ToB, bus2B, nil, nil)

	plat, err := platformdb.Open(ctx, baseconfig.Secret(platURL), db.Options{Name: "test-revr-autostart", MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(plat.Close)
	store := ingest.DBPipeline{DB: func(ctx2 context.Context, fn func(pgx.Tx) error) error {
		return platformdb.InPlatform(ctx2, plat, fn)
	}, FilesDir: t.TempDir()}
	if err := store.EnsurePartitions(ctx); err != nil {
		t.Fatal(err)
	}
	p := ingest.NewPipeline(store, clk, slog.New(slog.DiscardHandler))
	f := ingest.NewTripFollowUp(ingest.InPlatform(e.plat), clk, slog.New(slog.DiscardHandler), nil)

	row := func(sql string, args []any, dst ...any) {
		t.Helper()
		if err := e.plat(ctx, func(tx pgx.Tx) error { return tx.QueryRow(ctx, sql, args...).Scan(dst...) }); err != nil {
			t.Fatalf("query %q: %v", sql, err)
		}
	}
	handleAt := func(u ingest.Unit, rec time.Time, evs ...string) {
		t.Helper()
		body := fmt.Sprintf(`{"v":1,"did":%q,"fw":"0.2.0","recs":[],"evs":[%s]}`, u.UID, strings.Join(evs, ","))
		if err := p.Handle(ctx, ingest.Message{Unit: u, Channel: ingest.ChanTelemetry, Payload: []byte(body),
			Received: rec}); err != nil {
			t.Fatalf("%s: %v", u.UID, err)
		}
	}
	evAt := func(seq int64, at time.Time, k, d string) string {
		return fmt.Sprintf(`{"s":%d,"t":%d,"k":%q,"d":%s}`, seq, at.Unix(), k, d)
	}
	list := func(c ...string) string {
		if len(c) == 0 {
			return `[]`
		}
		return `["` + strings.Join(c, `","`) + `"]`
	}

	// ─── 1. Guards: must NOT auto-start ─────────────────────────────────────────
	handleAt(u3A, t0,
		evAt(1, t0, "DOOR", fmt.Sprintf(`{"uid":%q,"r":"I"}`, unknownCard)),
		evAt(2, t0.Add(10*time.Second), "SCAN", `{"id":1,"why":"stop","in":[],"n":0,"emp":1}`),
		evAt(3, t0.Add(20*time.Second), "SCAN", fmt.Sprintf(`{"id":2,"why":"empty","in":%s,"n":1}`, list(cards[0]))),
	)
	handleAt(u4A, t0, evAt(1, t0, "DOOR", fmt.Sprintf(`{"uid":%q,"r":"I"}`, cards[0])))
	handleAt(u2B, t0, evAt(1, t0, "DOOR", fmt.Sprintf(`{"uid":%q,"r":"I"}`, cards[0])))

	for _, id := range []int64{t3ToA, t4ToA} {
		var st string
		row(`SELECT status FROM trips WHERE tenant_id = $1 AND id = $2`, []any{a.id, id}, &st)
		if st != "scheduled" {
			t.Fatalf("guard trip %d status = %s, want scheduled", id, st)
		}
	}
	var b2Status, b2StartedBy string
	row(`SELECT status, coalesce(started_by, '') FROM trips WHERE tenant_id = $1 AND id = $2`,
		[]any{b.id, t2ToB}, &b2Status, &b2StartedBy)
	if b2Status != "started" || b2StartedBy != "auto" {
		t.Fatalf("School B t2ToB = %s/%s, want started/auto", b2Status, b2StartedBy)
	}

	// ─── 2. Inline auto-start (to_school) + failed inspection ignored ───────────
	handleAt(u1A, t0, evAt(1, t0, "DOOR", fmt.Sprintf(`{"uid":%q,"r":"I"}`, cards[0])))

	var st, startedBy string
	var startedAt *time.Time
	row(`SELECT status, coalesce(started_by, ''), started_at FROM trips WHERE tenant_id = $1 AND id = $2`,
		[]any{a.id, t1ToA}, &st, &startedBy, &startedAt)
	if st != "started" || startedBy != "auto" || startedAt == nil || !startedAt.Equal(t0) {
		t.Fatalf("t1ToA = %s/%s/%v, want started/auto/%v", st, startedBy, startedAt, t0)
	}
	if n := e.count(t, `SELECT count(*) FROM boardings WHERE tenant_id = $1 AND trip_id = $2 AND student_id = $3
		AND kind = 'board' AND method = 'door'`, a.id, t1ToA, sA1); n != 1 {
		t.Fatalf("t1ToA inline boarding count = %d, want 1", n)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'boarded'
		AND guardian_id = $2 AND (data->>'trip_id')::bigint = $3`, a.id, gA1, t1ToA); n != 1 {
		t.Fatalf("t1ToA boarded push = %d, want 1", n)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'trip_started'
		AND guardian_id = $2 AND (data->>'trip_id')::bigint = $3`, a.id, gA1, t1ToA); n != 1 {
		t.Fatalf("t1ToA trip_started push for gA1 = %d, want 1", n)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'trip_started'
		AND guardian_id = $2 AND (data->>'trip_id')::bigint = $3`, a.id, gA2, t1ToA); n != 0 {
		t.Fatalf("t1ToA trip_started push for absent gA2 = %d, want 0", n)
	}

	// ─── 3. Periodic auto-start + Rev R no_trip DOOR & moving SCAN recheck ─────
	// Bus 2A has planned_start = t0 + 5m. Reads arrive at t0 (DOOR sA3) and t0 + 30s (moving SCAN sA3 + sA4).
	handleAt(u2A, t0,
		evAt(1, t0, "DOOR", fmt.Sprintf(`{"uid":%q,"r":"I"}`, cards[2])),
		evAt(2, t0.Add(30*time.Second), "SCAN", fmt.Sprintf(`{"id":1,"why":"stop","in":%s,"n":2}`, list(cards[2], cards[3]))),
	)
	// Before planned_start (clk = t0 + 2m): TripFollowUp.Round leaves t2ToA scheduled, queues TRIP_START for t1ToA.
	clk.Set(t0.Add(2 * time.Minute))
	fr, err := f.Round(ctx)
	if err != nil {
		t.Fatalf("round before planned_start: %v", err)
	}
	if fr.AutoStarted != 0 {
		t.Fatalf("AutoStarted before planned_start = %d, want 0", fr.AutoStarted)
	}
	if n := e.count(t, `SELECT count(*) FROM unit_commands WHERE unit_id = $1 AND cmd->>'type' = 'TRIP_START'
		AND cmd->'p'->>'trip' = $2`, u1A.ID, fmt.Sprint(t1ToA)); n != 1 {
		t.Fatalf("t1ToA TRIP_START command count = %d, want 1", n)
	}
	row(`SELECT status FROM trips WHERE tenant_id = $1 AND id = $2`, []any{a.id, t2ToA}, &st)
	if st != "scheduled" {
		t.Fatalf("t2ToA before planned_start = %s, want scheduled", st)
	}
	if n := e.count(t, `SELECT count(*) FROM unit_events WHERE tenant_id = $1 AND unit_id = $2 AND kind = 'DOOR'
		AND result = 'no_trip'`, a.id, u2A.ID); n != 1 {
		t.Fatalf("u2A pre-start DOOR not stored as no_trip (n=%d)", n)
	}
	if n := e.count(t, `SELECT count(*) FROM unit_events WHERE tenant_id = $1 AND unit_id = $2 AND kind = 'SCAN'
		AND trip_id IS NULL`, a.id, u2A.ID); n != 1 {
		t.Fatalf("u2A pre-start SCAN not stored with trip_id IS NULL (n=%d)", n)
	}

	// At planned_start (clk = t0 + 5m): TripFollowUp.Round auto-starts t2ToA, queues TRIP_START + trip_started,
	// and re-decides both DOOR (sA3 door board) and moving SCAN (sA4 scan board + arrived trip_scan_lists).
	clk.Set(t0.Add(5 * time.Minute))
	fr, err = f.Round(ctx)
	if err != nil {
		t.Fatalf("round at planned_start: %v", err)
	}
	if fr.AutoStarted < 1 {
		t.Fatalf("AutoStarted at planned_start = %d, want >= 1", fr.AutoStarted)
	}
	row(`SELECT status, coalesce(started_by, ''), started_at FROM trips WHERE tenant_id = $1 AND id = $2`,
		[]any{a.id, t2ToA}, &st, &startedBy, &startedAt)
	if st != "started" || startedBy != "auto" || startedAt == nil || !startedAt.Equal(t0.Add(5*time.Minute)) {
		t.Fatalf("t2ToA = %s/%s/%v, want started/auto/%v", st, startedBy, startedAt, t0.Add(5*time.Minute))
	}
	if n := e.count(t, `SELECT count(*) FROM unit_commands WHERE unit_id = $1 AND cmd->>'type' = 'TRIP_START'
		AND cmd->'p'->>'trip' = $2`, u2A.ID, fmt.Sprint(t2ToA)); n != 1 {
		t.Fatalf("t2ToA TRIP_START command count = %d, want 1", n)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'trip_started'
		AND (data->>'trip_id')::bigint = $2`, a.id, t2ToA); n != 2 {
		t.Fatalf("t2ToA trip_started pushes = %d, want 2", n)
	}
	if n := e.count(t, `SELECT count(*) FROM boardings WHERE tenant_id = $1 AND trip_id = $2 AND student_id = $3
		AND kind = 'board' AND method = 'door'`, a.id, t2ToA, sA3); n != 1 {
		t.Fatalf("t2ToA sA3 recheck door board = %d, want 1", n)
	}
	if n := e.count(t, `SELECT count(*) FROM boardings WHERE tenant_id = $1 AND trip_id = $2 AND student_id = $3
		AND kind = 'board' AND method = 'scan'`, a.id, t2ToA, sA4); n != 1 {
		t.Fatalf("t2ToA sA4 recheck scan board = %d, want 1", n)
	}
	if n := e.count(t, `SELECT count(*) FROM trip_scan_lists WHERE tenant_id = $1 AND trip_id = $2
		AND kind = 'arrived' AND cardinality(student_ids) = 2`, a.id, t2ToA); n != 1 {
		t.Fatalf("t2ToA arrived trip_scan_lists = %d, want 1", n)
	}

	// ─── 3b. SEV-1.2 pre-window auto-end & SEV-1.3 earlier-trip overlap & SEV-2.1 unit_id swap ───
	// SEV-1.2: at T0 (10 min before t5FromA planned_start = T0+10m), u5A sends DOOR + camp SCAN.
	clk.Set(t0)
	handleAt(u5A, t0,
		evAt(1, t0, "DOOR", fmt.Sprintf(`{"uid":%q,"r":"I"}`, cards[4])),
		evAt(2, t0.Add(10*time.Second), "SCAN", fmt.Sprintf(`{"id":1,"why":"camp","in":%s,"n":1}`, list(cards[4]))),
	)
	var endedBy string
	var endedAt *time.Time
	row(`SELECT status, coalesce(ended_by, ''), ended_at FROM trips WHERE tenant_id = $1 AND id = $2`,
		[]any{a.id, t5ToA}, &st, &endedBy, &endedAt)
	if st != "completed" || endedBy != "auto" || endedAt == nil || !endedAt.Before(t0) {
		t.Fatalf("SEV-1.2 t5ToA = %s/%s/%v, want completed/auto/<%v", st, endedBy, endedAt, t0)
	}
	if n := e.count(t, `SELECT count(*) FROM unit_events WHERE tenant_id = $1 AND unit_id = $2 AND kind = 'DOOR'
		AND result = 'no_trip' AND trip_id IS NULL`, a.id, u5A.ID); n != 1 {
		t.Fatalf("SEV-1.2 u5A DOOR not stored as no_trip/null (n=%d)", n)
	}
	if n := e.count(t, `SELECT count(*) FROM unit_events WHERE tenant_id = $1 AND unit_id = $2 AND kind = 'SCAN'
		AND trip_id IS NULL`, a.id, u5A.ID); n != 1 {
		t.Fatalf("SEV-1.2 u5A camp SCAN not stored with trip_id IS NULL (n=%d)", n)
	}

	// SEV-1.3: u6A sends unattached DOOR at T0; then earlier trip t6EarlyA has ended_at = T0 + 5m (> T0).
	handleAt(u6A, t0, evAt(1, t0, "DOOR", fmt.Sprintf(`{"uid":%q,"r":"I"}`, cards[5])))
	e.exec(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, status, started_at, started_by,
		ended_at, ended_by)
		VALUES ($1, $2, ($3::timestamptz AT TIME ZONE 'Asia/Kolkata')::date, $4, 'completed', $5, 'driver_app',
		$6, 'driver_app')`,
		a.id, r6EarlyA, t0, bus6A, t0.Add(-time.Hour), t0.Add(5*time.Minute))

	// At T0 + 10m: TripFollowUp.Round starts t5FromA (attaching camp scan + re-deciding DOOR as board),
	// while t6LateA MUST stay scheduled (T0 DOOR is excluded because t6EarlyA.ended_at > T0).
	clk.Set(t0.Add(10 * time.Minute))
	if _, err := f.Round(ctx); err != nil {
		t.Fatalf("round at T0+10m: %v", err)
	}
	row(`SELECT status, coalesce(started_by, '') FROM trips WHERE tenant_id = $1 AND id = $2`,
		[]any{a.id, t5FromA}, &st, &startedBy)
	if st != "started" || startedBy != "auto" {
		t.Fatalf("SEV-1.2 t5FromA = %s/%s, want started/auto", st, startedBy)
	}
	if n := e.count(t, `SELECT count(*) FROM trip_scan_lists WHERE tenant_id = $1 AND trip_id = $2
		AND kind = 'camp' AND cardinality(student_ids) = 1`, a.id, t5FromA); n != 1 {
		t.Fatalf("SEV-1.2 t5FromA camp trip_scan_lists = %d, want 1", n)
	}
	if n := e.count(t, `SELECT count(*) FROM boardings WHERE tenant_id = $1 AND trip_id = $2 AND student_id = $3
		AND kind = 'board' AND method = 'door'`, a.id, t5FromA, sA5); n != 1 {
		t.Fatalf("SEV-1.2 t5FromA rechecked DOOR board = %d, want 1", n)
	}
	row(`SELECT status FROM trips WHERE tenant_id = $1 AND id = $2`, []any{a.id, t6LateA}, &st)
	if st != "scheduled" {
		t.Fatalf("SEV-1.3 t6LateA status = %s, want scheduled (pre-p.ended_at read excluded)", st)
	}

	// SEV-2.1: unit_id refresh after unit swap on bus6A (t6LateA seeded with unit_id = NULL).
	e.exec(t, `UPDATE bus_units SET status = 'retired' WHERE tenant_id = $1 AND id = $2`, a.id, u6A.ID)
	u6A2 := mkUnit(a, bus6A)
	handleAt(u6A2, t0.Add(10*time.Minute), evAt(1, t0.Add(10*time.Minute), "DOOR", fmt.Sprintf(`{"uid":%q,"r":"I"}`, cards[5])))
	var tripUnitID *int64
	row(`SELECT status, coalesce(started_by, ''), unit_id FROM trips WHERE tenant_id = $1 AND id = $2`,
		[]any{a.id, t6LateA}, &st, &startedBy, &tripUnitID)
	if st != "started" || startedBy != "auto" || tripUnitID == nil || *tripUnitID != u6A2.ID {
		t.Fatalf("SEV-2.1 t6LateA = %s/%s/unit=%v, want started/auto/%d", st, startedBy, tripUnitID, u6A2.ID)
	}

	// ─── 3c. AppSec /hack regressions: duplicate source_key replay & LockScheduledTripForAutoStart TOCTOU ───
	// Complete t6LateA, schedule another due trip t6ActA on bus6A, and replay u6A2 seq=1 with a newer timestamp:
	// prepareAutoStartsForBatch must treat already-stored source_key as a strict no-op.
	e.exec(t, `UPDATE trips SET status = 'completed', ended_at = $3, ended_by = 'admin'
		WHERE tenant_id = $1 AND id = $2`, a.id, t6LateA, t0.Add(11*time.Minute))
	var r6ActA int64
	e.q(t, `INSERT INTO routes (tenant_id, campus_id, code, name, direction, shift, vehicle_id, planned_start)
		VALUES ($1, $2, 'A6-ACT', 'Activity', 'to_school', 'activity', $3,
		        (($4::timestamptz) AT TIME ZONE 'Asia/Kolkata')::time) RETURNING id`,
		&r6ActA, a.id, campusA, bus6A, t0.Add(10*time.Minute))
	t6ActA := mkScheduledTrip(a, r6ActA, bus6A, nil, nil)

	handleAt(u6A2, t0.Add(12*time.Minute), evAt(1, t0.Add(12*time.Minute), "DOOR", fmt.Sprintf(`{"uid":%q,"r":"I"}`, cards[5])))
	row(`SELECT status FROM trips WHERE tenant_id = $1 AND id = $2`, []any{a.id, t6ActA}, &st)
	if st != "scheduled" {
		t.Fatalf("replayed seq=1 falsely started t6ActA: status = %s, want scheduled", st)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'trip_started'
		AND (data->>'trip_id')::bigint = $2`, a.id, t6ActA); n != 0 {
		t.Fatalf("replayed seq=1 queued trip_started pushes for t6ActA = %d, want 0", n)
	}

	// LockScheduledTripForAutoStart must reject mismatched vehicle_id (cancel/swap/restore TOCTOU) and future planned_start.
	dayIST := pgtype.Date{Time: time.Date(t0.In(ist).Year(), t0.In(ist).Month(), t0.In(ist).Day(), 0, 0, 0, 0, time.UTC), Valid: true}
	if err := e.plat(ctx, func(tx pgx.Tx) error {
		pq := platformq.New(tx)
		if _, err := pq.LockScheduledTripForAutoStart(ctx, platformq.LockScheduledTripForAutoStartParams{
			TenantID: a.id, ID: t6ActA, VehicleID: bus1A, Day: dayIST, Now: t0.Add(12 * time.Minute),
		}); !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("mismatched vehicle_id: got err=%v, want ErrNoRows", err)
		}
		if _, err := pq.LockScheduledTripForAutoStart(ctx, platformq.LockScheduledTripForAutoStartParams{
			TenantID: a.id, ID: t6ActA, VehicleID: bus6A, Day: dayIST, Now: t0.Add(5 * time.Minute),
		}); !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("before planned_start: got err=%v, want ErrNoRows", err)
		}
		if _, err := pq.LockScheduledTripForAutoStart(ctx, platformq.LockScheduledTripForAutoStartParams{
			TenantID: a.id, ID: t6ActA, VehicleID: bus6A, Day: dayIST, Now: t0.Add(12 * time.Minute),
		}); err != nil {
			return fmt.Errorf("matching bus & due window: %w", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// ─── 4. Multi-trip disambiguation & auto-ending older running trip ──────────
	// Advance to afternoon planned_start (t0 + 1h): card read on Bus 1A auto-ends t1ToA and auto-starts t1FromA.
	tAft := t0.Add(time.Hour)
	clk.Set(tAft)
	handleAt(u1A, tAft, evAt(2, tAft, "DOOR", fmt.Sprintf(`{"uid":%q,"r":"I"}`, cards[0])))
	row(`SELECT status, coalesce(ended_by, ''), ended_at FROM trips WHERE tenant_id = $1 AND id = $2`,
		[]any{a.id, t1ToA}, &st, &endedBy, &endedAt)
	if st != "completed" || endedBy != "auto" || endedAt == nil || !endedAt.Equal(tAft) {
		t.Fatalf("t1ToA after afternoon auto-start = %s/%s/%v, want completed/auto/%v", st, endedBy, endedAt, tAft)
	}
	row(`SELECT status, coalesce(started_by, ''), started_at FROM trips WHERE tenant_id = $1 AND id = $2`,
		[]any{a.id, t1FromA}, &st, &startedBy, &startedAt)
	if st != "started" || startedBy != "auto" || startedAt == nil || !startedAt.Equal(tAft) {
		t.Fatalf("t1FromA = %s/%s/%v, want started/auto/%v", st, startedBy, startedAt, tAft)
	}

	// ─── 5. Single-batch journal replay: left_on_bus crew push on auto-started trip ───
	// School B Bus 1B (scheduled t1ToB with attendant + driver) replays DOOR -> IGN_OFF -> empty SCAN in one batch.
	tReplay := t0.Add(3 * time.Minute)
	clk.Set(tReplay)
	handleAt(u1B, tReplay,
		evAt(1, t0, "DOOR", fmt.Sprintf(`{"uid":%q,"r":"I"}`, cards[1])),
		evAt(2, t0.Add(60*time.Second), "IGN_OFF", `{}`),
		evAt(3, tReplay, "SCAN", fmt.Sprintf(`{"id":1,"why":"empty","in":%s,"n":1}`, list(cards[1]))),
	)
	row(`SELECT status, coalesce(started_by, ''), started_at FROM trips WHERE tenant_id = $1 AND id = $2`,
		[]any{b.id, t1ToB}, &st, &startedBy, &startedAt)
	if st != "started" || startedBy != "auto" || startedAt == nil || !startedAt.Equal(t0) {
		t.Fatalf("t1ToB = %s/%s/%v, want started/auto/%v", st, startedBy, startedAt, t0)
	}
	var alertTripID *int64
	row(`SELECT trip_id FROM alerts WHERE tenant_id = $1 AND kind = 'left_on_bus'`, []any{b.id}, &alertTripID)
	if alertTripID == nil || *alertTripID != t1ToB {
		t.Fatalf("School B left_on_bus trip_id = %v, want %d", alertTripID, t1ToB)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'alert'
		AND data->>'kind' = 'left_on_bus' AND user_id = $2`, b.id, att1UserB); n != 1 {
		t.Fatalf("School B attendant left_on_bus push = %d, want 1", n)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'alert'
		AND data->>'kind' = 'left_on_bus' AND user_id = $2`, b.id, b.ownerID); n != 1 {
		t.Fatalf("School B owner left_on_bus push = %d, want 1", n)
	}
}
