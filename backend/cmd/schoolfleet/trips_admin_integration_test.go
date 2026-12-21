//go:build integration

package main

import (
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/ingest"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/campuses"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
)

// TestAdminTripStartEnd (M8R.16, docs/05 §1): a transport user starts and ends a bus's trip on the Trips page under
// the driver's rules — today's scheduled trip only, version-checked, one running trip per bus (ask, then end it auto),
// a failed inspection allowed first (none yet is fine), started_by/ended_by admin, trip_started for the riders'
// guardians, and ingest queues TRIP_START/TRIP_END for the bus's unit. Scoped per school and campus.
func TestAdminTripStartEnd(t *testing.T) {
	e, a, b := newAuthEnv(t)
	ca, cb := e.crewSchool(t, a), e.crewSchool(t, b)
	oa, ob := e.owner(t, a), e.owner(t, b)
	install := "install-adm-" + strings.ToLower(randomMobile(t))
	drv := e.pinSession(t, a, install)

	// One rider on R-01 in each school, with a linked guardian.
	rider := func(s school, route int64) int64 {
		var st int64
		e.q(t, `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, to_route_id)
			VALUES ($1, $2, 'A-1', 'Student-1', 'Grade 4', $3) RETURNING id`, &st, s.id, e.campusOf(t, s), route)
		g := e.guardian(t, s, randomMobile(t), true)
		e.exec(t, `INSERT INTO student_guardians (tenant_id, student_id, guardian_id, relation, is_primary)
			VALUES ($1, $2, $3, 'mother', true)`, s.id, st, g)
		return g
	}
	gA, gB := rider(a, ca.r1), rider(b, cb.r1)

	ver := func(id int64) int32 {
		var v int32
		e.q(t, `SELECT version FROM trips WHERE id = $1`, &v, id)
		return v
	}
	act := func(p portal, id int64, action string, body map[string]any) resp {
		return e.do(t, schoolCall(p, http.MethodPost, fmt.Sprintf("%s/%s", tripPath(id), action), body))
	}
	v := func(id int64) map[string]any { return map[string]any{"version": ver(id)} }

	// Scope: the other school → 404, another campus's transport manager → 404, the driver (crew client) → 403.
	wantCode(t, "other school starts", act(ob, ca.t2, "start", v(ca.t2)), http.StatusNotFound, "not_found")
	wantCode(t, "other school ends", act(ob, ca.t2, "end", v(ca.t2)), http.StatusNotFound, "not_found")
	r := e.do(t, schoolCall(oa, http.MethodPost, campuses.Path, campusBody("WEST")))
	wantCode(t, "campus", r, http.StatusCreated, "")
	west := idOf(r)
	tmWest := e.staffSession(t, a, "transport_manager", &west)
	wantCode(t, "west starts main", act(tmWest, ca.t2, "start", v(ca.t2)), http.StatusNotFound, "not_found")
	c := crewPost(drv, install, fmt.Sprintf("%s/start", tripPath(ca.t2)), v(ca.t2))
	wantCode(t, "driver on the portal start", e.do(t, c), http.StatusForbidden, "")

	// Gates: stale version, tomorrow's trip, a trip not running can't be ended.
	wantCode(t, "stale start", act(oa, ca.t2, "start", map[string]any{"version": ver(ca.t2) + 1}),
		http.StatusConflict, "trip_changed")
	wantCode(t, "tomorrow's start", act(oa, ca.t3, "start", v(ca.t3)), http.StatusConflict, "trip_not_today")
	wantCode(t, "end before start", act(oa, ca.t2, "end", v(ca.t2)), http.StatusConflict, "trip_not_started")

	// No inspection yet: the school may start it.
	r = act(oa, ca.t2, "start", v(ca.t2))
	wantCode(t, "start without inspection", r, http.StatusOK, "")
	if r.body["status"] != "started" || r.body["started_by"] != "admin" {
		t.Fatalf("start: %s", r.raw)
	}
	wantCode(t, "start again", act(oa, ca.t2, "start", v(ca.t2)), http.StatusConflict, "trip_not_scheduled")
	// Ingest's follow-up runs on the start's NOTIFY (here: by hand).
	f := ingest.NewTripFollowUp(ingest.InPlatform(e.plat), clock.System{}, slog.New(slog.DiscardHandler), nil)
	if _, err := f.Round(t.Context()); err != nil {
		t.Fatal(err)
	}

	// A failed inspection must be allowed first.
	wantCode(t, "failed inspection",
		e.do(t, crewPost(drv, install, crewTripPath(ca.t1, "inspection"), inspectionBody("brakes"))), http.StatusOK, "")
	wantCode(t, "start after a failed inspection", act(oa, ca.t1, "start", v(ca.t1)), http.StatusConflict,
		"inspection_failed")
	wantCode(t, "override", act(oa, ca.t1, "inspection-override",
		map[string]any{"version": ver(ca.t1), "reason": "brakes checked"}), http.StatusOK, "")

	// The bus still runs R-02: ask, then end it (auto).
	r = act(oa, ca.t1, "start", v(ca.t1))
	wantCode(t, "start on a busy bus", r, http.StatusConflict, "trip_running")
	if msg, _ := r.body["message"].(string); !strings.Contains(msg, "R-02") {
		t.Fatalf("trip_running names the running route: %s", r.raw)
	}
	r = act(oa, ca.t1, "start", map[string]any{"version": ver(ca.t1), "end_running": true})
	wantCode(t, "start confirmed", r, http.StatusOK, "")
	if st, by, _ := e.tripRow(t, ca.t1); st != "started" || by != "admin" {
		t.Fatalf("t1: %s started_by %s", st, by)
	}
	if st, _, by := e.tripRow(t, ca.t2); st != "completed" || by != "auto" {
		t.Fatalf("t2 after the confirmed start: %s ended_by %s", st, by)
	}
	started := `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'trip_started' AND guardian_id = $2
		AND (data->>'trip_id')::bigint = $3`
	if n := e.count(t, started, a.id, gA, ca.t1); n != 1 {
		t.Fatalf("trip_started for A's rider = %d, want 1", n)
	}
	if _, err := f.Round(t.Context()); err != nil {
		t.Fatal(err)
	}

	// End: version-checked, once.
	wantCode(t, "stale end", act(oa, ca.t1, "end", map[string]any{"version": ver(ca.t1) - 1}),
		http.StatusConflict, "trip_changed")
	r = act(oa, ca.t1, "end", v(ca.t1))
	wantCode(t, "end", r, http.StatusOK, "")
	if r.body["status"] != "completed" || r.body["ended_by"] != "admin" {
		t.Fatalf("end: %s", r.raw)
	}
	wantCode(t, "end again", act(oa, ca.t1, "end", v(ca.t1)), http.StatusConflict, "trip_not_started")

	// School B is untouched until its own owner starts its own trip.
	if st, _, _ := e.tripRow(t, cb.t1); st != "scheduled" {
		t.Fatalf("school B trip changed: %s", st)
	}
	if n := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'trip_started'`, b.id); n != 0 {
		t.Fatalf("B trip_started = %d", n)
	}
	wantCode(t, "B start", act(ob, cb.t1, "start", v(cb.t1)), http.StatusOK, "")
	if n := e.count(t, started, b.id, gB, cb.t1); n != 1 {
		t.Fatalf("trip_started for B's rider = %d, want 1", n)
	}

	// Audit, in A's own log.
	if n := e.count(t, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND entity = 'trip' AND entity_id = ANY($2)
		AND action IN ('trip.started','trip.ended')`, a.id, []int64{ca.t1, ca.t2}); n != 4 {
		t.Fatalf("A audit entries = %d, want 4", n)
	}

	// Ingest queues one TRIP_START/TRIP_END per unit and trip, for the school's own unit only.
	for range 2 {
		if _, err := f.Round(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	cmds := `SELECT count(*) FROM unit_commands WHERE unit_id = $1 AND cmd->>'type' = $2
		AND cmd->'p'->>'trip' = $3::bigint::text AND status = 'queued'`
	for _, k := range []struct {
		unit, trip int64
		typ        string
		want       int
	}{
		{ca.unit, ca.t2, "TRIP_START", 1}, {ca.unit, ca.t2, "TRIP_END", 1},
		{ca.unit, ca.t1, "TRIP_START", 1}, {ca.unit, ca.t1, "TRIP_END", 1},
		{cb.unit, cb.t1, "TRIP_START", 1}, {cb.unit, ca.t1, "TRIP_START", 0}, {ca.unit, cb.t1, "TRIP_START", 0},
	} {
		if n := e.count(t, cmds, k.unit, k.typ, k.trip); n != k.want {
			t.Fatalf("unit %d %s trip %d: %d commands, want %d", k.unit, k.typ, k.trip, n, k.want)
		}
	}
}
