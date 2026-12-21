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

// TestFixlessUnitLiveness (M8R.12): Rev R units send no fixes. Any message — an ack, telemetry with events only —
// turns the unit online in bus_units at once and moves last_seen_at, with no vehicle_live row; a disconnect or the
// sweep turns it off; unit_offline is raised for the silent unit on its running trip and records back_at when the
// unit talks again. Two schools: each only ever sees its own unit change.
func TestFixlessUnitLiveness(t *testing.T) {
	if h := time.Now().In(time.FixedZone("IST", 19800)).Hour(); h < 4 {
		t.Skip("planned times below are set up to 1 h back: not across IST midnight")
	}
	e, a, b := newAuthEnv(t)
	ctx := t.Context()
	la, lb := e.liveSchool(t, a), e.liveSchool(t, b)
	unit := func(ls liveSchool) ingest.Unit {
		t.Helper()
		e.exec(t, `UPDATE routes SET planned_start = ((now() - interval '60 minutes') AT TIME ZONE 'Asia/Kolkata')::time
			WHERE tenant_id = $1`, ls.id)
		u := ingest.Unit{UID: randomUID(t), TenantID: ls.id, VehicleID: &ls.bus1, Status: "installed"}
		e.q(t, `INSERT INTO bus_units (uid, hw_rev, secret_hash, tenant_id, vehicle_id, status, allocated_at, installed_at)
			VALUES ($1, 'sb-revr', 'x', $2, $3, 'installed', now() - interval '1 day', now() - interval '1 day')
			RETURNING id`, &u.ID, u.UID, ls.id, ls.bus1)
		return u
	}
	ua, ub := unit(la), unit(lb)

	store := ingest.DBPipeline{DB: ingest.InPlatform(e.plat), FilesDir: t.TempDir()}
	p := ingest.NewPipeline(store, clock.System{}, slog.New(slog.DiscardHandler))
	now := time.Now().UTC().Truncate(time.Second)
	handle := func(u ingest.Unit, ch string, payload string, received time.Time) {
		t.Helper()
		if err := p.Handle(ctx, ingest.Message{Unit: u, Channel: ch, Payload: []byte(payload), Received: received}); err != nil {
			t.Fatal(err)
		}
	}
	ack := func(u ingest.Unit, at time.Time) {
		t.Helper()
		handle(u, ingest.ChanAck, fmt.Sprintf(`{"v":1,"id":"c404","ok":true,"t":%d}`, at.Unix()), at)
	}
	events := func(u ingest.Unit, s int, at time.Time) {
		t.Helper()
		handle(u, ingest.ChanTelemetry, fmt.Sprintf(`{"v":1,"did":%q,"fw":"0.2.0","bt":%d,"recs":[],`+
			`"evs":[{"s":%d,"t":%d,"k":"IGN_OFF"}]}`, u.UID, at.Unix(), s, at.Unix()), at)
	}
	online := func(u ingest.Unit) bool {
		t.Helper()
		var on *bool
		e.q(t, `SELECT (last_status->>'online')::boolean FROM bus_units WHERE id = $1`, &on, u.ID)
		return on != nil && *on
	}
	wantOnline := func(why string, wa, wb bool) {
		t.Helper()
		if ga, gb := online(ua), online(ub); ga != wa || gb != wb {
			t.Fatalf("%s: online A %v B %v, want %v %v", why, ga, gb, wa, wb)
		}
	}
	flush := func() {
		t.Helper()
		if err := runFlush(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	clk := worker.AlertClock{DB: e.plat, Log: slog.New(slog.DiscardHandler), Clock: clock.System{}}
	check := func() {
		t.Helper()
		if _, err := clk.Check(ctx, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	offline := func(s school, extra string) int {
		return e.count(t, `SELECT count(*) FROM alerts WHERE tenant_id = $1 AND kind = 'unit_offline' `+extra, s.id)
	}

	// A's unit acked 15 min ago and then dropped; B's sends events now. Neither has a fix.
	wantOnline("before any message", false, false)
	ack(ua, now.Add(-15*time.Minute))
	wantOnline("after A's ack", true, false)
	if err := p.Offline(ctx, ua, now.Add(-15*time.Minute+time.Second)); err != nil {
		t.Fatal(err)
	}
	events(ub, 1, now)
	wantOnline("A dropped, B's events", false, true)
	flush()
	var seenA, seenB time.Time
	e.q(t, `SELECT last_seen_at FROM bus_units WHERE id = $1`, &seenA, ua.ID)
	e.q(t, `SELECT last_seen_at FROM bus_units WHERE id = $1`, &seenB, ub.ID)
	if !seenA.Equal(now.Add(-15*time.Minute)) || !seenB.Equal(now) {
		t.Fatalf("last_seen_at A %v B %v", seenA, seenB)
	}
	if n := e.count(t, `SELECT count(*) FROM vehicle_live WHERE tenant_id IN ($1, $2)`, a.id, b.id); n != 0 {
		t.Fatalf("vehicle_live rows = %d: no fix was sent", n)
	}

	// unit_offline: A's running trip only (silent 15 min), high; B's unit is talking.
	check()
	if n := offline(a, fmt.Sprintf("AND trip_id = %d AND severity = 'high'", la.trip)); n != 1 {
		t.Fatalf("A unit_offline on the running trip = %d, want 1", n)
	}
	if n := offline(b, ""); n != 0 {
		t.Fatalf("B unit_offline = %d", n)
	}

	// A's unit is back: its first message (events only) turns it online at once; the flush and the next minute
	// record back_at on the alert, which stays open for staff.
	events(ua, 1, now)
	wantOnline("A back", true, true)
	flush()
	check()
	if n := offline(a, "AND details ? 'back_at' AND status = 'open'"); n != 1 {
		t.Fatalf("A unit_offline back_at = %d", n)
	}

	// The sweep: only B's unit is still connected here; A's goes offline, and its next message turns it back on.
	if err := p.SweepOffline(ctx, []int64{ub.ID}); err != nil {
		t.Fatal(err)
	}
	wantOnline("after the sweep", false, true)
	ack(ua, time.Now().Add(time.Second))
	wantOnline("A's next message after the sweep", true, true)
}
