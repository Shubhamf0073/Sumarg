//go:build integration

package main

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/argon2id"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

func crewPositionsPath(trip int64) string { return crewTripPath(trip, "positions") }

// TestCrewTripPositionsTwoSchools exercises M8R.30 (POST /api/crew/trips/{id}/positions):
//   - Scheduled and completed trips return 409 trip_not_started (telling the mobile task to stop).
//   - Both the trip's assigned driver and attendant can upload batches while the trip is started.
//   - Coarse (>200 m), null-island (0,0), pre-trip, and duplicate timestamps are ignored cleanly.
//   - Bus tracker tables (`positions`, `vehicle_live`) are never written by crew phone positions (A38).
//   - Cross-school crew and unassigned same-school crew receive uniform 404 not_found; portal/parent receive 403;
//     unrotated PIN receives 403; suspended school receives 423; per-crew rate limit (>12/min) returns 429 without
//     affecting another school's crew.
func TestCrewTripPositionsTwoSchools(t *testing.T) {
	e, a, b := newAuthEnv(t)
	ca, cb := e.crewSchool(t, a), e.crewSchool(t, b)
	install := "install-pos-" + strings.ToLower(randomMobile(t))
	tokA := e.pinSession(t, a, install)
	tokB := e.pinSession(t, b, install+"-b")

	// Attendant session in School A.
	attR := e.do(t, pinCall(a.code, ca.attendantPhone, driverPIN, install+"-att"))
	wantCode(t, "attendant sign-in", attR, http.StatusOK, "")
	tokAttA := attR.body["token"].(string)

	// Second unassigned driver in School A (same school, not on ca.t1).
	otherPhone := randomMobile(t)
	pinHash, err := argon2id.Hash(driverPIN)
	if err != nil {
		t.Fatal(err)
	}
	var otherUser int64
	e.q(t, `INSERT INTO users (tenant_id, campus_id, name, mobile, role, pin_hash, must_change_secret)
		VALUES ($1, $2, 'Other Driver', $3, 'driver', $4, false) RETURNING id`,
		&otherUser, a.id, e.campusOf(t, a), otherPhone, pinHash)
	e.exec(t, `INSERT INTO crew (tenant_id, user_id, kind, licence_no, licence_expiry)
		VALUES ($1, $2, 'driver', 'GJ0120209999', current_date + 365)`, a.id, otherUser)
	otherR := e.do(t, pinCall(a.code, otherPhone, driverPIN, install+"-other"))
	wantCode(t, "other driver sign-in", otherR, http.StatusOK, "")
	tokOtherA := otherR.body["token"].(string)

	now := time.Now().UTC().Truncate(time.Second)
	fix := func(at time.Time, lat, lon float64, acc float64) map[string]any {
		return map[string]any{"at": at.Format(time.RFC3339), "lat": lat, "lon": lon, "accuracy_m": acc}
	}

	// Scheduled trip -> 409 trip_not_started.
	wantCode(t, "scheduled trip", e.do(t, crewPost(tokA, install, crewPositionsPath(ca.t1), map[string]any{
		"fixes": []any{fix(now, 23.03, 72.58, 12)},
	})), http.StatusConflict, "trip_not_started")

	// Start ca.t1 and cb.t1.
	e.exec(t, `UPDATE trips SET status = 'started', started_at = $2, started_by = 'auto' WHERE tenant_id = $1 AND id = $3`,
		a.id, now.Add(-10*time.Minute), ca.t1)
	e.exec(t, `UPDATE trips SET status = 'started', started_at = $2, started_by = 'auto' WHERE tenant_id = $1 AND id = $3`,
		b.id, now.Add(-10*time.Minute), cb.t1)

	// Driver uploads mixed batch: 1 valid, 1 coarse (>200 m), 1 (0,0), 1 pre-start (< started_at - 5m).
	r := e.do(t, crewPost(tokA, install, crewPositionsPath(ca.t1), map[string]any{
		"fixes": []any{
			fix(now.Add(-time.Minute), 23.0301, 72.5801, 14),
			fix(now.Add(-30*time.Second), 23.0302, 72.5802, 350),
			fix(now.Add(-20*time.Second), 0, 0, 5),
			fix(now.Add(-20*time.Minute), 23.0303, 72.5803, 10),
		},
	}))
	wantCode(t, "driver mixed batch", r, http.StatusOK, "")
	if int(r.body["stored"].(float64)) != 1 || int(r.body["ignored"].(float64)) != 3 {
		t.Fatalf("driver mixed batch = %s, want stored=1 ignored=3", r.raw)
	}

	// Duplicate timestamp resend -> idempotent stored=0, ignored=1.
	rDup := e.do(t, crewPost(tokA, install, crewPositionsPath(ca.t1), map[string]any{
		"fixes": []any{fix(now.Add(-time.Minute), 23.0301, 72.5801, 14)},
	}))
	wantCode(t, "duplicate resend", rDup, http.StatusOK, "")
	if int(rDup.body["stored"].(float64)) != 0 || int(rDup.body["ignored"].(float64)) != 1 {
		t.Fatalf("duplicate resend = %s, want stored=0 ignored=1", rDup.raw)
	}

	// Attendant of the same running trip can also report fixes.
	rAtt := e.do(t, crewPost(tokAttA, install+"-att", crewPositionsPath(ca.t1), map[string]any{
		"fixes": []any{fix(now.Add(-15*time.Second), 23.0305, 72.5805, 18)},
	}))
	wantCode(t, "attendant upload", rAtt, http.StatusOK, "")
	if int(rAtt.body["stored"].(float64)) != 1 {
		t.Fatalf("attendant upload = %s, want stored=1", rAtt.raw)
	}

	// Verify trip_crew_positions has 2 rows for School A, 0 for School B, and bus tracker tables are untouched (A38).
	if n := e.count(t, `SELECT count(*) FROM trip_crew_positions WHERE tenant_id = $1 AND trip_id = $2`, a.id, ca.t1); n != 2 {
		t.Fatalf("trip_crew_positions A = %d, want 2", n)
	}
	if n := e.count(t, `SELECT count(*) FROM positions WHERE tenant_id = $1`, a.id); n != 0 {
		t.Fatalf("positions leaked crew fix: %d", n)
	}
	if n := e.count(t, `SELECT count(*) FROM vehicle_live WHERE tenant_id = $1`, a.id); n != 0 {
		t.Fatalf("vehicle_live leaked crew fix: %d", n)
	}

	// Cross-school and unassigned same-school crew -> uniform 404 not_found.
	body1 := map[string]any{"fixes": []any{fix(now, 23.03, 72.58, 12)}}
	wantCode(t, "school B driver on A trip", e.do(t, crewPost(tokB, install+"-b", crewPositionsPath(ca.t1), body1)),
		http.StatusNotFound, "not_found")
	wantCode(t, "unassigned A driver on A trip", e.do(t, crewPost(tokOtherA, install+"-other", crewPositionsPath(ca.t1), body1)),
		http.StatusNotFound, "not_found")

	// Portal owner cannot call crew endpoint -> 403.
	oa := e.owner(t, a)
	wantCode(t, "portal owner on crew positions", e.do(t, schoolCall(oa, http.MethodPost, crewPositionsPath(ca.t1), body1)),
		http.StatusForbidden, "")

	// Unrotated PIN is blocked before reaching the handler -> 403.
	e.exec(t, `UPDATE users SET must_change_secret = true WHERE tenant_id = $1 AND id = $2`, a.id, a.driverID)
	wantCode(t, "unrotated PIN", e.do(t, crewPost(tokA, install, crewPositionsPath(ca.t1), body1)),
		http.StatusForbidden, "secret_change_required")
	e.exec(t, `UPDATE users SET must_change_secret = false WHERE tenant_id = $1 AND id = $2`, a.id, a.driverID)

	// Suspended school -> 423 tenant_read_only.
	e.exec(t, `UPDATE tenants SET status = 'suspended', suspended_at = now() WHERE id = $1`, a.id)
	wantCode(t, "suspended school", e.do(t, crewPost(tokA, install, crewPositionsPath(ca.t1), body1)),
		http.StatusLocked, "tenant_read_only")
	e.exec(t, `UPDATE tenants SET status = 'active', suspended_at = NULL WHERE id = $1`, a.id)

	// Rate limit (> 12 req/min per crew user) -> 429 rate_limited; School B remains unaffected.
	var limited bool
	for i := range 15 {
		res := e.do(t, crewPost(tokA, install, crewPositionsPath(ca.t1), map[string]any{
			"fixes": []any{fix(now.Add(time.Duration(i)*time.Second), 23.031, 72.581, 15)},
		}))
		if res.code == http.StatusTooManyRequests {
			wantCode(t, "rate limited", res, http.StatusTooManyRequests, "rate_limited")
			limited = true
			break
		}
		wantCode(t, "within limit", res, http.StatusOK, "")
	}
	if !limited {
		t.Fatal("expected 429 rate_limited after >12 requests/min")
	}
	wantCode(t, "school B unaffected by A rate limit", e.do(t, crewPost(tokB, install+"-b", crewPositionsPath(cb.t1), body1)),
		http.StatusOK, "")

	// Completed trip -> 409 trip_not_started (attendant still within rate limit).
	e.exec(t, `UPDATE trips SET status = 'completed', ended_at = now(), ended_by = 'driver_app' WHERE tenant_id = $1 AND id = $2`,
		a.id, ca.t1)
	wantCode(t, "completed trip", e.do(t, crewPost(tokAttA, install+"-att", crewPositionsPath(ca.t1), body1)),
		http.StatusConflict, "trip_not_started")
}

// TestCrewAppWalker walks the full OpenAPI spec as a driver_app session (M8R.30 acceptance):
//  1. Every non-crew operation (/api/school/*, /api/parent/*, /api/admin/*) is refused (400/401/403/422).
//  2. Every /api/crew/trips/{id}/* operation (including POST /positions) returns uniform 404 not_found when {id}
//     belongs to another crew member in the same school or to another school, with a passing positive control.
func TestCrewAppWalker(t *testing.T) {
	e, a, b := newAuthEnv(t)
	ca, cb := e.crewSchool(t, a), e.crewSchool(t, b)
	const inst = "install-crew-walk-01"
	tokA := e.pinSession(t, a, inst)

	// Create a second driver + bus + started trip inside School A (same school, different crew).
	campusA := e.campusOf(t, a)
	bus2A := e.vehicle(t, e.owner(t, a), campusA, "GJ01CW0002")
	var otherUser, otherCrew, otherRoute, otherTrip int64
	e.q(t, `INSERT INTO users (tenant_id, campus_id, name, mobile, role, pin_hash, must_change_secret)
		VALUES ($1, $2, 'Other Walk Driver', $3, 'driver', 'x', false) RETURNING id`,
		&otherUser, a.id, campusA, randomMobile(t))
	e.q(t, `INSERT INTO crew (tenant_id, user_id, kind, licence_no, licence_expiry)
		VALUES ($1, $2, 'driver', 'GJ0120208888', current_date + 365) RETURNING id`, &otherCrew, a.id, otherUser)
	e.q(t, `INSERT INTO routes (tenant_id, campus_id, code, name, direction, vehicle_id, driver_crew_id, planned_start)
		VALUES ($1, $2, 'CW-02', 'CW-02', 'to_school', $3, $4, '07:00') RETURNING id`,
		&otherRoute, a.id, campusA, bus2A, otherCrew)
	now := time.Now().UTC().Truncate(time.Second)
	e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, driver_crew_id, status, started_at, started_by)
		VALUES ($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date, $3, $4, 'started', $5, 'auto') RETURNING id`,
		&otherTrip, a.id, otherRoute, bus2A, otherCrew, now.Add(-5*time.Minute))
	e.exec(t, `UPDATE trips SET status = 'started', started_at = $2, started_by = 'auto' WHERE id IN ($1, $3)`,
		ca.t1, now.Add(-5*time.Minute), cb.t1)

	api := httpx.NewSpecAPI(apiTitle, apiVersion)
	registerAPI(api)
	doc := api.OpenAPI()

	// 1. Walk every non-crew operation and assert refusal.
	allowedNonCrew := map[string]bool{
		"GET " + auth.PathAuthConfig:        true,
		"GET " + auth.PathMe:                true,
		"POST " + auth.PathLogout:           true,
		"POST " + auth.PathPushToken:        true,
		"POST " + auth.PathLogin:            true,
		"POST " + auth.PathPIN:              true,
		"POST " + auth.PathStaffApp:         true,
		"POST " + auth.PathOTP:              true,
		"POST " + auth.PathOTPVerify:        true,
		"POST " + auth.PathStudentOTPSend:   true,
		"POST " + auth.PathStudentOTPVerify: true,
		"POST " + auth.PathSetPassword:      true,
	}
	refused := map[int]bool{
		http.StatusBadRequest: true, http.StatusUnauthorized: true,
		http.StatusForbidden: true, http.StatusUnprocessableEntity: true,
	}
	nonCrewWalked := 0
	crewTripOps := 0
	samplePos := map[string]any{
		"fixes": []any{map[string]any{"at": now.Format(time.RFC3339), "lat": 23.03, "lon": 72.58, "accuracy_m": 12}},
	}
	sampleMark := map[string]any{"reason": "card_forgotten", "student_id": 1}

	for _, p := range slices.Sorted(maps.Keys(doc.Paths)) {
		item := doc.Paths[p]
		for method, op := range map[string]*huma.Operation{
			http.MethodGet: item.Get, http.MethodPost: item.Post,
			http.MethodPut: item.Put, http.MethodPatch: item.Patch, http.MethodDelete: item.Delete,
		} {
			if op == nil {
				continue
			}
			if strings.HasPrefix(p, "/api/crew/trips/{id}/") {
				crewTripOps++
				for label, foreignID := range map[string]int64{"same-school other crew": otherTrip, "other school": cb.t1} {
					path := pathParam.ReplaceAllString(p, fmt.Sprint(foreignID))
					var body any
					switch {
					case strings.HasSuffix(p, "/positions"):
						body = samplePos
					case strings.HasSuffix(p, "/inspection"):
						body = inspectionBody()
					case strings.HasSuffix(p, "/boardings"):
						body = sampleMark
					}
					c := appCall(tokA, inst, method, path, body)
					if strings.HasSuffix(p, "/boardings") {
						c = keyed(c, "walker-mark-key-"+fmt.Sprint(foreignID))
					}
					wantCode(t, fmt.Sprintf("%s %s (%s)", method, p, label), e.do(t, c),
						http.StatusNotFound, "not_found")
				}
				continue
			}
			if strings.HasPrefix(p, "/api/crew/") || allowedNonCrew[method+" "+p] {
				continue
			}
			path := pathParam.ReplaceAllString(p, fmt.Sprint(ca.t1))
			var body any
			if method != http.MethodGet && method != http.MethodDelete {
				body = map[string]any{}
			}
			r := e.do(t, appCall(tokA, inst, method, path, body))
			nonCrewWalked++
			if !refused[r.code] {
				t.Errorf("%s %s as driver_app: %d %s", method, p, r.code, r.raw)
			}
		}
	}
	if nonCrewWalked < 50 || crewTripOps < 6 {
		t.Fatalf("walker coverage too small: nonCrew=%d crewTripOps=%d", nonCrewWalked, crewTripOps)
	}
	// Positive control: Driver A succeeds on own running trip's positions endpoint.
	wantCode(t, "own trip positions", e.do(t, crewPost(tokA, inst, crewPositionsPath(ca.t1), samplePos)),
		http.StatusOK, "")
}
