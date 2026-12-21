//go:build integration

package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/ingest"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/students"
	baseconfig "github.com/Shubhamf0073/previa-school-fleet/backend/platform/config"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db/platformdb"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/protocol"
)

// M3.5 on the real database, two schools: each unit's config data comes from its own school only (roster, routes,
// settings, running trip); a card issued in the portal reaches it; cfgVer moves only with the data; commands go to
// their unit, an ack from another unit changes nothing, and an expired command is never sent.
func TestDownlinkTwoSchools(t *testing.T) {
	platURL := os.Getenv("TEST_PLATFORM_URL")
	e, a, b := newAuthEnv(t)
	ctx := t.Context()

	type side struct {
		bus, route, student int64
		unit                int64
	}
	setup := func(s school, reg, code, name string) side {
		t.Helper()
		o := e.owner(t, s)
		campus := e.campusOf(t, s)
		x := side{}
		x.bus = e.vehicle(t, o, campus, reg)
		var stop int64
		x.route, stop = e.routeOnBus(t, o, campus, x.bus, code, "to_school")
		r := e.do(t, schoolCall(o, http.MethodPost, students.Path, with(studentBody(campus, "D-1"), "name", name,
			"to_route_id", x.route, "to_stop_id", stop)))
		wantCode(t, "student "+name, r, http.StatusCreated, "")
		x.student = idOf(r)
		e.q(t, `INSERT INTO bus_units (uid, hw_rev, secret_hash, tenant_id, vehicle_id, status, allocated_at, installed_at)
			VALUES ($1, 'C1', 'x', $2, $3, 'installed', now(), now()) RETURNING id`, &x.unit, randomUID(t), s.id, x.bus)
		return x
	}
	A, B := setup(a, "GJ01DL0001", "R-01", "Aarav Shah"), setup(b, "GJ01DL0002", "R-01", "Meera Iyer")
	var spare int64 // allocated to A, not installed: no bus data
	e.q(t, `INSERT INTO bus_units (uid, hw_rev, secret_hash, tenant_id, status, allocated_at)
		VALUES ($1, 'C1', 'x', $2, 'allocated', now()) RETURNING id`, &spare, randomUID(t), a.id)

	plat, err := platformdb.Open(ctx, baseconfig.Secret(platURL), db.Options{Name: "test-downlink", MaxConns: 3})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(plat.Close)
	inPlat := func(ctx2 context.Context, fn func(pgx.Tx) error) error { return platformdb.InPlatform(ctx2, plat, fn) }
	store := ingest.DBDownlink{DB: inPlat}
	load := func() map[int64]ingest.UnitConfigInput {
		t.Helper()
		ins, err := store.LoadConfigs(ctx, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		m := map[int64]ingest.UnitConfigInput{}
		for _, in := range ins {
			m[in.UnitID] = in
		}
		return m
	}

	// No cards yet: empty rosters, but routes with their stop and the school's settings.
	m := load()
	ca, cb, cs := m[A.unit], m[B.unit], m[spare]
	if ca.TenantCode != a.code || cb.TenantCode != b.code || len(ca.Cards) != 0 || len(ca.Routes) != 1 ||
		ca.Routes[0].ID != A.route || len(ca.Routes[0].Stops) != 1 || ca.Routes[0].Start == "" ||
		ca.SpeedKmh != 40 || ca.PhotoOnTap || // no settings row: defaults, no photos (M8R.11)
		ca.Trip != nil || ca.Routes[0].Trip != 0 {
		t.Fatalf("A config input: %+v", ca)
	}
	if cs.UnitID != spare || cs.VehicleID != nil || len(cs.Routes) != 0 || len(cs.Cards) != 0 {
		t.Fatalf("spare unit: %+v", cs)
	}

	// The same card uid issued in both schools through the portal: each unit gets only its own child.
	oa, ob := e.owner(t, a), e.owner(t, b)
	wantCode(t, "issue A", e.do(t, issue(oa, A.student, "04A1B2C3")), http.StatusOK, "")
	wantCode(t, "issue B", e.do(t, issue(ob, B.student, "04A1B2C3")), http.StatusOK, "")
	m = load()
	ca, cb = m[A.unit], m[B.unit]
	if len(ca.Cards) != 1 || ca.Cards[0].Name != "Aarav Shah" || len(cb.Cards) != 1 || cb.Cards[0].Name != "Meera Iyer" ||
		ca.RosterVer == 0 || ca.RosterVer != e.rosterVer(t, A.bus) {
		t.Fatalf("rosters: A %+v (ver %d) B %+v", ca.Cards, ca.RosterVer, cb.Cards)
	}

	// UHF EPC cards (M8R.5) replace them: each unit's roster carries its own school's EPC.
	const epcA, epcB = "E28011700000020A1B2C3D4E", "E28011700000020A1B2C3D4E5F6A7B8C"
	wantCode(t, "EPC A", e.do(t, issue(oa, A.student, epcA)), http.StatusOK, "")
	wantCode(t, "EPC B", e.do(t, issue(ob, B.student, epcB)), http.StatusOK, "")
	m = load()
	ca, cb = m[A.unit], m[B.unit]
	if len(ca.Cards) != 1 || ca.Cards[0].UID != epcA || len(cb.Cards) != 1 || cb.Cards[0].UID != epcB ||
		ca.RosterVer != e.rosterVer(t, A.bus) || cb.RosterVer != e.rosterVer(t, B.bus) {
		t.Fatalf("EPC rosters: A %+v (ver %d) B %+v (ver %d)", ca.Cards, ca.RosterVer, cb.Cards, cb.RosterVer)
	}

	// cfgVer: 1 for the first config, unchanged for the same hash, next for a new one.
	ver := func(in ingest.UnitConfigInput, h string) int32 {
		t.Helper()
		v, err := store.SetConfigVersion(ctx, in, []byte(h))
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if v := ver(ca, "h1"); v != 1 {
		t.Fatalf("first cfgVer %d", v)
	}
	ca = load()[A.unit]
	if v := ver(ca, "h1"); v != 1 || string(ca.CfgHash) != "h1" {
		t.Fatalf("same hash: %d", v)
	}
	if v := ver(ca, "h2"); v != 2 || load()[B.unit].CfgVer != 0 {
		t.Fatalf("new hash: %d", v)
	}

	// routes[].trip (M4.2b): today's scheduled trip; tomorrow's and a cancelled one never count, a running one wins.
	var tripB, tomorrowB int64
	e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, status)
		VALUES ($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date, $3, 'scheduled') RETURNING id`, &tripB, b.id, B.route, B.bus)
	e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, status)
		VALUES ($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date + 1, $3, 'scheduled') RETURNING id`,
		&tomorrowB, b.id, B.route, B.bus)
	var cancelledA int64
	e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, status, cancel_reason)
		VALUES ($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date - 1, $3, 'cancelled', 'x') RETURNING id`,
		&cancelledA, a.id, A.route, A.bus)
	m = load()
	if m[B.unit].Routes[0].Trip != tripB || m[A.unit].Routes[0].Trip != 0 {
		t.Fatalf("route trips: A %+v B %+v", m[A.unit].Routes, m[B.unit].Routes)
	}

	// A trip started on A's bus: in A's config only. A revoked card leaves A's roster.
	var trip int64
	e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, status, started_at, started_by)
		VALUES ($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date, $3, 'started', now(), 'admin') RETURNING id`,
		&trip, a.id, A.route, A.bus)
	wantCode(t, "revoke A", e.do(t, revoke(oa, A.student, "lost")), http.StatusNoContent, "")
	m = load()
	if m[A.unit].Trip == nil || m[A.unit].Trip.ID != trip || m[A.unit].Trip.Route != A.route || m[B.unit].Trip != nil ||
		len(m[A.unit].Cards) != 0 || len(m[B.unit].Cards) != 1 || m[A.unit].Routes[0].Trip != trip ||
		m[B.unit].Routes[0].Trip != tripB {
		t.Fatalf("after trip + revoke: A %+v B %+v", m[A.unit], m[B.unit])
	}

	// Commands.
	now := time.Now()
	var cmdA, short int64
	if err := inPlat(ctx, func(tx pgx.Tx) error {
		var err error
		if cmdA, err = ingest.EnqueueCommand(ctx, tx, A.unit, protocol.CmdTripStart,
			protocol.TripStartParams{Trip: trip, Route: A.route}, now, now.Add(time.Hour), nil); err != nil {
			return err
		}
		short, err = ingest.EnqueueCommand(ctx, tx, A.unit, "PING", nil, now, now.Add(time.Second), nil)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := inPlat(ctx, func(tx pgx.Tx) error {
		_, err := ingest.EnqueueCommand(ctx, tx, A.unit, protocol.CmdTripStart, map[string]any{"trip": trip}, now,
			now.Add(time.Hour), nil) // route missing
		return err
	}); !errors.Is(err, ingest.ErrBadCommand) {
		t.Fatalf("invalid command queued: %v", err)
	}
	if n, err := store.ExpireCommands(ctx, now.Add(2*time.Second)); err != nil || n < 1 {
		t.Fatalf("expire: %d %v", n, err)
	}
	q, err := store.QueuedCommands(ctx, []int64{A.unit, B.unit})
	if err != nil || len(q) != 1 || q[0].ID != cmdA || q[0].UnitID != A.unit {
		t.Fatalf("queued: %+v %v", q, err)
	}
	if err := store.MarkCommandSent(ctx, cmdA, now); err != nil {
		t.Fatal(err)
	}
	pipe := ingest.DBPipeline{DB: inPlat}
	ack := []byte(`{"v":1,"id":"c1","ok":true,"t":1}`)
	if ok, err := pipe.AckCommand(ctx, ingest.Unit{ID: B.unit, TenantID: b.id}, cmdA, true, ack, now); err != nil || ok {
		t.Fatalf("B acked A's command: %v %v", ok, err)
	}
	if ok, err := pipe.AckCommand(ctx, ingest.Unit{ID: A.unit, TenantID: a.id}, short, true, ack, now); err != nil || ok {
		t.Fatalf("expired command acked: %v %v", ok, err)
	}
	if ok, err := pipe.AckCommand(ctx, ingest.Unit{ID: A.unit, TenantID: a.id}, cmdA, true, ack, now); err != nil || !ok {
		t.Fatalf("ack: %v %v", ok, err)
	}
	if ok, _ := pipe.AckCommand(ctx, ingest.Unit{ID: A.unit, TenantID: a.id}, cmdA, false, ack, now); ok {
		t.Fatal("second ack changed the command")
	}
	var status string
	e.q(t, `SELECT status || '/' || (SELECT status FROM unit_commands WHERE id = $2) FROM unit_commands WHERE id = $1`,
		&status, cmdA, short)
	if status != "acked/expired" {
		t.Errorf("statuses %s", status)
	}

	// Schools never read the config columns (platform-only).
	var readable bool
	e.q(t, `SELECT has_column_privilege('sf_app', 'bus_units', 'cfg_hash', 'SELECT')
		OR has_column_privilege('sf_app', 'bus_units', 'cfg_ver', 'SELECT')
		OR has_table_privilege('sf_app', 'unit_commands', 'SELECT')`, &readable)
	if readable {
		t.Error("sf_app can read the config columns or unit_commands")
	}
}
