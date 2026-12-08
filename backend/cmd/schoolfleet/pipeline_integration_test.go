//go:build integration

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/ingest"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/live"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
	baseconfig "github.com/Shubhamf0073/previa-school-fleet/backend/platform/config"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db/platformdb"
)

// The M3.2 pipeline on the real database, two schools: positions land in their partitions under the unit's own
// school, bus and running trip (a resend adds nothing, a fix with no partition is skipped, the rest kept); NOTIFY
// sf_live carries each school's bus; status and offline reach bus_units; the flush writes vehicle_live; a refused
// batch is kept in unit_rejects; and each school, under RLS, sees only its own positions and live rows.
func TestIngestPipelineTwoSchools(t *testing.T) {
	appURL, platURL := os.Getenv("TEST_APP_URL"), os.Getenv("TEST_PLATFORM_URL")
	e, a, b := newAuthEnv(t)
	ctx := t.Context()

	oa, ob := e.owner(t, a), e.owner(t, b)
	busA := e.vehicle(t, oa, e.campusOf(t, a), "GJ01PL0001")
	busB := e.vehicle(t, ob, e.campusOf(t, b), "GJ01PL0002")
	routeA, _ := e.routeOnBus(t, oa, e.campusOf(t, a), busA, "R-01", "to_school")
	var tripA int64
	e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, status, started_at, started_by)
		VALUES ($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date, $3, 'started', now(), 'admin') RETURNING id`,
		&tripA, a.id, routeA, busA)

	unit := func(s school, bus int64) ingest.Unit {
		t.Helper()
		u := ingest.Unit{UID: randomUID(t), TenantID: s.id, VehicleID: &bus, Status: "installed"}
		e.q(t, `INSERT INTO bus_units (uid, hw_rev, secret_hash, tenant_id, vehicle_id, status, allocated_at,
				installed_at)
			VALUES ($1, 'C1', 'x', $2, $3, 'installed', now() - interval '1 hour', now() - interval '1 hour')
			RETURNING id`, &u.ID, u.UID, s.id, bus)
		return u
	}
	unitA, unitB := unit(a, busA), unit(b, busB)

	plat, err := platformdb.Open(ctx, baseconfig.Secret(platURL), db.Options{Name: "test-pipeline", MaxConns: 3})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(plat.Close)
	// A dedicated connection LISTENs to sf_live and forwards the notices.
	conn, err := plat.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, "LISTEN "+live.Channel); err != nil {
		t.Fatal(err)
	}
	lctx, lcancel := context.WithCancel(context.Background())
	notices := make(chan live.Notice, 64)
	ldone := make(chan struct{})
	go func() {
		defer close(ldone)
		for {
			n, err := conn.Conn().WaitForNotification(lctx)
			if err != nil {
				return
			}
			var v live.Notice
			if json.Unmarshal([]byte(n.Payload), &v) == nil {
				notices <- v
			}
		}
	}()
	t.Cleanup(func() { lcancel(); <-ldone; conn.Release() })

	inPlat := func(ctx context.Context, fn func(pgx.Tx) error) error { return platformdb.InPlatform(ctx, plat, fn) }
	store := ingest.DBPipeline{DB: inPlat, FilesDir: t.TempDir()}
	if err := store.EnsurePartitions(ctx); err != nil {
		t.Fatal(err)
	}
	p := ingest.NewPipeline(store, clock.System{}, slog.New(slog.DiscardHandler))
	now := time.Now().UTC().Truncate(time.Second)

	batch := func(uid string, fixes ...[2]any) []byte { // [seq, time]
		recs := ""
		for i, f := range fixes {
			if i > 0 {
				recs += ","
			}
			recs += fmt.Sprintf(`{"s":%d,"t":%d,"la":23.0%d,"lo":72.5,"sp":31.5,"hd":90,"sa":10,"hp":0.9,"ig":1}`,
				f[0], f[1].(time.Time).Unix(), f[0])
		}
		return []byte(fmt.Sprintf(`{"v":1,"did":%q,"fw":"0.1.0","recs":[%s]}`, uid, recs))
	}
	handle := func(u ingest.Unit, ch string, payload []byte) {
		t.Helper()
		if err := p.Handle(ctx, ingest.Message{Unit: u, Channel: ch, Payload: payload, Received: now}); err != nil {
			t.Fatalf("%s %s: %v", u.UID, ch, err)
		}
	}

	first := batch(unitA.UID, [2]any{1, now.Add(-20 * time.Second)}, [2]any{2, now.Add(-10 * time.Second)})
	handle(unitA, ingest.ChanTelemetry, first)
	handle(unitA, ingest.ChanTelemetry, first) // resent: no PUBACK reached the unit
	// A replay from long ago (before the unit's allocation, and with no partition) alongside a current fix: the
	// current one is kept.
	handle(unitA, ingest.ChanTelemetry, batch(unitA.UID, [2]any{3, now.Add(-400 * 24 * time.Hour)},
		[2]any{4, now.Add(-5 * time.Second)}))
	handle(unitB, ingest.ChanTelemetry, batch(unitB.UID, [2]any{1, now.Add(-3 * time.Second)}))
	// A fix inside the must-store window with no partition (here: a window reaching back 500 days, on a unit
	// allocated that long ago) fails the whole batch, so nothing of it is stored and the unit keeps it in its journal.
	e.exec(t, `UPDATE bus_units SET allocated_at = now() - interval '500 days' WHERE id = $1`, unitA.ID)
	old := now.Add(-400 * 24 * time.Hour)
	_, err = store.StoreFixes(ctx, unitA, nil, []ingest.Fix{{Seq: 90, At: now, Lat: 23.1, Lon: 72.5},
		{Seq: 91, At: old, Lat: 23.1, Lon: 72.5}}, now.Add(-500*24*time.Hour), nil, nil, nil)
	if !errors.Is(err, ingest.ErrNoPartition) {
		t.Fatalf("recent fix without partition: err = %v", err)
	}
	var held int
	e.q(t, `SELECT count(*) FROM positions WHERE unit_id = $1 AND seq = 90 AND at >= now() - interval '2 days'`,
		&held, unitA.ID)
	if held != 0 {
		t.Fatal("a held batch stored part of itself")
	}
	e.exec(t, `UPDATE bus_units SET allocated_at = now() - interval '1 hour' WHERE id = $1`, unitA.ID)

	type pos struct {
		seq             int64
		tenant, vehicle int64
		trip            *int64
	}
	positions := func(u ingest.Unit) []pos {
		t.Helper()
		rows, err := plat.Query(ctx, `SELECT seq, tenant_id, COALESCE(vehicle_id, 0), trip_id FROM positions
			WHERE unit_id = $1 AND at >= now() - interval '2 days' ORDER BY seq`, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (pos, error) {
			var p pos
			return p, r.Scan(&p.seq, &p.tenant, &p.vehicle, &p.trip)
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	pa := positions(unitA)
	if len(pa) != 3 || pa[0].seq != 1 || pa[2].seq != 4 {
		t.Fatalf("school A positions = %+v (want seq 1, 2, 4)", pa)
	}
	for _, r := range pa {
		if r.tenant != a.id || r.vehicle != busA || r.trip == nil || *r.trip != tripA {
			t.Fatalf("school A position = %+v", r)
		}
	}
	pb := positions(unitB)
	if len(pb) != 1 || pb[0].tenant != b.id || pb[0].vehicle != busB || pb[0].trip != nil {
		t.Fatalf("school B positions = %+v", pb)
	}

	// NOTIFY: A's bus at its newest fix, then B's.
	na := waitNotice(t, notices, a.id)
	if na.VehicleID != busA || na.UnitID != unitA.ID || na.TripID == nil || *na.TripID != tripA || !na.Online ||
		na.At != now.Add(-10*time.Second).Unix() {
		t.Fatalf("school A notice = %+v", na)
	}
	if na = waitNotice(t, notices, a.id); na.At != now.Add(-5*time.Second).Unix() {
		t.Fatalf("school A second notice = %+v", na)
	}
	if nb := waitNotice(t, notices, b.id); nb.VehicleID != busB || nb.TripID != nil {
		t.Fatalf("school B notice = %+v", nb)
	}

	// Status, then A's unit disconnects.
	handle(unitA, ingest.ChanStatus, []byte(fmt.Sprintf(
		`{"v":1,"online":true,"did":%q,"fw":"0.2.0","hw":"sb-r1","cfgVer":3,"csq":19}`, unitA.UID)))
	if err := p.Offline(ctx, unitA, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	var fw string
	var online bool
	e.q(t, `SELECT fw_version FROM bus_units WHERE id = $1`, &fw, unitA.ID)
	e.q(t, `SELECT (last_status->>'online')::boolean FROM bus_units WHERE id = $1`, &online, unitA.ID)
	if fw != "0.2.0" || online {
		t.Fatalf("bus_units: fw %q, online %v", fw, online)
	}
	if off := waitNotice(t, notices, a.id); off.Online || off.VehicleID != busA {
		t.Fatalf("offline notice = %+v", off)
	}

	// A refused batch (a TAP without its details) is kept raw, not lost.
	tap := []byte(fmt.Sprintf(`{"v":1,"did":%q,"fw":"0.1.0","recs":[],"evs":[{"s":9,"t":%d,"k":"TAP"}]}`,
		unitA.UID, now.Unix()))
	handle(unitA, ingest.ChanTelemetry, tap)
	var kept []byte
	var reason string
	e.q(t, `SELECT payload FROM unit_rejects WHERE unit_id = $1`, &kept, unitA.ID)
	e.q(t, `SELECT reason FROM unit_rejects WHERE unit_id = $1`, &reason, unitA.ID)
	if string(kept) != string(tap) || reason != "invalid" {
		t.Fatalf("unit_rejects: %q %s", reason, kept)
	}
	// A valid TAP from school B's unit is stored as an event (M3.4; no trip on B's bus, so no boarding), not kept.
	tapB := []byte(fmt.Sprintf(`{"v":1,"did":%q,"fw":"0.1.0","recs":[],"evs":[{"s":9,"t":%d,"k":"TAP",`+
		`"d":{"uid":"04A1B2C3D4E5F6","r":"B"}}]}`, unitB.UID, now.Unix()))
	handle(unitB, ingest.ChanTelemetry, tapB)
	var result string
	e.q(t, `SELECT result FROM unit_events WHERE tenant_id = $1 AND unit_id = $2 AND seq = 9`, &result, b.id, unitB.ID)
	if result != "unknown_card" || e.count(t, `SELECT count(*) FROM unit_rejects WHERE unit_id = $1`, unitB.ID) != 0 {
		t.Fatalf("school B tap: result %q", result)
	}

	// Flush: one vehicle_live row per bus; A's shows its newest fix and offline.
	if err := runFlush(ctx, p); err != nil {
		t.Fatal(err)
	}
	var liveAt time.Time
	e.q(t, `SELECT at FROM vehicle_live WHERE tenant_id = $1 AND vehicle_id = $2`, &liveAt, a.id, busA)
	e.q(t, `SELECT online FROM vehicle_live WHERE tenant_id = $1 AND vehicle_id = $2`, &online, a.id, busA)
	if !liveAt.Equal(now.Add(-5*time.Second)) || online {
		t.Fatalf("school A vehicle_live: at %v, online %v", liveAt, online)
	}
	var seen *time.Time
	e.q(t, `SELECT last_seen_at FROM bus_units WHERE id = $1`, &seen, unitB.ID)
	if seen == nil || !seen.Equal(now) {
		t.Fatalf("school B unit last_seen_at = %v", seen)
	}

	// Units reallocated (sessions last days, journals replay): fixes follow bus_units as it is now, bounded by when the
	// unit joined its bus. A's unit moves to another of A's buses, installed a minute ago: a fix after that is on the
	// new bus without the old bus's trip; a replayed one from before is kept for school A without bus or trip. B's
	// unit goes for repair: nothing stored.
	busA2 := e.vehicle(t, oa, e.campusOf(t, a), "GJ01PL0003")
	e.exec(t, `UPDATE bus_units SET vehicle_id = $2, installed_at = now() - interval '1 minute' WHERE id = $1`,
		unitA.ID, busA2)
	e.exec(t, `UPDATE bus_units SET status = 'repair', vehicle_id = NULL WHERE id = $1`, unitB.ID)
	handle(unitA, ingest.ChanTelemetry, batch(unitA.UID, [2]any{5, now.Add(-2 * time.Second)},
		[2]any{6, now.Add(-10 * time.Minute)}))
	handle(unitB, ingest.ChanTelemetry, batch(unitB.UID, [2]any{2, now.Add(-2 * time.Second)}))
	if pa = positions(unitA); len(pa) != 5 || pa[3].vehicle != busA2 || pa[3].trip != nil || pa[3].tenant != a.id {
		t.Fatalf("moved unit's position = %+v", pa)
	}
	if r := pa[4]; r.seq != 6 || r.vehicle != 0 || r.trip != nil || r.tenant != a.id {
		t.Fatalf("pre-install replay = %+v (want school A, no bus, no trip)", r)
	}
	if pb = positions(unitB); len(pb) != 1 {
		t.Fatalf("unit in repair stored %d positions", len(pb))
	}

	// Each school, as sf_app under RLS, sees only its own.
	app, err := db.OpenApp(ctx, baseconfig.Secret(appURL), db.Options{Name: "test-pipeline-app", MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	for _, c := range []struct {
		s        school
		mine     ingest.Unit
		theirBus int64
	}{{a, unitA, busB}, {b, unitB, busA}} {
		var mine, theirs, liveTheirs int
		if err := db.InTenantReadOnly(ctx, app, c.s.id, func(tx pgx.Tx) error {
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM positions WHERE unit_id = $1
				AND at >= now() - interval '2 days'`, c.mine.ID).Scan(&mine); err != nil {
				return err
			}
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM positions WHERE unit_id IN ($1, $2) AND unit_id <> $3
				AND at >= now() - interval '2 days'`, unitA.ID, unitB.ID, c.mine.ID).Scan(&theirs); err != nil {
				return err
			}
			return tx.QueryRow(ctx, `SELECT count(*) FROM vehicle_live WHERE vehicle_id = $1`, c.theirBus).
				Scan(&liveTheirs)
		}); err != nil {
			t.Fatal(err)
		}
		if mine == 0 || theirs != 0 || liveTheirs != 0 {
			t.Fatalf("school %s under RLS: own positions %d, other school's %d, other bus live %d", c.s.code, mine,
				theirs, liveTheirs)
		}
	}

	// B's unit (back from repair) is allocated to school A and replays its journal on its next CONNECT: the fix
	// recorded while it was B's is refused (it must not become A's data, nor stay B's: B no longer owns the unit),
	// the one after the allocation is A's.
	e.exec(t, `UPDATE bus_units SET tenant_id = $2, status = 'allocated', allocated_at = now() WHERE id = $1`,
		unitB.ID, a.id)
	moved := ingest.Unit{ID: unitB.ID, UID: unitB.UID, TenantID: a.id, Status: "allocated"}
	later := time.Now().UTC().Add(2 * time.Second).Truncate(time.Second)
	if err := p.Handle(ctx, ingest.Message{Unit: moved, Channel: ingest.ChanTelemetry, Received: later,
		Payload: batch(unitB.UID, [2]any{3, now.Add(-30 * time.Second)}, [2]any{4, later})}); err != nil {
		t.Fatal(err)
	}
	var inA, inB int
	e.q(t, `SELECT count(*) FROM positions WHERE unit_id = $1 AND tenant_id = $2 AND at >= now() - interval '2 days'`,
		&inA, unitB.ID, a.id)
	e.q(t, `SELECT count(*) FROM positions WHERE unit_id = $1 AND tenant_id = $2 AND at >= now() - interval '2 days'`,
		&inB, unitB.ID, b.id)
	if inA != 1 || inB != 1 {
		t.Fatalf("reallocated unit: %d positions for school A (want 1, after allocation), %d for B (want 1, from before)",
			inA, inB)
	}
}

// runFlush runs one flush round through Run: a context that ends at once makes Run flush and return.
func runFlush(ctx context.Context, p *ingest.Pipeline) error {
	c, cancel := context.WithCancel(ctx)
	cancel()
	return p.Run(c)
}

// waitNotice is the next notice for tenant (other tests' schools are skipped).
func waitNotice(t *testing.T, ch <-chan live.Notice, tenant int64) live.Notice {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case n := <-ch:
			if n.TenantID == tenant {
				return n
			}
		case <-timeout:
			t.Fatalf("no sf_live notice for tenant %d", tenant)
		}
	}
}
