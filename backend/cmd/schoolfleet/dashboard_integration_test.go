//go:build integration

package main

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/parent/family"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/student"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/dashboard"
)

func arrOf(t *testing.T, r resp, key string) []any {
	t.Helper()
	v, ok := r.body[key]
	if !ok || v == nil {
		t.Fatalf("expected non-null array %q in %s", key, r.raw)
	}
	arr, ok := v.([]any)
	if !ok {
		t.Fatalf("expected array %q, got %T in %s", key, v, r.raw)
	}
	return arr
}

// TestDashboardTwoSchoolsAndCampusScope verifies M8R.34 dashboard aggregates, Rev R sweep/antenna/compliance
// rollups, 30-min IST boarding buckets, open_alerts priority ordering (count-only DPDP messages), non-null empty
// arrays, and strict two-school + two-campus 404 isolation.
func TestDashboardTwoSchoolsAndCampusScope(t *testing.T) {
	e, a, b := newAuthEnv(t)
	oa, ob := e.owner(t, a), e.owner(t, b)
	c1A, c1B := e.campusOf(t, a), e.campusOf(t, b)
	// Retire seedSchool's placeholder vehicles so explicit fleet counts below are exact.
	e.exec(t, `UPDATE vehicles SET status = 'retired' WHERE tenant_id IN ($1, $2)`, a.id, b.id)
	var c2A int64
	e.q(t, `INSERT INTO campuses (tenant_id, code, name, lat, lon) VALUES ($1, 'EAST', 'East Campus', 23.02, 72.58)
		RETURNING id`, &c2A, a.id)

	tmC1 := e.staffSession(t, a, "transport_manager", &c1A)
	tmC2 := e.staffSession(t, a, "transport_manager", &c2A)

	// Empty campus returns non-null empty arrays and zeroes.
	empty := e.do(t, schoolCall(tmC2, http.MethodGet, dashboard.Path, nil))
	wantCode(t, "empty campus dashboard", empty, http.StatusOK, "")
	if len(arrOf(t, empty, "active_trips")) != 0 || len(arrOf(t, empty, "activity_buckets")) != 0 ||
		len(arrOf(t, empty, "open_alerts")) != 0 {
		t.Fatalf("expected empty arrays for empty campus: %s", empty.raw)
	}

	// Vehicles & Rev R units across school A (campus 1 + campus 2) and school B.
	var vA1, vA2, vB1 int64
	e.q(t, `INSERT INTO vehicles (tenant_id, campus_id, reg_no, label, seats, fitness_expiry, insurance_expiry, status)
		VALUES ($1, $2, 'GJ01AA1001', 'Bus A1', 40, (now() AT TIME ZONE 'Asia/Kolkata')::date + 10,
		        (now() AT TIME ZONE 'Asia/Kolkata')::date + 90, 'active') RETURNING id`, &vA1, a.id, c1A)
	e.q(t, `INSERT INTO vehicles (tenant_id, campus_id, reg_no, label, seats, fitness_expiry, status)
		VALUES ($1, $2, 'GJ01AA1002', 'Bus A2', 40, (now() AT TIME ZONE 'Asia/Kolkata')::date + 60, 'active')
		RETURNING id`, &vA2, a.id, c2A)
	e.q(t, `INSERT INTO vehicles (tenant_id, campus_id, reg_no, label, seats, fitness_expiry, status)
		VALUES ($1, $2, 'GJ01BB1001', 'Bus B1', 40, (now() AT TIME ZONE 'Asia/Kolkata')::date + 5, 'active')
		RETURNING id`, &vB1, b.id, c1B)

	var uA1, uA2 int64
	e.q(t, `INSERT INTO bus_units (uid, hw_rev, secret_hash, tenant_id, vehicle_id, status, allocated_at, installed_at, last_status)
		VALUES ($1, 'R', 'x', $2, $3, 'installed', now() - interval '1 day', now() - interval '1 day',
		        '{"v":1,"online":true,"rdr":{"ok":true,"ant":"1011"}}') RETURNING id`, &uA1, randomUID(t), a.id, vA1)
	e.q(t, `INSERT INTO bus_units (uid, hw_rev, secret_hash, tenant_id, vehicle_id, status, allocated_at, installed_at, last_status)
		VALUES ($1, 'R', 'x', $2, $3, 'installed', now() - interval '1 day', now() - interval '1 day',
		        '{"v":1,"online":false,"rdr":{"ok":false,"ant":"1111"}}') RETURNING id`, &uA2, randomUID(t), a.id, vA2)
	e.exec(t, `INSERT INTO bus_units (uid, hw_rev, secret_hash, tenant_id, vehicle_id, status, allocated_at, installed_at, last_status)
		VALUES ($1, 'R', 'x', $2, $3, 'installed', now() - interval '1 day', now() - interval '1 day',
		        '{"v":1,"online":true,"rdr":{"ok":true,"ant":"1111"}}')`, randomUID(t), b.id, vB1)

	// Crew compliance: one expiring driver on c1A, one valid driver on c2A, one expiring driver on B.
	dA1 := e.crewWithUser(t, a, "driver", &c1A)
	dA2 := e.crewWithUser(t, a, "driver", &c2A)
	dB1 := e.crewWithUser(t, b, "driver", &c1B)
	e.exec(t, `UPDATE crew SET licence_expiry = (now() AT TIME ZONE 'Asia/Kolkata')::date + 15 WHERE id = $1`, dA1)
	e.exec(t, `UPDATE crew SET licence_expiry = (now() AT TIME ZONE 'Asia/Kolkata')::date + 90 WHERE id = $1`, dA2)
	e.exec(t, `UPDATE crew SET licence_expiry = (now() AT TIME ZONE 'Asia/Kolkata')::date + 5 WHERE id = $1`, dB1)

	// Routes and today's trips (IST).
	var rA1, rA1Pm, rA2, rB1 int64
	e.q(t, `INSERT INTO routes (tenant_id, campus_id, code, name, direction, vehicle_id, driver_crew_id, planned_start)
		VALUES ($1, $2, 'R-01', 'Morning C1', 'to_school', $3, $4, '07:00') RETURNING id`, &rA1, a.id, c1A, vA1, dA1)
	e.q(t, `INSERT INTO routes (tenant_id, campus_id, code, name, direction, vehicle_id, driver_crew_id, planned_start)
		VALUES ($1, $2, 'R-02', 'Afternoon C1', 'from_school', $3, $4, '13:30') RETURNING id`, &rA1Pm, a.id, c1A, vA1, dA1)
	e.q(t, `INSERT INTO routes (tenant_id, campus_id, code, name, direction, vehicle_id, driver_crew_id, planned_start)
		VALUES ($1, $2, 'R-E1', 'East Morning', 'to_school', $3, $4, '07:15') RETURNING id`, &rA2, a.id, c2A, vA2, dA2)
	e.q(t, `INSERT INTO routes (tenant_id, campus_id, code, name, direction, vehicle_id, driver_crew_id, planned_start)
		VALUES ($1, $2, 'R-B1', 'School B', 'to_school', $3, $4, '07:00') RETURNING id`, &rB1, b.id, c1B, vB1, dB1)

	var tA1, tA1Pm, tA2, tB1 int64
	e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, unit_id, driver_crew_id, status, started_at, started_by)
		VALUES ($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date, $3, $4, $5, 'started',
		        ((now() AT TIME ZONE 'Asia/Kolkata')::date::timestamp + interval '7 hours') AT TIME ZONE 'Asia/Kolkata', 'auto')
		RETURNING id`, &tA1, a.id, rA1, vA1, uA1, dA1)
	e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, unit_id, driver_crew_id, status)
		VALUES ($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date, $3, $4, $5, 'scheduled')
		RETURNING id`, &tA1Pm, a.id, rA1Pm, vA1, uA1, dA1)
	e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, unit_id, driver_crew_id, status, started_at, ended_at, started_by)
		VALUES ($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date, $3, $4, $5, 'completed',
		        ((now() AT TIME ZONE 'Asia/Kolkata')::date::timestamp + interval '7 hours') AT TIME ZONE 'Asia/Kolkata',
		        ((now() AT TIME ZONE 'Asia/Kolkata')::date::timestamp + interval '8 hours') AT TIME ZONE 'Asia/Kolkata', 'driver_app')
		RETURNING id`, &tA2, a.id, rA2, vA2, uA2, dA2)
	e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, driver_crew_id, status, started_at, started_by)
		VALUES ($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date, $3, $4, 'started', now(), 'admin')
		RETURNING id`, &tB1, b.id, rB1, vB1, dB1)

	// Students: 2 on c1A (both on rA1, s1 also on rA1Pm), 1 on c2A, 1 on B.
	var s1, s2, s3, sB int64
	e.q(t, `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, to_route_id, from_route_id)
		VALUES ($1, $2, 'A-1', 'Aarav Patel', '5', $3, $4) RETURNING id`, &s1, a.id, c1A, rA1, rA1Pm)
	e.q(t, `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, to_route_id)
		VALUES ($1, $2, 'A-2', 'Meera Shah', '5', $3) RETURNING id`, &s2, a.id, c1A, rA1)
	e.q(t, `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, to_route_id)
		VALUES ($1, $2, 'A-3', 'Kiran Joshi', '6', $3) RETURNING id`, &s3, a.id, c2A, rA2)
	e.q(t, `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, to_route_id)
		VALUES ($1, $2, 'B-1', 'Other School', '6', $3) RETURNING id`, &sB, b.id, c1B, rB1)

	// Boardings across two 30-min IST buckets + 1 voided boarding (must be ignored).
	e.exec(t, `INSERT INTO boardings (tenant_id, trip_id, student_id, kind, method, at, source_key) VALUES
		($1, $2, $3, 'board', 'scan', ((now() AT TIME ZONE 'Asia/Kolkata')::date::timestamp + interval '7 hours 10 minutes') AT TIME ZONE 'Asia/Kolkata', 'd:1'),
		($1, $2, $3, 'alight', 'scan', ((now() AT TIME ZONE 'Asia/Kolkata')::date::timestamp + interval '7 hours 40 minutes') AT TIME ZONE 'Asia/Kolkata', 'd:2'),
		($1, $4, $5, 'board', 'door', ((now() AT TIME ZONE 'Asia/Kolkata')::date::timestamp + interval '7 hours 20 minutes') AT TIME ZONE 'Asia/Kolkata', 'd:3')`,
		a.id, tA1, s1, tA2, s3)
	e.exec(t, `INSERT INTO boardings (tenant_id, trip_id, student_id, kind, method, at, source_key, voided_at, void_reason)
		VALUES ($1, $2, $3, 'board', 'scan', ((now() AT TIME ZONE 'Asia/Kolkata')::date::timestamp + interval '7 hours 12 minutes') AT TIME ZONE 'Asia/Kolkata', 'd:void', now(), 'dup')`,
		a.id, tA1, s2)
	e.exec(t, `INSERT INTO boardings (tenant_id, trip_id, student_id, kind, method, at, source_key)
		VALUES ($1, $2, $3, 'board', 'scan', ((now() AT TIME ZONE 'Asia/Kolkata')::date::timestamp + interval '7 hours 05 minutes') AT TIME ZONE 'Asia/Kolkata', 'b:1')`,
		b.id, tB1, sB)

	// Absence for s1 ('both' -> 1 row in absences_today, 2 legs in riders.absent_today across rA1 + rA1Pm).
	e.exec(t, `INSERT INTO absences (tenant_id, student_id, on_date, direction) VALUES ($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date, 'both')`, a.id, s1)
	// Uncleared not_on_bus for s2 on tA1; cleared row for s1 must be excluded from not_on_bus counts.
	e.exec(t, `INSERT INTO trip_not_boarded (tenant_id, trip_id, student_id, at, cleared_at) VALUES
		($1, $2, $3, now(), NULL),
		($1, $2, $4, now() - interval '5 minutes', now())`, a.id, tA1, s2, s1)
	// Uncleared not_on_bus on School B must never leak into School A.
	e.exec(t, `INSERT INTO trip_not_boarded (tenant_id, trip_id, student_id, at) VALUES ($1, $2, $3, now())`, b.id, tB1, sB)

	// Stops & trip_stops: rA1 has 3 active stops (1 arrived, 2 skipped, 3 pending) + 1 inactive stop.
	var rA1St1, rA1St2 int64
	e.q(t, `INSERT INTO stops (tenant_id, route_id, seq, name, lat, lon) VALUES ($1, $2, 1, 'Stop 1', 23.01, 72.51) RETURNING id`, &rA1St1, a.id, rA1)
	e.q(t, `INSERT INTO stops (tenant_id, route_id, seq, name, lat, lon) VALUES ($1, $2, 2, 'Stop 2', 23.02, 72.52) RETURNING id`, &rA1St2, a.id, rA1)
	e.exec(t, `INSERT INTO stops (tenant_id, route_id, seq, name, lat, lon, is_active) VALUES
		($1, $2, 3, 'Stop 3', 23.03, 72.53, true),
		($1, $2, 4, 'Inactive Stop', 23.04, 72.54, false)`, a.id, rA1)
	e.exec(t, `INSERT INTO trip_stops (tenant_id, trip_id, stop_id, arrived_at, skipped) VALUES
		($1, $2, $3, now() - interval '10 minutes', false),
		($1, $2, $4, NULL, true)`, a.id, tA1, rA1St1, rA1St2)
	// rA1Pm has 2 active stops and no trip_stops arrivals yet (pre-AIS-140 state).
	e.exec(t, `INSERT INTO stops (tenant_id, route_id, seq, name, lat, lon) VALUES
		($1, $2, 1, 'PM Stop 1', 23.05, 72.55),
		($1, $2, 2, 'PM Stop 2', 23.06, 72.56)`, a.id, rA1Pm)
	// School B route has 1 active stop and no vehicle_live ETA.
	e.exec(t, `INSERT INTO stops (tenant_id, route_id, seq, name, lat, lon) VALUES ($1, $2, 1, 'B Stop 1', 23.07, 72.57)`, b.id, rB1)
	// Live ETA on vA1 belongs strictly to running trip tA1 (must not leak onto scheduled afternoon trip tA1Pm).
	etaA1 := time.Now().UTC().Add(6 * time.Minute).Truncate(time.Second)
	e.exec(t, `INSERT INTO vehicle_live (tenant_id, vehicle_id, unit_id, trip_id, at, lat, lon, eta_next_at, online)
		VALUES ($1, $2, $3, $4, now(), 23.025, 72.525, $5, true)`, a.id, vA1, uA1, tA1, etaA1)

	// Empty-bus scans: 1 clear on tA1, 1 clear on tA2, 1 dirty on tA1, 1 unknown-baseline on tA1.
	e.exec(t, `INSERT INTO unit_events (tenant_id, unit_id, vehicle_id, trip_id, seq, kind, at, d, result, scan_cards, source_key, received_at) VALUES
		($1, $2, $3, $4, 1, 'SCAN', ((now() AT TIME ZONE 'Asia/Kolkata')::date::timestamp + interval '8 hours 05 minutes') AT TIME ZONE 'Asia/Kolkata', '{"why":"empty","n":0,"emp":1}', 'scan', '{}'::text[], 'ue:1', now()),
		($1, $2, $3, $4, 2, 'SCAN', ((now() AT TIME ZONE 'Asia/Kolkata')::date::timestamp + interval '8 hours 10 minutes') AT TIME ZONE 'Asia/Kolkata', '{"why":"empty","n":1}', 'scan', ARRAY['E2800001'], 'ue:2', now()),
		($1, $2, $3, $4, 3, 'SCAN', ((now() AT TIME ZONE 'Asia/Kolkata')::date::timestamp + interval '8 hours 12 minutes') AT TIME ZONE 'Asia/Kolkata', '{"why":"empty","n":0}', 'scan', NULL, 'ue:3', now()),
		($1, $5, $6, $7, 4, 'SCAN', ((now() AT TIME ZONE 'Asia/Kolkata')::date::timestamp + interval '8 hours 02 minutes') AT TIME ZONE 'Asia/Kolkata', '{"why":"empty","n":0,"emp":1}', 'scan', '{}'::text[], 'ue:4', now())`,
		a.id, uA1, vA1, tA1, uA2, vA2, tA2)

	// Alerts: normal delay on c2A, high not_on_bus with student_ids (count-only message), high left_on_bus on c1A, critical sos on c1A.
	e.exec(t, `INSERT INTO alerts (tenant_id, kind, severity, vehicle_id, trip_id, at, source, details) VALUES
		($1, 'delay', 'normal', $2, $3, now() - interval '1 minute', 'system', '{}'),
		($1, 'not_on_bus', 'high', $4, $5, now() - interval '5 minutes', 'system', jsonb_build_object('student_ids', jsonb_build_array($6::bigint, $7::bigint))),
		($1, 'left_on_bus', 'high', $4, $5, now() - interval '2 minutes', 'unit', '{}'),
		($1, 'sos', 'critical', $4, $5, now() - interval '10 minutes', 'unit', '{}')`,
		a.id, vA2, tA2, vA1, tA1, s1, s2)
	e.exec(t, `INSERT INTO alerts (tenant_id, kind, severity, vehicle_id, trip_id, at, source)
		VALUES ($1, 'sos', 'critical', $2, $3, now(), 'unit')`, b.id, vB1, tB1)

	// ── Owner A (school-wide) ──
	d := e.do(t, schoolCall(oa, http.MethodGet, dashboard.Path, nil))
	wantCode(t, "owner A dashboard", d, http.StatusOK, "")
	for _, tc := range []struct {
		path []string
		want float64
	}{
		{[]string{"alerts", "open"}, 4}, {[]string{"alerts", "critical"}, 1}, {[]string{"alerts", "high"}, 2},
		{[]string{"trips", "started"}, 1}, {[]string{"trips", "scheduled"}, 1}, {[]string{"trips", "completed"}, 1}, {[]string{"trips", "cancelled"}, 0},
		{[]string{"buses", "active"}, 2}, {[]string{"buses", "online"}, 1},
		{[]string{"absences_today"}, 1},
		{[]string{"riders", "expected_today"}, 3}, {[]string{"riders", "boarded_today"}, 2},
		{[]string{"riders", "alighted_today"}, 1}, {[]string{"riders", "absent_today"}, 2}, {[]string{"riders", "not_on_bus_today"}, 1},
		{[]string{"sweeps", "empty_scans_clear"}, 2}, {[]string{"sweeps", "left_on_bus_open"}, 1}, {[]string{"sweeps", "units_antenna_warn"}, 2},
		{[]string{"compliance", "vehicle_docs_expiring_30d"}, 1}, {[]string{"compliance", "crew_licences_expiring_30d"}, 1},
	} {
		if got := num(d, tc.path...); got != tc.want {
			t.Errorf("owner A %v = %v, want %v (body=%s)", tc.path, got, tc.want, d.raw)
		}
	}
	// Active trips order: started (tA1) -> scheduled (tA1Pm) -> completed (tA2).
	trips := arrOf(t, d, "active_trips")
	if len(trips) != 3 {
		t.Fatalf("active_trips len = %d, want 3", len(trips))
	}
	gotOrder := []float64{
		trips[0].(map[string]any)["trip_id"].(float64),
		trips[1].(map[string]any)["trip_id"].(float64),
		trips[2].(map[string]any)["trip_id"].(float64),
	}
	if gotOrder[0] != float64(tA1) || gotOrder[1] != float64(tA1Pm) || gotOrder[2] != float64(tA2) {
		t.Fatalf("active_trips order = %v, want [%d %d %d]", gotOrder, tA1, tA1Pm, tA2)
	}
	if tr0 := trips[0].(map[string]any); tr0["empty_sweep_clear"] != true || tr0["expected_riders"] != float64(2) ||
		tr0["boarded_count"] != float64(1) || tr0["alighted_count"] != float64(1) || tr0["absent_count"] != float64(1) ||
		tr0["not_on_bus_count"] != float64(1) || tr0["stops_total"] != float64(3) || tr0["stops_done"] != float64(1) ||
		tr0["next_stop_seq"] != float64(3) || tr0["next_stop_name"] != "Stop 3" || tr0["eta_next_at"] == nil ||
		tr0["last_event_at"] == nil {
		t.Fatalf("active_trips[0] = %v", tr0)
	}
	if tr1 := trips[1].(map[string]any); tr1["absent_count"] != float64(1) || tr1["not_on_bus_count"] != float64(0) ||
		tr1["stops_total"] != float64(2) || tr1["stops_done"] != float64(0) ||
		tr1["next_stop_seq"] != float64(1) || tr1["next_stop_name"] != "PM Stop 1" || tr1["eta_next_at"] != nil {
		t.Fatalf("active_trips[1] (scheduled, pre-arrivals, must not inherit tA1 ETA) = %v", tr1)
	}
	if tr2 := trips[2].(map[string]any); tr2["not_on_bus_count"] != float64(0) ||
		tr2["stops_total"] != float64(0) || tr2["stops_done"] != float64(0) ||
		tr2["next_stop_seq"] != nil || tr2["next_stop_name"] != nil || tr2["eta_next_at"] != nil {
		t.Fatalf("active_trips[2] (completed, no stops) = %v", tr2)
	}
	// Activity buckets: 07:00 (2 boards, 0 alights), 07:30 (0 boards, 1 alight).
	buckets := arrOf(t, d, "activity_buckets")
	if len(buckets) != 2 {
		t.Fatalf("activity_buckets len = %d: %v", len(buckets), buckets)
	}
	b0, b1 := buckets[0].(map[string]any), buckets[1].(map[string]any)
	if b0["bucket_ist"] != "07:00" || b0["boards"] != float64(2) || b0["alights"] != float64(0) ||
		b1["bucket_ist"] != "07:30" || b1["boards"] != float64(0) || b1["alights"] != float64(1) {
		t.Fatalf("activity_buckets = %v", buckets)
	}
	// Open alerts order: sos (critical), left_on_bus (high, newer), not_on_bus (high, older), delay (normal).
	oAlerts := arrOf(t, d, "open_alerts")
	if len(oAlerts) != 4 {
		t.Fatalf("open_alerts len = %d", len(oAlerts))
	}
	if oAlerts[0].(map[string]any)["kind"] != "sos" ||
		oAlerts[1].(map[string]any)["kind"] != "left_on_bus" ||
		oAlerts[2].(map[string]any)["kind"] != "not_on_bus" ||
		oAlerts[3].(map[string]any)["kind"] != "delay" {
		t.Fatalf("open_alerts order = %v", oAlerts)
	}
	if msg := oAlerts[2].(map[string]any)["message"].(string); !strings.Contains(msg, "2 students not on bus") ||
		strings.Contains(msg, "Aarav") || strings.Contains(msg, "Meera") {
		t.Fatalf("not_on_bus message must be count-only (DPDP): %q", msg)
	}

	// ── Campus filtering & 404 isolation ──
	dC1 := e.do(t, schoolCall(oa, http.MethodGet, fmt.Sprintf("%s?campus_id=%d", dashboard.Path, c1A), nil))
	wantCode(t, "owner A filter c1A", dC1, http.StatusOK, "")
	if num(dC1, "buses", "active") != 1 || num(dC1, "alerts", "open") != 3 ||
		num(dC1, "riders", "expected_today") != 2 || num(dC1, "sweeps", "empty_scans_clear") != 1 {
		t.Fatalf("owner A c1A filter: %s", dC1.raw)
	}
	dTmC1 := e.do(t, schoolCall(tmC1, http.MethodGet, dashboard.Path, nil))
	wantCode(t, "tmC1 dashboard", dTmC1, http.StatusOK, "")
	if num(dTmC1, "buses", "active") != 1 || num(dTmC1, "alerts", "open") != 3 ||
		num(dTmC1, "riders", "expected_today") != 2 {
		t.Fatalf("tmC1 dashboard: %s", dTmC1.raw)
	}
	wantCode(t, "tmC1 own campus_id", e.do(t, schoolCall(tmC1, http.MethodGet, fmt.Sprintf("%s?campus_id=%d", dashboard.Path, c1A), nil)), http.StatusOK, "")
	wantCode(t, "tmC1 other campus 404", e.do(t, schoolCall(tmC1, http.MethodGet, fmt.Sprintf("%s?campus_id=%d", dashboard.Path, c2A), nil)), http.StatusNotFound, "not_found")
	wantCode(t, "tmC1 school B campus 404", e.do(t, schoolCall(tmC1, http.MethodGet, fmt.Sprintf("%s?campus_id=%d", dashboard.Path, c1B), nil)), http.StatusNotFound, "not_found")
	wantCode(t, "owner A school B campus 404", e.do(t, schoolCall(oa, http.MethodGet, fmt.Sprintf("%s?campus_id=%d", dashboard.Path, c1B), nil)), http.StatusNotFound, "not_found")
	wantCode(t, "owner A unknown campus 404", e.do(t, schoolCall(oa, http.MethodGet, dashboard.Path+"?campus_id=999999999", nil)), http.StatusNotFound, "not_found")

	// School B isolated from School A.
	dB := e.do(t, schoolCall(ob, http.MethodGet, dashboard.Path, nil))
	wantCode(t, "owner B dashboard", dB, http.StatusOK, "")
	if num(dB, "buses", "active") != 1 || num(dB, "alerts", "open") != 1 ||
		num(dB, "riders", "expected_today") != 1 || num(dB, "riders", "boarded_today") != 1 ||
		num(dB, "riders", "not_on_bus_today") != 1 ||
		num(dB, "compliance", "vehicle_docs_expiring_30d") != 1 || num(dB, "compliance", "crew_licences_expiring_30d") != 1 {
		t.Fatalf("owner B dashboard leaked or wrong: %s", dB.raw)
	}
	bTrips := arrOf(t, dB, "active_trips")
	if len(bTrips) != 1 {
		t.Fatalf("school B active_trips len = %d, want 1", len(bTrips))
	}
	if tb0 := bTrips[0].(map[string]any); tb0["not_on_bus_count"] != float64(1) || tb0["absent_count"] != float64(0) ||
		tb0["stops_total"] != float64(1) || tb0["stops_done"] != float64(0) ||
		tb0["next_stop_seq"] != float64(1) || tb0["next_stop_name"] != "B Stop 1" || tb0["eta_next_at"] != nil {
		t.Fatalf("school B active_trips[0] = %v", tb0)
	}
}

// TestDashboardActiveTripsLimit120 confirms 32-bus × 2-leg KSV fleets (>50 daily legs) are not truncated at 50,
// while capping active_trips at 120 rows and staying isolated across schools.
func TestDashboardActiveTripsLimit120(t *testing.T) {
	e, a, b := newAuthEnv(t)
	oa, ob := e.owner(t, a), e.owner(t, b)
	cA, cB := e.campusOf(t, a), e.campusOf(t, b)
	e.exec(t, `UPDATE vehicles SET status = 'retired' WHERE tenant_id IN ($1, $2)`, a.id, b.id)

	// 32 buses × 2 legs = 64 trips for school A (must return all 64).
	e.exec(t, `
		WITH buses AS (
			INSERT INTO vehicles (tenant_id, campus_id, reg_no, label, seats, status)
			SELECT $1, $2, 'GJ01KA' || lpad(g::text, 4, '0'), 'KSV ' || g, 40, 'active'
			FROM generate_series(1, 32) g
			RETURNING id, reg_no
		), numbered AS (
			SELECT id, row_number() OVER (ORDER BY reg_no) AS n FROM buses
		), routes_ins AS (
			INSERT INTO routes (tenant_id, campus_id, code, name, direction, vehicle_id, planned_start)
			SELECT $1, $2,
			       CASE WHEN dir = 'to_school' THEN 'KM-' ELSE 'KP-' END || lpad(n::text, 2, '0'),
			       'KSV ' || dir || ' ' || n, dir, id,
			       CASE WHEN dir = 'to_school' THEN '07:00'::time ELSE '13:30'::time END
			FROM numbered, (VALUES ('to_school'), ('from_school')) d(dir)
			RETURNING id, vehicle_id
		)
		INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, status)
		SELECT $1, id, (now() AT TIME ZONE 'Asia/Kolkata')::date, vehicle_id, 'scheduled'
		FROM routes_ins`, a.id, cA)

	// 125 trips for school B (must cap at 120 without leaking into school A).
	e.exec(t, `
		WITH bus AS (
			INSERT INTO vehicles (tenant_id, campus_id, reg_no, label, seats, status)
			VALUES ($1, $2, 'GJ01LA0001', 'Bulk B', 40, 'active') RETURNING id
		), routes_ins AS (
			INSERT INTO routes (tenant_id, campus_id, code, name, direction, vehicle_id, planned_start)
			SELECT $1, $2, 'BL-' || lpad(g::text, 3, '0'), 'Bulk ' || g, 'to_school', bus.id, '07:00'::time
			FROM bus, generate_series(1, 125) g
			RETURNING id, vehicle_id
		)
		INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, status)
		SELECT $1, id, (now() AT TIME ZONE 'Asia/Kolkata')::date, vehicle_id, 'scheduled'
		FROM routes_ins`, b.id, cB)

	dA := e.do(t, schoolCall(oa, http.MethodGet, dashboard.Path, nil))
	wantCode(t, "school A 64 legs", dA, http.StatusOK, "")
	if got := len(arrOf(t, dA, "active_trips")); got != 64 {
		t.Fatalf("school A active_trips len = %d, want 64 (must not truncate at 50)", got)
	}
	dB := e.do(t, schoolCall(ob, http.MethodGet, dashboard.Path, nil))
	wantCode(t, "school B 125 legs capped", dB, http.StatusOK, "")
	if got := len(arrOf(t, dB, "active_trips")); got != 120 {
		t.Fatalf("school B active_trips len = %d, want 120", got)
	}
}

// TestDashboard30BusPeakSurge verifies exact aggregates and fast latency at 7:15 AM 30-bus scale
// (30 active buses, 30 running trips, 900 students, 600 boardings across 3 IST slots, 15 empty sweeps, 15 alerts).
func TestDashboard30BusPeakSurge(t *testing.T) {
	e, a, _ := newAuthEnv(t)
	oa := e.owner(t, a)
	campus := e.campusOf(t, a)
	e.exec(t, `UPDATE vehicles SET status = 'retired' WHERE tenant_id = $1`, a.id)

	e.exec(t, `
		WITH buses AS (
			INSERT INTO vehicles (tenant_id, campus_id, reg_no, label, seats, status)
			SELECT $1, $2, 'GJ01SB' || lpad(g::text, 4, '0'), 'Bus ' || g, 40, 'active'
			FROM generate_series(1, 30) g
			RETURNING id, reg_no
		), numbered_buses AS (
			SELECT id, row_number() OVER (ORDER BY reg_no) AS n FROM buses
		), units AS (
			INSERT INTO bus_units (uid, hw_rev, secret_hash, tenant_id, vehicle_id, status, allocated_at, installed_at, last_status)
			SELECT 'SB-' || upper(lpad(to_hex((($1::bigint * 100 + n) % 16777215)::int), 6, '0')), 'R', 'x', $1, id, 'installed',
			       now() - interval '1 day', now() - interval '1 day',
			       CASE WHEN n <= 3 THEN '{"v":1,"online":true,"rdr":{"ok":true,"ant":"1011"}}'::jsonb
			            ELSE '{"v":1,"online":true,"rdr":{"ok":true,"ant":"1111"}}'::jsonb END
			FROM numbered_buses
			RETURNING id, vehicle_id
		), routes_ins AS (
			INSERT INTO routes (tenant_id, campus_id, code, name, direction, vehicle_id, planned_start)
			SELECT $1, $2, 'SR-' || lpad(n::text, 2, '0'), 'Surge Route ' || n, 'to_school', id, '07:00'::time
			FROM numbered_buses
			RETURNING id, vehicle_id, code
		), trips_ins AS (
			INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, unit_id, status, started_at, started_by)
			SELECT $1, r.id, (now() AT TIME ZONE 'Asia/Kolkata')::date, r.vehicle_id, u.id, 'started',
			       ((now() AT TIME ZONE 'Asia/Kolkata')::date::timestamp + interval '7 hours') AT TIME ZONE 'Asia/Kolkata', 'auto'
			FROM routes_ins r
			JOIN units u ON u.vehicle_id = r.vehicle_id
			RETURNING id, route_id, vehicle_id, unit_id
		), studs AS (
			INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, to_route_id)
			SELECT $1, $2, 'SG-' || r.code || '-' || lpad(s::text, 2, '0'), 'Student ' || s, '6', r.id
			FROM routes_ins r, generate_series(1, 30) s
			RETURNING id, to_route_id, admission_no
		), ranked_studs AS (
			SELECT id, to_route_id, row_number() OVER (PARTITION BY to_route_id ORDER BY admission_no) AS rn FROM studs
		), board_ins AS (
			INSERT INTO boardings (tenant_id, trip_id, student_id, kind, method, at, source_key)
			SELECT $1, tr.id, rs.id, 'board', 'scan',
			       ((now() AT TIME ZONE 'Asia/Kolkata')::date::timestamp +
			        CASE WHEN rs.rn <= 7 THEN interval '7 hours 05 minutes'
			             WHEN rs.rn <= 14 THEN interval '7 hours 35 minutes'
			             ELSE interval '8 hours 05 minutes' END) AT TIME ZONE 'Asia/Kolkata',
			       'surge:' || tr.id || ':' || rs.id
			FROM ranked_studs rs
			JOIN trips_ins tr ON tr.route_id = rs.to_route_id
			WHERE rs.rn <= 20
			RETURNING id
		), sweep_ins AS (
			INSERT INTO unit_events (tenant_id, unit_id, vehicle_id, trip_id, seq, kind, at, d, result, scan_cards, source_key, received_at)
			SELECT $1, tr.unit_id, tr.vehicle_id, tr.id, rn, 'SCAN',
			       ((now() AT TIME ZONE 'Asia/Kolkata')::date::timestamp + interval '8 hours 20 minutes') AT TIME ZONE 'Asia/Kolkata',
			       '{"why":"empty","n":0,"emp":1}'::jsonb, 'scan', '{}'::text[], 'surge-ev:' || tr.id, now()
			FROM (SELECT *, row_number() OVER (ORDER BY id) AS rn FROM trips_ins) tr
			WHERE tr.rn <= 15
			RETURNING id
		)
		INSERT INTO alerts (tenant_id, kind, severity, vehicle_id, trip_id, at, source)
		SELECT $1,
		       CASE WHEN rn <= 2 THEN 'sos' WHEN rn <= 5 THEN 'left_on_bus' ELSE 'delay' END,
		       CASE WHEN rn <= 2 THEN 'critical' WHEN rn <= 5 THEN 'high' ELSE 'normal' END,
		       tr.vehicle_id, tr.id, now() - (rn * interval '1 second'), 'system'
		FROM (SELECT *, row_number() OVER (ORDER BY id) AS rn FROM trips_ins) tr
		WHERE tr.rn <= 15`, a.id, campus)

	// Warm pgx prepared-statement cache on 1 request, then measure 20 steady-state requests and enforce p95 < 50 ms.
	wantCode(t, "surge warmup", e.do(t, schoolCall(oa, http.MethodGet, dashboard.Path, nil)), http.StatusOK, "")
	const samples = 20
	durs := make([]time.Duration, 0, samples)
	var last resp
	for i := range samples {
		start := time.Now()
		r := e.do(t, schoolCall(oa, http.MethodGet, dashboard.Path, nil))
		durs = append(durs, time.Since(start))
		wantCode(t, fmt.Sprintf("surge call %d", i), r, http.StatusOK, "")
		last = r
	}
	slices.Sort(durs)
	p95 := durs[(samples*95)/100-1]
	t.Logf("30-bus surge dashboard latency (n=%d): p50=%s p95=%s max=%s", samples, durs[samples/2], p95, durs[samples-1])
	if p95 >= 50*time.Millisecond {
		t.Fatalf("30-bus surge dashboard p95 = %s, want < 50ms", p95)
	}
	if num(last, "buses", "active") != 30 || num(last, "buses", "online") != 30 ||
		num(last, "trips", "started") != 30 || num(last, "riders", "expected_today") != 900 ||
		num(last, "riders", "boarded_today") != 600 || num(last, "sweeps", "empty_scans_clear") != 15 ||
		num(last, "sweeps", "units_antenna_warn") != 3 || num(last, "alerts", "open") != 15 ||
		num(last, "alerts", "critical") != 2 || num(last, "alerts", "high") != 3 {
		t.Fatalf("30-bus surge counts wrong: %s", last.raw)
	}
	if len(arrOf(t, last, "active_trips")) != 30 || len(arrOf(t, last, "open_alerts")) != 10 ||
		len(arrOf(t, last, "activity_buckets")) != 3 {
		t.Fatalf("30-bus surge arrays wrong: trips=%d alerts=%d buckets=%d",
			len(arrOf(t, last, "active_trips")), len(arrOf(t, last, "open_alerts")), len(arrOf(t, last, "activity_buckets")))
	}
}

// TestHomeEnrichedParentAndStudent checks bus_label, bus_reg_no, driver_name, stage, and unread_notifications
// on both GET /api/parent/home and GET /api/student/home (including live_location=false stop-name gating).
func TestHomeEnrichedParentAndStudent(t *testing.T) {
	e, a, _ := newAuthEnv(t)
	pa := e.parentReadsSchool(t, a)
	campus := e.campusOf(t, a)

	// Assign a named driver on bus 1's to_school route and enable student login on school A.
	drvCrew := e.crewWithUser(t, a, "driver", &campus)
	e.exec(t, `UPDATE users SET name = 'Rameshbhai Patel' WHERE id = (SELECT user_id FROM crew WHERE id = $1)`, drvCrew)
	e.exec(t, `UPDATE trips SET driver_crew_id = $2 WHERE id = $1`, pa.trip, drvCrew)
	e.exec(t, `UPDATE routes SET driver_crew_id = $2 WHERE id = $1`, pa.route, drvCrew)

	// Parent home check (2 pushes within 7 days from fixture, 1 older than 30 days excluded; add 1 SMS excluded).
	e.exec(t, `INSERT INTO notifications (tenant_id, guardian_id, event, channel, title, body, dedupe_key)
		VALUES ($1, $2, 'otp', 'sms', 'OTP', '1234', 'sms-excl:' || $2::bigint)`, a.id, pa.guardian)
	pInst := "inst-home-p-" + strings.ToLower(randomMobile(t))
	pTok, err := otpSignIn(t.Context(), e.h, e.keys, e.plat, a.id, pa.guardian, pInst)
	if err != nil {
		t.Fatal(err)
	}
	pr := e.do(t, bearer(pTok, pInst, family.PathHome))
	wantCode(t, "parent home", pr, http.StatusOK, "")
	if num(pr, "unread_notifications") != 2 {
		t.Fatalf("parent unread_notifications = %v, want 2: %s", num(pr, "unread_notifications"), pr.raw)
	}
	pKid := pr.body["children"].([]any)[0].(map[string]any)
	pTrips := pKid["trips"].([]any)
	to, from := pTrips[0].(map[string]any), pTrips[1].(map[string]any)
	if to["stage"] != "boarded" || to["driver_name"] != "Rameshbhai Patel" || to["bus_label"] == nil || to["bus_reg_no"] == nil {
		t.Fatalf("parent to-school leg missing enriched fields: %v", to)
	}
	if from["stage"] != "absent" {
		t.Fatalf("parent from-school stage = %v, want absent", from["stage"])
	}

	// Student home check (with live_location=false: stop.name omitted, bus/driver/stage still present).
	e.exec(t, `INSERT INTO tenant_settings (tenant_id, student_login_enabled, live_location)
		VALUES ($1, true, false)
		ON CONFLICT (tenant_id) DO UPDATE SET student_login_enabled = true, live_location = false`, a.id)
	e.exec(t, `UPDATE students SET mobile = $2, app_access = true WHERE id = $1`, pa.student, randomMobile(t))
	e.exec(t, `INSERT INTO notifications (tenant_id, student_id, event, channel, title, body, dedupe_key, created_at) VALUES
		($1, $2, 'boarded', 'push', 'Boarded', 'b', 's-recent:' || $2::bigint, now() - interval '2 days'),
		($1, $2, 'boarded', 'push', 'Old', 'b', 's-old:' || $2::bigint, now() - interval '9 days')`, a.id, pa.student)
	sInst := "inst-home-s-" + strings.ToLower(randomMobile(t))
	sTok, err := studentOTPSignIn(t.Context(), e.h, e.keys, e.plat, a.id, pa.student, sInst)
	if err != nil {
		t.Fatal(err)
	}
	sr := e.do(t, bearer(sTok, sInst, student.PathHome))
	wantCode(t, "student home", sr, http.StatusOK, "")
	if num(sr, "unread_notifications") != 1 {
		t.Fatalf("student unread_notifications = %v, want 1: %s", num(sr, "unread_notifications"), sr.raw)
	}
	sTrips := sr.body["trips"].([]any)
	sTo, sFrom := sTrips[0].(map[string]any), sTrips[1].(map[string]any)
	if sTo["stage"] != "boarded" || sTo["driver_name"] != "Rameshbhai Patel" || sTo["bus_label"] == nil || sTo["bus_reg_no"] == nil {
		t.Fatalf("student to-school leg missing enriched fields: %v", sTo)
	}
	if stop, _ := sTo["stop"].(map[string]any); stop["name"] != nil && stop["name"] != "" {
		t.Fatalf("student stop.name leaked when live_location=false: %v", stop)
	}
	if sFrom["stage"] != "absent" {
		t.Fatalf("student from-school stage = %v, want absent", sFrom["stage"])
	}
}
