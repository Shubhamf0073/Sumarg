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
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/locks"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
	baseconfig "github.com/Shubhamf0073/previa-school-fleet/backend/platform/config"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db/platformdb"
)

// M8R.13 on the real database, two schools issuing the same UHF EPCs. School A's to-school trip (with an
// attendant): its "arrived with" list follows its last moving scan; after the trip ends, an empty-bus scan finding a
// card raises one left_on_bus alert (high) pushed to the desk and the attendant, and the 10-min scan updates it
// without a second alert or push. School B's from-school trip (driver only): a campus scan before the start joins
// its departure list once the follow-up runs, the scans while it runs are added as they come, and an empty-bus scan
// pushes its driver. M8R.13a: a second ignition-off within the hour folds into A's open alert, a scan after it is
// resolved raises a new one, B's two concurrent empty-bus scans make one alert, and the attached campus scans carry
// the trip so the follow-up reads them once. The portal shows each school only its own trip's lists.
func TestRevRListsTwoSchools(t *testing.T) {
	platURL := os.Getenv("TEST_PLATFORM_URL")
	e, a, b := newAuthEnv(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	t0 := now.Add(-20 * time.Minute)
	cards := []string{"E2801160600002084A1B2D01", "E2801160600002084A1B2D02", "E2801160600002084A1B2D03"}
	const stray = "E2801160600002084A1B2DFF" // no student's

	type side struct {
		s        school
		owner    portal
		bus      int64
		trip     int64
		crewUser int64 // the attendant (A) / driver (B) user
		students []int64
		unit     ingest.Unit
	}
	setup := func(s school, reg, dir, crewKind string) side {
		t.Helper()
		x := side{s: s, owner: e.owner(t, s)}
		campus := e.campusOf(t, s)
		x.bus = e.vehicle(t, x.owner, campus, reg)
		route, _ := e.routeOnBus(t, x.owner, campus, x.bus, "R-01", dir)
		crew := e.crewWithUser(t, s, crewKind, nil)
		e.q(t, `SELECT user_id FROM crew WHERE tenant_id = $1 AND id = $2`, &x.crewUser, s.id, crew)
		col, routeCol := "attendant_crew_id", "to_route_id"
		if crewKind == "driver" {
			col = "driver_crew_id"
		}
		if dir == "from_school" {
			routeCol = "from_route_id"
		}
		// A's trip started before the first scan; B's 15 min ago — after its first campus scan.
		started := map[string]time.Time{"to_school": t0.Add(-10 * time.Minute), "from_school": now.Add(-15 * time.Minute)}[dir]
		e.exec(t, `UPDATE routes SET planned_start = (($1::timestamptz) AT TIME ZONE 'Asia/Kolkata')::time
			WHERE tenant_id = $2 AND id = $3`, started, s.id, route)
		e.q(t, fmt.Sprintf(`INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, %s, status, started_at,
			started_by) VALUES ($1, $2, ($4::timestamptz AT TIME ZONE 'Asia/Kolkata')::date, $3, $5, 'started', $4,
			'admin') RETURNING id`, col), &x.trip, s.id, route, x.bus, started, crew)
		for i, c := range cards {
			var id int64
			e.q(t, fmt.Sprintf(`INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, %s)
				VALUES ($1, $2, $3, $4, 'Grade 5', $5) RETURNING id`, routeCol), &id, s.id, campus,
				fmt.Sprintf("L-%d", i+1), fmt.Sprintf("Student-%d", i+1), route)
			e.exec(t, `INSERT INTO rfid_cards (tenant_id, student_id, uid, issued_at)
				VALUES ($1, $2, $3, now() - interval '1 day')`, s.id, id, c)
			x.students = append(x.students, id)
		}
		x.unit = ingest.Unit{UID: randomUID(t), TenantID: s.id, VehicleID: &x.bus, Status: "installed"}
		e.q(t, `INSERT INTO bus_units (uid, hw_rev, secret_hash, tenant_id, vehicle_id, status, allocated_at, installed_at)
			VALUES ($1, 'R', 'x', $2, $3, 'installed', now() - interval '2 hours', now() - interval '2 hours')
			RETURNING id`, &x.unit.ID, x.unit.UID, s.id, x.bus)
		return x
	}
	A := setup(a, "GJ01RL0012", "to_school", "attendant")
	B := setup(b, "GJ01RL0034", "from_school", "driver")

	plat, err := platformdb.Open(ctx, baseconfig.Secret(platURL), db.Options{Name: "test-revr-lists", MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(plat.Close)
	store := ingest.DBPipeline{DB: func(ctx2 context.Context, fn func(pgx.Tx) error) error {
		return platformdb.InPlatform(ctx2, plat, fn)
	}, FilesDir: t.TempDir()}
	p := ingest.NewPipeline(store, clock.System{}, slog.New(slog.DiscardHandler))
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
	list := func(c ...string) string { return `["` + strings.Join(c, `","`) + `"]` }

	// School A: two stops, then the trip ends at the campus with Student-2 still on board.
	ride := []string{
		ev(1, 0, "STOPPED", `{}`),
		ev(2, 5, "DOOR", fmt.Sprintf(`{"uid":%q,"r":"I"}`, cards[0])),
		ev(3, 30, "MOVING", `{}`),
		ev(4, 60, "SCAN", fmt.Sprintf(`{"id":1,"why":"stop","in":%s,"n":2}`, list(cards[0], cards[1]))),
		ev(5, 120, "STOPPED", `{}`),
		ev(6, 125, "DOOR", fmt.Sprintf(`{"uid":%q,"r":"O"}`, cards[0])),
		ev(7, 150, "MOVING", `{}`),
		ev(8, 180, "SCAN", fmt.Sprintf(`{"id":2,"why":"stop","pv":1,"out":%s,"n":1}`, list(cards[0]))),
	}
	handle(A.unit, ride...)
	e.exec(t, `UPDATE trips SET status = 'completed', ended_at = $1, ended_by = 'admin' WHERE tenant_id = $2 AND id = $3`,
		t0.Add(200*time.Second), a.id, A.trip)
	empty1 := ev(10, 330, "SCAN", fmt.Sprintf(`{"id":3,"why":"empty","in":%s,"n":1}`, list(cards[1])))
	empty2 := ev(11, 810, "SCAN", fmt.Sprintf(`{"id":4,"why":"empty","in":%s,"n":2}`, list(cards[1], stray)))
	handle(A.unit, ev(9, 210, "IGN_OFF", `{}`), empty1)

	alerts := func(x side) string {
		t.Helper()
		var out string
		e.q(t, `SELECT coalesce(string_agg(kind || ' ' || severity || ' trip=' || coalesce(trip_id = $2, false)
				|| ' student=' || coalesce(student_id::text, '-') || ' scans=' || (details->>'scans')
				|| ' unknown=' || (details->>'unknown_cards'), '; ' ORDER BY id), '')
			FROM alerts WHERE tenant_id = $1 AND kind = 'left_on_bus'`, &out, x.s.id, x.trip)
		return out
	}
	pushes := func(x side) (crew, total int) {
		t.Helper()
		crew = e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'alert'
			AND user_id = $2 AND data->>'kind' = 'left_on_bus'`, x.s.id, x.crewUser)
		total = e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'alert'
			AND data->>'kind' = 'left_on_bus'`, x.s.id)
		return crew, total
	}
	wantA := fmt.Sprintf("left_on_bus high trip=true student=%d scans=1 unknown=0", A.students[1])
	if got := alerts(A); got != wantA {
		t.Fatalf("school A after the 2-min scan:\n got %s\nwant %s", got, wantA)
	}
	crewA, totalA := pushes(A)
	if crewA != 1 || totalA < 2 {
		t.Fatalf("school A pushes: attendant %d, all %d; want 1 and the desk too", crewA, totalA)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'alert'
		AND data->>'kind' = 'left_on_bus' AND user_id IN (SELECT id FROM users WHERE tenant_id = $1
		AND role IN ('owner', 'admin', 'transport_manager'))`, a.id); n < 1 {
		t.Fatal("school A: the transport desk wasn't pushed")
	}
	// The 10-min scan of the same ignition-off still finds Student-2's card and a stray one: same alert, no push.
	handle(A.unit, empty2)
	handle(A.unit, append(ride, ev(9, 210, "IGN_OFF", `{}`), empty1, empty2)...) // resend: nothing new
	wantA = "left_on_bus high trip=true student=" + fmt.Sprint(A.students[1]) + " scans=2 unknown=1"
	if got := alerts(A); got != wantA {
		t.Fatalf("school A after the 10-min scan:\n got %s\nwant %s", got, wantA)
	}
	if c, n := pushes(A); c != crewA || n != totalA {
		t.Fatalf("school A pushes after the 10-min scan: %d/%d, want %d/%d", c, n, crewA, totalA)
	}

	// M8R.13a: a second ignition-off within the hour of the first, while its alert is open, is folded into it.
	handle(A.unit, ev(12, 900, "IGN_OFF", `{}`),
		ev(13, 960, "SCAN", fmt.Sprintf(`{"id":5,"why":"empty","in":%s,"n":1}`, list(cards[1]))))
	wantA = "left_on_bus high trip=true student=" + fmt.Sprint(A.students[1]) + " scans=3 unknown=0"
	if got := alerts(A); got != wantA {
		t.Fatalf("school A after a second ignition-off:\n got %s\nwant %s", got, wantA)
	}
	if c, n := pushes(A); c != crewA || n != totalA {
		t.Fatalf("school A pushes after a second ignition-off: %d/%d, want %d/%d", c, n, crewA, totalA)
	}
	// Once staff resolve it, a later empty-bus scan that still finds the card raises a new alert and pushes again.
	e.exec(t, `UPDATE alerts SET status = 'resolved' WHERE tenant_id = $1 AND kind = 'left_on_bus'`, a.id)
	handle(A.unit, ev(14, 1080, "SCAN", fmt.Sprintf(`{"id":6,"why":"empty","in":%s,"n":1}`, list(cards[1]))))
	wantA += fmt.Sprintf("; left_on_bus high trip=true student=%d scans=1 unknown=0", A.students[1])
	if got := alerts(A); got != wantA {
		t.Fatalf("school A after resolving and a later scan:\n got %s\nwant %s", got, wantA)
	}
	if c, n := pushes(A); c != 2*crewA || n != 2*totalA {
		t.Fatalf("school A pushes after the new alert: %d/%d, want %d/%d", c, n, 2*crewA, 2*totalA)
	}

	// School B: a campus scan before the trip started (stored with no trip) while Student-3 is already marked on
	// board; the follow-up attaches it to the trip once started; then the second campus scan and moving off.
	lists := func(x side) string {
		t.Helper()
		var out string
		e.q(t, `SELECT coalesce(string_agg(kind || ':' || cardinality(student_ids) || ':' || unknown_cards, ' '
				ORDER BY at, id), '') FROM trip_scan_lists WHERE tenant_id = $1 AND trip_id = $2`, &out, x.s.id, x.trip)
		return out
	}
	handle(B.unit, ev(1, 60, "SCAN", fmt.Sprintf(`{"id":1,"why":"camp","in":%s,"n":1}`, list(cards[0]))))
	e.exec(t, `INSERT INTO boardings (tenant_id, trip_id, student_id, kind, method, at, source_key, by_user_id)
		VALUES ($1, $2, $3, 'board', 'manual', $4, 'app:test:pre-start', $5)`, b.id, B.trip, B.students[2],
		t0.Add(30*time.Second), B.crewUser)
	if got := lists(B); got != "" {
		t.Fatalf("school B lists before the follow-up: %s", got)
	}
	f := ingest.NewTripFollowUp(ingest.InPlatform(e.plat), clock.System{}, slog.New(slog.DiscardHandler), nil)
	if r, err := f.Round(ctx); err != nil || r.Campus < 1 {
		t.Fatalf("follow-up: %+v, %v", r, err)
	}
	if r, err := f.Round(ctx); err != nil || r.Campus != 0 {
		t.Fatalf("second follow-up re-read the attached campus scan: %+v, %v", r, err) // M8R.13a
	}
	if got := lists(B); got != "camp:1:0" {
		t.Fatalf("school B lists after the follow-up: %s", got)
	}
	// The second campus scan misses Student-3: the attached pre-start scan isn't the trip's previous scan (human
	// decision 2026-12-23), so this is a first absence — no drop.
	handle(B.unit,
		ev(2, 360, "SCAN", fmt.Sprintf(`{"id":2,"why":"camp","pv":1,"in":%s,"n":2}`, list(cards[1]))),
		ev(3, 400, "MOVING", `{}`),
		ev(4, 420, "SCAN", fmt.Sprintf(`{"id":3,"why":"dep","pv":2,"in":%s,"n":3}`, list(cards[2]))),
	)
	if got := lists(B); got != "camp:1:0 camp:2:0 dep:3:0" {
		t.Fatalf("school B lists: %s", got)
	}
	if n := e.count(t, `SELECT count(*) FROM boardings WHERE tenant_id = $1 AND student_id = $2 AND voided_at IS NULL`,
		b.id, B.students[2]); n != 1 {
		t.Fatalf("school B: Student-3 has %d boardings, want only the pre-start mark (no drop from the campus scan)", n)
	}
	if n := e.count(t, `SELECT count(*) FROM unit_events WHERE tenant_id = $1 AND kind = 'SCAN'
		AND d->>'why' IN ('camp', 'dep') AND trip_id IS DISTINCT FROM $2`, b.id, B.trip); n != 0 {
		t.Fatalf("school B: %d campus scans without the trip", n)
	}
	if got := lists(A); got != "arrived:1:0" {
		t.Fatalf("school A lists: %s", got)
	}
	// Two empty-bus scans (no IGN_OFF on record, a stray card: no student lock) reaching two ingest processes at
	// once: the test holds the bus's left_on_bus lock until both wait on it, then lets them go — one alert of two
	// scans (M8R.13a).
	hold, err := plat.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hold.Rollback(context.Background()) }) // before plat.Close, if the test stops early
	if _, err := hold.Exec(ctx, `SELECT pg_advisory_xact_lock($1, $2)`, locks.SpaceBusLeftOnBus,
		locks.BusLeftOnBus(B.bus)); err != nil {
		t.Fatal(err)
	}
	p2 := ingest.NewPipeline(store, clock.System{}, slog.New(slog.DiscardHandler))
	errs := make(chan error, 2)
	for i, pp := range []*ingest.Pipeline{p, p2} {
		go func() {
			body := fmt.Sprintf(`{"v":1,"did":%q,"fw":"0.2.0","recs":[],"evs":[%s]}`, B.unit.UID,
				ev(int64(5+i), 900+5*i, "SCAN", fmt.Sprintf(`{"id":%d,"why":"empty","in":%s,"n":1}`, 4+i, list(stray))))
			errs <- pp.Handle(ctx, ingest.Message{Unit: B.unit, Channel: ingest.ChanTelemetry, Payload: []byte(body),
				Received: now})
		}()
	}
	waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	for e.count(t, `SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND NOT granted
		AND classid = $1 AND objid = $2`, locks.SpaceBusLeftOnBus, locks.BusLeftOnBus(B.bus)) < 2 {
		if waitCtx.Err() != nil {
			t.Fatal("school B: the two scans never both waited on the bus's left_on_bus lock")
		}
	}
	cancel()
	if err := hold.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if n := e.count(t, `SELECT count(*) FROM alerts WHERE tenant_id = $1 AND kind = 'left_on_bus'
		AND details->>'scans' = '2'`, b.id); n != 1 || e.count(t, `SELECT count(*) FROM alerts
		WHERE tenant_id = $1 AND kind = 'left_on_bus'`, b.id) != 1 {
		t.Fatal("school B: two concurrent empty-bus scans didn't make one alert of two scans")
	}
	if c, _ := pushes(B); c != 1 {
		t.Fatalf("school B: driver pushed %d times, want 1 (no attendant)", c)
	}
	if got := alerts(A); got != wantA {
		t.Fatalf("school A's alert changed by B's scan: %s", got)
	}

	// The portal: each school sees its own trip's lists; the other school's trip is 404.
	r := e.do(t, schoolCall(A.owner, http.MethodGet, tripPath(A.trip)+"/scans", nil))
	wantCode(t, "A scans", r, http.StatusOK, "")
	arrived, _ := r.body["arrived"].(map[string]any)
	studs, _ := arrived["students"].([]any)
	if arrived["why"] != "arrived" || arrived["known"] != true || len(studs) != 1 ||
		studs[0].(map[string]any)["name"] != "Student-2" || len(r.body["route_students"].([]any)) != 3 {
		t.Fatalf("A scans: %s", r.raw)
	}
	r = e.do(t, schoolCall(B.owner, http.MethodGet, tripPath(B.trip)+"/scans", nil))
	wantCode(t, "B scans", r, http.StatusOK, "")
	if dep, _ := r.body["departure"].([]any); len(dep) != 3 || r.body["arrived"] != nil ||
		dep[0].(map[string]any)["why"] != "camp" || dep[2].(map[string]any)["why"] != "dep" {
		t.Fatalf("B scans: %s", r.raw)
	}
	wantCode(t, "A reads B's trip", e.do(t, schoolCall(A.owner, http.MethodGet, tripPath(B.trip)+"/scans", nil)),
		http.StatusNotFound, "")
}
