//go:build integration

package main

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/campuses"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/routes"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/trips"
)

func tripPath(id int64) string { return fmt.Sprintf("%s/%d", trips.Path, id) }

func addTrip(p portal, route int64, date string) call {
	return schoolCall(p, http.MethodPost, trips.Path, map[string]any{"route_id": route, "service_date": date})
}

func cancelTrip(p portal, id int64, version int, reason string) call {
	return schoolCall(p, http.MethodPost, tripPath(id)+"/cancel", map[string]any{"version": version, "reason": reason})
}

func tripOf(r resp) (id int64, version int) {
	t, _ := r.body["trip"].(map[string]any)
	if t == nil {
		t = r.body
	}
	return int64(t["id"].(float64)), int(t["version"].(float64))
}

func items(r resp) []any { v, _ := r.body["items"].([]any); return v }

func TestTripsTwoSchools(t *testing.T) {
	e, a, b := newAuthEnv(t)
	oa, ob := e.owner(t, a), e.owner(t, b)
	mainA, mainB := e.campusOf(t, a), e.campusOf(t, b)
	today := e.istToday(t)

	busA := e.vehicle(t, oa, mainA, "GJ01TP0001")
	busA2 := e.vehicle(t, oa, mainA, "GJ01TP0002")
	busB := e.vehicle(t, ob, mainB, "GJ01TP0003")
	drv := e.crewWithUser(t, a, "driver", nil)
	var unit int64
	e.q(t, `INSERT INTO bus_units (uid, hw_rev, secret_hash, tenant_id, vehicle_id, status)
		VALUES ($1, 'C1', 'x', $2, $3, 'installed') RETURNING id`,
		&unit, fmt.Sprintf("SB-%06X", a.id%0x7FFFFF+0x800000), a.id, busA)
	mk := func(p portal, body map[string]any) int64 {
		t.Helper()
		r := e.do(t, schoolCall(p, http.MethodPost, routes.Path, body))
		wantCode(t, "route "+body["code"].(string), r, http.StatusCreated, "")
		return idOf(r)
	}
	half := mk(oa, with(routeBody(mainA, "R-01", "from_school"), "shift", "half_day", "vehicle_id", busA,
		"driver_crew_id", drv))
	activity := mk(oa, with(routeBody(mainA, "R-02", "to_school"), "shift", "activity", "vehicle_id", busA2))
	noBus := mk(oa, with(routeBody(mainA, "R-03", "to_school"), "shift", "half_day"))
	off := mk(oa, with(routeBody(mainA, "R-04", "to_school"), "vehicle_id", busA2, "is_active", false))
	routeB := mk(ob, with(routeBody(mainB, "R-01", "to_school"), "vehicle_id", busB))

	// Add by hand: the route's bus, unit and driver; once per route and day.
	r := e.do(t, addTrip(oa, half, today))
	wantCode(t, "add half-day", r, http.StatusCreated, "")
	tr := r.body["trip"].(map[string]any)
	if r.body["restored"] != false || tr["status"] != "scheduled" || tr["service_date"] != today ||
		tr["vehicle"].(map[string]any)["id"] != float64(busA) || tr["unit_uid"] == nil ||
		tr["driver"].(map[string]any)["id"] != float64(drv) || tr["attendant"] != nil ||
		tr["route"].(map[string]any)["shift"] != "half_day" || tr["route"].(map[string]any)["planned_start"] != "07:10" {
		t.Fatalf("added trip: %s", r.raw)
	}
	halfTrip, halfVer := tripOf(r)
	wantCode(t, "add again", e.do(t, addTrip(oa, half, today)), http.StatusConflict, "trip_exists")
	wantCode(t, "yesterday", e.do(t, addTrip(oa, activity, addDays(t, today, -1))), http.StatusUnprocessableEntity,
		"date_invalid")
	wantCode(t, "31 days", e.do(t, addTrip(oa, activity, addDays(t, today, 31))), http.StatusUnprocessableEntity,
		"date_invalid")
	r = e.do(t, addTrip(oa, activity, addDays(t, today, 30)))
	wantCode(t, "30 days", r, http.StatusCreated, "")
	if r.body["trip"].(map[string]any)["unit_uid"] != nil {
		t.Fatalf("bus without unit: %s", r.raw)
	}
	wantCode(t, "no bus", e.do(t, addTrip(oa, noBus, today)), http.StatusConflict, "route_no_vehicle")
	wantCode(t, "switched off", e.do(t, addTrip(oa, off, today)), http.StatusConflict, "route_inactive")
	wantCode(t, "unknown route", e.do(t, addTrip(oa, 1<<40, today)), http.StatusNotFound, "not_found")

	// The other school's route and trip don't exist for A, nor A's for B.
	wantCode(t, "B adds A's route", e.do(t, addTrip(ob, half, today)), http.StatusNotFound, "not_found")
	wantCode(t, "B reads A's trip", e.do(t, schoolCall(ob, http.MethodGet, tripPath(halfTrip), nil)),
		http.StatusNotFound, "not_found")
	wantCode(t, "B cancels A's trip", e.do(t, cancelTrip(ob, halfTrip, halfVer, "x")), http.StatusNotFound, "not_found")
	wantCode(t, "B adds own", e.do(t, addTrip(ob, routeB, today)), http.StatusCreated, "")
	r = e.do(t, schoolCall(ob, http.MethodGet, trips.Path, nil))
	wantCode(t, "B lists", r, http.StatusOK, "")
	if len(items(r)) != 1 {
		t.Fatalf("B's trips today: %s", r.raw)
	}

	// List: today by default, a date, a status, paged.
	r = e.do(t, schoolCall(oa, http.MethodGet, trips.Path, nil))
	if len(items(r)) != 1 || r.body["next"] != nil {
		t.Fatalf("A today: %s", r.raw)
	}
	r = e.do(t, schoolCall(oa, http.MethodGet, trips.Path+"?date="+addDays(t, today, 30), nil))
	if len(items(r)) != 1 {
		t.Fatalf("A +30: %s", r.raw)
	}
	wantCode(t, "bad date", e.do(t, schoolCall(oa, http.MethodGet, trips.Path+"?date=31-12-2026", nil)),
		http.StatusUnprocessableEntity, "value_invalid")
	r = e.do(t, schoolCall(oa, http.MethodGet, trips.Path+"?status=cancelled", nil))
	if len(items(r)) != 0 {
		t.Fatalf("A cancelled: %s", r.raw)
	}
	wantCode(t, "detail", e.do(t, schoolCall(oa, http.MethodGet, tripPath(halfTrip), nil)), http.StatusOK, "")

	// Cancel: version-checked, with a reason; only before it starts.
	wantCode(t, "stale cancel", e.do(t, cancelTrip(oa, halfTrip, halfVer+5, "Rain")), http.StatusConflict, "trip_changed")
	r = e.do(t, cancelTrip(oa, halfTrip, halfVer, "  Heavy   rain "))
	wantCode(t, "cancel", r, http.StatusOK, "")
	if r.body["status"] != "cancelled" || r.body["cancel_reason"] != "Heavy rain" {
		t.Fatalf("cancelled: %s", r.raw)
	}
	_, v := tripOf(r)
	wantCode(t, "cancel again", e.do(t, cancelTrip(oa, halfTrip, v, "Again")), http.StatusConflict, "trip_not_scheduled")
	r = e.do(t, schoolCall(oa, http.MethodGet, trips.Path+"?status=cancelled", nil))
	if len(items(r)) != 1 {
		t.Fatalf("A cancelled after cancel: %s", r.raw)
	}

	// Adding it again brings it back, with the route's bus now.
	e.exec(t, `UPDATE routes SET vehicle_id = $1, driver_crew_id = NULL WHERE id = $2`, busA2, half)
	r = e.do(t, addTrip(oa, half, today))
	wantCode(t, "restore", r, http.StatusOK, "")
	tr = r.body["trip"].(map[string]any)
	if r.body["restored"] != true || tr["id"] != float64(halfTrip) || tr["status"] != "scheduled" ||
		tr["cancel_reason"] != nil || tr["vehicle"].(map[string]any)["id"] != float64(busA2) ||
		tr["unit_uid"] != nil || tr["driver"] != nil {
		t.Fatalf("restored trip: %s", r.raw)
	}

	// A started trip can't be cancelled.
	e.exec(t, `UPDATE trips SET status = 'started', started_at = now(), started_by = 'driver_app' WHERE id = $1`, halfTrip)
	r = e.do(t, schoolCall(oa, http.MethodGet, tripPath(halfTrip), nil))
	_, v = tripOf(r)
	wantCode(t, "cancel started", e.do(t, cancelTrip(oa, halfTrip, v, "Late")), http.StatusConflict, "trip_not_scheduled")
	wantCode(t, "add on started", e.do(t, addTrip(oa, half, today)), http.StatusConflict, "trip_exists")

	for action, want := range map[string]int{"trip.added": 2, "trip.restored": 1, "trip.cancelled": 1} {
		if n := e.auditCount(t, a.id, action); n != want {
			t.Errorf("A audit %s: %d, want %d", action, n, want)
		}
	}
	if n := e.auditCount(t, b.id, "trip.added"); n != 1 {
		t.Errorf("B audit trip.added: %d", n)
	}
}

func TestTripsScopeAndRoles(t *testing.T) {
	e, a, b := newAuthEnv(t)
	oa := e.owner(t, a)
	mainA := e.campusOf(t, a)
	today := e.istToday(t)
	r := e.do(t, schoolCall(oa, http.MethodPost, campuses.Path, campusBody("WEST")))
	wantCode(t, "campus", r, http.StatusCreated, "")
	west := idOf(r)
	busMain := e.vehicle(t, oa, mainA, "GJ01TS0001")
	busWest := e.vehicle(t, oa, west, "GJ01TS0002")
	routeMain, _ := e.routeOnBus(t, oa, mainA, busMain, "R-11", "to_school")
	routeWest, _ := e.routeOnBus(t, oa, west, busWest, "R-12", "to_school")
	r = e.do(t, addTrip(oa, routeMain, today))
	wantCode(t, "add main", r, http.StatusCreated, "")
	mainTrip, mainVer := tripOf(r)

	// A west transport manager sees and works only west's trips.
	tmWest := e.staffSession(t, a, "transport_manager", &west)
	wantCode(t, "west adds main", e.do(t, addTrip(tmWest, routeMain, today)), http.StatusNotFound, "not_found")
	wantCode(t, "west reads main", e.do(t, schoolCall(tmWest, http.MethodGet, tripPath(mainTrip), nil)),
		http.StatusNotFound, "not_found")
	wantCode(t, "west cancels main", e.do(t, cancelTrip(tmWest, mainTrip, mainVer, "x")), http.StatusNotFound, "not_found")
	r = e.do(t, addTrip(tmWest, routeWest, today))
	wantCode(t, "west adds west", r, http.StatusCreated, "")
	r = e.do(t, schoolCall(tmWest, http.MethodGet, trips.Path, nil))
	if len(items(r)) != 1 {
		t.Fatalf("west's list: %s", r.raw)
	}
	r = e.do(t, schoolCall(oa, http.MethodGet, trips.Path+"?limit=1", nil))
	if len(items(r)) != 1 || r.body["next"] == nil {
		t.Fatalf("owner's first page: %s", r.raw)
	}
	r = e.do(t, schoolCall(oa, http.MethodGet, fmt.Sprintf("%s?limit=1&after=%d", trips.Path, int64(r.body["next"].(float64))), nil))
	if len(items(r)) != 1 || r.body["next"] != nil {
		t.Fatalf("owner's second page: %s", r.raw)
	}

	// An inactive campus takes no trips.
	e.exec(t, `UPDATE campuses SET is_active = false WHERE id = $1`, west)
	wantCode(t, "inactive campus", e.do(t, addTrip(oa, routeWest, addDays(t, today, 1))), http.StatusConflict,
		"campus_inactive")

	// Suspended: reads only.
	e.exec(t, `UPDATE tenants SET status = 'suspended' WHERE id = $1`, a.id)
	wantCode(t, "suspended reads", e.do(t, schoolCall(oa, http.MethodGet, trips.Path, nil)), http.StatusOK, "")
	wantCode(t, "suspended adds", e.do(t, addTrip(oa, routeMain, addDays(t, today, 1))), http.StatusLocked,
		"tenant_read_only")

	// Crew and parents don't see it.
	drv := e.pinSession(t, b, installTwo)
	c := meWithBearer(drv, installTwo)
	c.path = trips.Path
	wantCode(t, "driver reads", e.do(t, c), http.StatusForbidden, "forbidden")
	g := e.guardian(t, b, randomMobile(t), true)
	tok := e.parentToken(t, b, g, installOne)
	c = meWithBearer(tok, installOne)
	c.path = trips.Path
	wantCode(t, "parent reads", e.do(t, c), http.StatusForbidden, "forbidden")
}
