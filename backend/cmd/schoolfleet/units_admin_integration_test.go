//go:build integration

package main

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/admin/adminauth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/admin/units"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/platformq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/devicesecret"
)

func stationSecret(t *testing.T) string {
	t.Helper()
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// imeiOf is a 15-digit IMEI made from the uid's hex, so each test unit has its own.
func imeiOf(t *testing.T, uid string) string {
	t.Helper()
	n, err := strconv.ParseInt(uid[3:], 16, 64)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("86%013d", n)
}

func unitPath(p string, id int64) string { return strings.Replace(p, "{id}", fmt.Sprint(id), 1) }

// TestAdminUnits: M6.3 — the unit lifecycle in /admin (docs/05 §13) across two schools: provision → allocate →
// install (the bus's open trips take the unit) → replace mid-trip (old to repair, running trip ended by admin, trips
// moved) → return to stock with a new secret → retire; illegal moves 409, another school's bus or unit 404; roles;
// every change in the unit's history; commands queued with a 24 h expiry.
func TestAdminUnits(t *testing.T) {
	e, a, b := newAuthEnv(t)
	la, lb := e.liveSchool(t, a), e.liveSchool(t, b)
	sup := e.adminAs(t, adminauth.RoleSuperadmin)
	inst := e.adminAs(t, adminauth.RoleInstaller)
	support := e.adminAs(t, adminauth.RoleSupport)
	billing := e.adminAs(t, adminauth.RoleBilling)
	do := func(c adminCookies, method, path string, body any) resp {
		t.Helper()
		return e.do(t, adminCall(c, method, path, body))
	}
	want := func(what string, r resp, code int, errCode string) {
		t.Helper()
		wantCode(t, what, r, code, errCode)
	}
	provision := func(c adminCookies) (int64, string) {
		t.Helper()
		uid := randomUID(t)
		r := do(c, http.MethodPost, units.PathUnits, map[string]any{"uid": uid, "hw_rev": "R",
			"imei": imeiOf(t, uid), "secret": stationSecret(t)})
		want("provision "+uid, r, http.StatusCreated, "")
		if r.body["status"] != "stock" || strings.Contains(r.raw, "secret") {
			t.Fatalf("provisioned: %s", r.raw)
		}
		return int64(r.body["id"].(float64)), uid
	}
	unitRow := func(id int64) (status string, tenant, vehicle *int64) {
		t.Helper()
		e.q(t, `SELECT status FROM bus_units WHERE id = $1`, &status, id)
		e.q(t, `SELECT tenant_id FROM bus_units WHERE id = $1`, &tenant, id)
		e.q(t, `SELECT vehicle_id FROM bus_units WHERE id = $1`, &vehicle, id)
		return
	}
	tripUnit := func(trip int64) *int64 {
		var u *int64
		e.q(t, `SELECT unit_id FROM trips WHERE id = $1`, &u, trip)
		return u
	}

	// ── Provision: installer yes, billing/support no; secret stored as argon2id only; duplicate uid 409 ──
	want("billing provisions", do(billing, http.MethodPost, units.PathUnits, map[string]any{"uid": randomUID(t),
		"hw_rev": "R", "secret": stationSecret(t)}), http.StatusForbidden, "")
	want("support provisions", do(support, http.MethodPost, units.PathUnits, map[string]any{"uid": randomUID(t),
		"hw_rev": "R", "secret": stationSecret(t)}), http.StatusForbidden, "")
	u1, uid1 := provision(inst)
	u2, uid2 := provision(inst)
	uB, _ := provision(inst)
	secret := stationSecret(t)
	r := do(inst, http.MethodPost, units.PathUnits, map[string]any{"uid": uid1, "hw_rev": "R", "secret": secret})
	want("duplicate uid", r, http.StatusConflict, "duplicate")
	var hash string
	e.q(t, `SELECT secret_hash FROM bus_units WHERE id = $1`, &hash, u1)
	if !strings.HasPrefix(hash, "argon2id$") {
		t.Fatalf("hash %q", hash)
	}
	if r := do(inst, http.MethodPost, units.PathUnits, map[string]any{"uid": "SB-xyz", "hw_rev": "R",
		"secret": secret}); r.code != http.StatusUnprocessableEntity && r.code != http.StatusBadRequest {
		t.Fatalf("bad uid: %d", r.code)
	}

	// ── Allocate ──
	want("install a stock unit", do(inst, http.MethodPost, unitPath(units.PathInstall, u1),
		map[string]any{"vehicle_id": la.bus1}), http.StatusConflict, "unit_state")
	want("allocate to no school", do(inst, http.MethodPost, unitPath(units.PathAllocate, u1),
		map[string]any{"school_id": 999999999}), http.StatusNotFound, "not_found")
	for _, u := range []int64{u1, u2} {
		want("allocate A", do(inst, http.MethodPost, unitPath(units.PathAllocate, u),
			map[string]any{"school_id": a.id}), http.StatusOK, "")
	}
	want("allocate B", do(inst, http.MethodPost, unitPath(units.PathAllocate, uB),
		map[string]any{"school_id": b.id}), http.StatusOK, "")
	want("allocate twice", do(inst, http.MethodPost, unitPath(units.PathAllocate, u1),
		map[string]any{"school_id": b.id}), http.StatusConflict, "unit_state")

	// ── Install: own school's bus only; the bus's open trips (today's running, tomorrow's) take the unit ──
	want("install on B's bus", do(inst, http.MethodPost, unitPath(units.PathInstall, u1),
		map[string]any{"vehicle_id": lb.bus1}), http.StatusNotFound, "not_found")
	want("install", do(inst, http.MethodPost, unitPath(units.PathInstall, u1),
		map[string]any{"vehicle_id": la.bus1}), http.StatusOK, "")
	if got := tripUnit(la.trip); got == nil || *got != u1 {
		t.Fatalf("running trip unit = %v, want %d", got, u1)
	}
	if got := tripUnit(la.scheduledTrip); got == nil || *got != u1 {
		t.Fatalf("tomorrow's trip unit = %v", got)
	}
	if got := tripUnit(lb.trip); got != nil {
		t.Fatalf("school B's trip touched: %v", *got)
	}
	want("second unit on the same bus", do(inst, http.MethodPost, unitPath(units.PathInstall, u2),
		map[string]any{"vehicle_id": la.bus1}), http.StatusConflict, "bus_has_unit")

	// ── Replace mid-trip ──
	want("replace with B's unit", do(inst, http.MethodPost, unitPath(units.PathReplace, u1),
		map[string]any{"new_unit_id": uB}), http.StatusNotFound, "not_found")
	r = do(inst, http.MethodPost, unitPath(units.PathReplace, u1), map[string]any{"new_unit_id": u2})
	want("replace", r, http.StatusOK, "")
	if r.body["uid"] != uid2 || r.body["status"] != "installed" {
		t.Fatalf("replace returns the new unit: %s", r.raw)
	}
	if st, ten, veh := unitRow(u1); st != "repair" || ten == nil || *ten != a.id || veh != nil {
		t.Fatalf("old unit: %s %v %v", st, ten, veh)
	}
	var tripStatus, endedBy string
	e.q(t, `SELECT status FROM trips WHERE id = $1`, &tripStatus, la.trip)
	e.q(t, `SELECT coalesce(ended_by, '') FROM trips WHERE id = $1`, &endedBy, la.trip)
	if tripStatus != "completed" || endedBy != "admin" {
		t.Fatalf("running trip after replace: %s %s", tripStatus, endedBy)
	}
	var arrived int
	e.q(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'arrived_school'`, &arrived, a.id)
	if arrived != 0 {
		t.Fatalf("an arrived push for a trip ended by a unit swap: %d", arrived)
	}
	if got := tripUnit(la.scheduledTrip); got == nil || *got != u2 {
		t.Fatalf("tomorrow's trip after replace = %v, want %d", got, u2)
	}
	if st, _, _ := unitRow(uB); st != "allocated" {
		t.Fatalf("B's unit touched: %s", st)
	}
	// Ingest's trip follow-up must not send the new unit a TRIP_END for the trip the old unit ran.
	if err := e.plat(t.Context(), func(tx pgx.Tx) error {
		due, err := platformq.New(tx).TripCommandsDue(t.Context(), time.Now().Add(-time.Hour))
		for _, d := range due {
			if d.TripID == la.trip && d.UnitID == u2 {
				t.Errorf("TRIP_END of the admin-ended trip queued for the new unit")
			}
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}

	// ── The school check the composite FK used to make (trigger unit_of_row_tenant): as sf_app under school A's RLS,
	// a trip can't take school B's unit; the unit of A can. ──
	err := e.appDB.InTenant(t.Context(), a.id, func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Context(), `UPDATE trips SET unit_id = $1 WHERE id = $2`, uB, la.scheduledTrip)
		return err
	})
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "23503" {
		t.Fatalf("A's trip took B's unit: %v", err)
	}
	if err := e.appDB.InTenant(t.Context(), a.id, func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Context(), `UPDATE trips SET unit_id = $1 WHERE id = $2`, u2, la.scheduledTrip)
		return err
	}); err != nil {
		t.Fatalf("A's trip with A's unit: %v", err)
	}
	var student int64
	e.q(t, `SELECT student_id FROM student_guardians WHERE guardian_id = $1`, &student, la.guardian)
	err = e.appDB.InTenant(t.Context(), a.id, func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Context(), `INSERT INTO boardings (tenant_id, trip_id, student_id, kind, method, at, unit_id,
			source_key) VALUES ($1, $2, $3, 'board', 'rfid', now(), $4, $5)`, a.id, la.trip, student, uB, fmt.Sprint("unit-check:", student))
		return err
	})
	if !errors.As(err, &pg) || pg.Code != "23503" {
		t.Fatalf("A's boarding took B's unit: %v", err)
	}

	// ── Return to stock (new secret), retire (superadmin only; running trip ended; trips lose the unit) ──
	want("return an installed unit", do(inst, http.MethodPost, unitPath(units.PathReturn, u2),
		map[string]any{"secret": stationSecret(t)}), http.StatusConflict, "unit_state")
	r = do(support, http.MethodPost, unitPath(units.PathCommands, u1), map[string]any{"type": "REBOOT"})
	want("queue before return", r, http.StatusCreated, "")
	staleCmd := int64(r.body["id"].(float64))
	want("return", do(inst, http.MethodPost, unitPath(units.PathReturn, u1),
		map[string]any{"secret": secret}), http.StatusOK, "")
	if st, ten, _ := unitRow(u1); st != "stock" || ten != nil {
		t.Fatalf("returned: %s %v", st, ten)
	}
	var cmdStatus string
	e.q(t, `SELECT status FROM unit_commands WHERE id = $1`, &cmdStatus, staleCmd)
	if cmdStatus != "expired" {
		t.Fatalf("a returned unit's queued command is %s, want expired", cmdStatus)
	}
	e.q(t, `SELECT secret_hash FROM bus_units WHERE id = $1`, &hash, u1)
	if ok, err := devicesecret.Verify(secret, hash); err != nil || !ok {
		t.Fatalf("new secret not stored: %v %v", ok, err)
	}
	want("installer retires", do(inst, http.MethodPost, unitPath(units.PathRetire, u2),
		map[string]any{"reason": "stolen"}), http.StatusForbidden, "")
	e.exec(t, `UPDATE trips SET status = 'started', started_at = now(), started_by = 'unit' WHERE id = $1`,
		la.scheduledTrip)
	want("retire", do(sup, http.MethodPost, unitPath(units.PathRetire, u2), map[string]any{"reason": "stolen"}),
		http.StatusOK, "")
	e.q(t, `SELECT status FROM trips WHERE id = $1`, &tripStatus, la.scheduledTrip)
	if st, _, veh := unitRow(u2); st != "retired" || veh != nil || tripStatus != "completed" {
		t.Fatalf("retired: %s %v trip %s", st, veh, tripStatus)
	}
	want("retire twice", do(sup, http.MethodPost, unitPath(units.PathRetire, u2), map[string]any{"reason": "x"}),
		http.StatusConflict, "unit_state")

	// ── Commands ──
	want("billing sends", do(billing, http.MethodPost, unitPath(units.PathCommands, uB),
		map[string]any{"type": "PING"}), http.StatusForbidden, "")
	want("support resets", do(support, http.MethodPost, unitPath(units.PathCommands, uB),
		map[string]any{"type": "FACTORY_RESET", "confirm": true}), http.StatusForbidden, "")
	want("reset unconfirmed", do(sup, http.MethodPost, unitPath(units.PathCommands, uB),
		map[string]any{"type": "FACTORY_RESET"}), http.StatusUnprocessableEntity, "confirm_required")
	if r := do(support, http.MethodPost, unitPath(units.PathCommands, uB), map[string]any{"type": "OTA"}); r.code < 400 {
		t.Fatalf("OTA from admin: %d", r.code)
	}
	r = do(support, http.MethodPost, unitPath(units.PathCommands, uB), map[string]any{"type": "PING"})
	want("ping", r, http.StatusCreated, "")
	var ttl int64
	e.q(t, `SELECT (cmd->>'exp')::bigint - extract(epoch FROM created_at)::bigint FROM unit_commands WHERE id = $1`,
		&ttl, int64(r.body["id"].(float64)))
	if ttl < 86390 || ttl > 86410 {
		t.Fatalf("command ttl %d s, want 24 h", ttl)
	}
	want("command to a retired unit", do(sup, http.MethodPost, unitPath(units.PathCommands, u2),
		map[string]any{"type": "PING"}), http.StatusConflict, "unit_state")

	// ── Reads: history from the audit log, commands, list filters; billing may read ──
	g := do(billing, http.MethodGet, unitPath(units.PathUnit, u1), nil)
	want("get", g, http.StatusOK, "")
	var actions []string
	for _, h := range g.body["history"].([]any) {
		actions = append(actions, h.(map[string]any)["action"].(string))
	}
	if strings.Join(actions, ",") != "unit.returned,unit.command,unit.replaced,unit.installed,unit.allocated,unit.provisioned" {
		t.Fatalf("history %v", actions)
	}
	if g := do(billing, http.MethodGet, unitPath(units.PathUnit, uB), nil); len(g.body["commands"].([]any)) != 1 {
		t.Fatalf("commands: %s", g.raw)
	}
	want("get missing", do(billing, http.MethodGet, unitPath(units.PathUnit, 999999999), nil), http.StatusNotFound, "")
	l := do(billing, http.MethodGet, units.PathUnits+fmt.Sprintf("?school=%d", b.id), nil)
	want("list B", l, http.StatusOK, "")
	if got := listIDs(t, l); len(got) != 1 || got[0] != uB {
		t.Fatalf("list B %v", got)
	}
	if got := listIDs(t, do(billing, http.MethodGet, units.PathUnits+"?q="+uid1, nil)); len(got) != 1 || got[0] != u1 {
		t.Fatalf("q=%s %v", uid1, got)
	}
	if r := do(billing, http.MethodGet, units.PathUnits+"?q=SB%25", nil); r.code != http.StatusBadRequest &&
		r.code != http.StatusUnprocessableEntity {
		t.Fatalf("LIKE wildcard in q: %d", r.code)
	}

	// Retire from allocated; allocating to a cancelled school is 404.
	want("retire allocated", do(sup, http.MethodPost, unitPath(units.PathRetire, uB), map[string]any{"reason": "dead"}),
		http.StatusOK, "")
	if st, _, _ := unitRow(uB); st != "retired" {
		t.Fatalf("retired from allocated: %s", st)
	}
	e.exec(t, `UPDATE tenants SET status = 'cancelled', cancelled_at = now() WHERE id = $1`, b.id)
	want("allocate to a cancelled school", do(inst, http.MethodPost, unitPath(units.PathAllocate, u1),
		map[string]any{"school_id": b.id}), http.StatusNotFound, "not_found")
}
