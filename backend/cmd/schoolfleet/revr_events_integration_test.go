//go:build integration

package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/ingest"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
	baseconfig "github.com/Shubhamf0073/previa-school-fleet/backend/platform/config"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db/platformdb"
)

// M8R.3 on the real database, two schools: a Rev R unit's DOOR, SCAN, STOPPED and MOVING events (UHF EPC card ids,
// no fixes) are stored once each in its own school's unit_events with their d as sent; with no trip and no card
// issued, a DOOR is an unknown_card alert and a SCAN is processed with no boarding or notice (reconciliation, M8R.4:
// revr_reconcile_integration_test.go); a resend changes nothing; a DOOR from before the unit's allocation is refused
// but kept raw for Previa staff (invariant 5).
func TestRevREventsTwoSchools(t *testing.T) {
	platURL := os.Getenv("TEST_PLATFORM_URL")
	e, a, b := newAuthEnv(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	epc := "E2801160600002084A1B2C3D" // the same EPC in both schools' batches

	unit := func(s school, reg string) ingest.Unit {
		t.Helper()
		o := e.owner(t, s)
		bus := e.vehicle(t, o, e.campusOf(t, s), reg)
		u := ingest.Unit{UID: randomUID(t), TenantID: s.id, VehicleID: &bus, Status: "installed"}
		e.q(t, `INSERT INTO bus_units (uid, hw_rev, secret_hash, tenant_id, vehicle_id, status, allocated_at, installed_at)
			VALUES ($1, 'R', 'x', $2, $3, 'installed', now() - interval '1 hour', now() - interval '1 hour')
			RETURNING id`, &u.ID, u.UID, s.id, bus)
		return u
	}
	uA, uB := unit(a, "GJ01RR0012"), unit(b, "GJ01RR0034")

	plat, err := platformdb.Open(ctx, baseconfig.Secret(platURL), db.Options{Name: "test-revr", MaxConns: 3})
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
		body := fmt.Sprintf(`{"v":1,"did":%q,"fw":"0.2.0","recs":[{"s":1,"t":%d,"tq":1,"ig":1,"mv":0}],"evs":[%s]}`,
			u.UID, now.Add(-time.Minute).Unix(), strings.Join(evs, ","))
		if err := p.Handle(ctx, ingest.Message{Unit: u, Channel: ingest.ChanTelemetry, Payload: []byte(body),
			Received: now}); err != nil {
			t.Fatalf("%s: %v", u.UID, err)
		}
	}
	t1 := now.Add(-10 * time.Minute)
	ev := func(seq int64, dt time.Duration, k, d string) string {
		return fmt.Sprintf(`{"s":%d,"t":%d,"k":%q,"d":%s}`, seq, t1.Add(dt).Unix(), k, d)
	}
	batchA := []string{
		ev(10, 0, "STOPPED", `{}`),
		ev(11, 5*time.Second, "DOOR", fmt.Sprintf(`{"uid":%q,"r":"I","rs":-48}`, epc)),
		ev(12, 30*time.Second, "MOVING", `{}`),
		ev(13, 50*time.Second, "SCAN", fmt.Sprintf(`{"id":7,"why":"stop","pv":6,"in":[%q],"out":["0A1B2C3D"],"n":1}`, epc)),
		ev(14, 9*time.Minute, "SCAN", `{"id":8,"why":"empty","in":[],"n":0,"emp":1}`),
		// from before the unit joined school A: refused, kept raw
		fmt.Sprintf(`{"s":9,"t":%d,"k":"DOOR","d":{"uid":%q,"r":"O"}}`, now.Add(-2*time.Hour).Unix(), epc),
	}
	handle(uA, batchA...)
	handle(uA, batchA...) // resend
	handle(uB, ev(10, 0, "DOOR", fmt.Sprintf(`{"uid":%q,"r":"O"}`, epc)),
		ev(11, time.Minute, "SCAN", `{"id":1,"why":"stop","in":["E28011606000020856E4F1A2B3C4D5E6"],"n":1}`))

	events := func(u ingest.Unit, s school) string {
		t.Helper()
		var out string
		e.q(t, `SELECT coalesce(string_agg(seq || '=' || kind || '/' || coalesce(result, '-'), ' ' ORDER BY seq), '')
			FROM unit_events WHERE tenant_id = $1 AND unit_id = $2`, &out, s.id, u.ID)
		return out
	}
	if got := events(uA, a); got != "10=STOPPED/- 11=DOOR/unknown_card 12=MOVING/- 13=SCAN/scan 14=SCAN/scan" {
		t.Fatalf("school A events: %s", got)
	}
	if got := events(uB, b); got != "10=DOOR/unknown_card 11=SCAN/scan" {
		t.Fatalf("school B events: %s", got)
	}
	var in, why string
	var rs int
	e.q(t, `SELECT d->'in'->>0 FROM unit_events WHERE tenant_id = $1 AND unit_id = $2 AND seq = 13`, &in, a.id, uA.ID)
	e.q(t, `SELECT d->>'why' FROM unit_events WHERE tenant_id = $1 AND unit_id = $2 AND seq = 13`, &why, a.id, uA.ID)
	e.q(t, `SELECT (d->>'rs')::int FROM unit_events WHERE tenant_id = $1 AND unit_id = $2 AND seq = 11`, &rs, a.id, uA.ID)
	if in != epc || why != "stop" || rs != -48 {
		t.Fatalf("stored d: scan in %q why %q, door rs %d", in, why, rs)
	}
	e.q(t, `SELECT d->'in'->>0 FROM unit_events WHERE tenant_id = $1 AND unit_id = $2 AND seq = 11`, &in, b.id, uB.ID)
	if in != "E28011606000020856E4F1A2B3C4D5E6" {
		t.Fatalf("school B scan in %q", in)
	}
	for _, s := range []school{a, b} {
		for table, q := range map[string]string{
			"boardings":     `SELECT count(*) FROM boardings WHERE tenant_id = $1`,
			"notifications": `SELECT count(*) FROM notifications WHERE tenant_id = $1`,
		} {
			if n := e.count(t, q, s.id); n != 0 {
				t.Fatalf("school %d: %d %s from Rev R events with no trip", s.id, n, table)
			}
		}
		if n := e.count(t, `SELECT count(*) FROM alerts WHERE tenant_id = $1 AND source = 'unit'
			AND kind = 'unknown_card'`, s.id); n != 1 {
			t.Fatalf("school %d: %d unknown_card alerts, want 1 (its DOOR)", s.id, n)
		}
	}
	if n := e.count(t, `SELECT count(*) FROM unit_rejects WHERE unit_id = $1 AND reason = 'before_allocation'`,
		uA.ID); n == 0 {
		t.Fatal("a DOOR from before the allocation was dropped")
	}
	if n := e.count(t, `SELECT count(*) FROM unit_rejects WHERE unit_id = $1`, uB.ID); n != 0 {
		t.Fatalf("school B: %d rejects", n)
	}
}
