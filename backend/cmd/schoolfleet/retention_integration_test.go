//go:build integration

package main

import (
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/ingest"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/worker"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
)

// M3.7 retention on the real database, two schools with different settings, run 10 days in the future: school A
// (positions 7 days, photos 3) loses its positions, unit events and photos; school B (defaults, 30) keeps them,
// except a document past its own expiry. Files leave the disk and their rows are marked deleted. unit_rejects go
// with the unit's school retention, at once for a unit in stock, and for rows from before the unit's allocation.
// A second round changes nothing. Then the offline sweep turns off only the bus whose unit is not connected.
func TestRetentionTwoSchools(t *testing.T) {
	e, a, b := newAuthEnv(t)
	ctx := t.Context()
	e.exec(t, `INSERT INTO tenant_settings (tenant_id, position_retention_days, photo_retention_days) VALUES ($1, 7, 3)`,
		a.id)
	e.exec(t, `INSERT INTO tenant_settings (tenant_id) VALUES ($1)`, b.id)
	busA := e.vehicle(t, e.owner(t, a), e.campusOf(t, a), "GJ01RT0001")
	busB := e.vehicle(t, e.owner(t, b), e.campusOf(t, b), "GJ01RT0002")
	unit := func(tenant, bus *int64, status, allocated string) int64 {
		t.Helper()
		var id int64
		e.q(t, `INSERT INTO bus_units (uid, hw_rev, secret_hash, tenant_id, vehicle_id, status, allocated_at,
				installed_at)
			VALUES ($1, 'C1', 'x', $2, $3, $4, now() - $5::interval,
			        CASE WHEN $3::bigint IS NOT NULL THEN now() - $5::interval END)
			RETURNING id`, &id, randomUID(t), tenant, bus, status, allocated)
		return id
	}
	unitA := unit(&a.id, &busA, "installed", "1 hour")
	unitB := unit(&b.id, &busB, "installed", "1 hour")
	unitB2 := unit(&b.id, nil, "allocated", "0 seconds") // just allocated: a previous school's rows are older
	stock := unit(nil, nil, "stock", "0 seconds")

	for _, s := range []struct {
		tenant, unit, bus, driverUser int64
	}{{a.id, unitA, busA, a.driverID}, {b.id, unitB, busB, b.driverID}} {
		e.exec(t, `INSERT INTO positions (tenant_id, unit_id, vehicle_id, seq, at, lat, lon)
			VALUES ($1, $2, $3, 1, now() - interval '20 hours', 23.0, 72.5)`, s.tenant, s.unit, s.bus)
		e.exec(t, `INSERT INTO unit_events (tenant_id, unit_id, vehicle_id, seq, kind, at, d, source_key, received_at)
			VALUES ($1, $2::bigint, $3, 2, 'TAP', now() - interval '20 hours', '{"uid":"04A1B2C3"}', $2::bigint || ':2', now())`,
			s.tenant, s.unit, s.bus)
		var crewID, routeID, tripID, campusID int64
		e.q(t, `SELECT id FROM campuses WHERE tenant_id = $1 LIMIT 1`, &campusID, s.tenant)
		e.q(t, `INSERT INTO crew (tenant_id, user_id, kind, licence_no, licence_expiry)
			VALUES ($1, $2, 'driver', 'GJ01RT9999', current_date + 365) RETURNING id`, &crewID, s.tenant, s.driverUser)
		e.q(t, `INSERT INTO routes (tenant_id, campus_id, code, name, direction, vehicle_id, driver_crew_id, planned_start)
			VALUES ($1, $2, 'RT-01', 'RT-01', 'to_school', $3, $4, '07:00') RETURNING id`,
			&routeID, s.tenant, campusID, s.bus, crewID)
		e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, driver_crew_id, status, started_at, started_by)
			VALUES ($1, $2, current_date, $3, $4, 'started', now() - interval '21 hours', 'auto') RETURNING id`,
			&tripID, s.tenant, routeID, s.bus, crewID)
		e.exec(t, `INSERT INTO trip_crew_positions (tenant_id, trip_id, crew_id, at, received_at, lat, lon, accuracy_m)
			VALUES ($1, $2, $3, now() - interval '20 hours', now(), 23.0, 72.5, 12)`, s.tenant, tripID, crewID)
	}

	// Files: A's photo (5 days old, made when its retention was 30), B's photo (new), B's document expiring
	// tomorrow, and a row whose file is already gone.
	dir := t.TempDir()
	file := func(tenant int64, kind, created, expires string) (int64, string) {
		t.Helper()
		key := filepath.ToSlash(filepath.Join(randomUID(t), kind, "f.jpg"))
		if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(key)), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, key), []byte("jpeg"), 0o600); err != nil {
			t.Fatal(err)
		}
		var id int64
		e.q(t, `INSERT INTO files (tenant_id, kind, storage_key, content_type, bytes, sha256, created_at, expires_at)
			VALUES ($1, $2, $3, 'image/jpeg', 4, '\x00', now() - $4::interval, now() + $5::interval) RETURNING id`,
			&id, tenant, kind, key, created, expires)
		return id, key
	}
	photoA, keyA := file(a.id, "boarding_photo", "5 days", "25 days")
	photoB, keyB := file(b.id, "boarding_photo", "0 seconds", "30 days")
	docB, keyDoc := file(b.id, "document", "0 seconds", "1 day")
	goneA, keyGone := file(a.id, "incident_photo", "0 seconds", "1 day")
	if err := os.Remove(filepath.Join(dir, keyGone)); err != nil {
		t.Fatal(err)
	}

	reject := func(unit int64, reason, received string) int64 {
		t.Helper()
		var id int64
		var seq *int64
		if reason == "pending_tap" {
			seq = &unit
		}
		e.q(t, `INSERT INTO unit_rejects (unit_id, channel, reason, payload, received_at, photo_seq)
			VALUES ($1, 'telemetry', $2, '\x7b7d', now() - $3::interval, $4) RETURNING id`, &id, unit, reason,
			received, seq)
		return id
	}
	rejA := reject(unitA, "invalid", "0 seconds")          // 10 days old at the run: past A's 7
	rejB := reject(unitB, "pending_events", "0 seconds")   // 10 days: within B's 30
	heldB := reject(unitB, "pending_tap", "0 seconds")     // B's photos: 30
	beforeB2 := reject(unitB2, "invalid", "2 hours")       // before B2's allocation: a previous school's
	afterB2 := reject(unitB2, "invalid", "-1 minute")      // after it
	rejStock := reject(stock, "did_mismatch", "0 seconds") // a unit in stock keeps nothing

	var now time.Time
	e.q(t, `SELECT now()`, &now)
	w := worker.Retention{DB: e.plat, FilesDir: dir, Log: slog.New(slog.DiscardHandler),
		Clock: clock.NewFake(now.Add(10 * 24 * time.Hour))}
	for round := range 2 {
		if err := w.Round(ctx); err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		for _, c := range []struct {
			what string
			sql  string
			arg  any
			want int
		}{
			{"A positions", `SELECT count(*) FROM positions WHERE tenant_id = $1 AND at > now() - interval '2 days'`, a.id, 0},
			{"B positions", `SELECT count(*) FROM positions WHERE tenant_id = $1 AND at > now() - interval '2 days'`, b.id, 1},
			{"A unit events", `SELECT count(*) FROM unit_events WHERE tenant_id = $1`, a.id, 0},
			{"B unit events", `SELECT count(*) FROM unit_events WHERE tenant_id = $1`, b.id, 1},
			{"A crew positions", `SELECT count(*) FROM trip_crew_positions WHERE tenant_id = $1`, a.id, 0},
			{"B crew positions", `SELECT count(*) FROM trip_crew_positions WHERE tenant_id = $1`, b.id, 1},
			{"A photo deleted", `SELECT count(*) FROM files WHERE id = $1 AND deleted_at IS NOT NULL`, photoA, 1},
			{"A gone file deleted", `SELECT count(*) FROM files WHERE id = $1 AND deleted_at IS NOT NULL`, goneA, 1},
			{"B photo kept", `SELECT count(*) FROM files WHERE id = $1 AND deleted_at IS NULL`, photoB, 1},
			{"B document deleted", `SELECT count(*) FROM files WHERE id = $1 AND deleted_at IS NOT NULL`, docB, 1},
		} {
			if got := e.count(t, c.sql, c.arg); got != c.want {
				t.Errorf("round %d: %s = %d, want %d", round, c.what, got, c.want)
			}
		}
		for key, want := range map[string]bool{keyA: false, keyB: true, keyDoc: false} {
			if _, err := os.Stat(filepath.Join(dir, key)); (err == nil) != want {
				t.Errorf("round %d: file %s on disk = %v, want %v", round, key, err == nil, want)
			}
		}
		var kept []int64
		for _, id := range []int64{rejA, rejB, heldB, beforeB2, afterB2, rejStock} {
			if e.count(t, `SELECT count(*) FROM unit_rejects WHERE id = $1`, id) == 1 {
				kept = append(kept, id)
			}
		}
		if want := []int64{rejB, heldB, afterB2}; !slices.Equal(kept, want) {
			t.Errorf("round %d: unit_rejects kept %v, want %v (A %d, stock %d, before B2 %d)", round, kept, want,
				rejA, rejStock, beforeB2)
		}
	}

	// Offline sweep: both buses and units shown online; only B's unit is connected.
	for _, s := range []struct{ tenant, bus, unit int64 }{{a.id, busA, unitA}, {b.id, busB, unitB}} {
		e.exec(t, `INSERT INTO vehicle_live (tenant_id, vehicle_id, unit_id, at, lat, lon, online)
			VALUES ($1, $2, $3, now(), 23.0, 72.5, true)`, s.tenant, s.bus, s.unit)
		e.exec(t, `UPDATE bus_units SET last_status = '{"v":1,"online":true,"rdr":{"ok":true}}' WHERE id = $1`, s.unit)
	}
	off, units, err := ingest.DBPipeline{DB: ingest.InPlatform(e.plat)}.SweepOffline(ctx, []int64{unitB})
	if err != nil {
		t.Fatal(err)
	}
	// M8R.12: the units too (a Rev R bus has no vehicle_live row); the health fields stay.
	if !slices.Contains(units, unitA) || slices.Contains(units, unitB) {
		t.Fatalf("swept units %v: want A's (%d) and not B's (%d)", units, unitA, unitB)
	}
	if e.count(t, `SELECT count(*) FROM bus_units WHERE id = $1 AND last_status->>'online' = 'false'
			AND last_status->'rdr'->>'ok' = 'true'`, unitA) != 1 ||
		e.count(t, `SELECT count(*) FROM bus_units WHERE id = $1 AND last_status->>'online' = 'true'`, unitB) != 1 {
		t.Fatal("bus_units online flags after the sweep")
	}
	var sawA, sawB bool
	for _, n := range off {
		sawA = sawA || (n.TenantID == a.id && n.VehicleID == busA && n.UnitID == unitA && !n.Online)
		sawB = sawB || n.TenantID == b.id
	}
	if !sawA || sawB {
		t.Fatalf("swept %+v: want A's bus and not B's", off)
	}
	if e.count(t, `SELECT count(*) FROM vehicle_live WHERE tenant_id = $1 AND online`, a.id) != 0 ||
		e.count(t, `SELECT count(*) FROM vehicle_live WHERE tenant_id = $1 AND online`, b.id) != 1 {
		t.Fatal("vehicle_live online flags after the sweep")
	}
	// B's unit moved off its bus: even connected, the bus is no longer shown online through it.
	e.exec(t, `UPDATE bus_units SET status = 'allocated', vehicle_id = NULL, installed_at = NULL WHERE id = $1`, unitB)
	if _, _, err := (ingest.DBPipeline{DB: ingest.InPlatform(e.plat)}).SweepOffline(ctx, []int64{unitB}); err != nil {
		t.Fatal(err)
	}
	if e.count(t, `SELECT count(*) FROM vehicle_live WHERE tenant_id = $1 AND online`, b.id) != 0 {
		t.Fatal("a bus stays online through a unit no longer installed on it")
	}
}
