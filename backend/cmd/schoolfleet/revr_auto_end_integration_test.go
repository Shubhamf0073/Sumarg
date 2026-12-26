//go:build integration

package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/ingest"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/argon2id"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
	baseconfig "github.com/Shubhamf0073/previa-school-fleet/backend/platform/config"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db/platformdb"
)

// TestRevRAutoEndTwoSchools exercises M8R.29 (docs/05 §1, docs/09 V37, automatic trip end) across two schools:
//   - Order A (to_school live auto-end in StoreEvents): driver posts in-campus fix via POST /positions, riders
//     alight via DOOR (pending), then IGN_OFF + empty 0-card SCAN settles doors, links scan trip_id, ends the trip
//     (ended_by = 'auto', ended_at = max(started_at, scan_at, fix_at)), queues arrived_school for boarded riders,
//     and TripFollowUp.Round queues TRIP_END and runs M8R.14 not_on_bus without touching School B.
//   - Order B (commutative 4G blackout replay): empty 0-card SCAN lands first (trip stays started); later, the
//     assigned attendant (Didi) uploads buffered [outside, campus_before_scan, campus_after_scan] fixes via
//     POST /positions; TripFollowUp.Round auto-ends at the identical commutative ended_at, queuing TRIP_END and
//     arrived_school.
//   - Guards & negative cases: from_school campus-gate yard-start guard (must stay started before departure, then
//     genuine return > 10m after last drop-off auto-ends at return fix with 0 arrived_school / 0 not_dropped),
//     known=false scan, stale campus fix (> 10m before scan), phone-less bus, and cross-school isolation.
func TestRevRAutoEndTwoSchools(t *testing.T) {
	platURL := os.Getenv("TEST_PLATFORM_URL")
	e, a, b := newAuthEnv(t)
	ctx := t.Context()

	// Align fake ingest clock with system clock so POST /api/crew/trips/{id}/positions (clock.System) accepts
	// every fix timestamp in [t0, now] without future-clamping or pre-start rejection.
	now := time.Now().UTC().Truncate(time.Second)
	t0 := now.Add(-32 * time.Minute)
	clk := clock.NewFake(t0.Add(15 * time.Minute))

	const (
		inLat, inLon   = 23.0302, 72.5802 // ~30 m from seedSchool campus (23.03, 72.58; geofence_m = 150)
		outLat, outLon = 23.0450, 72.5950 // ~2.2 km outside campus (> geofence_m + 100 m)
	)

	oa, ob := e.owner(t, a), e.owner(t, b)
	campusA := e.campusOf(t, a)
	campusB := e.campusOf(t, b)

	drvA := e.crewRecord(t, a, a.driverID, "driver")
	install := "install-ae-" + strings.ToLower(randomMobile(t))
	tokDrvA := e.pinSession(t, a, install)

	// Attendant (Didi) in School A for Order B.
	attPhoneA := randomMobile(t)
	pinHash, err := argon2id.Hash(driverPIN)
	if err != nil {
		t.Fatal(err)
	}
	var attUserA, attA int64
	e.q(t, `INSERT INTO users (tenant_id, campus_id, name, mobile, role, pin_hash, must_change_secret)
		VALUES ($1, $2, 'Didi Attendant', $3, 'attendant', $4, false) RETURNING id`,
		&attUserA, a.id, campusA, attPhoneA, pinHash)
	e.q(t, `INSERT INTO crew (tenant_id, user_id, kind) VALUES ($1, $2, 'attendant') RETURNING id`,
		&attA, a.id, attUserA)
	attR := e.do(t, pinCall(a.code, attPhoneA, driverPIN, install+"-att"))
	wantCode(t, "attendant sign-in", attR, http.StatusOK, "")
	tokAttA := attR.body["token"].(string)

	bus1A := e.vehicle(t, oa, campusA, "GJ01AE0001") // Order A (to_school live)
	bus2A := e.vehicle(t, oa, campusA, "GJ01AE0002") // Order B (attendant 4G blackout replay)
	bus3A := e.vehicle(t, oa, campusA, "GJ01AE0003") // from_school yard-start guard + genuine return
	bus4A := e.vehicle(t, oa, campusA, "GJ01AE0004") // known=false scan guard
	bus5A := e.vehicle(t, oa, campusA, "GJ01AE0005") // stale campus fix guard (>10m)
	bus6A := e.vehicle(t, oa, campusA, "GJ01AE0006") // phone-less bus guard
	bus7A := e.vehicle(t, oa, campusA, "GJ01AE0007") // SEV-1 #2: dual-crew teleportation guard
	bus8A := e.vehicle(t, oa, campusA, "GJ01AE0008") // SEV-1 #3: pre-start no_trip DOOR + empty scan batch
	bus9A := e.vehicle(t, oa, campusA, "GJ01AE0009") // SEV-2 #5A: pre-start IGN_OFF turnaround guard
	bus1B := e.vehicle(t, ob, campusB, "GJ01AE0101") // School B isolation

	mkUnit := func(s school, bus int64) ingest.Unit {
		t.Helper()
		u := ingest.Unit{UID: randomUID(t), TenantID: s.id, VehicleID: &bus, Status: "installed"}
		e.q(t, `INSERT INTO bus_units (uid, hw_rev, secret_hash, tenant_id, vehicle_id, status, allocated_at, installed_at)
			VALUES ($1, 'R', 'x', $2, $3, 'installed', $4, $4) RETURNING id`,
			&u.ID, u.UID, s.id, bus, t0.Add(-2*time.Hour))
		return u
	}
	u1A, u2A, u3A := mkUnit(a, bus1A), mkUnit(a, bus2A), mkUnit(a, bus3A)
	u4A, u5A, u6A := mkUnit(a, bus4A), mkUnit(a, bus5A), mkUnit(a, bus6A)
	u7A, u8A, u9A := mkUnit(a, bus7A), mkUnit(a, bus8A), mkUnit(a, bus9A)
	u1B := mkUnit(b, bus1B)

	mkRoute := func(p portal, s school, campus, bus int64, code, dir string) int64 {
		t.Helper()
		r, _ := e.routeOnBus(t, p, campus, bus, code, dir)
		e.exec(t, `UPDATE routes SET planned_start = (($1::timestamptz) AT TIME ZONE 'Asia/Kolkata')::time
			WHERE tenant_id = $2 AND id = $3`, t0, s.id, r)
		return r
	}
	r1A := mkRoute(oa, a, campusA, bus1A, "AE-1", "to_school")
	r2A := mkRoute(oa, a, campusA, bus2A, "AE-2", "to_school")
	r3A := mkRoute(oa, a, campusA, bus3A, "AE-3", "from_school")
	r4A := mkRoute(oa, a, campusA, bus4A, "AE-4", "to_school")
	r5A := mkRoute(oa, a, campusA, bus5A, "AE-5", "to_school")
	r6A := mkRoute(oa, a, campusA, bus6A, "AE-6", "to_school")
	r7A := mkRoute(oa, a, campusA, bus7A, "AE-7", "to_school")
	r8A := mkRoute(oa, a, campusA, bus8A, "AE-8", "to_school")
	r9A := mkRoute(oa, a, campusA, bus9A, "AE-9", "to_school")
	r1B := mkRoute(ob, b, campusB, bus1B, "BE-1", "to_school")

	cards := []string{
		"E2801160600002084A290001",
		"E2801160600002084A290002",
		"E2801160600002084A290003",
		"E2801160600002084A290004",
		"E2801160600002084A290005",
		"E2801160600002084A290006",
		"E2801160600002084A290007",
		"E2801160600002084A290008",
		"E2801160600002084A290009",
		"E2801160600002084A290010",
		"E2801160600002084A290011",
		"E2801160600002084A290012",
	}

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
	_, gA1 := mkStudent(a, campusA, "AE-S1", "Asha One", cards[0], &r1A, nil)
	_, gA2 := mkStudent(a, campusA, "AE-S2", "Dev Two", cards[1], &r1A, nil)
	sA3, gA3 := mkStudent(a, campusA, "AE-S3", "Mira Unboarded", cards[2], &r1A, nil)
	_, gA4 := mkStudent(a, campusA, "AE-S4", "Kiran Four", cards[3], &r2A, nil)
	_, gA5 := mkStudent(a, campusA, "AE-S5", "Neel Five", cards[4], nil, &r3A)
	_, _ = mkStudent(a, campusA, "AE-S6", "Pooja Six", cards[5], &r4A, nil)
	_, _ = mkStudent(a, campusA, "AE-S7", "Rohan Seven", cards[6], &r5A, nil)
	_, _ = mkStudent(a, campusA, "AE-S8", "Tara Eight", cards[7], &r6A, nil)
	_, _ = mkStudent(a, campusA, "AE-S9", "Neha Nine", cards[9], &r7A, nil)
	sA10, gA10 := mkStudent(a, campusA, "AE-S10", "Vivaan Ten", cards[10], &r8A, nil)
	_, _ = mkStudent(a, campusA, "AE-S11", "Zoya Eleven", cards[11], &r9A, nil)
	_, _ = mkStudent(b, campusB, "BE-S1", "B-Rider", cards[8], &r1B, nil)

	mkStartedTrip := func(s school, route, bus, unit int64, drv, att *int64, startedAt time.Time) int64 {
		t.Helper()
		var id int64
		e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, unit_id, driver_crew_id,
			attendant_crew_id, status, started_at, started_by)
			VALUES ($1, $2, ($4::timestamptz AT TIME ZONE 'Asia/Kolkata')::date, $3, $5, $6, $7, 'started', $8, 'auto')
			RETURNING id`, &id, s.id, route, bus, t0, unit, drv, att, startedAt)
		return id
	}
	t1A := mkStartedTrip(a, r1A, bus1A, u1A.ID, &drvA, nil, t0)
	t2A := mkStartedTrip(a, r2A, bus2A, u2A.ID, nil, &attA, t0)
	t3A := mkStartedTrip(a, r3A, bus3A, u3A.ID, &drvA, nil, t0)
	t4A := mkStartedTrip(a, r4A, bus4A, u4A.ID, &drvA, nil, t0)
	t5A := mkStartedTrip(a, r5A, bus5A, u5A.ID, &drvA, nil, t0)
	t6A := mkStartedTrip(a, r6A, bus6A, u6A.ID, nil, nil, t0)
	t7A := mkStartedTrip(a, r7A, bus7A, u7A.ID, &drvA, &attA, t0)
	t8A := mkStartedTrip(a, r8A, bus8A, u8A.ID, &drvA, nil, t0.Add(10*time.Minute))
	t9A := mkStartedTrip(a, r9A, bus9A, u9A.ID, &drvA, nil, t0.Add(10*time.Minute))
	t1B := mkStartedTrip(b, r1B, bus1B, u1B.ID, nil, nil, t0)

	plat, err := platformdb.Open(ctx, baseconfig.Secret(platURL), db.Options{Name: "test-revr-autoend", MaxConns: 4})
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
	postFixes := func(tok, inst string, tripID int64, fixes ...map[string]any) {
		t.Helper()
		r := e.do(t, crewPost(tok, inst, crewTripPath(tripID, "positions"), map[string]any{"fixes": fixes}))
		wantCode(t, "crew positions", r, http.StatusOK, "")
		if int(r.body["stored"].(float64)) != len(fixes) {
			t.Fatalf("stored = %v, want %d (raw: %s)", r.body["stored"], len(fixes), r.raw)
		}
	}
	fix := func(at time.Time, lat, lon float64) map[string]any {
		return map[string]any{"at": at.Format(time.RFC3339), "lat": lat, "lon": lon, "accuracy_m": 12.0}
	}

	// Keep School B running with a boarded student (no 0-card scan) so isolation checks have active rows in B.
	handleAt(u1B, t0.Add(time.Minute), evAt(1, t0.Add(time.Minute), "DOOR", fmt.Sprintf(`{"uid":%q,"r":"I"}`, cards[8])))

	// ─── 1. Order A: to_school live auto-end via StoreEvents post-commit ────────
	handleAt(u1A, t0.Add(4*time.Minute),
		evAt(1, t0.Add(2*time.Minute), "DOOR", fmt.Sprintf(`{"uid":%q,"r":"I"}`, cards[0])),
		evAt(2, t0.Add(3*time.Minute), "DOOR", fmt.Sprintf(`{"uid":%q,"r":"I"}`, cards[1])),
		evAt(3, t0.Add(4*time.Minute), "SCAN", fmt.Sprintf(`{"id":1,"why":"stop","in":%s,"n":2,"emp":0}`, list(cards[0], cards[1]))),
	)
	fixA := t0.Add(10 * time.Minute)
	postFixes(tokDrvA, install, t1A, fix(fixA, inLat, inLon))

	scanA := t0.Add(14 * time.Minute)
	handleAt(u1A, scanA,
		evAt(4, t0.Add(11*time.Minute), "DOOR", fmt.Sprintf(`{"uid":%q,"r":"O"}`, cards[0])),
		evAt(5, t0.Add(11*time.Minute), "DOOR", fmt.Sprintf(`{"uid":%q,"r":"O"}`, cards[1])),
		evAt(6, t0.Add(12*time.Minute), "IGN_OFF", `{}`),
		evAt(7, scanA, "SCAN", `{"id":2,"why":"empty","in":[],"n":0,"emp":1}`),
	)

	var st, endedBy string
	var endedAt *time.Time
	row(`SELECT status, coalesce(ended_by, ''), ended_at FROM trips WHERE tenant_id = $1 AND id = $2`,
		[]any{a.id, t1A}, &st, &endedBy, &endedAt)
	if st != "completed" || endedBy != "auto" || endedAt == nil || !endedAt.Equal(scanA) {
		t.Fatalf("Order A t1A = %s/%s/%v, want completed/auto/%v", st, endedBy, endedAt, scanA)
	}
	if n := e.count(t, `SELECT count(*) FROM boardings WHERE tenant_id = $1 AND trip_id = $2
		AND kind = 'alight' AND method = 'door' AND voided_at IS NULL`, a.id, t1A); n != 2 {
		t.Fatalf("Order A settled alight boardings = %d, want 2", n)
	}
	var scanTripID *int64
	row(`SELECT trip_id FROM unit_events WHERE tenant_id = $1 AND unit_id = $2 AND seq = 7`,
		[]any{a.id, u1A.ID}, &scanTripID)
	if scanTripID == nil || *scanTripID != t1A {
		t.Fatalf("Order A empty SCAN trip_id = %v, want %d", scanTripID, t1A)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'arrived_school'
		AND (data->>'trip_id')::bigint = $2 AND guardian_id IN ($3, $4)`, a.id, t1A, gA1, gA2); n != 2 {
		t.Fatalf("Order A arrived_school pushes for boarded guardians = %d, want 2", n)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'arrived_school'
		AND (data->>'trip_id')::bigint = $2 AND guardian_id = $3`, a.id, t1A, gA3); n != 0 {
		t.Fatalf("Order A arrived_school push for unboarded guardian = %d, want 0", n)
	}

	clk.Set(scanA.Add(time.Minute))
	if _, err := f.Round(ctx); err != nil {
		t.Fatalf("Order A FollowUp round: %v", err)
	}
	if n := e.count(t, `SELECT count(*) FROM unit_commands WHERE unit_id = $1 AND cmd->>'type' = 'TRIP_END'
		AND cmd->'p'->>'trip' = $2::bigint::text`, u1A.ID, t1A); n != 1 {
		t.Fatalf("Order A TRIP_END command = %d, want 1", n)
	}
	if n := e.count(t, `SELECT count(*) FROM trip_not_boarded WHERE tenant_id = $1 AND trip_id = $2
		AND student_id = $3`, a.id, t1A, sA3); n != 1 {
		t.Fatalf("Order A M8R.14 trip_not_boarded for sA3 = %d, want 1", n)
	}
	if n := e.count(t, `SELECT count(*) FROM alerts WHERE tenant_id = $1 AND kind = 'not_on_bus' AND trip_id = $2`,
		a.id, t1A); n != 1 {
		t.Fatalf("Order A M8R.14 not_on_bus alert = %d, want 1", n)
	}

	// ─── 2. Order B: Commutative 4G-blackout replay via attendant (Didi) phone ───
	scanB := t0.Add(14 * time.Minute)
	handleAt(u2A, scanB,
		evAt(1, t0.Add(2*time.Minute), "DOOR", fmt.Sprintf(`{"uid":%q,"r":"I"}`, cards[3])),
		evAt(2, t0.Add(11*time.Minute), "DOOR", fmt.Sprintf(`{"uid":%q,"r":"O"}`, cards[3])),
		evAt(3, t0.Add(12*time.Minute), "IGN_OFF", `{}`),
		evAt(4, scanB, "SCAN", `{"id":1,"why":"empty","in":[],"n":0,"emp":1}`),
	)
	row(`SELECT status FROM trips WHERE tenant_id = $1 AND id = $2`, []any{a.id, t2A}, &st)
	if st != "started" {
		t.Fatalf("Order B t2A before phone upload = %s, want started", st)
	}

	postFixes(tokAttA, install+"-att", t2A,
		fix(t0.Add(5*time.Minute), outLat, outLon),
		fix(t0.Add(10*time.Minute), inLat, inLon),
		fix(t0.Add(15*time.Minute), inLat, inLon),
	)
	clk.Set(scanB.Add(2 * time.Minute))
	fr, err := f.Round(ctx)
	if err != nil {
		t.Fatalf("Order B FollowUp round: %v", err)
	}
	if fr.AutoEnded < 1 {
		t.Fatalf("Order B AutoEnded = %d, want >= 1", fr.AutoEnded)
	}
	row(`SELECT status, coalesce(ended_by, ''), ended_at FROM trips WHERE tenant_id = $1 AND id = $2`,
		[]any{a.id, t2A}, &st, &endedBy, &endedAt)
	if st != "completed" || endedBy != "auto" || endedAt == nil || !endedAt.Equal(scanB) {
		t.Fatalf("Order B t2A = %s/%s/%v, want completed/auto/%v (commutative with Order A)", st, endedBy, endedAt, scanB)
	}
	if n := e.count(t, `SELECT count(*) FROM unit_commands WHERE unit_id = $1 AND cmd->>'type' = 'TRIP_END'
		AND cmd->'p'->>'trip' = $2::bigint::text`, u2A.ID, t2A); n != 1 {
		t.Fatalf("Order B TRIP_END command = %d, want 1", n)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'arrived_school'
		AND (data->>'trip_id')::bigint = $2 AND guardian_id = $3`, a.id, t2A, gA4); n != 1 {
		t.Fatalf("Order B arrived_school push = %d, want 1", n)
	}

	// ─── 3a. Campus-gate yard-start guard & afternoon from_school genuine return ───
	handleAt(u3A, t0.Add(2*time.Minute),
		evAt(1, t0.Add(time.Minute), "SCAN", `{"id":1,"why":"camp","in":[],"n":0,"emp":1}`),
		evAt(2, t0.Add(2*time.Minute), "SCAN", `{"id":2,"why":"empty","in":[],"n":0,"emp":1}`),
	)
	postFixes(tokDrvA, install, t3A, fix(t0.Add(2*time.Minute), inLat, inLon))
	if _, err := f.Round(ctx); err != nil {
		t.Fatalf("yard-start guard round: %v", err)
	}
	row(`SELECT status FROM trips WHERE tenant_id = $1 AND id = $2`, []any{a.id, t3A}, &st)
	if st != "started" {
		t.Fatalf("from_school yard-start t3A = %s, want started", st)
	}

	// Depart campus, board & drop sA5 at last stop (0-card stop scan S), then return to campus > 10m after S.
	handleAt(u3A, t0.Add(5*time.Minute),
		evAt(3, t0.Add(4*time.Minute), "DOOR", fmt.Sprintf(`{"uid":%q,"r":"I"}`, cards[4])),
		evAt(4, t0.Add(5*time.Minute), "SCAN", fmt.Sprintf(`{"id":3,"why":"dep","in":%s,"n":1,"emp":0}`, list(cards[4]))),
	)
	postFixes(tokDrvA, install, t3A, fix(t0.Add(10*time.Minute), outLat, outLon))
	handleAt(u3A, t0.Add(15*time.Minute),
		evAt(5, t0.Add(14*time.Minute), "DOOR", fmt.Sprintf(`{"uid":%q,"r":"O"}`, cards[4])),
		evAt(6, t0.Add(15*time.Minute), "SCAN", fmt.Sprintf(`{"id":4,"why":"stop","pv":3,"out":%s,"n":0,"emp":1}`, list(cards[4]))),
	)
	fixReturn := t0.Add(30 * time.Minute) // 15 min (> 10 min) after scan S
	postFixes(tokDrvA, install, t3A, fix(fixReturn, inLat, inLon))

	clk.Set(fixReturn.Add(time.Minute))
	if _, err := f.Round(ctx); err != nil {
		t.Fatalf("from_school return round: %v", err)
	}
	row(`SELECT status, coalesce(ended_by, ''), ended_at FROM trips WHERE tenant_id = $1 AND id = $2`,
		[]any{a.id, t3A}, &st, &endedBy, &endedAt)
	if st != "completed" || endedBy != "auto" || endedAt == nil || !endedAt.Equal(fixReturn) {
		t.Fatalf("from_school return t3A = %s/%s/%v, want completed/auto/%v", st, endedBy, endedAt, fixReturn)
	}
	if n := e.count(t, `SELECT count(*) FROM unit_commands WHERE unit_id = $1 AND cmd->>'type' = 'TRIP_END'
		AND cmd->'p'->>'trip' = $2::bigint::text`, u3A.ID, t3A); n != 1 {
		t.Fatalf("from_school TRIP_END command = %d, want 1", n)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'arrived_school'
		AND (data->>'trip_id')::bigint = $2 AND guardian_id = $3`, a.id, t3A, gA5); n != 0 {
		t.Fatalf("from_school arrived_school push = %d, want 0", n)
	}
	if n := e.count(t, `SELECT count(*) FROM alerts WHERE tenant_id = $1 AND kind = 'not_dropped'
		AND trip_id = $2`, a.id, t3A); n != 0 {
		t.Fatalf("from_school not_dropped alerts = %d, want 0", n)
	}

	// ─── 3b. known=false scan, stale campus fix (>10m), phone-less bus, and School B isolation ───
	// Bus 4A: pv unknown -> scan_cards IS NULL (known = false) + in-campus fix -> must stay started.
	postFixes(tokDrvA, install, t4A, fix(t0.Add(3*time.Minute), inLat, inLon))
	handleAt(u4A, t0.Add(4*time.Minute),
		evAt(1, t0.Add(time.Minute), "DOOR", fmt.Sprintf(`{"uid":%q,"r":"I"}`, cards[5])),
		evAt(2, t0.Add(2*time.Minute), "DOOR", fmt.Sprintf(`{"uid":%q,"r":"O"}`, cards[5])),
		evAt(3, t0.Add(4*time.Minute), "SCAN", `{"id":1,"why":"stop","pv":99,"in":[],"n":0,"emp":1}`),
	)

	// Bus 5A: campus fix at +3m, empty scan at +15m (12m > 10m stale) -> must stay started.
	postFixes(tokDrvA, install, t5A, fix(t0.Add(3*time.Minute), inLat, inLon))
	handleAt(u5A, t0.Add(15*time.Minute),
		evAt(1, t0.Add(time.Minute), "DOOR", fmt.Sprintf(`{"uid":%q,"r":"I"}`, cards[6])),
		evAt(2, t0.Add(2*time.Minute), "DOOR", fmt.Sprintf(`{"uid":%q,"r":"O"}`, cards[6])),
		evAt(3, t0.Add(15*time.Minute), "SCAN", `{"id":1,"why":"empty","in":[],"n":0,"emp":1}`),
	)

	// Bus 6A: phone-less bus (zero trip_crew_positions) + empty 0-card scan -> must stay started.
	handleAt(u6A, t0.Add(4*time.Minute),
		evAt(1, t0.Add(time.Minute), "DOOR", fmt.Sprintf(`{"uid":%q,"r":"I"}`, cards[7])),
		evAt(2, t0.Add(2*time.Minute), "DOOR", fmt.Sprintf(`{"uid":%q,"r":"O"}`, cards[7])),
		evAt(3, t0.Add(4*time.Minute), "SCAN", `{"id":1,"why":"empty","in":[],"n":0,"emp":1}`),
	)

	if _, err := f.Round(ctx); err != nil {
		t.Fatalf("negative guards round: %v", err)
	}
	for _, tc := range []struct {
		name string
		s    school
		trip int64
	}{
		{"known=false", a, t4A},
		{"stale campus fix", a, t5A},
		{"phone-less bus", a, t6A},
		{"School B isolation", b, t1B},
	} {
		row(`SELECT status FROM trips WHERE tenant_id = $1 AND id = $2`, []any{tc.s.id, tc.trip}, &st)
		if st != "started" {
			t.Fatalf("%s trip %d status = %s, want started", tc.name, tc.trip, st)
		}
	}
	if n := e.count(t, `SELECT count(*) FROM unit_commands WHERE unit_id = $1 AND cmd->>'type' = 'TRIP_END'`,
		u1B.ID); n != 0 {
		t.Fatalf("School B TRIP_END commands = %d, want 0", n)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'arrived_school'`,
		b.id); n != 0 {
		t.Fatalf("School B arrived_school pushes = %d, want 0", n)
	}
	if n := e.count(t, `SELECT count(*) FROM alerts WHERE tenant_id = $1 AND kind = 'not_on_bus'`,
		b.id); n != 0 {
		t.Fatalf("School B not_on_bus alerts = %d, want 0", n)
	}

	// ─── 4. /break SEV-1 #2: Dual-crew teleportation guard ───────────────────────
	// Bus 7A has both driver and attendant: Didi's office fix inside campus is contradicted by Driver's highway fix.
	postFixes(tokAttA, install+"-att", t7A, fix(t0.Add(9*time.Minute), inLat, inLon))
	postFixes(tokDrvA, install, t7A, fix(t0.Add(11*time.Minute), outLat, outLon))
	handleAt(u7A, t0.Add(10*time.Minute),
		evAt(1, t0.Add(2*time.Minute), "DOOR", fmt.Sprintf(`{"uid":%q,"r":"I"}`, cards[9])),
		evAt(2, t0.Add(8*time.Minute), "DOOR", fmt.Sprintf(`{"uid":%q,"r":"O"}`, cards[9])),
		evAt(3, t0.Add(10*time.Minute), "SCAN", `{"id":1,"why":"stop","in":[],"n":0,"emp":1}`),
	)
	if _, err := f.Round(ctx); err != nil {
		t.Fatalf("SEV-1 #2 dual-crew round: %v", err)
	}
	row(`SELECT status FROM trips WHERE tenant_id = $1 AND id = $2`, []any{a.id, t7A}, &st)
	if st != "started" {
		t.Fatalf("SEV-1 #2 dual-crew t7A status = %s, want started", st)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'arrived_school'
		AND (data->>'trip_id')::bigint = $2`, a.id, t7A); n != 0 {
		t.Fatalf("SEV-1 #2 dual-crew arrived_school pushes = %d, want 0", n)
	}
	if n := e.count(t, `SELECT count(*) FROM unit_commands WHERE unit_id = $1 AND cmd->>'type' = 'TRIP_END'`,
		u7A.ID); n != 0 {
		t.Fatalf("SEV-1 #2 dual-crew TRIP_END commands = %d, want 0", n)
	}

	// ─── 5. /break SEV-1 #3: Pre-start no_trip DOOR + empty scan in one batch ───
	// t8A has planned_start = t0 and started_at = t0 + 10m; in-campus fix at +14m; batch at +15m has pre-start DOOR.
	postFixes(tokDrvA, install, t8A, fix(t0.Add(14*time.Minute), inLat, inLon))
	handleAt(u8A, t0.Add(15*time.Minute),
		evAt(1, t0.Add(2*time.Minute), "DOOR", fmt.Sprintf(`{"uid":%q,"r":"I"}`, cards[10])),
		evAt(2, t0.Add(13*time.Minute), "IGN_OFF", `{}`),
		evAt(3, t0.Add(15*time.Minute), "SCAN", `{"id":1,"why":"empty","in":[],"n":0,"emp":1}`),
	)
	row(`SELECT status FROM trips WHERE tenant_id = $1 AND id = $2`, []any{a.id, t8A}, &st)
	if st != "started" {
		t.Fatalf("SEV-1 #3 t8A before FollowUp recheck = %s, want started (deferred)", st)
	}

	clk.Set(now)
	if _, err := f.Round(ctx); err != nil {
		t.Fatalf("SEV-1 #3 FollowUp round: %v", err)
	}
	if n := e.count(t, `SELECT count(*) FROM boardings WHERE tenant_id = $1 AND trip_id = $2
		AND student_id = $3 AND kind = 'board' AND method = 'door' AND voided_at IS NULL`, a.id, t8A, sA10); n != 1 {
		t.Fatalf("SEV-1 #3 rechecked DOOR board = %d, want 1", n)
	}
	row(`SELECT status, coalesce(ended_by, '') FROM trips WHERE tenant_id = $1 AND id = $2`,
		[]any{a.id, t8A}, &st, &endedBy)
	if st != "completed" || endedBy != "auto" {
		t.Fatalf("SEV-1 #3 t8A = %s/%s, want completed/auto", st, endedBy)
	}
	if n := e.count(t, `SELECT count(*) FROM unit_commands WHERE unit_id = $1 AND cmd->>'type' = 'TRIP_END'
		AND cmd->'p'->>'trip' = $2::bigint::text`, u8A.ID, t8A); n != 1 {
		t.Fatalf("SEV-1 #3 TRIP_END command = %d, want 1", n)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'arrived_school'
		AND (data->>'trip_id')::bigint = $2 AND guardian_id = $3`, a.id, t8A, gA10); n != 1 {
		t.Fatalf("SEV-1 #3 arrived_school push = %d, want 1", n)
	}

	// ─── 6. /break SEV-2 #5A: Pre-start IGN_OFF turnaround guard ────────────────
	// t9A started at t0 + 10m; IGN_OFF at +9m (before started_at) makes the +11m empty scan pre-start -> ignored.
	postFixes(tokDrvA, install, t9A, fix(t0.Add(11*time.Minute), inLat, inLon))
	handleAt(u9A, t0.Add(11*time.Minute),
		evAt(1, t0.Add(9*time.Minute), "IGN_OFF", `{}`),
		evAt(2, t0.Add(10*time.Minute+30*time.Second), "DOOR", fmt.Sprintf(`{"uid":%q,"r":"I"}`, cards[11])),
		evAt(3, t0.Add(11*time.Minute), "SCAN", `{"id":1,"why":"empty","in":[],"n":0,"emp":1}`),
	)
	if _, err := f.Round(ctx); err != nil {
		t.Fatalf("SEV-2 #5A round: %v", err)
	}
	row(`SELECT status FROM trips WHERE tenant_id = $1 AND id = $2`, []any{a.id, t9A}, &st)
	if st != "started" {
		t.Fatalf("SEV-2 #5A pre-start IGN_OFF t9A status = %s, want started", st)
	}

	// ─── 7. /hack HIGH #1: Deactivated / unassigned crew GPS fixes ignored ──────
	// On t7A (Section 4), Driver now returns to campus (+13m) while Attendant posts a contradicting highway fix (+14m);
	// t7A stays started while Attendant is active, then auto-ends once Attendant is deactivated (her stale/poisoning
	// fixes are excluded by TripCrewPositionsForAutoEnd & RunningTripsToAutoEnd).
	postFixes(tokDrvA, install, t7A, fix(t0.Add(13*time.Minute), inLat, inLon))
	postFixes(tokAttA, install+"-att", t7A, fix(t0.Add(14*time.Minute), outLat, outLon))
	handleAt(u7A, t0.Add(15*time.Minute),
		evAt(4, t0.Add(15*time.Minute), "SCAN", `{"id":2,"why":"stop","in":[],"n":0,"emp":1}`),
	)
	if _, err := f.Round(ctx); err != nil {
		t.Fatalf("HIGH #1 active-contradiction round: %v", err)
	}
	row(`SELECT status FROM trips WHERE tenant_id = $1 AND id = $2`, []any{a.id, t7A}, &st)
	if st != "started" {
		t.Fatalf("HIGH #1 t7A while attendant active & outside = %s, want started", st)
	}
	e.exec(t, `UPDATE users SET is_active = false WHERE tenant_id = $1 AND id = $2`, a.id, attUserA)
	clk.Set(t0.Add(16 * time.Minute))
	if _, err := f.Round(ctx); err != nil {
		t.Fatalf("HIGH #1 post-deactivation round: %v", err)
	}
	row(`SELECT status, coalesce(ended_by, '') FROM trips WHERE tenant_id = $1 AND id = $2`,
		[]any{a.id, t7A}, &st, &endedBy)
	if st != "completed" || endedBy != "auto" {
		t.Fatalf("HIGH #1 t7A after attendant deactivation = %s/%s, want completed/auto", st, endedBy)
	}
}
