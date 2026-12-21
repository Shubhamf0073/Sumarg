//go:build integration

package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/live"
	livesvc "github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/live"
)

func parentLivePath(route int64) string {
	return strings.Replace(livesvc.PathParent, "{route_id}", fmt.Sprint(route), 1)
}

func crewLivePath(trip int64) string {
	return strings.Replace(livesvc.PathCrew, "{id}", fmt.Sprint(trip), 1)
}

func bearer(tok, install, path string) call {
	c := meWithBearer(tok, install)
	c.path = path
	return c
}

// liveSchool is one school's fixture: two campuses with a bus each; on bus 1 a route with a started trip driven by
// the school's driver, plus a from-school route with no trip; a child on both routes with a guardian.
type liveSchool struct {
	school
	campus2, bus1, bus2   int64
	route, idleRoute      int64
	trip, scheduledTrip   int64
	otherRoute, otherTrip int64 // a started trip of another route in the same school, not the driver's
	guardian              int64
	startedAt             int64 // unix seconds
}

func (e *authEnv) liveSchool(t *testing.T, s school) liveSchool {
	t.Helper()
	ls := liveSchool{school: s}
	campus1 := e.campusOf(t, s)
	e.q(t, `SELECT id FROM vehicles WHERE tenant_id = $1`, &ls.bus1, s.id)
	e.q(t, `INSERT INTO campuses (tenant_id, code, name, lat, lon) VALUES ($1, 'EAST', 'East', 23.1, 72.6) RETURNING id`,
		&ls.campus2, s.id)
	e.q(t, `INSERT INTO vehicles (tenant_id, campus_id, reg_no, label, seats) VALUES ($1, $2, 'GJ01AB5678', 'Bus 2', 30)
		RETURNING id`, &ls.bus2, s.id, ls.campus2)
	var driverCrew int64
	e.q(t, `INSERT INTO crew (tenant_id, user_id, kind, licence_no, licence_expiry)
		VALUES ($1, $2, 'driver', 'GJ0120200001', current_date + 365) RETURNING id`, &driverCrew, s.id, s.driverID)
	route := func(code, dir string) int64 {
		var id int64
		e.q(t, `INSERT INTO routes (tenant_id, campus_id, code, name, direction, vehicle_id, driver_crew_id, planned_start)
			VALUES ($1, $2, $3, $3, $4, $5, $6, '07:00') RETURNING id`, &id, s.id, campus1, code, dir, ls.bus1, driverCrew)
		return id
	}
	ls.route, ls.idleRoute, ls.otherRoute = route("R-01", "to_school"), route("R-01", "from_school"), route("R-02", "to_school")
	e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, driver_crew_id, status, started_at, started_by)
		VALUES ($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date, $3, $4, 'started', now() - interval '10 minutes', 'unit')
		RETURNING id`, &ls.trip, s.id, ls.route, ls.bus1, driverCrew)
	e.q(t, `SELECT extract(epoch FROM started_at)::bigint FROM trips WHERE id = $1`, &ls.startedAt, ls.trip)
	e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, driver_crew_id)
		VALUES ($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date + 1, $3, $4) RETURNING id`,
		&ls.scheduledTrip, s.id, ls.route, ls.bus1, driverCrew)
	e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, status, started_at, started_by)
		VALUES ($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date, $3, 'started', now(), 'unit') RETURNING id`,
		&ls.otherTrip, s.id, ls.otherRoute, ls.bus2)
	var student int64
	e.q(t, `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, to_route_id, from_route_id)
		VALUES ($1, $2, 'L-001', 'Child', 'Grade 2', $3, $4) RETURNING id`, &student, s.id, campus1, ls.route, ls.idleRoute)
	ls.guardian = e.guardian(t, s, randomMobile(t), true)
	e.exec(t, `INSERT INTO student_guardians (tenant_id, student_id, guardian_id, relation, is_primary)
		VALUES ($1, $2, $3, 'father', true)`, s.id, student, ls.guardian)
	return ls
}

// installUnit puts a unit on the bus with the given connection state (bus_units.last_status online, M8R.12).
func (e *authEnv) installUnit(t *testing.T, s school, bus int64, online bool) int64 {
	t.Helper()
	var id int64
	e.q(t, `INSERT INTO bus_units (uid, hw_rev, secret_hash, tenant_id, vehicle_id, status, allocated_at, installed_at,
			last_status)
		VALUES ($1, 'sb-revr', 'x', $2, $3, 'installed', now() - interval '1 day', now() - interval '1 day',
			jsonb_build_object('v', 1, 'online', $4::boolean)) RETURNING id`, &id, randomUID(t), s.id, bus, online)
	return id
}

func boardItems(t *testing.T, r resp) map[float64]map[string]any {
	t.Helper()
	out := map[float64]map[string]any{}
	items, _ := r.body["items"].([]any)
	for _, it := range items {
		m := it.(map[string]any)
		out[m["bus"].(map[string]any)["id"].(float64)] = m
	}
	return out
}

func lat(t *testing.T, m map[string]any) any {
	t.Helper()
	p, ok := m["position"].(map[string]any)
	if !ok {
		return nil
	}
	return p["lat"]
}

// TestLiveEndpoints: the live board, the parent tracking screen and the crew trip view answer from the api's map,
// scoped per school, campus, guardian and crew member (docs/04, invariant 3, docs/07 S2).
func TestLiveEndpoints(t *testing.T) {
	e, a, b := newAuthEnv(t)
	e.schoolFeaturesOn(t, a, b)
	la, lb := e.liveSchool(t, a), e.liveSchool(t, b)

	// School B's vehicle ids are its own; the map is keyed by school, so put B's bus at another place.
	e.live.Apply(live.Notice{TenantID: a.id, VehicleID: la.bus1, At: la.startedAt + 60, Lat: 23.01, Lon: 72.5, Online: true})
	e.live.Apply(live.Notice{TenantID: b.id, VehicleID: lb.bus1, At: lb.startedAt + 60, Lat: 21.17, Lon: 72.8, Online: true})
	// Bus 2 of school A is only in vehicle_live (heard before the api started): the first request warms it.
	e.exec(t, `INSERT INTO vehicle_live (tenant_id, vehicle_id, at, lat, lon, online) VALUES ($1, $2, now(), 23.2, 72.7, false)`,
		a.id, la.bus2)
	// Online is the installed unit's (M8R.12), not the map's: A's bus 1 unit is connected, bus 2's is not; B's bus 1
	// has no unit (offline, whatever the map says) and B's bus 2 has a Rev R unit connected with no fix at all.
	e.installUnit(t, a, la.bus1, true)
	e.installUnit(t, a, la.bus2, false)
	e.installUnit(t, b, lb.bus2, true)

	// ── Live board ──
	oa := e.owner(t, a)
	r := e.do(t, schoolCall(oa, http.MethodGet, livesvc.PathBoard, nil))
	wantCode(t, "board A", r, http.StatusOK, "")
	if cc := r.header.Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("board Cache-Control = %q", cc)
	}
	items := boardItems(t, r)
	if len(items) != 2 {
		t.Fatalf("board A: %d buses, want 2: %s", len(items), r.raw)
	}
	b1, b2 := items[float64(la.bus1)], items[float64(la.bus2)]
	if lat(t, b1) != 23.01 || b1["online"] != true || b1["trip"].(map[string]any)["id"] != float64(la.trip) {
		t.Fatalf("board A bus 1: %v", b1)
	}
	if lat(t, b2) != 23.2 || b2["online"] != false || b2["trip"].(map[string]any)["id"] != float64(la.otherTrip) {
		t.Fatalf("board A bus 2 (warmed from vehicle_live): %v", b2)
	}
	if r.body["maps_key"] != testMapsKey {
		t.Fatalf("board maps_key = %v", r.body["maps_key"])
	}

	r = e.do(t, schoolCall(e.owner(t, b), http.MethodGet, livesvc.PathBoard, nil))
	items = boardItems(t, r)
	if len(items) != 2 || lat(t, items[float64(lb.bus1)]) != 21.17 || lat(t, items[float64(lb.bus2)]) != nil {
		t.Fatalf("board B shows another school's data: %s", r.raw)
	}
	if items[float64(lb.bus1)]["online"] != false || items[float64(lb.bus2)]["online"] != true {
		t.Fatalf("board B online: a bus without a unit is offline, a fix-less connected unit online: %s", r.raw)
	}

	// A campus user sees only their campus's bus; transport managers hold `live`; a driver on the web has nothing.
	r = e.do(t, schoolCall(e.staffSession(t, a, "transport_manager", &la.campus2), http.MethodGet, livesvc.PathBoard, nil))
	if items = boardItems(t, r); len(items) != 1 || items[float64(la.bus2)] == nil {
		t.Fatalf("campus user board: %s", r.raw)
	}

	// ── Crew ──
	install := "install-live-" + strings.ToLower(randomMobile(t))
	tok := e.pinSession(t, a, install)
	r = e.do(t, bearer(tok, install, crewLivePath(la.trip)))
	wantCode(t, "crew own trip", r, http.StatusOK, "")
	if lat(t, r.body) != 23.01 || r.body["trip_id"] != float64(la.trip) || r.body["online"] != true ||
		r.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("crew live: %s", r.raw)
	}
	wantCode(t, "crew scheduled trip", e.do(t, bearer(tok, install, crewLivePath(la.scheduledTrip))), http.StatusConflict, "no_trip")
	wantCode(t, "crew: a trip they don't run", e.do(t, bearer(tok, install, crewLivePath(la.otherTrip))), http.StatusNotFound, "not_found")
	wantCode(t, "crew: other school's trip", e.do(t, bearer(tok, install, crewLivePath(lb.trip))), http.StatusNotFound, "not_found")
	wantCode(t, "crew on the board", e.do(t, bearer(tok, install, livesvc.PathBoard)), http.StatusForbidden, "")
	wantCode(t, "owner on crew live", e.do(t, schoolCall(oa, http.MethodGet, crewLivePath(la.trip), nil)), http.StatusForbidden, "")

	// ── Parent ──
	pinstall := "install-parent-" + strings.ToLower(randomMobile(t))
	ptok, err := otpSignIn(t.Context(), e.h, e.keys, e.plat, a.id, la.guardian, pinstall)
	if err != nil {
		t.Fatal(err)
	}
	r = e.do(t, bearer(ptok, pinstall, parentLivePath(la.route)))
	wantCode(t, "parent own route", r, http.StatusOK, "")
	bus, _ := r.body["bus"].(map[string]any)
	if lat(t, r.body) != 23.01 || r.body["online"] != true || bus["label"] != "Bus 1" || r.body["next_stop"] != nil {
		t.Fatalf("parent live: %s", r.raw)
	}
	wantCode(t, "parent: child's route without a running trip",
		e.do(t, bearer(ptok, pinstall, parentLivePath(la.idleRoute))), http.StatusConflict, "no_trip")
	wantCode(t, "parent: a route of the school without their child",
		e.do(t, bearer(ptok, pinstall, parentLivePath(la.otherRoute))), http.StatusNotFound, "not_found")
	wantCode(t, "parent: other school's route",
		e.do(t, bearer(ptok, pinstall, parentLivePath(lb.route))), http.StatusNotFound, "not_found")
	wantCode(t, "parent on the board", e.do(t, bearer(ptok, pinstall, livesvc.PathBoard)), http.StatusForbidden, "")
	wantCode(t, "parent on crew live", e.do(t, bearer(ptok, pinstall, crewLivePath(la.trip))), http.StatusForbidden, "")

	// Nothing from before the trip started reaches a parent: move the start past the bus's latest fix.
	e.exec(t, `UPDATE trips SET started_at = now() + interval '1 hour' WHERE id = $1`, la.trip)
	r = e.do(t, bearer(ptok, pinstall, parentLivePath(la.route)))
	wantCode(t, "parent, fix before the trip started", r, http.StatusOK, "")
	if r.body["position"] != nil || r.body["online"] != true {
		t.Fatalf("parent sees a fix from before the trip started: %s", r.raw)
	}

	// The trip ends: the parent sees nothing more.
	e.exec(t, `UPDATE trips SET status = 'completed', ended_at = now() WHERE id = $1`, la.trip)
	wantCode(t, "parent after the trip ended", e.do(t, bearer(ptok, pinstall, parentLivePath(la.route))),
		http.StatusConflict, "no_trip")
	wantCode(t, "crew after the trip ended", e.do(t, bearer(tok, install, crewLivePath(la.trip))),
		http.StatusConflict, "no_trip")

	// The link ends: the route is no longer the guardian's.
	e.exec(t, `UPDATE student_guardians SET is_active = false WHERE guardian_id = $1`, la.guardian)
	wantCode(t, "parent after unlink", e.do(t, bearer(ptok, pinstall, parentLivePath(la.route))),
		http.StatusNotFound, "not_found")
}
