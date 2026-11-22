//go:build integration

package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/campuses"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/routes"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/vehicles"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/maps"
)

const testMapsKey = "test-browser-key"

// fakeRouter is the Google Routes API: every leg takes 2 min and 1 km; it counts calls and can be made to fail.
type fakeRouter struct {
	mu    sync.Mutex
	calls int
	last  []maps.Point
	fail  bool
}

func (f *fakeRouter) Route(_ context.Context, pts []maps.Point) (maps.Path, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.last = slices.Clone(pts)
	if f.fail {
		return maps.Path{}, errors.New("fake: routes api down")
	}
	p := maps.Path{Polyline: fmt.Sprintf("enc%d", len(pts)), DistanceM: int32(1000 * (len(pts) - 1))}
	for range len(pts) - 1 {
		p.Legs = append(p.Legs, 2*time.Minute)
	}
	return p, nil
}

func (f *fakeRouter) count() int { f.mu.Lock(); defer f.mu.Unlock(); return f.calls }

func (f *fakeRouter) failing(on bool) { f.mu.Lock(); f.fail = on; f.mu.Unlock() }

func routePath(id int64) string { return fmt.Sprintf("%s/%d", routes.Path, id) }
func stopsPath(id int64) string { return routePath(id) + "/stops" }
func routeBody(campus int64, code, dir string) map[string]any {
	return map[string]any{"campus_id": campus, "code": code, "name": "Route " + code, "direction": dir,
		"shift": "regular", "planned_start": "07:10", "is_active": true}
}

func with(m map[string]any, kv ...any) map[string]any {
	out := map[string]any{}
	for k, v := range m {
		out[k] = v
	}
	for i := 0; i < len(kv); i += 2 {
		out[kv[i].(string)] = kv[i+1]
	}
	return out
}

type stopIn = map[string]any

func newStop(name string, lat, lon float64) stopIn {
	return stopIn{"name": name, "lat": lat, "lon": lon, "radius_m": 60}
}

// keep turns a returned stop into one to send back unchanged.
func keep(s any) stopIn {
	m := s.(map[string]any)
	return stopIn{"id": m["id"], "name": m["name"], "lat": m["lat"], "lon": m["lon"], "radius_m": m["radius_m"]}
}

func stopsOfResp(t *testing.T, r resp) []any {
	t.Helper()
	s, ok := r.body["stops"].([]any)
	if !ok {
		t.Fatalf("no stops: %s", r.raw)
	}
	return s
}

func offsets(t *testing.T, r resp) []int {
	t.Helper()
	var out []int
	for _, s := range stopsOfResp(t, r) {
		out = append(out, int(s.(map[string]any)["planned_offset_s"].(float64)))
	}
	return out
}

func version(r resp) int { v, _ := r.body["version"].(float64); return int(v) }

// crewRecord adds a compliance record for userID (a driver gets a licence).
func (e *authEnv) crewRecord(t *testing.T, s school, userID int64, kind string) int64 {
	t.Helper()
	var id int64
	e.q(t, `INSERT INTO crew (tenant_id, user_id, kind, licence_no, licence_expiry)
		VALUES ($1, $2, $3, CASE WHEN $3 = 'driver' THEN 'GJ0120190001234' END,
		        CASE WHEN $3 = 'driver' THEN date '2030-01-01' END) RETURNING id`, &id, s.id, userID, kind)
	return id
}

// crewWithUser adds a driver/attendant user (campus nil = all campuses) with a record.
func (e *authEnv) crewWithUser(t *testing.T, s school, kind string, campus *int64) int64 {
	t.Helper()
	return e.crewRecord(t, s, e.crewUser(t, s, kind, campus), kind)
}

func TestRoutesTwoSchools(t *testing.T) {
	e, a, b := newAuthEnv(t)
	oa, ob := e.owner(t, a), e.owner(t, b)
	mainA, mainB := e.campusOf(t, a), e.campusOf(t, b)
	busA := e.seedVehicle(t, a)
	driverA := e.crewRecord(t, a, a.driverID, "driver")

	body := with(routeBody(mainA, "R-01", "to_school"), "vehicle_id", busA, "driver_crew_id", driverA)
	r := e.do(t, schoolCall(oa, http.MethodPost, routes.Path, body))
	wantCode(t, "create", r, http.StatusCreated, "")
	r1 := idOf(r)
	if r.body["planned_start"] != "07:10" || r.body["has_path"] != false || r.body["stop_count"].(float64) != 0 ||
		r.body["driver_crew_id"].(float64) != float64(driverA) {
		t.Fatalf("created: %s", r.raw)
	}
	var n int
	e.q(t, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = 'route.created' AND entity_id = $2
		AND changes->'after'->>'code' = 'R-01'`, &n, a.id, r1)
	if n != 1 {
		t.Fatalf("create audit rows: %d", n)
	}
	wantCode(t, "duplicate", e.do(t, schoolCall(oa, http.MethodPost, routes.Path, routeBody(mainA, "R-01", "to_school"))),
		http.StatusConflict, "duplicate")
	r = e.do(t, schoolCall(oa, http.MethodPost, routes.Path, routeBody(mainA, "R-01", "from_school")))
	wantCode(t, "same code, evening", r, http.StatusCreated, "")
	r2 := idOf(r)
	wantCode(t, "same code, other school", e.do(t, schoolCall(ob, http.MethodPost, routes.Path,
		routeBody(mainB, "R-01", "to_school"))), http.StatusCreated, "")

	// Each school lists only its own.
	if ids := listIDs(t, e.do(t, schoolCall(oa, http.MethodGet, routes.Path, nil))); !slices.Equal(ids, []int64{r1, r2}) {
		t.Fatalf("A lists %v", ids)
	}
	if ids := listIDs(t, e.do(t, schoolCall(ob, http.MethodGet, routes.Path, nil))); len(ids) != 1 || slices.Contains(ids, r1) {
		t.Fatalf("B lists %v", ids)
	}

	// The other school's route, campus, vehicle and crew don't exist for B.
	for name, c := range map[string]call{
		"get":        schoolCall(ob, http.MethodGet, routePath(r1), nil),
		"edit":       schoolCall(ob, http.MethodPatch, routePath(r1), with(routeBody(mainB, "R-09", "to_school"), "version", 1)),
		"stops":      schoolCall(ob, http.MethodGet, stopsPath(r1), nil),
		"save stops": schoolCall(ob, http.MethodPut, stopsPath(r1), map[string]any{"version": 1, "stops": []stopIn{}}),
		"A's campus": schoolCall(ob, http.MethodPost, routes.Path, routeBody(mainA, "R-07", "to_school")),
		"A's bus":    schoolCall(ob, http.MethodPost, routes.Path, with(routeBody(mainB, "R-07", "to_school"), "vehicle_id", busA)),
		"A's driver": schoolCall(ob, http.MethodPost, routes.Path, with(routeBody(mainB, "R-07", "to_school"), "driver_crew_id", driverA)),
	} {
		wantCode(t, "B "+name, e.do(t, c), http.StatusNotFound, "not_found")
	}

	// First save: three new stops → one Routes call; to_school ends at the campus, offsets from stop 1.
	before := e.router.count()
	put := func(p portal, id int64, v int, stops []stopIn) resp {
		return e.do(t, schoolCall(p, http.MethodPut, stopsPath(id), map[string]any{"version": v, "stops": stops}))
	}
	r = put(oa, r1, 1, []stopIn{newStop("Sargasan", 23.19, 72.62), newStop("Infocity", 23.18, 72.63),
		newStop("Koba", 23.15, 72.61)})
	wantCode(t, "first save", r, http.StatusOK, "")
	if got := e.router.count() - before; got != 1 {
		t.Fatalf("first save made %d Routes calls", got)
	}
	if last := e.router.last; len(last) != 4 || last[3] != (maps.Point{Lat: 23.03, Lon: 72.58}) {
		t.Fatalf("to_school points %v (want 3 stops then the campus)", last)
	}
	if !slices.Equal(offsets(t, r), []int{0, 120, 240}) || r.body["polyline"] != "enc4" ||
		r.body["distance_m"].(float64) != 3000 || r.body["routing_failed"] != false || r.body["maps_key"] != testMapsKey {
		t.Fatalf("first save: %s", r.raw)
	}
	v := version(r)
	stops := stopsOfResp(t, r)

	// Same positions, a rename and an offset override: no call, the path stays, the override is stored.
	s0, s1, s2 := keep(stops[0]), keep(stops[1]), keep(stops[2])
	s1["name"], s2["planned_offset_s"] = "Infocity Gate 2", 400
	r = put(oa, r1, v, []stopIn{s0, s1, s2})
	wantCode(t, "rename", r, http.StatusOK, "")
	if got := e.router.count() - before; got != 1 {
		t.Fatalf("a rename called Routes (%d calls)", got)
	}
	if !slices.Equal(offsets(t, r), []int{0, 120, 400}) || r.body["polyline"] != "enc4" {
		t.Fatalf("rename: %s", r.raw)
	}
	wantCode(t, "stale", put(oa, r1, v, []stopIn{s0, s1, s2}), http.StatusConflict, "route_changed")
	if got := e.router.count() - before; got != 1 {
		t.Fatalf("a stale save called Routes (%d calls)", got)
	}
	v = version(r)

	// Reorder (Koba before Infocity): one more call, offsets recomputed (the override goes with the old order).
	delete(s2, "planned_offset_s")
	r = put(oa, r1, v, []stopIn{s0, s2, s1})
	wantCode(t, "reorder", r, http.StatusOK, "")
	if got := e.router.count() - before; got != 2 {
		t.Fatalf("reorder: %d calls in all", got)
	}
	stops = stopsOfResp(t, r)
	if stops[1].(map[string]any)["name"] != "Koba" || !slices.Equal(offsets(t, r), []int{0, 120, 240}) {
		t.Fatalf("reorder: %s", r.raw)
	}
	v = version(r)

	// Another route's stop, or one repeated → 422; nothing changes.
	r = put(oa, r2, 1, []stopIn{newStop("Campus gate", 23.03, 72.58)})
	wantCode(t, "evening save", r, http.StatusOK, "")
	if !slices.Equal(offsets(t, r), []int{120}) { // from_school starts at the campus
		t.Fatalf("from_school offsets: %s", r.raw)
	}
	foreign := keep(stopsOfResp(t, r)[0])
	wantCode(t, "another route's stop", put(oa, r1, v, []stopIn{s0, foreign}), http.StatusUnprocessableEntity, "value_invalid")
	wantCode(t, "repeated stop", put(oa, r1, v, []stopIn{s0, s0}), http.StatusUnprocessableEntity, "value_invalid")

	// A stop with a student on it can't be removed; an unused one can, and is deactivated (not deleted).
	koba := int64(stops[1].(map[string]any)["id"].(float64))
	e.exec(t, `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, to_route_id, to_stop_id)
		VALUES ($1, $2, 'A-001', 'Child', 'Grade 3', $3, $4)`, a.id, mainA, r1, koba)
	wantCode(t, "remove used stop", put(oa, r1, v, []stopIn{s0, s1}), http.StatusConflict, "stop_in_use")
	r = put(oa, r1, v, []stopIn{s0, s2})
	wantCode(t, "remove unused stop", r, http.StatusOK, "")
	if len(stopsOfResp(t, r)) != 2 || e.router.count()-before != 4 { // +1 for the evening route, +1 here
		t.Fatalf("remove: %d calls, %s", e.router.count()-before, r.raw)
	}
	var inactive, total int
	e.q(t, `SELECT count(*) FROM stops WHERE route_id = $1 AND NOT is_active AND seq >= 100`, &inactive, r1)
	e.q(t, `SELECT count(*) FROM stops WHERE route_id = $1`, &total, r1)
	if inactive != 1 || total != 3 {
		t.Fatalf("stops after removal: %d inactive of %d", inactive, total)
	}
	e.q(t, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = 'route.stops_saved' AND entity_id = $2`,
		&n, a.id, r1)
	if n != 4 {
		t.Fatalf("stops audit rows: %d", n)
	}
	v = version(r)

	// Routes API down: the stops still save, without a path; saving again (positions unchanged) retries.
	e.router.failing(true)
	moved := keep(stopsOfResp(t, r)[1])
	moved["lat"] = 23.16
	r = put(oa, r1, v, []stopIn{s0, moved})
	wantCode(t, "save while routes api down", r, http.StatusOK, "")
	if r.body["routing_failed"] != true || r.body["polyline"] != nil || r.body["distance_m"] != nil {
		t.Fatalf("failed routing: %s", r.raw)
	}
	e.router.failing(false)
	r = put(oa, r1, version(r), []stopIn{s0, moved})
	wantCode(t, "retry", r, http.StatusOK, "")
	if r.body["routing_failed"] != false || r.body["polyline"] != "enc3" {
		t.Fatalf("retry: %s", r.raw)
	}

	// A new direction clears the path (recomputed on the next stops save) — refused while the student rides it (M2.2a).
	g := e.do(t, schoolCall(oa, http.MethodGet, routePath(r1), nil))
	wantCode(t, "get", g, http.StatusOK, "")
	wantCode(t, "flip direction with a student", e.do(t, schoolCall(oa, http.MethodPatch, routePath(r1),
		with(body, "code", "R-02", "direction", "from_school", "version", version(g)))), http.StatusConflict, "route_in_use")
	e.exec(t, `UPDATE students SET status = 'left', left_on = current_date WHERE tenant_id = $1 AND admission_no = 'A-001'`, a.id)
	r = e.do(t, schoolCall(oa, http.MethodPatch, routePath(r1),
		with(body, "code", "R-02", "direction", "from_school", "version", version(g))))
	wantCode(t, "flip direction", r, http.StatusOK, "")
	if r.body["has_path"] != false || r.body["stop_count"].(float64) != 2 {
		t.Fatalf("flipped: %s", r.raw)
	}
	wantCode(t, "stale edit", e.do(t, schoolCall(oa, http.MethodPatch, routePath(r1), with(body, "version", version(g)))),
		http.StatusConflict, "route_changed")

	// Request validation.
	for name, edit := range map[string]func(map[string]any){
		"lowercase code": func(m map[string]any) { m["code"] = "r-01" },
		"bad time":       func(m map[string]any) { m["planned_start"] = "7:10" },
		"bad direction":  func(m map[string]any) { m["direction"] = "both" },
		"blank name":     func(m map[string]any) { m["name"] = "  " },
	} {
		m := routeBody(mainA, "R-55", "to_school")
		edit(m)
		wantCode(t, name, e.do(t, schoolCall(oa, http.MethodPost, routes.Path, m)), http.StatusBadRequest, "validation_failed")
	}
	tooMany := make([]stopIn, routes.MaxStops+1)
	for i := range tooMany {
		tooMany[i] = newStop(fmt.Sprintf("S%d", i), 23+float64(i)/100, 72.5)
	}
	wantCode(t, "26 stops", put(oa, r2, 2, tooMany), http.StatusBadRequest, "validation_failed")
	wantCode(t, "tiny radius", put(oa, r2, 2, []stopIn{with(newStop("X", 23, 72), "radius_m", 5)}),
		http.StatusBadRequest, "validation_failed")
}

func TestRoutesAssignmentsAndCampuses(t *testing.T) {
	e, a, _ := newAuthEnv(t)
	oa := e.owner(t, a)
	mainA := e.campusOf(t, a)
	busA := e.seedVehicle(t, a)
	r := e.do(t, schoolCall(oa, http.MethodPost, campuses.Path, campusBody("EAST")))
	wantCode(t, "create campus", r, http.StatusCreated, "")
	east := idOf(r)
	r = e.do(t, schoolCall(oa, http.MethodPost, vehicles.Path, vehicleBody(east, "GJ01EE0001")))
	wantCode(t, "bus on east", r, http.StatusCreated, "")
	busEast := idOf(r)
	driverMain := e.crewRecord(t, a, a.driverID, "driver")
	attendantAny := e.crewWithUser(t, a, "attendant", nil)
	driverEast := e.crewWithUser(t, a, "driver", &east)

	ok := with(routeBody(mainA, "R-01", "to_school"), "vehicle_id", busA, "driver_crew_id", driverMain,
		"attendant_crew_id", attendantAny)
	r = e.do(t, schoolCall(oa, http.MethodPost, routes.Path, ok))
	wantCode(t, "assigned", r, http.StatusCreated, "")
	r1 := idOf(r)
	for name, c := range map[string]struct {
		body map[string]any
		code string
	}{
		"east bus on main":       {with(routeBody(mainA, "R-02", "to_school"), "vehicle_id", busEast), "assignment_campus"},
		"east driver on main":    {with(routeBody(mainA, "R-02", "to_school"), "driver_crew_id", driverEast), "assignment_campus"},
		"attendant as driver":    {with(routeBody(mainA, "R-02", "to_school"), "driver_crew_id", attendantAny), "assignment_invalid"},
		"driver as attendant":    {with(routeBody(mainA, "R-02", "to_school"), "attendant_crew_id", driverMain), "assignment_invalid"},
		"unknown vehicle":        {with(routeBody(mainA, "R-02", "to_school"), "vehicle_id", busA+1000), "not_found"},
		"unknown crew":           {with(routeBody(mainA, "R-02", "to_school"), "driver_crew_id", driverMain+1000), "not_found"},
		"campus-less crew, east": {with(routeBody(east, "R-02", "to_school"), "attendant_crew_id", attendantAny), ""},
	} {
		want := http.StatusConflict
		switch c.code {
		case "not_found":
			want = http.StatusNotFound
		case "":
			want = http.StatusCreated
		}
		wantCode(t, name, e.do(t, schoolCall(oa, http.MethodPost, routes.Path, c.body)), want, c.code)
	}

	// An off-road bus can't be newly assigned, but a route already using it can still be renamed.
	off := vehicleBody(mainA, "GJ01AB1234")
	off["status"] = "off_road"
	wantCode(t, "bus off road", e.do(t, schoolCall(oa, http.MethodPatch, vehiclePath(busA), vehiclePatch(off, 1))),
		http.StatusOK, "")
	wantCode(t, "new route on off-road bus", e.do(t, schoolCall(oa, http.MethodPost, routes.Path,
		with(routeBody(mainA, "R-03", "to_school"), "vehicle_id", busA))), http.StatusConflict, "assignment_invalid")
	r = e.do(t, schoolCall(oa, http.MethodPatch, routePath(r1), with(ok, "name", "Renamed", "version", 1)))
	wantCode(t, "rename with off-road bus", r, http.StatusOK, "")
	// Moving the route to east: its main bus and main driver no longer fit.
	wantCode(t, "move with main bus", e.do(t, schoolCall(oa, http.MethodPatch, routePath(r1),
		with(ok, "campus_id", east, "version", 2))), http.StatusConflict, "assignment_campus")

	// A campus-scoped transport manager sees and edits only their campus's routes.
	tm := e.staffSession(t, a, "transport_manager", &east)
	ids := listIDs(t, e.do(t, schoolCall(tm, http.MethodGet, routes.Path, nil)))
	if slices.Contains(ids, r1) || len(ids) != 1 {
		t.Fatalf("east manager lists %v", ids)
	}
	for name, c := range map[string]call{
		"get main route":   schoolCall(tm, http.MethodGet, routePath(r1), nil),
		"stops main route": schoolCall(tm, http.MethodGet, stopsPath(r1), nil),
		"save main stops":  schoolCall(tm, http.MethodPut, stopsPath(r1), map[string]any{"version": 2, "stops": []stopIn{}}),
		"add on main":      schoolCall(tm, http.MethodPost, routes.Path, routeBody(mainA, "R-04", "to_school")),
		"main bus":         schoolCall(tm, http.MethodPost, routes.Path, with(routeBody(east, "R-04", "to_school"), "vehicle_id", busA)),
		"main driver":      schoolCall(tm, http.MethodPost, routes.Path, with(routeBody(east, "R-04", "to_school"), "driver_crew_id", driverMain)),
	} {
		wantCode(t, "east manager: "+name, e.do(t, c), http.StatusNotFound, "not_found")
	}
	wantCode(t, "east manager adds on east", e.do(t, schoolCall(tm, http.MethodPost, routes.Path,
		with(routeBody(east, "R-05", "to_school"), "vehicle_id", busEast, "driver_crew_id", driverEast))),
		http.StatusCreated, "")

	// Nothing goes onto an inactive campus (its active routes keep it in use, so park them first).
	wantCode(t, "east in use", e.do(t, schoolCall(oa, http.MethodPatch, campusPath(east),
		patchBody(campusBody("EAST"), 1, false))), http.StatusConflict, "campus_in_use")
	e.exec(t, `UPDATE routes SET is_active = false WHERE campus_id = $1`, east)
	e.exec(t, `UPDATE vehicles SET status = 'retired' WHERE campus_id = $1`, east)
	e.exec(t, `UPDATE users SET is_active = false WHERE campus_id = $1`, east)
	wantCode(t, "deactivate east", e.do(t, schoolCall(oa, http.MethodPatch, campusPath(east),
		patchBody(campusBody("EAST"), 1, false))), http.StatusOK, "")
	wantCode(t, "add on inactive", e.do(t, schoolCall(oa, http.MethodPost, routes.Path, routeBody(east, "R-06", "to_school"))),
		http.StatusConflict, "campus_inactive")
}

func TestRoutesRolesReadOnlyAndParent(t *testing.T) {
	e, a, b := newAuthEnv(t)
	oa := e.owner(t, a)
	mainA := e.campusOf(t, a)
	for _, role := range []string{"admin", "transport_manager"} {
		p := e.staffSession(t, a, role, nil)
		r := e.do(t, schoolCall(p, http.MethodPost, routes.Path, routeBody(mainA, map[string]string{"admin": "R-AD", "transport_manager": "R-TM"}[role], "to_school")))
		wantCode(t, role+" adds", r, http.StatusCreated, "")
		wantCode(t, role+" saves stops", e.do(t, schoolCall(p, http.MethodPut, stopsPath(idOf(r)),
			map[string]any{"version": 1, "stops": []stopIn{newStop("A", 23.1, 72.6)}})), http.StatusOK, "")
	}
	r := e.do(t, schoolCall(oa, http.MethodPost, routes.Path, routeBody(mainA, "R-01", "to_school")))
	wantCode(t, "owner adds", r, http.StatusCreated, "")
	r1 := idOf(r)

	calls := e.router.count()
	e.exec(t, `UPDATE tenants SET status = 'suspended' WHERE id = $1`, a.id)
	wantCode(t, "suspended lists", e.do(t, schoolCall(oa, http.MethodGet, routes.Path, nil)), http.StatusOK, "")
	wantCode(t, "suspended stops", e.do(t, schoolCall(oa, http.MethodGet, stopsPath(r1), nil)), http.StatusOK, "")
	wantCode(t, "suspended adds", e.do(t, schoolCall(oa, http.MethodPost, routes.Path, routeBody(mainA, "R-09", "to_school"))),
		http.StatusLocked, "tenant_read_only")
	wantCode(t, "suspended saves stops", e.do(t, schoolCall(oa, http.MethodPut, stopsPath(r1),
		map[string]any{"version": 1, "stops": []stopIn{newStop("A", 23.1, 72.6)}})), http.StatusLocked, "tenant_read_only")
	if e.router.count() != calls {
		t.Fatal("a read-only save called the Routes API")
	}

	g := e.guardian(t, b, randomMobile(t), true)
	tok := e.parentToken(t, b, g, installOne)
	c := meWithBearer(tok, installOne)
	c.path = routes.Path
	wantCode(t, "parent lists routes", e.do(t, c), http.StatusForbidden, "forbidden")
	drv := e.pinSession(t, b, installTwo)
	c = meWithBearer(drv, installTwo)
	c.path = routes.Path
	wantCode(t, "driver lists routes", e.do(t, c), http.StatusForbidden, "forbidden")
}

// A campus moved on the map makes its routes' paths wrong (the campus is the to_school end / from_school start):
// they are cleared and the routes' versions bumped, so a stops editor still open gets 409 and the next save
// recomputes. Other edits of the campus, other campuses and other schools keep their paths.
func TestRoutesCampusMoveClearsPaths(t *testing.T) {
	e, a, b := newAuthEnv(t)
	oa, ob := e.owner(t, a), e.owner(t, b)
	mainA, mainB := e.campusOf(t, a), e.campusOf(t, b)
	r := e.do(t, schoolCall(oa, http.MethodPost, campuses.Path, campusBody("EAST")))
	wantCode(t, "create campus", r, http.StatusCreated, "")
	east := idOf(r)

	stops := []stopIn{newStop("Sargasan", 23.19, 72.62), newStop("Koba", 23.15, 72.61)}
	withPath := func(p portal, campus int64, code, dir string) int64 {
		t.Helper()
		r := e.do(t, schoolCall(p, http.MethodPost, routes.Path, routeBody(campus, code, dir)))
		wantCode(t, "create "+code, r, http.StatusCreated, "")
		id := idOf(r)
		r = e.do(t, schoolCall(p, http.MethodPut, stopsPath(id), map[string]any{"version": 1, "stops": stops}))
		wantCode(t, "stops "+code, r, http.StatusOK, "")
		return id
	}
	morning, evening := withPath(oa, east, "E-01", "to_school"), withPath(oa, east, "E-01", "from_school")
	onMain, onB := withPath(oa, mainA, "M-01", "to_school"), withPath(ob, mainB, "B-01", "to_school")
	state := func(p portal, id int64) (bool, int) {
		t.Helper()
		r := e.do(t, schoolCall(p, http.MethodGet, routePath(id), nil))
		wantCode(t, "get route", r, http.StatusOK, "")
		return r.body["has_path"] == true, version(r)
	}
	for _, id := range []int64{morning, evening, onMain} {
		if has, v := state(oa, id); !has || v != 2 {
			t.Fatalf("route %d before: path %v, version %d", id, has, v)
		}
	}

	// Renaming the campus (same position) keeps every path.
	c := campusBody("EAST")
	c["name"] = "East wing"
	wantCode(t, "rename campus", e.do(t, schoolCall(oa, http.MethodPatch, campusPath(east), patchBody(c, 1, true))),
		http.StatusOK, "")
	if has, v := state(oa, morning); !has || v != 2 {
		t.Fatalf("after rename: path %v, version %d", has, v)
	}

	// Moving it clears both east routes' paths, not main's nor school B's.
	c["lat"] = 23.07
	before := e.router.count()
	wantCode(t, "move campus", e.do(t, schoolCall(oa, http.MethodPatch, campusPath(east), patchBody(c, 2, true))),
		http.StatusOK, "")
	if e.router.count() != before {
		t.Fatal("a campus edit called the Routes API")
	}
	for _, id := range []int64{morning, evening} {
		if has, v := state(oa, id); has || v != 3 {
			t.Fatalf("east route %d after move: path %v, version %d", id, has, v)
		}
	}
	if has, v := state(oa, onMain); !has || v != 2 {
		t.Fatalf("main route after move: path %v, version %d", has, v)
	}
	if has, v := state(ob, onB); !has || v != 2 {
		t.Fatalf("school B route after move: path %v, version %d", has, v)
	}
	var n int
	e.q(t, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = 'campus.updated' AND entity_id = $2
		AND (changes->>'paths_cleared')::int = 2`, &n, a.id, east)
	if n != 1 {
		t.Fatalf("move audit rows: %d", n)
	}

	// The editor loaded before the move is stale; the next save recomputes from the new campus position.
	put := func(v int) resp {
		return e.do(t, schoolCall(oa, http.MethodPut, stopsPath(morning), map[string]any{"version": v, "stops": keepAll(t,
			e.do(t, schoolCall(oa, http.MethodGet, stopsPath(morning), nil)))}))
	}
	wantCode(t, "stale editor", put(2), http.StatusConflict, "route_changed")
	before = e.router.count()
	r = put(3)
	wantCode(t, "save after move", r, http.StatusOK, "")
	if got := e.router.count() - before; got != 1 {
		t.Fatalf("save after move made %d Routes calls", got)
	}
	if last := e.router.last[len(e.router.last)-1]; last.Lat != 23.07 {
		t.Fatalf("to_school path ends at %v, want the moved campus", last)
	}
	if has, _ := state(oa, morning); !has {
		t.Fatal("no path after the save")
	}
}

func keepAll(t *testing.T, r resp) []stopIn {
	t.Helper()
	var out []stopIn
	for _, s := range stopsOfResp(t, r) {
		out = append(out, keep(s))
	}
	return out
}
