//go:build integration

package main

import (
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/ingest"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
)

// TestAlertsFromFixesAndEvents (M4.3a, docs/05 §4): a bus's fixes raise one overspeed alert per episode (over the
// school's own limit ≥ 20 s) and one route_deviation alert per episode on its running trip (> 300 m off for ≥ 2 min),
// whose details record the episode's end while the alert stays open; an ingest restart mid-episode raises nothing
// twice. TAMPER raises a high alert any time, POWER_CUT only within a trip window, POWER_RESTORE records the restore.
// High alerts queue one staff push per active owner/admin/transport manager who sees the bus's campus. Every school
// on its own data.
func TestAlertsFromFixesAndEvents(t *testing.T) {
	e, a, b := newAuthEnv(t)
	ctx := t.Context()
	la, lb := e.liveSchool(t, a), e.liveSchool(t, b)

	// Each route runs north along lon 72.5: stops at 23.00 and 23.01, the campus at 23.02. Only A's has its stored
	// road path; B's has none, so B gets no deviation check (human decision 2026-12-08).
	e.exec(t, `UPDATE routes SET polyline = '_ekkC_doyLo}@?o}@?' WHERE tenant_id = $1 AND id = $2`, a.id, la.route)
	for _, ls := range []liveSchool{la, lb} {
		e.exec(t, `UPDATE campuses SET lat = 23.02, lon = 72.5 WHERE tenant_id = $1 AND id = $2`, ls.id, e.campusOf(t, ls.school))
		for i := 0; i < 2; i++ {
			e.exec(t, `INSERT INTO stops (tenant_id, route_id, seq, name, lat, lon) VALUES ($1, $2, $3, $4, $5, 72.5)`,
				ls.id, ls.route, i+1, fmt.Sprintf("Stop %d", i+1), 23.0+0.01*float64(i))
		}
	}
	// B's limit is 60 km/h; A keeps the default 40.
	e.exec(t, `INSERT INTO tenant_settings (tenant_id, speed_limit_kmph) VALUES ($1, 60)
		ON CONFLICT (tenant_id) DO UPDATE SET speed_limit_kmph = 60`, b.id)
	// A's staff besides the owner: a transport manager of the other campus (doesn't see bus 1), an inactive admin.
	staff := func(s school, role string, campus *int64, active bool) int64 {
		var id int64
		e.q(t, `INSERT INTO users (tenant_id, campus_id, name, mobile, role, password_hash, is_active)
			VALUES ($1, $2, $3, $4, $5, 'x', $6) RETURNING id`, &id, s.id, campus, role, randomMobile(t), role, active)
		return id
	}
	otherTM := staff(a, "transport_manager", &la.campus2, true)
	staff(a, "admin", nil, false)
	tmA := staff(a, "transport_manager", ptrTo(e.campusOf(t, a)), true)

	unit := func(ls liveSchool) ingest.Unit {
		u := ingest.Unit{UID: randomUID(t), TenantID: ls.id, VehicleID: &ls.bus1, Status: "installed"}
		e.q(t, `INSERT INTO bus_units (uid, hw_rev, secret_hash, tenant_id, vehicle_id, status, allocated_at, installed_at)
			VALUES ($1, 'C1', 'x', $2, $3, 'installed', now() - interval '1 day', now() - interval '1 day') RETURNING id`,
			&u.ID, u.UID, ls.id, ls.bus1)
		return u
	}
	ua, ub := unit(la), unit(lb)

	store := ingest.DBPipeline{DB: ingest.InPlatform(e.plat), FilesDir: t.TempDir()}
	if err := store.EnsurePartitions(ctx); err != nil {
		t.Fatal(err)
	}
	p := ingest.NewPipeline(store, clock.System{}, slog.New(slog.DiscardHandler))
	now := time.Now().UTC().Truncate(time.Second)
	seq := int64(0)
	// fixes sends one batch: a fix every 30 s from `from` ago, at lon and speed.
	fixes := func(u ingest.Unit, from time.Duration, n int, lon, sp float64) []byte {
		recs := make([]string, n)
		for i := range recs {
			seq++
			recs[i] = fmt.Sprintf(`{"s":%d,"t":%d,"la":23.005,"lo":%v,"sp":%v}`, seq,
				now.Add(-from+time.Duration(30*i)*time.Second).Unix(), lon, sp)
		}
		return []byte(fmt.Sprintf(`{"v":1,"did":%q,"fw":"0.1.0","recs":[%s]}`, u.UID, strings.Join(recs, ",")))
	}
	send := func(p *ingest.Pipeline, u ingest.Unit, payload []byte) {
		t.Helper()
		if err := p.Handle(ctx, ingest.Message{Unit: u, Channel: ingest.ChanTelemetry, Received: now,
			Payload: payload}); err != nil {
			t.Fatal(err)
		}
	}
	row := func(sql string, args []any, dst ...any) {
		t.Helper()
		if err := e.plat(ctx, func(tx pgx.Tx) error { return tx.QueryRow(ctx, sql, args...).Scan(dst...) }); err != nil {
			t.Fatalf("query %q: %v", sql, err)
		}
	}
	alerts := func(tenant int64, kind string) int {
		return e.count(t, `SELECT count(*) FROM alerts WHERE tenant_id = $1 AND kind = $2`, tenant, kind)
	}

	// A: 3 km east of its route at 50 km/h from 10 min ago. Overspeed confirmed at 30 s; deviation not yet (90 s).
	first := fixes(ua, 600*time.Second, 4, 72.53, 50)
	send(p, ua, first)
	send(p, ua, first) // a resend changes nothing
	// B: 3 km off its route (no stored path: not checked) for 4.5 min at 50 km/h, under its own limit of 60.
	send(p, ub, fixes(ub, 600*time.Second, 10, 72.53, 50))
	if n := alerts(a.id, "overspeed"); n != 1 {
		t.Fatalf("A overspeed alerts = %d", n)
	}
	if n := alerts(a.id, "route_deviation"); n != 0 {
		t.Fatalf("A deviation after 90 s = %d", n)
	}

	// Ingest restarts mid-episode: the confirmed overspeed goes on (no second alert); the deviation candidate starts
	// again (only confirmed episodes are resumed) and is confirmed 2 min later.
	p = ingest.NewPipeline(store, clock.System{}, slog.New(slog.DiscardHandler))
	send(p, ua, fixes(ua, 480*time.Second, 5, 72.53, 65))
	if n := alerts(a.id, "overspeed"); n != 1 {
		t.Fatalf("A overspeed after restart = %d", n)
	}
	if n := alerts(a.id, "route_deviation"); n != 1 {
		t.Fatalf("A deviation = %d", n)
	}
	// Back on the route at 30 km/h for over a minute: both episodes end; the alerts stay open.
	send(p, ua, fixes(ua, 330*time.Second, 4, 72.5, 30))
	var kind, severity, status string
	var trip *int64
	var maxV float64
	var ended bool
	for _, k := range []string{"overspeed", "route_deviation"} {
		row(`SELECT kind, severity, status, trip_id, (details->>'max')::float8, details ? 'ended_at' FROM alerts
			WHERE tenant_id = $1 AND kind = $2`, []any{a.id, k}, &kind, &severity, &status, &trip, &maxV, &ended)
		if status != "open" || !ended {
			t.Fatalf("%s: status %s, ended %v", k, status, ended)
		}
		if k == "overspeed" && (severity != "normal" || maxV != 65) {
			t.Fatalf("overspeed: %s max %v", severity, maxV)
		}
		if k == "route_deviation" && (severity != "high" || trip == nil || *trip != la.trip || maxV < 2500) {
			t.Fatalf("deviation: %s trip %v max %v", severity, trip, maxV)
		}
	}
	if n := e.count(t, `SELECT count(*) FROM alerts WHERE tenant_id = $1`, b.id); n != 0 {
		t.Fatalf("B alerts = %d", n)
	}

	// Staff pushes for the deviation (high) only: the owner and A's campus-1 transport manager, once each.
	pushes := func(tenant int64) map[int64]int {
		out := map[int64]int{}
		for _, u := range []int64{a.ownerID, b.ownerID, otherTM, tmA} {
			if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND user_id = $2
				AND event = 'alert'`, tenant, u); n > 0 {
				out[u] = n
			}
		}
		return out
	}
	if got := pushes(a.id); len(got) != 2 || got[a.ownerID] != 1 || got[tmA] != 1 {
		t.Fatalf("A staff pushes %v (owner %d, tm %d)", got, a.ownerID, tmA)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE event = 'alert' AND tenant_id = $1`, b.id); n != 0 {
		t.Fatalf("B staff pushes = %d", n)
	}

	// ── Unit events ──
	ev := func(u ingest.Unit, kind string, ago time.Duration) {
		seq++
		send(p, u, []byte(fmt.Sprintf(`{"v":1,"did":%q,"fw":"0.1.0","recs":[],"evs":[{"s":%d,"t":%d,"k":%q,"la":23.0,"lo":72.5}]}`,
			u.UID, seq, now.Add(-ago).Unix(), kind)))
	}
	pushesBefore := e.count(t, `SELECT count(*) FROM notifications WHERE event = 'alert' AND tenant_id = $1`, a.id)
	ev(ua, "POWER_CUT", 20*time.Hour) // outside every trip window (a battery switched off at night): stored only
	ev(ua, "POWER_CUT", time.Minute)  // A's trip is running: high alert on the trip
	ev(ua, "TAMPER", 20*time.Hour)    // any time
	ev(ua, "POWER_RESTORE", 30*time.Second)
	if n := alerts(a.id, "power_cut"); n != 1 {
		t.Fatalf("A power_cut alerts = %d", n)
	}
	if n := alerts(a.id, "tamper"); n != 1 {
		t.Fatalf("A tamper alerts = %d", n)
	}
	var restored bool
	row(`SELECT trip_id, details ? 'restored_at', status FROM alerts WHERE tenant_id = $1 AND kind = 'power_cut'`,
		[]any{a.id}, &trip, &restored, &status)
	if trip == nil || *trip != la.trip || !restored || status != "open" {
		t.Fatalf("power_cut: trip %v restored %v status %s", trip, restored, status)
	}
	if n := e.count(t, `SELECT count(*) FROM unit_events WHERE tenant_id = $1 AND kind = 'POWER_CUT' AND result = 'alert'`,
		a.id); n != 1 {
		t.Fatalf("POWER_CUT events with an alert = %d", n)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE event = 'alert' AND tenant_id = $1`,
		a.id); n != pushesBefore+4 { // power_cut + tamper, to the owner and the campus-1 manager
		t.Fatalf("A staff pushes after events = %d, want %d", n, pushesBefore+4)
	}
	// B's restore never touches A's alert; B gets nothing from A's events.
	ev(ub, "POWER_RESTORE", 10*time.Second)
	if n := e.count(t, `SELECT count(*) FROM alerts WHERE tenant_id = $1`, b.id); n != 0 {
		t.Fatalf("B alerts = %d", n)
	}
}

func ptrTo[T any](v T) *T { return &v }
