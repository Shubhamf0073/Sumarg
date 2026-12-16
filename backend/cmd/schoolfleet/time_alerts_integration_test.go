//go:build integration

package main

import (
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/ingest"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/worker"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
)

// TestTimeAlerts (M4.3b, docs/05 §1, §3, §4; human decisions 2026-12-16), every school on its own data:
//   - late_start (high, staff pushed): a scheduled trip not started 10 min after its planned start — not one added by
//     hand after that moment, not one still within its 10 min; started later → started_at in details, still open.
//   - unit_offline (high on a started trip, staff pushed): the bus's unit silent for 10 min within the trip's window;
//     heard again → back_at.
//   - delay (normal): the next stop's ETA ≥ delay_alert_minutes after plan, only while the bus's live position is
//     fresh; one alert per trip, and one parent 'delay' row per trip, stop and guardian (not for an absent child).
//   - not_dropped (high, staff pushed): a completed from-school trip's students whose latest (not voided) boarding is
//     a board; parents get nothing.
func TestTimeAlerts(t *testing.T) {
	if h := time.Now().In(time.FixedZone("IST", 19800)).Hour(); h < 4 {
		t.Skip("planned times below are set up to 3 h back: not across IST midnight")
	}
	e, a, b := newAuthEnv(t)
	ctx := t.Context()
	la, lb := e.liveSchool(t, a), e.liveSchool(t, b)
	ago := func(min int) string { // a route's planned_start, min minutes ago in IST
		return fmt.Sprintf("((now() - interval '%d minutes') AT TIME ZONE 'Asia/Kolkata')::time", min)
	}
	today := "(now() AT TIME ZONE 'Asia/Kolkata')::date"
	clk := worker.AlertClock{DB: e.plat, Log: slog.New(slog.DiscardHandler), Clock: clock.System{}}
	check := func() {
		t.Helper()
		if _, err := clk.Check(ctx, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	alerts := func(s school, kind string, extra string) int {
		return e.count(t, `SELECT count(*) FROM alerts WHERE tenant_id = $1 AND kind = $2 AND source = 'system' `+extra,
			s.id, kind)
	}
	staffPushes := func(s school, kind string) int {
		return e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'alert'
			AND user_id IS NOT NULL AND data->>'kind' = $2`, s.id, kind)
	}
	staff := func(s school) int { // owner/admin/transport managers who see campus 1 (all the buses below are there)
		return e.count(t, `SELECT count(*) FROM users WHERE tenant_id = $1 AND is_active
			AND role IN ('owner','admin','transport_manager') AND (campus_id IS NULL OR campus_id = $2)`,
			s.id, e.campusOf(t, s))
	}

	type fixture struct {
		ls                liveSchool
		lateTrip, unitID  int64
		stops             [3]int64
		guardian2, absent int64
		fromTrip          int64
		students          [4]int64 // X alighted, Y still on board, Z boarded again, W's board voided
	}
	setup := func(ls liveSchool) fixture {
		f := fixture{ls: ls}
		campus := e.campusOf(t, ls.school)
		e.exec(t, `UPDATE vehicles SET campus_id = $2 WHERE tenant_id = $1`, ls.id, campus)
		// Late start: three scheduled trips today on bus 2 — 15 min late (made an hour ago), 15 min late but added
		// by hand just now, 5 min after planned (not late yet).
		route := func(code, planned string) int64 {
			var id int64
			e.q(t, `INSERT INTO routes (tenant_id, campus_id, code, name, direction, vehicle_id, planned_start)
				VALUES ($1, $2, $3, $3, 'to_school', $4, `+planned+`) RETURNING id`, &id, ls.id, campus, code, ls.bus2)
			return id
		}
		trip := func(route int64, created string) int64 {
			var id int64
			e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, created_at)
				VALUES ($1, $2, `+today+`, $3, `+created+`) RETURNING id`, &id, ls.id, route, ls.bus2)
			return id
		}
		f.lateTrip = trip(route("L-01", ago(15)), "now() - interval '1 hour'")
		trip(route("L-02", ago(15)), "now()")
		trip(route("L-03", ago(5)), "now() - interval '1 hour'")

		// The running trip (bus 1, started 10 min ago) was planned 25 min ago; stops at offsets 0, 600, 1200 s are
		// 25, 15 and 15 min late (well clear of the 10 min limit: the database's clock and ours may differ a little).
		e.exec(t, `UPDATE routes SET planned_start = `+ago(25)+` WHERE tenant_id = $1 AND id = $2`, ls.id, ls.route)
		// A trip of bus 1 planned 3 h ago never started (added by hand: no late_start): past its 2 h cap, its unit's
		// silence raises nothing for it (human decision 2026-12-16, after review).
		var skippedRoute int64
		e.q(t, `INSERT INTO routes (tenant_id, campus_id, code, name, direction, vehicle_id, planned_start)
			VALUES ($1, $2, 'L-04', 'L-04', 'to_school', $3, `+ago(180)+`) RETURNING id`, &skippedRoute, ls.id, campus,
			ls.bus1)
		e.exec(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id) VALUES ($1, $2, `+today+`, $3)`,
			ls.id, skippedRoute, ls.bus1)
		for i := range f.stops {
			e.q(t, `INSERT INTO stops (tenant_id, route_id, seq, name, lat, lon, planned_offset_s)
				VALUES ($1, $2, $3, $4, 23.0, 72.5, $5) RETURNING id`, &f.stops[i], ls.id, ls.route, i+1,
				fmt.Sprintf("Stop %d", i+1), 600*i)
		}
		// The fixture's child gets on at stop 2; a second child (another guardian) at stop 3 is absent today.
		e.exec(t, `UPDATE students SET to_stop_id = $2 WHERE tenant_id = $1 AND to_route_id = $3`, ls.id, f.stops[1],
			ls.route)
		e.q(t, `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, to_route_id, to_stop_id)
			VALUES ($1, $2, 'L-002', 'Absent', 'Grade 2', $3, $4) RETURNING id`, &f.absent, ls.id, campus, ls.route,
			f.stops[2])
		f.guardian2 = e.guardian(t, ls.school, randomMobile(t), true)
		e.exec(t, `INSERT INTO student_guardians (tenant_id, student_id, guardian_id, relation, is_primary)
			VALUES ($1, $2, $3, 'mother', true)`, ls.id, f.absent, f.guardian2)
		e.exec(t, `INSERT INTO absences (tenant_id, student_id, on_date, direction) VALUES ($1, $2, `+today+`, 'both')`,
			ls.id, f.absent)

		// The unit on bus 1.
		e.q(t, `INSERT INTO bus_units (uid, hw_rev, secret_hash, tenant_id, vehicle_id, status, allocated_at, installed_at)
			VALUES ($1, 'C1', 'x', $2, $3, 'installed', now() - interval '1 day', now() - interval '1 day') RETURNING id`,
			&f.unitID, randomUID(t), ls.id, ls.bus1)

		// A from-school trip of bus 1 completed a minute ago, with four riders.
		e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, status, started_at, started_by,
			ended_at, ended_by) VALUES ($1, $2, `+today+`, $3, 'completed', now() - interval '40 minutes', 'unit',
			now() - interval '1 minute', 'unit') RETURNING id`, &f.fromTrip, ls.id, ls.idleRoute, ls.bus1)
		for i := range f.students {
			e.q(t, `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, from_route_id)
				VALUES ($1, $2, $3, 'Rider', 'Grade 3', $4) RETURNING id`, &f.students[i], ls.id, campus,
				fmt.Sprintf("R-%d", i), ls.idleRoute)
		}
		board := func(student int64, kind string, min int, voided bool) {
			e.exec(t, `INSERT INTO boardings (tenant_id, trip_id, student_id, kind, method, at, source_key, voided_at,
				void_reason) VALUES ($1, $2, $3, $4, 'rfid', now() - make_interval(mins => $5), $6,
				CASE WHEN $7 THEN now() END, CASE WHEN $7 THEN 'wrong child' END)`,
				ls.id, f.fromTrip, student, kind, min, randomUID(t)+":1", voided)
		}
		board(f.students[0], "board", 35, false)
		board(f.students[0], "alight", 20, false)
		board(f.students[1], "board", 35, false)
		board(f.students[2], "board", 35, false)
		board(f.students[2], "alight", 25, false)
		board(f.students[2], "board", 15, false)
		board(f.students[3], "board", 35, true)
		return f
	}
	fa, fb := setup(la), setup(lb)

	// A's unit last spoke 15 min ago, B's a minute ago. A's bus position is fresh; B's is 5 min old (not judged).
	e.exec(t, `UPDATE bus_units SET last_seen_at = now() - interval '15 minutes' WHERE id = $1`, fa.unitID)
	e.exec(t, `UPDATE bus_units SET last_seen_at = now() - interval '1 minute' WHERE id = $1`, fb.unitID)
	live := func(f fixture, age string) {
		e.exec(t, `INSERT INTO vehicle_live (tenant_id, vehicle_id, unit_id, trip_id, at, lat, lon)
			VALUES ($1, $2, $3, $4, now() - interval '`+age+`', 23.0, 72.5)`, f.ls.id, f.ls.bus1, f.unitID, f.ls.trip)
	}
	live(fa, "10 seconds")
	live(fb, "5 minutes")

	check()
	check() // a second minute adds nothing

	// late_start: one per school (only the trip made before it was due), high, staff pushed.
	for _, f := range []fixture{fa, fb} {
		s := f.ls.school
		if n := alerts(s, "late_start", ""); n != 1 {
			t.Fatalf("%d late_start = %d, want 1", s.id, n)
		}
		if n := alerts(s, "late_start", fmt.Sprintf("AND trip_id = %d AND severity = 'high'", f.lateTrip)); n != 1 {
			t.Fatalf("%d late_start on the wrong trip or severity", s.id)
		}
		if n, want := staffPushes(s, "late_start"), staff(s); want == 0 || n != want {
			t.Fatalf("%d late_start pushes = %d, want %d", s.id, n, want)
		}
	}
	// unit_offline: A only (15 min silent), on the running trip only (the never-started one is past its cap); high
	// on a started trip, so staff are pushed (human decision 2026-12-16).
	if n, want := staffPushes(a, "unit_offline"), staff(a); want == 0 || n != want {
		t.Fatalf("A unit_offline pushes = %d, want %d", n, want)
	}
	if n := alerts(a, "unit_offline", fmt.Sprintf("AND trip_id = %d AND severity = 'high'", fa.ls.trip)); n != 1 {
		t.Fatalf("A unit_offline = %d, want 1", n)
	}
	if n := alerts(a, "unit_offline", ""); n != 1 {
		t.Fatalf("A unit_offline in all = %d, want 1 (the capped trip raised one)", n)
	}
	if n := alerts(b, "unit_offline", ""); n != 0 {
		t.Fatalf("B unit_offline = %d", n)
	}
	// delay: A only (B's position is stale); the next stop (stop 1) is 25 min late; one parent row for stop 2's
	// guardian, none for the absent child's (stop 3, late too).
	var stop, lateMin int64
	e.q(t, `SELECT (details->>'stop_id')::bigint FROM alerts WHERE tenant_id = $1 AND kind = 'delay'`, &stop, a.id)
	e.q(t, `SELECT (details->>'late_min')::bigint FROM alerts WHERE tenant_id = $1 AND kind = 'delay'`, &lateMin, a.id)
	if stop != fa.stops[0] || lateMin < 24 || lateMin > 26 {
		t.Fatalf("A delay at stop %d (want %d), %d min", stop, fa.stops[0], lateMin)
	}
	if n := alerts(a, "delay", ""); n != 1 {
		t.Fatalf("A delay alerts = %d", n)
	}
	if n := alerts(b, "delay", ""); n != 0 {
		t.Fatalf("B delay alerts = %d (stale position)", n)
	}
	parents := `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'delay' AND guardian_id = $2`
	if n := e.count(t, parents+` AND dedupe_key = $3`, a.id, fa.ls.guardian,
		fmt.Sprintf("delay:%d:%d:%d", fa.ls.trip, fa.stops[1], fa.ls.guardian)); n != 1 {
		t.Fatalf("A parent delay rows = %d, want 1", n)
	}
	if n := e.count(t, parents, a.id, fa.guardian2); n != 0 {
		t.Fatalf("absent child's guardian got %d delay rows", n)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'delay'`, b.id); n != 0 {
		t.Fatalf("B parent delay rows = %d", n)
	}

	// Cleared conditions: A's late trip starts, A's unit is heard again → details record it; alerts stay open.
	e.exec(t, `UPDATE trips SET status = 'completed', ended_at = now(), ended_by = 'auto' WHERE id = $1`,
		fa.ls.otherTrip) // the fixture's other trip on bus 2 (one running trip per bus)
	e.exec(t, `UPDATE trips SET status = 'started', started_at = now(), started_by = 'driver_app' WHERE id = $1`,
		fa.lateTrip)
	e.exec(t, `UPDATE bus_units SET last_seen_at = now() WHERE id = $1`, fa.unitID)
	check()
	if n := alerts(a, "late_start", "AND details ? 'started_at' AND status = 'open'"); n != 1 {
		t.Fatalf("A late_start started_at = %d", n)
	}
	if n := alerts(b, "late_start", "AND details ? 'started_at'"); n != 0 {
		t.Fatalf("B late_start marked started")
	}
	if n := alerts(a, "unit_offline", "AND details ? 'back_at' AND status = 'open'"); n != 1 {
		t.Fatalf("A unit_offline back_at = %d", n)
	}

	// not_dropped: the trip follow-up raises one per rider still on board (Y; Z boarded again), with staff pushes;
	// parents get nothing. A second round adds nothing.
	fclk := clock.NewFake(time.Now())
	follow := ingest.NewTripFollowUp(ingest.InPlatform(e.plat), fclk, slog.New(slog.DiscardHandler), nil)
	round := func() {
		t.Helper()
		if _, err := follow.Round(ctx); err != nil {
			t.Fatal(err)
		}
	}
	round()
	fclk.Advance(10 * time.Second)
	round()
	for _, f := range []fixture{fa, fb} {
		s := f.ls.school
		for i, want := range []int{0, 1, 1, 0} {
			if n := alerts(s, "not_dropped", fmt.Sprintf("AND trip_id = %d AND student_id = %d AND severity = 'high'",
				f.fromTrip, f.students[i])); n != want {
				t.Fatalf("%d not_dropped for student %d = %d, want %d", s.id, i, n, want)
			}
		}
		if n, want := staffPushes(s, "not_dropped"), 2*staff(s); n != want {
			t.Fatalf("%d not_dropped pushes = %d, want %d", s.id, n, want)
		}
	}
	// A trip whose end came in late (a unit's TRIP_END in a journal batch: ended_at is the event's time, 5 min back)
	// after the rounds above: the next round's cursor doesn't reach it; the minute's full rescan does.
	var lateEnd, rider int64
	e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, status, started_at, started_by, ended_at,
		ended_by) VALUES ($1, $2, `+today+` - 1, $3, 'completed', now() - interval '40 minutes', 'unit',
		now() - interval '5 minutes', 'unit') RETURNING id`, &lateEnd, a.id, la.idleRoute, la.bus1)
	rider = fa.students[1]
	e.exec(t, `INSERT INTO boardings (tenant_id, trip_id, student_id, kind, method, at, source_key)
		VALUES ($1, $2, $3, 'board', 'rfid', now() - interval '30 minutes', $4)`, a.id, lateEnd, rider, randomUID(t)+":1")
	lateAlert := fmt.Sprintf("AND trip_id = %d", lateEnd)
	fclk.Advance(10 * time.Second)
	round()
	if n := alerts(a, "not_dropped", lateAlert); n != 0 {
		t.Fatalf("late-ended trip seen by the cursor round: %d", n)
	}
	fclk.Advance(time.Minute)
	round()
	if n := alerts(a, "not_dropped", lateAlert); n != 1 {
		t.Fatalf("late-ended trip after the full rescan: %d not_dropped, want 1", n)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id IN ($1, $2) AND guardian_id IS NOT NULL
		AND event NOT IN ('delay', 'approaching')`, a.id, b.id); n != 0 {
		t.Fatalf("parents got %d other rows", n)
	}
	// M4.4: A's fresh bus stands at the stops' place (within 1.5 km), so the present child's guardian at stop 2 is told
	// it is approaching — once; the absent child's isn't, and B's stale bus tells nobody.
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'approaching'
		AND (data->>'stop_id')::bigint = $2`, a.id, fa.stops[1]); n != 1 {
		t.Fatalf("A approaching rows at stop 2 = %d, want 1", n)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id IN ($1, $2) AND event = 'approaching'`,
		a.id, b.id); n != 1 {
		t.Fatalf("approaching rows = %d, want 1 (A, stop 2)", n)
	}
}
