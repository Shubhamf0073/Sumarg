//go:build integration

package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/admin/adminauth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/admin/schools"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/parent/family"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/features"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/live"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/otp"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/student"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/routes"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/config"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db/platformdb"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

const stagingDemoPassword = "staging-demo-password-42"

// stagingZero2FAFixture holds two seeded is_demo=true schools (K-12 School A + University B),
// platform/app pools, and a tracked tenant ID list so the dynamic non-demo fence queries real
// Postgres rows without being poisoned by sibling tests in sf_test.
type stagingZero2FAFixture struct {
	appDB      db.Tenants
	keys       otp.Keys
	clock      *clock.Fake
	inPlat     func(context.Context, func(pgx.Tx) error) error
	inPlatRead func(context.Context, func(pgx.Tx) error) error

	mu         sync.RWMutex
	trackedIDs []int64

	// School A (K-12, student_login_enabled = false)
	tA         int64
	codeA      string
	campusA    int64
	routeA     int64
	tripA      int64
	studentA   int64
	guardianA  int64
	disabledGA int64
	mobileGA   string
	mobileDisA string

	// University B (UGC, student_login_enabled = true)
	tB          int64
	codeB       string
	campusB     int64
	routeB1     int64
	routeB2     int64
	tripB1      int64
	tripB2      int64
	studentB1   int64
	studentB2   int64
	guardianB   int64
	mobileStuB1 string
	mobileStuB2 string
	mobileGB    string
}

func newStagingZero2FAFixture(t *testing.T) *stagingZero2FAFixture {
	t.Helper()
	appURL, platURL := os.Getenv("TEST_APP_URL"), os.Getenv("TEST_PLATFORM_URL")
	if appURL == "" || platURL == "" {
		t.Skip("TEST_APP_URL / TEST_PLATFORM_URL not set")
	}
	ctx := t.Context()
	plat, err := platformdb.Open(ctx, config.Secret(platURL), db.Options{Name: "test-staging-z2fa-plat", MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(plat.Close)
	app, err := db.OpenApp(ctx, config.Secret(appURL), db.Options{Name: "test-staging-z2fa-app", MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)

	suffix := strings.ToLower(rand.Text()[:8])
	f := &stagingZero2FAFixture{
		appDB:  db.Bind(app),
		keys:   testOTPKeys(t),
		clock:  clock.NewFake(time.Date(2026, 12, 30, 8, 0, 0, 0, time.UTC)),
		inPlat: func(ctx context.Context, fn func(pgx.Tx) error) error { return platformdb.InPlatform(ctx, plat, fn) },
		inPlatRead: func(ctx context.Context, fn func(pgx.Tx) error) error {
			return platformdb.InPlatformReadOnly(ctx, plat, fn)
		},
		codeA:       "demo-a-" + suffix,
		codeB:       "demo-uni-b-" + suffix,
		mobileGA:    "9861000101",
		mobileDisA:  "9861000102",
		mobileStuB1: "9862000201",
		mobileStuB2: "9862000202",
		mobileGB:    "9862000203",
	}

	err = f.inPlat(ctx, func(tx pgx.Tx) error {
		// School A: K-12 demo tenant (student_login_enabled = false).
		if err := tx.QueryRow(ctx, `INSERT INTO tenants (code, legal_name, display_name, short_name, state_code,
			contact_name, contact_mobile, institution_kind, is_demo)
			VALUES ($1, 'Demo School A Trust', 'Demo School A', 'Demo A', '24', 'Principal A', '9800000011', 'school', true)
			RETURNING id`, f.codeA).Scan(&f.tA); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO tenant_settings (tenant_id, student_login_enabled, student_self_absence, live_location)
			VALUES ($1, false, false, true)`, f.tA); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO campuses (tenant_id, code, name, lat, lon)
			VALUES ($1, 'MAIN', 'Main A', 23.03, 72.58) RETURNING id`, f.tA).Scan(&f.campusA); err != nil {
			return err
		}
		var busA, stopA int64
		if err := tx.QueryRow(ctx, `INSERT INTO vehicles (tenant_id, campus_id, reg_no, label, seats)
			VALUES ($1, $2, 'GJ01DA0001', 'Demo Bus A1', 40) RETURNING id`, f.tA, f.campusA).Scan(&busA); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO routes (tenant_id, campus_id, code, name, direction, vehicle_id, planned_start)
			VALUES ($1, $2, 'RA-1', 'Route A1', 'to_school', $3, '07:00') RETURNING id`, f.tA, f.campusA, busA).Scan(&f.routeA); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO stops (tenant_id, route_id, seq, name, lat, lon, planned_offset_s)
			VALUES ($1, $2, 1, 'Stop A1', 23.031, 72.581, 300) RETURNING id`, f.tA, f.routeA).Scan(&stopA); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, to_route_id, to_stop_id, mobile, app_access, language)
			VALUES ($1, $2, 'A-101', 'Kavya Patel', 'Grade 6', $3, $4, '9861000199', true, 'en') RETURNING id`,
			f.tA, f.campusA, f.routeA, stopA).Scan(&f.studentA); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO guardians (tenant_id, name, mobile, app_enabled)
			VALUES ($1, 'Guardian A', $2, true) RETURNING id`, f.tA, f.mobileGA).Scan(&f.guardianA); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO guardians (tenant_id, name, mobile, app_enabled)
			VALUES ($1, 'Disabled Guardian A', $2, false) RETURNING id`, f.tA, f.mobileDisA).Scan(&f.disabledGA); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO student_guardians (tenant_id, student_id, guardian_id, relation, is_primary)
			VALUES ($1, $2, $3, 'mother', true), ($1, $2, $4, 'father', false)`,
			f.tA, f.studentA, f.guardianA, f.disabledGA); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, status, started_at, started_by)
			VALUES ($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date, $3, 'started', now(), 'auto') RETURNING id`,
			f.tA, f.routeA, busA).Scan(&f.tripA); err != nil {
			return err
		}

		// University B: UGC university demo tenant (student_login_enabled = true).
		if err := tx.QueryRow(ctx, `INSERT INTO tenants (code, legal_name, display_name, short_name, state_code,
			contact_name, contact_mobile, institution_kind, board, is_demo)
			VALUES ($1, 'Demo University B Trust', 'Demo Uni B', 'Uni B', '24', 'Registrar B', '9800000022', 'university', 'UGC', true)
			RETURNING id`, f.codeB).Scan(&f.tB); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO tenant_settings (tenant_id, student_login_enabled, student_self_absence, live_location)
			VALUES ($1, true, true, true)`, f.tB); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO campuses (tenant_id, code, name, lat, lon)
			VALUES ($1, 'ENG', 'Engineering', 23.04, 72.59) RETURNING id`, f.tB).Scan(&f.campusB); err != nil {
			return err
		}
		var busB1, busB2, stopB1 int64
		if err := tx.QueryRow(ctx, `INSERT INTO vehicles (tenant_id, campus_id, reg_no, label, seats)
			VALUES ($1, $2, 'GJ01UB0001', 'Uni Shuttle 1', 40) RETURNING id`, f.tB, f.campusB).Scan(&busB1); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO vehicles (tenant_id, campus_id, reg_no, label, seats)
			VALUES ($1, $2, 'GJ01UB0002', 'Uni Shuttle 2', 40) RETURNING id`, f.tB, f.campusB).Scan(&busB2); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO routes (tenant_id, campus_id, code, name, direction, vehicle_id, planned_start)
			VALUES ($1, $2, 'UB-1', 'North Loop', 'to_school', $3, '07:30') RETURNING id`, f.tB, f.campusB, busB1).Scan(&f.routeB1); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO routes (tenant_id, campus_id, code, name, direction, vehicle_id, planned_start)
			VALUES ($1, $2, 'UB-2', 'South Loop', 'to_school', $3, '07:30') RETURNING id`, f.tB, f.campusB, busB2).Scan(&f.routeB2); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO stops (tenant_id, route_id, seq, name, lat, lon, planned_offset_s)
			VALUES ($1, $2, 1, 'Hostel Gate', 23.041, 72.591, 300) RETURNING id`, f.tB, f.routeB1).Scan(&stopB1); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, section, to_route_id, to_stop_id, mobile, app_access, language)
			VALUES ($1, $2, 'UB-101', 'Diya Shah', 'BTech Y2', 'A', $3, $4, $5, true, 'gu') RETURNING id`,
			f.tB, f.campusB, f.routeB1, stopB1, f.mobileStuB1).Scan(&f.studentB1); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, to_route_id, mobile, app_access, language)
			VALUES ($1, $2, 'UB-102', 'Rohan Mehta', 'BTech Y2', $3, $4, true, 'hi') RETURNING id`,
			f.tB, f.campusB, f.routeB2, f.mobileStuB2).Scan(&f.studentB2); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO guardians (tenant_id, name, mobile, app_enabled)
			VALUES ($1, 'Guardian B', $2, true) RETURNING id`, f.tB, f.mobileGB).Scan(&f.guardianB); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO student_guardians (tenant_id, student_id, guardian_id, relation, is_primary)
			VALUES ($1, $2, $3, 'mother', true)`, f.tB, f.studentB1, f.guardianB); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, status, started_at, started_by)
			VALUES ($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date, $3, 'started', now(), 'auto') RETURNING id`,
			f.tB, f.routeB1, busB1).Scan(&f.tripB1); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, status, started_at, started_by)
			VALUES ($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date, $3, 'started', now(), 'auto') RETURNING id`,
			f.tB, f.routeB2, busB2).Scan(&f.tripB2); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatalf("seed staging zero-2FA fixture: %v", err)
	}
	f.trackTenant(f.tA, f.tB)
	return f
}

func (f *stagingZero2FAFixture) trackTenant(ids ...int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.trackedIDs = append(f.trackedIDs, ids...)
}

func (f *stagingZero2FAFixture) hasNonDemoTenant(ctx context.Context) (bool, error) {
	f.mu.RLock()
	ids := append([]int64(nil), f.trackedIDs...)
	f.mu.RUnlock()
	var exists bool
	err := f.inPlatRead(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx,
			`SELECT EXISTS (SELECT 1 FROM tenants WHERE id = ANY($1) AND NOT is_demo)::boolean`,
			ids).Scan(&exists)
	})
	return exists, err
}

func (f *stagingZero2FAFixture) buildEnv(t *testing.T, appEnv string, disable2FA bool) (*authEnv, error) {
	t.Helper()
	device, err := auth.NewDeviceKeys(strings.Repeat("cd", 32), f.clock)
	if err != nil {
		return nil, err
	}
	deps := auth.Deps{
		DB:      f.appDB,
		Origins: []string{testOrigin},
		OTP:     f.keys,
		Device:  device,
		Limits:  auth.NewLimits(f.clock),
	}
	if err := auth.ConfigureStagingZero2FA(t.Context(), &deps, auth.StagingConfig{
		AppEnv:           appEnv,
		Enabled:          disable2FA,
		HasNonDemoTenant: f.hasNonDemoTenant,
	}); err != nil {
		return nil, err
	}
	admin, err := adminauth.NewDeps(f.inPlat, f.inPlatRead, testRPID, []string{testOrigin}, 12, nil, f.clock,
		adminauth.StagingConfig{
			AppEnv:           appEnv,
			Enabled:          disable2FA,
			DemoPassword:     config.Secret(stagingDemoPassword),
			HasNonDemoTenant: f.hasNonDemoTenant,
			Clock:            f.clock,
		})
	if err != nil {
		return nil, err
	}
	r := chi.NewRouter()
	r.Use(httpx.Middleware(slog.New(slog.DiscardHandler))...)
	lm := live.NewMap()
	mountAPI(r, deps, admin, routes.Deps{Router: &fakeRouter{}, BrowserKey: testMapsKey}, lm, t.TempDir(),
		features.Switches{LiveLocation: true, BoardingPhotos: true})
	env := &authEnv{
		h:     r,
		clock: f.clock,
		keys:  f.keys,
		plat:  f.inPlat,
		live:  lm,
		appDB: f.appDB,
		exec:  func(t *testing.T, sql string, args ...any) { t.Helper(); f.execPlat(t, sql, args...) },
		q:     func(t *testing.T, sql string, dst any, args ...any) { t.Helper(); f.queryPlat(t, sql, dst, args...) },
	}
	return env, nil
}

func (f *stagingZero2FAFixture) execPlat(t *testing.T, sql string, args ...any) {
	t.Helper()
	if err := f.inPlat(t.Context(), func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Context(), sql, args...)
		return err
	}); err != nil {
		t.Fatalf("exec %q: %v", sql, err)
	}
}

func (f *stagingZero2FAFixture) queryPlat(t *testing.T, sql string, dst any, args ...any) {
	t.Helper()
	if err := f.inPlatRead(t.Context(), func(tx pgx.Tx) error {
		return tx.QueryRow(t.Context(), sql, args...).Scan(dst)
	}); err != nil {
		t.Fatalf("query %q: %v", sql, err)
	}
}

func (f *stagingZero2FAFixture) seedPlatformAdmin(t *testing.T, active bool) (int64, string) {
	t.Helper()
	email := "staging-adm-" + strings.ToLower(rand.Text()[:8]) + "@previa.test"
	var id int64
	if err := f.inPlat(t.Context(), func(tx pgx.Tx) error {
		return tx.QueryRow(t.Context(), `INSERT INTO platform_users (name, email, role, is_active)
			VALUES ('Staging Ops', $1, $2, $3) RETURNING id`, email, adminauth.RoleSuperadmin, active).Scan(&id)
	}); err != nil {
		t.Fatalf("seedPlatformAdmin: %v", err)
	}
	return id, email
}

func assertStagingConfig(t *testing.T, e *authEnv, want bool) {
	t.Helper()
	r := e.do(t, call{method: http.MethodGet, path: auth.PathAuthConfig})
	if r.code != http.StatusOK || r.body["staging_disable_2fa"] != want {
		t.Fatalf("GET %s = %d %s, want staging_disable_2fa=%v", auth.PathAuthConfig, r.code, r.raw, want)
	}
}

// 1. Startup / Constructor & Dynamic Non-Demo Fence.
func TestStagingZero2FAStartupAndDynamicFence(t *testing.T) {
	f := newStagingZero2FAFixture(t)
	_, adminEmail := f.seedPlatformAdmin(t, true)

	// Disabled flag -> staging_disable_2fa = false.
	envOff, err := f.buildEnv(t, "staging", false)
	if err != nil {
		t.Fatalf("buildEnv disabled: %v", err)
	}
	assertStagingConfig(t, envOff, false)

	// Refused outside APP_ENV=staging.
	if _, err := f.buildEnv(t, "production", true); err == nil {
		t.Fatal("expected constructor refusal when APP_ENV=production and STAGING_DISABLE_2FA=true")
	}

	// Enabled on APP_ENV=staging with only is_demo=true schools -> staging_disable_2fa = true.
	envOn, err := f.buildEnv(t, "staging", true)
	if err != nil {
		t.Fatalf("buildEnv enabled: %v", err)
	}
	assertStagingConfig(t, envOn, true)

	// Mint a passwordless /admin session while zero-2FA is active and confirm passkey_id IS NULL.
	loginResp := envOn.do(t, call{
		method:  http.MethodPost,
		path:    adminauth.PathStagingLogin,
		headers: originHdr(),
		body:    map[string]string{"email": adminEmail, "password": stagingDemoPassword},
	})
	adm := signedIn(t, loginResp)
	if me := envOn.adminMe(t, adm); me.code != http.StatusOK {
		t.Fatalf("admin me before non-demo tenant: %d %s", me.code, me.raw)
	}
	var nullPasskey int
	envOn.q(t, `SELECT count(*) FROM platform_sessions WHERE platform_user_id = (SELECT id FROM platform_users WHERE email = $1)
		AND passkey_id IS NULL AND revoked_at IS NULL`, &nullPasskey, adminEmail)
	if nullPasskey != 1 {
		t.Fatalf("passwordless admin sessions = %d, want 1", nullPasskey)
	}

	// Introduce a non-demo tenant (is_demo = false) at runtime -> every fence must trip immediately.
	var nonDemoID int64
	if err := f.inPlat(t.Context(), func(tx pgx.Tx) error {
		return tx.QueryRow(t.Context(), `INSERT INTO tenants (code, legal_name, display_name, short_name, state_code, contact_name, contact_mobile, is_demo)
			VALUES ($1, 'Real School', 'Real School', 'Real', '24', 'Owner', '9800000099', false) RETURNING id`,
			"real-"+strings.ToLower(rand.Text()[:8])).Scan(&nonDemoID)
	}); err != nil {
		t.Fatalf("insert non-demo tenant: %v", err)
	}
	f.trackTenant(nonDemoID)

	// Constructor setup refuses once a non-demo tenant exists.
	if _, err := f.buildEnv(t, "staging", true); err == nil {
		t.Fatal("expected constructor refusal when a non-demo tenant exists")
	}
	var authDeps auth.Deps
	if err := auth.ConfigureStagingZero2FA(t.Context(), &authDeps, auth.StagingConfig{
		AppEnv: "staging", Enabled: true, HasNonDemoTenant: f.hasNonDemoTenant,
	}); err == nil {
		t.Fatal("expected auth.ConfigureStagingZero2FA to refuse when a non-demo tenant exists")
	}
	// Default HasNonDemoTenant (nil -> platformq.HasNonDemoTenant) also refuses with real DB non-demo row.
	if _, err := adminauth.NewDeps(f.inPlat, nil, testRPID, []string{testOrigin}, 12, nil, f.clock, adminauth.StagingConfig{
		AppEnv: "staging", Enabled: true, DemoPassword: config.Secret(stagingDemoPassword), Clock: f.clock,
	}); err == nil {
		t.Fatal("expected adminauth.NewDeps (platformq.HasNonDemoTenant) to refuse when a non-demo tenant exists")
	}

	// Runtime fences on the already-running router flip closed immediately.
	assertStagingConfig(t, envOn, false)

	if r := envOn.do(t, call{
		method:  http.MethodPost,
		path:    adminauth.PathStagingLogin,
		headers: originHdr(),
		body:    map[string]string{"email": adminEmail, "password": stagingDemoPassword},
	}); r.code != http.StatusNotFound {
		t.Fatalf("POST %s after non-demo tenant: %d %s, want 404", adminauth.PathStagingLogin, r.code, r.raw)
	}

	if me := envOn.adminMe(t, adm); me.code != http.StatusUnauthorized {
		t.Fatalf("previously minted passwordless /admin session after non-demo tenant: %d %s, want 401", me.code, me.raw)
	}

	// Parent and student 1-step endpoints refuse direct session minting and fall back to OTP challenges.
	parentFallback := envOn.do(t, call{
		method: http.MethodPost,
		path:   auth.PathOTP,
		body:   map[string]string{"school_code": f.codeA, "mobile": f.mobileGA, "install_id": installOne},
	})
	if parentFallback.code != http.StatusAccepted || parentFallback.raw != "" {
		t.Fatalf("parent otp after non-demo tenant: %d %q, want 202 empty body", parentFallback.code, parentFallback.raw)
	}
	studentFallback := envOn.do(t, call{
		method: http.MethodPost,
		path:   auth.PathStudentOTPSend,
		body:   map[string]string{"school_code": f.codeB, "mobile": f.mobileStuB1, "install_id": installOne},
	})
	if studentFallback.code != http.StatusOK || studentFallback.raw != "" {
		t.Fatalf("student otp after non-demo tenant: %d %q, want 200 empty body", studentFallback.code, studentFallback.raw)
	}
}

// 2. Previa /admin Direct Staging Login (POST /api/admin/auth/staging-login).
func TestStagingAdminDirectLogin(t *testing.T) {
	f := newStagingZero2FAFixture(t)
	activeID, activeEmail := f.seedPlatformAdmin(t, true)
	inactiveID, inactiveEmail := f.seedPlatformAdmin(t, false)

	envOff, err := f.buildEnv(t, "staging", false)
	if err != nil {
		t.Fatal(err)
	}
	if r := envOff.do(t, call{
		method:  http.MethodPost,
		path:    adminauth.PathStagingLogin,
		headers: originHdr(),
		body:    map[string]string{"email": activeEmail, "password": stagingDemoPassword},
	}); r.code != http.StatusNotFound {
		t.Fatalf("staging-login when disabled: %d %s, want 404", r.code, r.raw)
	}

	env, err := f.buildEnv(t, "staging", true)
	if err != nil {
		t.Fatal(err)
	}
	var baselineAuditID int64
	env.q(t, `SELECT coalesce(max(id), 0) FROM platform_audit_log`, &baselineAuditID)

	// Missing / bad Origin -> 403.
	for name, hdr := range map[string]map[string]string{
		"missing origin": nil,
		"bad origin":     {"Origin": "https://evil.example.com"},
	} {
		r := env.do(t, call{
			method:  http.MethodPost,
			path:    adminauth.PathStagingLogin,
			headers: hdr,
			body:    map[string]string{"email": activeEmail, "password": stagingDemoPassword},
		})
		if r.code != http.StatusForbidden {
			t.Fatalf("%s: %d %s, want 403", name, r.code, r.raw)
		}
	}

	// Wrong password, unknown email, inactive user -> 401 + admin.staging_login_failed, zero password leak.
	badPassword := "wrong-secret-leak-check-999"
	for name, tc := range map[string]struct {
		email, pass string
		remote      string
	}{
		"wrong password": {activeEmail, badPassword, "198.51.100.11"},
		"unknown email":  {"nobody-" + strings.ToLower(rand.Text()[:6]) + "@previa.test", stagingDemoPassword, "198.51.100.12"},
		"inactive user":  {inactiveEmail, stagingDemoPassword, "198.51.100.13"},
	} {
		r := env.do(t, call{
			method:  http.MethodPost,
			path:    adminauth.PathStagingLogin,
			headers: originHdr(),
			remote:  tc.remote,
			body:    map[string]string{"email": tc.email, "password": tc.pass},
		})
		if r.code != http.StatusUnauthorized {
			t.Fatalf("%s: %d %s, want 401", name, r.code, r.raw)
		}
	}

	var failedCount, leakedCount int
	env.q(t, `SELECT count(*) FROM platform_audit_log WHERE id > $1 AND action = 'admin.staging_login_failed'`,
		&failedCount, baselineAuditID)
	if failedCount != 3 {
		t.Fatalf("admin.staging_login_failed rows = %d, want 3", failedCount)
	}
	env.q(t, `SELECT count(*) FROM platform_audit_log WHERE id > $1 AND (
		summary ILIKE '%'||$2||'%' OR actor_name ILIKE '%'||$2||'%' OR
		summary ILIKE '%'||$3||'%' OR actor_name ILIKE '%'||$3||'%')`,
		&leakedCount, baselineAuditID, badPassword, stagingDemoPassword)
	if leakedCount != 0 {
		t.Fatalf("password leaked into platform_audit_log (%d rows)", leakedCount)
	}
	var inactiveFailed int
	env.q(t, `SELECT count(*) FROM platform_audit_log WHERE id > $1 AND platform_user_id = $2 AND action = 'admin.staging_login_failed'`,
		&inactiveFailed, baselineAuditID, inactiveID)
	if inactiveFailed != 1 {
		t.Fatalf("inactive user failed audit rows = %d, want 1", inactiveFailed)
	}

	// Active superadmin + DEMO_PASSWORD -> 200, __Host-sf_admin + __Host-sf_admin_csrf cookies, GET /api/admin/me 200,
	// admin.staging_login audit row, and POST /api/admin/schools returns 403 staging_non_demo_refused.
	okResp := env.do(t, call{
		method:  http.MethodPost,
		path:    adminauth.PathStagingLogin,
		headers: originHdr(),
		remote:  "198.51.100.20",
		body:    map[string]string{"email": strings.ToUpper(activeEmail), "password": stagingDemoPassword},
	})
	adm := signedIn(t, okResp)
	me := env.adminMe(t, adm)
	if me.code != http.StatusOK || int64(me.body["id"].(float64)) != activeID || me.body["email"] != activeEmail {
		t.Fatalf("GET /api/admin/me = %d %s", me.code, me.raw)
	}
	var loginAudit int
	env.q(t, `SELECT count(*) FROM platform_audit_log WHERE id > $1 AND platform_user_id = $2 AND action = 'admin.staging_login'`,
		&loginAudit, baselineAuditID, activeID)
	if loginAudit != 1 {
		t.Fatalf("admin.staging_login audit rows = %d, want 1", loginAudit)
	}
	env.q(t, `SELECT count(*) FROM platform_audit_log WHERE id > $1 AND (summary ILIKE '%'||$2||'%' OR actor_name ILIKE '%'||$2||'%')`,
		&leakedCount, baselineAuditID, stagingDemoPassword)
	if leakedCount != 0 {
		t.Fatalf("DEMO_PASSWORD leaked into platform_audit_log (%d rows)", leakedCount)
	}

	// Non-demo school creation is refused with 403 staging_non_demo_refused while zero-2FA is active.
	createRes := env.do(t, adminCall(adm, http.MethodPost, schools.PathSchools, wizardBody(newCode())))
	wantCode(t, "POST /api/admin/schools while zero-2FA active", createRes, http.StatusForbidden, "staging_non_demo_refused")
}

// 3. Two-School 1-Step Mobile Parent & Student Staging Login + Scope Isolation.
func TestStagingMobileParentAndStudentLogin(t *testing.T) {
	f := newStagingZero2FAFixture(t)
	env, err := f.buildEnv(t, "staging", true)
	if err != nil {
		t.Fatal(err)
	}

	// ── Parent 1-step staging login on K-12 School A ──
	parentRes := env.do(t, call{
		method: http.MethodPost,
		path:   auth.PathOTP,
		body:   map[string]string{"school_code": f.codeA, "mobile": f.mobileGA, "install_id": installOne},
	})
	wantCode(t, "parent staging direct login", parentRes, http.StatusOK, "")
	pTok, _ := parentRes.body["token"].(string)
	pGuardian, _ := parentRes.body["guardian"].(map[string]any)
	pSchool, _ := parentRes.body["school"].(map[string]any)
	if parentRes.body["staging_direct"] != true || pTok == "" ||
		parentRes.body["client"] != auth.ClientParentApp ||
		pGuardian["id"] != float64(f.guardianA) ||
		pSchool["id"] != float64(f.tA) {
		t.Fatalf("unexpected parent staging body: %s", parentRes.raw)
	}

	// Zero OTP SMS / challenges queued, masked mobile audit recorded.
	var otpCount, challengeCount, auditCount int
	env.q(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'otp'`, &otpCount, f.tA)
	env.q(t, `SELECT count(*) FROM otp_challenges WHERE tenant_id = $1`, &challengeCount, f.tA)
	env.q(t, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND guardian_id = $2
		AND action = 'parent.staging_login' AND summary LIKE '%******0101%' AND summary NOT LIKE '%'||$3||'%'`,
		&auditCount, f.tA, f.guardianA, f.mobileGA)
	if otpCount != 0 || challengeCount != 0 || auditCount != 1 {
		t.Fatalf("parent staging side-effects: otp=%d challenges=%d audit=%d (want 0, 0, 1)",
			otpCount, challengeCount, auditCount)
	}

	// Works on GET /api/parent/home with matching X-Install-Id; 401 with mismatched X-Install-Id.
	pHome := env.do(t, call{
		method:  http.MethodGet,
		path:    family.PathHome,
		headers: map[string]string{"Authorization": "Bearer " + pTok, auth.InstallHeader: installOne},
	})
	wantCode(t, "parent home", pHome, http.StatusOK, "")
	if !strings.Contains(pHome.raw, "Kavya Patel") {
		t.Fatalf("parent home missing School A child: %s", pHome.raw)
	}
	wantCode(t, "parent wrong install", env.do(t, call{
		method:  http.MethodGet,
		path:    family.PathHome,
		headers: map[string]string{"Authorization": "Bearer " + pTok, auth.InstallHeader: installTwo},
	}), http.StatusUnauthorized, "unauthenticated")

	// Cross-school isolation: School A parent gets 404 on University B child and trip IDs.
	wantCode(t, "parent cross-school child", env.do(t, call{
		method:  http.MethodGet,
		path:    strings.Replace(family.PathChild, "{id}", fmt.Sprint(f.studentB1), 1),
		headers: map[string]string{"Authorization": "Bearer " + pTok, auth.InstallHeader: installOne},
	}), http.StatusNotFound, "not_found")
	wantCode(t, "parent cross-school trip", env.do(t, call{
		method:  http.MethodGet,
		path:    strings.Replace(family.PathTrip, "{id}", fmt.Sprint(f.tripB1), 1),
		headers: map[string]string{"Authorization": "Bearer " + pTok, auth.InstallHeader: installOne},
	}), http.StatusNotFound, "not_found")

	// Disabled / wrong-school / unknown guardian -> 401.
	for name, body := range map[string]map[string]string{
		"app_enabled=false": {"school_code": f.codeA, "mobile": f.mobileDisA, "install_id": installOne},
		"wrong school":      {"school_code": f.codeB, "mobile": f.mobileGA, "install_id": installOne},
		"unknown mobile":    {"school_code": f.codeA, "mobile": "9861999999", "install_id": installOne},
	} {
		wantCode(t, "parent refusal "+name, env.do(t, call{
			method: http.MethodPost,
			path:   auth.PathOTP,
			body:   body,
		}), http.StatusUnauthorized, "invalid_credentials")
	}

	// ── Student 1-step staging login on University B ──
	stuRes := env.do(t, call{
		method: http.MethodPost,
		path:   auth.PathStudentOTPSend,
		body:   map[string]string{"school_code": f.codeB, "mobile": f.mobileStuB1, "install_id": installOne},
	})
	wantCode(t, "student staging direct login", stuRes, http.StatusOK, "")
	sTok, _ := stuRes.body["token"].(string)
	sBody, _ := stuRes.body["student"].(map[string]any)
	sSchool, _ := stuRes.body["school"].(map[string]any)
	if stuRes.body["staging_direct"] != true || sTok == "" ||
		stuRes.body["client"] != auth.ClientStudentApp ||
		sBody["id"] != float64(f.studentB1) ||
		sSchool["id"] != float64(f.tB) {
		t.Fatalf("unexpected student staging body: %s", stuRes.raw)
	}

	env.q(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'otp'`, &otpCount, f.tB)
	env.q(t, `SELECT count(*) FROM otp_challenges WHERE tenant_id = $1`, &challengeCount, f.tB)
	env.q(t, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND student_id = $2
		AND action = 'student.staging_login' AND summary LIKE '%******0201%' AND summary NOT LIKE '%'||$3||'%'`,
		&auditCount, f.tB, f.studentB1, f.mobileStuB1)
	if otpCount != 0 || challengeCount != 0 || auditCount != 1 {
		t.Fatalf("student staging side-effects: otp=%d challenges=%d audit=%d (want 0, 0, 1)",
			otpCount, challengeCount, auditCount)
	}

	sHome := env.do(t, call{
		method:  http.MethodGet,
		path:    student.PathHome,
		headers: map[string]string{"Authorization": "Bearer " + sTok, auth.InstallHeader: installOne},
	})
	wantCode(t, "student home", sHome, http.StatusOK, "")
	if !strings.Contains(sHome.raw, "Diya Shah") {
		t.Fatalf("student home missing own profile: %s", sHome.raw)
	}
	wantCode(t, "student wrong install", env.do(t, call{
		method:  http.MethodGet,
		path:    student.PathHome,
		headers: map[string]string{"Authorization": "Bearer " + sTok, auth.InstallHeader: installTwo},
	}), http.StatusUnauthorized, "unauthenticated")

	// Cross-student and cross-school trip isolation -> 404.
	wantCode(t, "student peer trip", env.do(t, call{
		method:  http.MethodGet,
		path:    strings.Replace(student.PathTrip, "{id}", fmt.Sprint(f.tripB2), 1),
		headers: map[string]string{"Authorization": "Bearer " + sTok, auth.InstallHeader: installOne},
	}), http.StatusNotFound, "not_found")
	wantCode(t, "student cross-school trip", env.do(t, call{
		method:  http.MethodGet,
		path:    strings.Replace(student.PathTrip, "{id}", fmt.Sprint(f.tripA), 1),
		headers: map[string]string{"Authorization": "Bearer " + sTok, auth.InstallHeader: installOne},
	}), http.StatusNotFound, "not_found")

	// Every M8R.33 gate must hold under staging zero-2FA (401 if ANY is off).
	wantCode(t, "student_login_enabled=false (School A)", env.do(t, call{
		method: http.MethodPost,
		path:   auth.PathStudentOTPSend,
		body:   map[string]string{"school_code": f.codeA, "mobile": "9861000199", "install_id": installOne},
	}), http.StatusUnauthorized, "invalid_credentials")

	for name, tc := range map[string]struct {
		disableSQL, restoreSQL string
	}{
		"student_login_enabled=false": {
			disableSQL: `UPDATE tenant_settings SET student_login_enabled = false WHERE tenant_id = $1`,
			restoreSQL: `UPDATE tenant_settings SET student_login_enabled = true WHERE tenant_id = $1`,
		},
		"app_access=false": {
			disableSQL: `UPDATE students SET app_access = false WHERE tenant_id = $1 AND id = $2`,
			restoreSQL: `UPDATE students SET app_access = true WHERE tenant_id = $1 AND id = $2`,
		},
		"transport=false": {
			disableSQL: `UPDATE students SET transport = false WHERE tenant_id = $1 AND id = $2`,
			restoreSQL: `UPDATE students SET transport = true WHERE tenant_id = $1 AND id = $2`,
		},
		"status=left": {
			disableSQL: `UPDATE students SET status = 'left' WHERE tenant_id = $1 AND id = $2`,
			restoreSQL: `UPDATE students SET status = 'active' WHERE tenant_id = $1 AND id = $2`,
		},
	} {
		if strings.Contains(tc.disableSQL, "$2") {
			env.exec(t, tc.disableSQL, f.tB, f.studentB1)
		} else {
			env.exec(t, tc.disableSQL, f.tB)
		}
		wantCode(t, "student gate "+name, env.do(t, call{
			method: http.MethodPost,
			path:   auth.PathStudentOTPSend,
			body:   map[string]string{"school_code": f.codeB, "mobile": f.mobileStuB1, "install_id": installOne},
		}), http.StatusUnauthorized, "invalid_credentials")
		if strings.Contains(tc.restoreSQL, "$2") {
			env.exec(t, tc.restoreSQL, f.tB, f.studentB1)
		} else {
			env.exec(t, tc.restoreSQL, f.tB)
		}
	}

	// ── When STAGING_DISABLE_2FA=false, both endpoints revert to standard OTP challenges ──
	envOff, err := f.buildEnv(t, "staging", false)
	if err != nil {
		t.Fatal(err)
	}
	pOTP := envOff.do(t, call{
		method: http.MethodPost,
		path:   auth.PathOTP,
		body:   map[string]string{"school_code": f.codeA, "mobile": f.mobileGA, "install_id": installOne},
	})
	if pOTP.code != http.StatusAccepted || pOTP.raw != "" {
		t.Fatalf("parent otp with flag off: %d %q, want 202 empty", pOTP.code, pOTP.raw)
	}
	sOTP := envOff.do(t, call{
		method: http.MethodPost,
		path:   auth.PathStudentOTPSend,
		body:   map[string]string{"school_code": f.codeB, "mobile": f.mobileStuB1, "install_id": installOne},
	})
	if sOTP.code != http.StatusOK || sOTP.raw != "" {
		t.Fatalf("student otp with flag off: %d %q, want 200 empty", sOTP.code, sOTP.raw)
	}
	envOff.q(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'otp' AND status = 'queued'`, &otpCount, f.tA)
	if otpCount != 1 {
		t.Fatalf("parent queued OTP rows with flag off = %d, want 1", otpCount)
	}
	envOff.q(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event = 'otp' AND status = 'queued'`, &otpCount, f.tB)
	if otpCount != 1 {
		t.Fatalf("student queued OTP rows with flag off = %d, want 1", otpCount)
	}
}
