//go:build integration

package main

import (
	"fmt"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/routes"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/worker"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
)

const (
	calendarPath   = "/api/school/calendar"
	schoolDaysPath = "/api/school/calendar/school-days"
	holidaysPath   = "/api/school/holidays"
)

func holidayPath(id int64) string { return fmt.Sprintf("%s/%d", holidaysPath, id) }

func holiday(p portal, date, name string) call {
	return schoolCall(p, http.MethodPost, holidaysPath, map[string]any{"on_date": date, "name": name})
}

func schoolDays(p portal, days ...int) call {
	return schoolCall(p, http.MethodPut, schoolDaysPath, map[string]any{"school_days": days})
}

// isoDay is the ISO weekday (1 = Mon) of a YYYY-MM-DD date.
func isoDay(t *testing.T, date string) int {
	t.Helper()
	d, err := time.Parse(time.DateOnly, date)
	if err != nil {
		t.Fatal(err)
	}
	return (int(d.Weekday())+6)%7 + 1
}

func addDays(t *testing.T, date string, n int) string {
	t.Helper()
	d, err := time.Parse(time.DateOnly, date)
	if err != nil {
		t.Fatal(err)
	}
	return d.AddDate(0, 0, n).Format(time.DateOnly)
}

func TestCalendarAndDailyTrips(t *testing.T) {
	e, a, b := newAuthEnv(t)
	for _, s := range []school{a, b} {
		e.exec(t, `INSERT INTO tenant_settings (tenant_id) VALUES ($1)`, s.id) // the wizard makes it in production
	}
	oa, ob := e.owner(t, a), e.owner(t, b)
	mainA, mainB := e.campusOf(t, a), e.campusOf(t, b)
	today := e.istToday(t)
	// d is a weekday other than today's; d1 the day after.
	d, d1 := addDays(t, today, 8), addDays(t, today, 9)

	// The default week, and validation.
	r := e.do(t, schoolCall(oa, http.MethodGet, calendarPath, nil))
	wantCode(t, "calendar", r, http.StatusOK, "")
	if fmt.Sprint(r.body["school_days"]) != "[1 2 3 4 5]" || len(r.body["holidays"].([]any)) != 0 {
		t.Fatalf("default calendar: %s", r.raw)
	}
	for _, bad := range [][]int{{}, {0, 1}, {1, 8}, {2, 2}} {
		r = e.do(t, schoolDays(oa, bad...))
		if r.code != http.StatusBadRequest && r.code != http.StatusUnprocessableEntity {
			t.Fatalf("school days %v: %d %s", bad, r.code, r.raw)
		}
	}
	// A runs every day; B every day but d's weekday.
	r = e.do(t, schoolDays(oa, 7, 1, 2, 3, 4, 5, 6))
	wantCode(t, "A all week", r, http.StatusOK, "")
	if fmt.Sprint(r.body["school_days"]) != "[1 2 3 4 5 6 7]" {
		t.Fatalf("A days: %s", r.raw)
	}
	var bDays []int
	for i := 1; i <= 7; i++ {
		if i != isoDay(t, d) {
			bDays = append(bDays, i)
		}
	}
	wantCode(t, "B days", e.do(t, schoolDays(ob, bDays...)), http.StatusOK, "")

	// Routes: A has one regular route on a bus with an installed unit and a driver, plus routes that get no trip
	// (half-day, no vehicle, switched off) and a second regular bus; B has one regular route.
	busA := e.vehicle(t, oa, mainA, "GJ01TR0001")
	busA2 := e.vehicle(t, oa, mainA, "GJ01TR0002")
	busB := e.vehicle(t, ob, mainB, "GJ01TR0003")
	drv := e.crewWithUser(t, a, "driver", nil)
	var unit int64
	e.q(t, `INSERT INTO bus_units (uid, hw_rev, secret_hash, tenant_id, vehicle_id, status, allocated_at, installed_at)
		VALUES ($1, 'C1', 'x', $2, $3, 'installed', now(), now()) RETURNING id`,
		&unit, fmt.Sprintf("SB-%06X", a.id%0xFFFFFF), a.id, busA)
	mk := func(p portal, body map[string]any) int64 {
		t.Helper()
		r := e.do(t, schoolCall(p, http.MethodPost, routes.Path, body))
		wantCode(t, "route "+body["code"].(string), r, http.StatusCreated, "")
		return idOf(r)
	}
	regA := mk(oa, with(routeBody(mainA, "R-01", "to_school"), "vehicle_id", busA, "driver_crew_id", drv))
	regA2 := mk(oa, with(routeBody(mainA, "R-02", "to_school"), "vehicle_id", busA2))
	mk(oa, with(routeBody(mainA, "R-01", "to_school"), "vehicle_id", busA, "shift", "half_day"))
	mk(oa, routeBody(mainA, "R-03", "to_school"))
	mk(oa, with(routeBody(mainA, "R-04", "from_school"), "vehicle_id", busA, "is_active", false))
	regB := mk(ob, with(routeBody(mainB, "R-01", "to_school"), "vehicle_id", busB))

	// Holidays: in range only, one per date per school; B may use the same date.
	r = e.do(t, holiday(oa, d, "  Founders'   day "))
	wantCode(t, "A holiday on d", r, http.StatusCreated, "")
	hol := r.body["holiday"].(map[string]any)
	holD := int64(hol["id"].(float64))
	if hol["name"] != "Founders' day" || hol["on_date"] != d || r.body["trips_cancelled"] != float64(0) {
		t.Fatalf("holiday: %s", r.raw)
	}
	wantCode(t, "same date again", e.do(t, holiday(oa, d, "Again")), http.StatusConflict, "duplicate")
	wantCode(t, "yesterday", e.do(t, holiday(oa, addDays(t, today, -1), "Past")), http.StatusUnprocessableEntity,
		"date_invalid")
	wantCode(t, "too far", e.do(t, holiday(oa, addDays(t, today, 401), "Far")), http.StatusUnprocessableEntity,
		"date_invalid")
	wantCode(t, "400 days ahead", e.do(t, holiday(oa, addDays(t, today, 400), "Far")), http.StatusCreated, "")
	r = e.do(t, holiday(ob, d1, "B's day"))
	wantCode(t, "B holiday on d1", r, http.StatusCreated, "")
	holB := int64(r.body["holiday"].(map[string]any)["id"].(float64))
	r = e.do(t, schoolCall(oa, http.MethodGet, calendarPath, nil))
	if hs := r.body["holidays"].([]any); len(hs) != 2 || hs[0].(map[string]any)["on_date"] != d {
		t.Fatalf("A's holidays: %s", r.raw)
	}

	tripsOn := func(s school, date string) int {
		t.Helper()
		return e.count(t, `SELECT count(*) FROM trips WHERE tenant_id = $1 AND service_date = $2::date`, s.id, date)
	}
	plan := worker.TripPlanner{DB: e.plat, Log: slog.New(slog.DiscardHandler), Clock: clock.System{}}
	run := func(date string) {
		t.Helper()
		day, _ := time.Parse(time.DateOnly, date)
		if err := plan.PlanDay(t.Context(), day); err != nil {
			t.Fatalf("plan %s: %v", date, err)
		}
	}

	// d: A's holiday, B's weekday off → no trips. d1: A plans both regular buses (twice = once); B's holiday.
	run(d)
	if n, m := tripsOn(a, d), tripsOn(b, d); n != 0 || m != 0 {
		t.Fatalf("trips on d: A %d, B %d", n, m)
	}
	run(d1)
	run(d1)
	if n, m := tripsOn(a, d1), tripsOn(b, d1); n != 2 || m != 0 {
		t.Fatalf("trips on d1: A %d, B %d", n, m)
	}
	if n := e.count(t, `SELECT count(*) FROM trips WHERE route_id = $1 AND service_date = $2::date
		AND status = 'scheduled' AND vehicle_id = $3 AND unit_id = $4 AND driver_crew_id = $5
		AND attendant_crew_id IS NULL`, regA, d1, busA, unit, drv); n != 1 {
		t.Fatalf("R-01's trip doesn't carry the route's bus, unit and driver")
	}
	if n := e.count(t, `SELECT count(*) FROM trips WHERE route_id = $1 AND unit_id IS NULL`, regA2); n != 1 {
		t.Fatalf("R-02 (no unit) trips: %d", n)
	}

	// B removes its holiday (A can't, and doesn't see it): B's d1 trip comes on the next run.
	wantCode(t, "A removes B's holiday", e.do(t, schoolCall(oa, http.MethodDelete, holidayPath(holB), nil)),
		http.StatusNotFound, "not_found")
	wantCode(t, "B removes", e.do(t, schoolCall(ob, http.MethodDelete, holidayPath(holB), nil)), http.StatusNoContent, "")
	wantCode(t, "B removes again", e.do(t, schoolCall(ob, http.MethodDelete, holidayPath(holB), nil)),
		http.StatusNotFound, "not_found")
	run(d1)
	if n := e.count(t, `SELECT count(*) FROM trips WHERE route_id = $1 AND service_date = $2::date`, regB, d1); n != 1 {
		t.Fatalf("B's d1 trip after removing the holiday: %d", n)
	}
	if n := e.count(t, `SELECT count(*) FROM holidays WHERE id = $1 AND deleted_at IS NOT NULL AND deleted_by IS NOT NULL`,
		holB); n != 1 {
		t.Fatal("removed holiday row not kept")
	}

	// Today: both schools run. One of A's trips has started; a holiday for today cancels only the other one, and
	// leaves B alone. Removing it doesn't bring the trip back.
	run(today)
	if n, m := tripsOn(a, today), tripsOn(b, today); n != 2 || m != 1 {
		t.Fatalf("today's trips: A %d, B %d", n, m)
	}
	e.exec(t, `UPDATE trips SET status = 'started', started_at = now(), started_by = 'driver_app'
		WHERE route_id = $1 AND service_date = $2::date`, regA, today)
	r = e.do(t, holiday(oa, today, "Rain"))
	wantCode(t, "holiday today", r, http.StatusCreated, "")
	if r.body["trips_cancelled"] != float64(1) {
		t.Fatalf("holiday today: %s", r.raw)
	}
	holToday := int64(r.body["holiday"].(map[string]any)["id"].(float64))
	if n := e.count(t, `SELECT count(*) FROM trips WHERE route_id = $1 AND service_date = $2::date
		AND status = 'cancelled' AND cancel_reason = 'holiday'`, regA2, today); n != 1 {
		t.Fatal("R-02's trip today not cancelled")
	}
	if n := e.count(t, `SELECT count(*) FROM trips WHERE tenant_id = $1 AND status = 'cancelled'`, b.id); n != 0 {
		t.Fatalf("B's cancelled trips: %d", n)
	}
	wantCode(t, "remove today's", e.do(t, schoolCall(oa, http.MethodDelete, holidayPath(holToday), nil)),
		http.StatusNoContent, "")
	run(today)
	if n := e.count(t, `SELECT count(*) FROM trips WHERE tenant_id = $1 AND service_date = $2::date
		AND status = 'cancelled'`, a.id, today); n != 1 || tripsOn(a, today) != 2 {
		t.Fatal("removing today's holiday changed today's trips")
	}
	// A weekday change applies from the next run; d's holiday removed → d plans.
	wantCode(t, "A removes d", e.do(t, schoolCall(oa, http.MethodDelete, holidayPath(holD), nil)), http.StatusNoContent, "")
	run(d)
	if n := tripsOn(a, d); n != 2 {
		t.Fatalf("A's d trips after removing the holiday: %d", n)
	}

	// Audited.
	for action, want := range map[string]int{"calendar.school_days": 1, "holiday.added": 3, "holiday.removed": 2} {
		if n := e.auditCount(t, a.id, action); n != want {
			t.Errorf("A audit %s: %d, want %d", action, n, want)
		}
	}
	if n := e.count(t, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = 'holiday.added'
		AND changes->>'trips_cancelled' = '1'`, a.id); n != 1 {
		t.Error("today's holiday audit lacks trips_cancelled")
	}
}

func TestCalendarRoles(t *testing.T) {
	e, a, b := newAuthEnv(t)
	e.exec(t, `INSERT INTO tenant_settings (tenant_id) VALUES ($1)`, a.id)
	mainA := e.campusOf(t, a)
	date := addDays(t, e.istToday(t), 3)

	// The school's managers and its transport staff read it; only all-campus owners/admins change it.
	adminAll := e.staffSession(t, a, "admin", nil)
	wantCode(t, "admin adds", e.do(t, holiday(adminAll, date, "Exam")), http.StatusCreated, "")
	wantCode(t, "admin sets days", e.do(t, schoolDays(adminAll, 1, 2, 3, 4, 5, 6)), http.StatusOK, "")
	for name, p := range map[string]portal{
		"campus admin":      e.staffSession(t, a, "admin", &mainA),
		"transport manager": e.staffSession(t, a, "transport_manager", nil),
	} {
		wantCode(t, name+" reads", e.do(t, schoolCall(p, http.MethodGet, calendarPath, nil)), http.StatusOK, "")
		wantCode(t, name+" adds", e.do(t, holiday(p, addDays(t, date, 1), "X")), http.StatusForbidden, "forbidden")
		wantCode(t, name+" sets days", e.do(t, schoolDays(p, 1)), http.StatusForbidden, "forbidden")
	}

	// Suspended: reads only.
	oa := e.owner(t, a)
	e.exec(t, `UPDATE tenants SET status = 'suspended' WHERE id = $1`, a.id)
	wantCode(t, "suspended reads", e.do(t, schoolCall(oa, http.MethodGet, calendarPath, nil)), http.StatusOK, "")
	wantCode(t, "suspended adds", e.do(t, holiday(oa, addDays(t, date, 2), "Y")), http.StatusLocked, "tenant_read_only")

	// Crew and parents don't see it.
	drv := e.pinSession(t, b, installTwo)
	c := meWithBearer(drv, installTwo)
	c.path = calendarPath
	wantCode(t, "driver reads", e.do(t, c), http.StatusForbidden, "forbidden")
	g := e.guardian(t, b, randomMobile(t), true)
	tok := e.parentToken(t, b, g, installOne)
	c = meWithBearer(tok, installOne)
	c.path = calendarPath
	wantCode(t, "parent reads", e.do(t, c), http.StatusForbidden, "forbidden")
}
