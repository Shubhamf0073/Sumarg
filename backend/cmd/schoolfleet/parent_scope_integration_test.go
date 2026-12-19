//go:build integration

package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/admin/adminauth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/isolation"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/features"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/routes"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/config"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db/platformdb"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

// parentNoIDs: parent operations that take no id, with the reason their answer is still only the caller's own
// (docs/04 "Parent app"). Each also needs its own two-guardian test of what it returns.
var parentNoIDs = map[string]string{
	"parent-home": "every row is read through the caller's own active student_guardians links (ParentHomeLegs, " +
		"ParentAnnouncements); TestParentReads checks B's child is never in A's answer",
	"parent-notifications": "filtered by the caller's guardian_id; TestParentReads checks B's pushes never show for A",
	"parent-requests": "read through the caller's own active student_guardians links (ParentRequests); " +
		"TestParentWrites checks another family's and school's requests never show for A",
	"parent-settings": "updates only the caller's own guardian row (id from the session); TestParentWrites checks " +
		"B's language is untouched",
}

// parentBodies: sample bodies for parent operations whose JSON body carries ids.
var parentBodies = map[string]isolation.Body{
	"parent-absence-create": {Kinds: []isolation.Kind{isolation.Student}, Make: func(ids isolation.IDs) any {
		// three days ahead (IST): always before the cutoff, never overlapping the fixture's absence (tomorrow)
		day := time.Now().In(clock.IST).AddDate(0, 0, 3).Format(time.DateOnly)
		return map[string]any{"student_id": ids[isolation.Student], "date": day, "direction": "both"}
	}},
	"parent-request-create": {Kinds: []isolation.Kind{isolation.Student}, Make: func(ids isolation.IDs) any {
		// 'other', not the fixture's open 'contact' request
		return map[string]any{"student_id": ids[isolation.Student], "kind": "other", "details": map[string]any{"note": "walk"}}
	}},
}

// parentOwnStatus: the expected status with the caller's own ids where that isn't 2xx (e.g. live → 409 no_trip).
var parentOwnStatus = map[string]int{}

// TestParentScope walks every /parent operation registerAPI registers (CLAUDE.md invariant 3, docs/07 S2): as
// guardian A, each id swapped for guardian B's (same school) or guardian C's (other school) must be a 404.
func TestParentScope(t *testing.T) {
	appURL, platURL := os.Getenv("TEST_APP_URL"), os.Getenv("TEST_PLATFORM_URL")
	if appURL == "" || platURL == "" {
		t.Skip("TEST_APP_URL / TEST_PLATFORM_URL not set")
	}
	ctx := t.Context()
	plat, err := platformdb.Open(ctx, config.Secret(platURL), db.Options{Name: "test-parent-scope", MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(plat.Close)

	var a, b, c isolation.Principal
	err = platformdb.InPlatform(ctx, plat, func(tx pgx.Tx) error {
		suffix := rand.Text()[:10] // committed seed: unique per run, never colliding with an earlier one
		t1, campus1, bus1, err := seedSchool(ctx, tx, "scope-a-"+strings.ToLower(suffix))
		if err != nil {
			return err
		}
		t2, campus2, bus2, err := seedSchool(ctx, tx, "scope-b-"+strings.ToLower(suffix))
		if err != nil {
			return err
		}
		if a, err = seedFamily(ctx, tx, "A", t1, campus1, bus1, 1); err != nil {
			return err
		}
		if b, err = seedFamily(ctx, tx, "B (same school)", t1, campus1, bus1, 2); err != nil {
			return err
		}
		if c, err = seedFamily(ctx, tx, "C (other school)", t2, campus2, bus2, 1); err != nil {
			return err
		}
		// live location and photos on for both schools, so the walk reaches the scope checks behind the switches
		// (the switches themselves: TestParentFeatureSwitches)
		_, err = tx.Exec(ctx, `INSERT INTO tenant_settings (tenant_id, live_location, photo_on_tap)
			VALUES ($1, true, true), ($2, true, true)`, t1, t2)
		return err
	})
	if err != nil {
		t.Fatalf("seed: %v", err)
	}

	// Each guardian signs in for real, through the OTP endpoints (the code read back from the outbox as the worker
	// would), and the walk goes through main's router: mountAPI on the sf_app pool, so the session resolver, RLS and the request
	// transaction are the production ones.
	app, err := db.OpenApp(ctx, config.Secret(appURL), db.Options{Name: "test-parent-scope-app", MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	keys := testOTPKeys(t)
	r := chi.NewRouter()
	mountAPI(r, auth.Deps{DB: db.Bind(app), OTP: keys}, adminauth.Deps{}, routes.Deps{}, nil, "",
		features.Switches{LiveLocation: true, BoardingPhotos: true})
	inPlat := func(ctx context.Context, fn func(pgx.Tx) error) error { return platformdb.InPlatform(ctx, plat, fn) }
	headers := map[int64]http.Header{}
	for _, p := range []isolation.Principal{a, b, c} {
		install := "walker-" + strings.ToLower(rand.Text())
		tok, err := otpSignIn(ctx, r, keys, inPlat, p.Tenant, p.Guardian, install)
		if err != nil {
			t.Fatalf("sign-in for %s: %v", p.Name, err)
		}
		headers[p.Guardian] = http.Header{"Authorization": {"Bearer " + tok}, auth.InstallHeader: {install}}
	}
	w := isolation.Walk{
		API: httpx.NewSpecAPI(apiTitle, apiVersion), Handler: r, Me: a, Others: []isolation.Principal{b, c},
		NoIDs: parentNoIDs, Bodies: parentBodies, OwnStatus: parentOwnStatus,
		Auth: func(p isolation.Principal) http.Header { return headers[p.Guardian].Clone() },
	}
	registerAPI(w.API)

	// The sign-in itself works: A is A, in A's school. Without this, a broken Auth would turn every walk into
	// 401s, which the own-id positive control catches only once a parent route exists.
	for _, p := range []isolation.Principal{a, c} {
		req := httptest.NewRequestWithContext(ctx, http.MethodGet, auth.PathMe, nil)
		req.Header = w.Auth(p)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		var me struct {
			Client   string `json:"client"`
			Guardian struct {
				ID int64 `json:"id"`
			} `json:"guardian"`
			School struct {
				ID int64 `json:"id"`
			} `json:"school"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &me)
		if rec.Code != http.StatusOK || me.Client != "parent_app" || me.Guardian.ID != p.Guardian || me.School.ID != p.Tenant {
			t.Fatalf("%s: GET /api/me = %d %s", p.Name, rec.Code, rec.Body.String())
		}
	}

	if ops, _ := w.Operations(); len(ops) == 0 {
		t.Log("no /parent operations registered yet; fixture seeded, nothing to walk")
	}
	if problems := w.Check(ctx); len(problems) > 0 {
		t.Fatalf("parent scope:\n%s", strings.Join(problems, "\n"))
	}
}

// TestParentFeatureSwitches: the parent live and photo endpoints follow the product switches (M8R.11a) — a feature
// is readable only when the server config and the school's own setting are both on; otherwise the caller's own ids
// answer the same 404 as another family's. School A has both settings on, school C has none (off).
func TestParentFeatureSwitches(t *testing.T) {
	appURL, platURL := os.Getenv("TEST_APP_URL"), os.Getenv("TEST_PLATFORM_URL")
	if appURL == "" || platURL == "" {
		t.Skip("TEST_APP_URL / TEST_PLATFORM_URL not set")
	}
	ctx := t.Context()
	plat, err := platformdb.Open(ctx, config.Secret(platURL), db.Options{Name: "test-parent-switches", MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(plat.Close)
	var a, c, d isolation.Principal
	err = platformdb.InPlatform(ctx, plat, func(tx pgx.Tx) error {
		suffix := strings.ToLower(rand.Text()[:10])
		t3, campus3, bus3, err := seedSchool(ctx, tx, "sw-d-"+suffix)
		if err != nil {
			return err
		}
		if d, err = seedFamily(ctx, tx, "D", t3, campus3, bus3, 1); err != nil {
			return err
		}
		// school D: live location on, photos off — each setting is read on its own
		if _, err = tx.Exec(ctx, `INSERT INTO tenant_settings (tenant_id, live_location, photo_on_tap)
			VALUES ($1, true, false)`, t3); err != nil {
			return err
		}
		t1, campus1, bus1, err := seedSchool(ctx, tx, "sw-a-"+suffix)
		if err != nil {
			return err
		}
		t2, campus2, bus2, err := seedSchool(ctx, tx, "sw-c-"+suffix)
		if err != nil {
			return err
		}
		if a, err = seedFamily(ctx, tx, "A", t1, campus1, bus1, 1); err != nil {
			return err
		}
		if c, err = seedFamily(ctx, tx, "C", t2, campus2, bus2, 1); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO tenant_settings (tenant_id, live_location, photo_on_tap) VALUES ($1, true, true)`, t1)
		return err
	})
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	app, err := db.OpenApp(ctx, config.Secret(appURL), db.Options{Name: "test-parent-switches-app", MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	keys := testOTPKeys(t)
	router := func(sw features.Switches) http.Handler {
		r := chi.NewRouter()
		mountAPI(r, auth.Deps{DB: db.Bind(app), OTP: keys}, adminauth.Deps{}, routes.Deps{}, nil, "", sw)
		return r
	}
	inPlat := func(ctx context.Context, fn func(pgx.Tx) error) error { return platformdb.InPlatform(ctx, plat, fn) }
	headers := map[int64]http.Header{}
	for _, p := range []isolation.Principal{a, c, d} {
		install := "switches-" + strings.ToLower(rand.Text())
		tok, err := otpSignIn(ctx, router(features.Switches{}), keys, inPlat, p.Tenant, p.Guardian, install)
		if err != nil {
			t.Fatalf("sign-in for %s: %v", p.Name, err)
		}
		headers[p.Guardian] = http.Header{"Authorization": {"Bearer " + tok}, auth.InstallHeader: {install}}
	}
	live := func(p isolation.Principal) string { return fmt.Sprintf("/api/parent/live/%d", p.IDs[isolation.Route]) }
	photo := func(p isolation.Principal) string {
		return fmt.Sprintf("/api/parent/boardings/%d/photo", p.IDs[isolation.Boarding])
	}
	both := features.Switches{LiveLocation: true, BoardingPhotos: true}
	for _, tc := range []struct {
		name string
		sw   features.Switches
		who  isolation.Principal
		path string
		want int
	}{
		{"config off: A's live", features.Switches{}, a, live(a), http.StatusNotFound},
		{"config off: A's photo", features.Switches{}, a, photo(a), http.StatusNotFound},
		{"config on: A's live", both, a, live(a), http.StatusOK},
		{"config on: A's photo", both, a, photo(a), http.StatusOK},
		{"config on, school C off: C's live", both, c, live(c), http.StatusNotFound},
		{"config on, school C off: C's photo", both, c, photo(c), http.StatusNotFound},
		{"only live on: A's live", features.Switches{LiveLocation: true}, a, live(a), http.StatusOK},
		{"only live on: A's photo", features.Switches{LiveLocation: true}, a, photo(a), http.StatusNotFound},
		{"only photos on: A's live", features.Switches{BoardingPhotos: true}, a, live(a), http.StatusNotFound},
		{"only photos on: A's photo", features.Switches{BoardingPhotos: true}, a, photo(a), http.StatusOK},
		{"SOS on alone: A's live", features.Switches{SOS: true}, a, live(a), http.StatusNotFound},
		{"config on, school D live only: D's live", both, d, live(d), http.StatusOK},
		{"config on, school D live only: D's photo", both, d, photo(d), http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequestWithContext(ctx, http.MethodGet, tc.path, nil)
			req.Header = headers[tc.who.Guardian].Clone()
			rec := httptest.NewRecorder()
			router(tc.sw).ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("GET %s = %d %s, want %d", tc.path, rec.Code, rec.Body.String(), tc.want)
			}
			if tc.want == http.StatusNotFound && !strings.Contains(rec.Body.String(), `"not_found"`) {
				t.Fatalf("GET %s: want the not_found body of a foreign id, got %s", tc.path, rec.Body.String())
			}
		})
	}
	// signed out: 401 comes before the switch's 404
	for _, path := range []string{live(a), photo(a)} {
		req := httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		router(features.Switches{}).ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("signed out GET %s = %d %s, want 401", path, rec.Code, rec.Body.String())
		}
	}
}

func seedSchool(ctx context.Context, tx pgx.Tx, code string) (tenant, campus, vehicle int64, err error) {
	if err = tx.QueryRow(ctx, `INSERT INTO tenants (code, legal_name, display_name, short_name, state_code,
		contact_name, contact_mobile) VALUES ($1, $1, $1, 'T', '24', 'Owner', '9800000000') RETURNING id`,
		code).Scan(&tenant); err != nil {
		return 0, 0, 0, fmt.Errorf("tenant: %w", err)
	}
	if err = tx.QueryRow(ctx, `INSERT INTO campuses (tenant_id, code, name, lat, lon)
		VALUES ($1, 'MAIN', 'Main', 23.03, 72.58) RETURNING id`, tenant).Scan(&campus); err != nil {
		return 0, 0, 0, fmt.Errorf("campus: %w", err)
	}
	if err = tx.QueryRow(ctx, `INSERT INTO vehicles (tenant_id, campus_id, reg_no, label, seats)
		VALUES ($1, $2, 'GJ01AB1234', 'Bus 1', 40) RETURNING id`, tenant, campus).Scan(&vehicle); err != nil {
		return 0, 0, 0, fmt.Errorf("vehicle: %w", err)
	}
	return tenant, campus, vehicle, nil
}

// seedFamily: one guardian with one child on its own route, a started trip today, a boarding, an absence and a
// request and an announcement for its route — one id of every parent-facing kind. n keeps codes unique inside the school.
func seedFamily(ctx context.Context, tx pgx.Tx, name string, tenant, campus, vehicle int64, n int) (isolation.Principal, error) {
	p := isolation.Principal{Name: name, Tenant: tenant, IDs: isolation.IDs{}}
	var route, student, trip, boarding, absence, request, announcement int64
	steps := []struct {
		what string
		dst  *int64
		sql  string
		args []any
	}{
		// each family's own bus: a bus runs one trip at a time (trips_one_running)
		{"bus", &vehicle, `INSERT INTO vehicles (tenant_id, campus_id, reg_no, label, seats)
			VALUES ($1, $2, $3, $4, 40) RETURNING id`,
			[]any{tenant, campus, fmt.Sprintf("GJ01FM%04d", n), fmt.Sprintf("Family bus %d", n)}},
		{"route", &route, `INSERT INTO routes (tenant_id, campus_id, code, name, direction, vehicle_id, planned_start)
			VALUES ($1, $2, $3, 'Route', 'to_school', $4, '07:00') RETURNING id`,
			[]any{tenant, campus, fmt.Sprintf("R-%02d", n), &vehicle}},
		{"student", &student, `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, to_route_id)
			VALUES ($1, $2, $3, 'Child', 'Grade 3', $4) RETURNING id`,
			[]any{tenant, campus, fmt.Sprintf("A-%03d", n), &route}},
		{"guardian", &p.Guardian, `INSERT INTO guardians (tenant_id, name, mobile) VALUES ($1, 'Parent', $2) RETURNING id`,
			[]any{tenant, fmt.Sprintf("98000001%02d", n)}},
		{"trip", &trip, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, status, started_at, started_by)
			VALUES ($1, $2, current_date, $3, 'started', now(), 'unit') RETURNING id`,
			[]any{tenant, &route, &vehicle}},
		{"boarding", &boarding, `INSERT INTO boardings (tenant_id, trip_id, student_id, kind, method, at, source_key)
			VALUES ($1, $2, $3, 'board', 'rfid', now(), $4) RETURNING id`,
			[]any{tenant, &trip, &student, fmt.Sprintf("SB-00000%d:%d", n, n)}},
		{"absence", &absence, `INSERT INTO absences (tenant_id, student_id, on_date, direction, guardian_id)
			VALUES ($1, $2, current_date + 1, 'both', $3) RETURNING id`,
			[]any{tenant, &student, &p.Guardian}},
		{"request", &request, `INSERT INTO requests (tenant_id, student_id, guardian_id, kind, details)
			VALUES ($1, $2, $3, 'contact', '{}') RETURNING id`,
			[]any{tenant, &student, &p.Guardian}},
		// a notice for this family's route only (created by a staff user of the school)
		{"announcement", &announcement, `WITH u AS (
				INSERT INTO users (tenant_id, name, mobile, role, password_hash)
				VALUES ($1, 'Staff', $3, 'admin', 'x') RETURNING id)
			INSERT INTO announcements (tenant_id, route_id, title, body, created_by)
			SELECT $1, $2, 'Notice', 'b', id FROM u RETURNING id`,
			[]any{tenant, &route, fmt.Sprintf("97000001%02d", n)}},
	}
	for _, s := range steps {
		args := make([]any, len(s.args))
		for i, a := range s.args { // ids from earlier steps are passed by pointer; read them now
			if ptr, ok := a.(*int64); ok {
				a = *ptr
			}
			args[i] = a
		}
		if err := tx.QueryRow(ctx, s.sql, args...).Scan(s.dst); err != nil {
			return p, fmt.Errorf("%s %s: %w", name, s.what, err)
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO student_guardians (tenant_id, student_id, guardian_id, relation, is_primary)
		VALUES ($1, $2, $3, 'mother', true)`, tenant, student, p.Guardian); err != nil {
		return p, fmt.Errorf("%s student_guardians: %w", name, err)
	}
	// a kept tap photo on the boarding (GET /parent/boardings/{id}/photo)
	if _, err := tx.Exec(ctx, `WITH f AS (
			INSERT INTO files (tenant_id, kind, storage_key, content_type, bytes, sha256, expires_at)
			VALUES ($1, 'boarding_photo', format('%s/boarding_photo/scope/%s.jpg', $1::bigint, $2::bigint), 'image/jpeg', 1,
			        '\x00', now() + interval '30 days') RETURNING id)
		UPDATE boardings SET photo_file_id = (SELECT id FROM f) WHERE id = $2`, tenant, boarding); err != nil {
		return p, fmt.Errorf("%s photo: %w", name, err)
	}
	p.IDs = isolation.IDs{
		isolation.Route: route, isolation.Student: student, isolation.Trip: trip,
		isolation.Boarding: boarding, isolation.Absence: absence, isolation.Request: request,
		isolation.Announcement: announcement,
	}
	return p, nil
}
