//go:build integration

package main

import (
	"bytes"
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
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/otp"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/platformq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/routes"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/argon2id"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/config"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db/platformdb"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

func studentOTPSignIn(ctx context.Context, h http.Handler, keys otp.Keys, plat func(context.Context, func(pgx.Tx) error) error,
	tenant, studentID int64, install string) (string, error) {
	var mobile, code string
	if err := plat(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT st.mobile, t.code FROM students st JOIN tenants t ON t.id = st.tenant_id
			WHERE st.tenant_id = $1 AND st.id = $2`, tenant, studentID).Scan(&mobile, &code)
	}); err != nil {
		return "", fmt.Errorf("student lookup: %w", err)
	}
	rec := serve(h, http.MethodPost, auth.PathStudentOTPSend, map[string]string{"school_code": code, "mobile": mobile}, nil)
	if rec.Code != http.StatusOK {
		return "", fmt.Errorf("student otp send: %d %s", rec.Code, rec.Body)
	}
	got, err := sentStudentCode(ctx, keys, plat, tenant, studentID)
	if err != nil {
		return "", err
	}
	rec = serve(h, http.MethodPost, auth.PathStudentOTPVerify, map[string]string{
		"school_code": code, "mobile": mobile, "code": got, "install_id": install,
	}, nil)
	var out struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != http.StatusOK || out.Token == "" {
		return "", fmt.Errorf("student otp verify: %d %s", rec.Code, rec.Body)
	}
	return out.Token, nil
}

func sentStudentCode(ctx context.Context, keys otp.Keys, plat func(context.Context, func(pgx.Tx) error) error,
	tenant, studentID int64) (string, error) {
	var box, key string
	if err := plat(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT data->>'box', dedupe_key FROM notifications
			WHERE tenant_id = $1 AND student_id = $2 AND event = 'otp' AND status = 'queued'
			ORDER BY id DESC LIMIT 1`, tenant, studentID).Scan(&box, &key)
	}); err != nil {
		return "", fmt.Errorf("student queued code: %w", err)
	}
	return keys.Open(box, otp.BoxAAD(tenant, key))
}

func reqWithAuth(method, path string, body any, hdr http.Header, cookies ...*http.Cookie) *http.Request {
	var r *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	} else {
		r = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, vals := range hdr {
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	return req
}

func portalLoginCookies(t *testing.T, h http.Handler, schoolCode, mobile, password string) (*http.Cookie, *http.Cookie) {
	t.Helper()
	rec := serve(h, http.MethodPost, auth.PathLogin, map[string]string{
		"school_code": schoolCode, "mobile": mobile, "password": password,
	}, map[string]string{"Origin": testOrigin})
	if rec.Code != http.StatusOK {
		t.Fatalf("portal login %s: %d %s", schoolCode, rec.Code, rec.Body.String())
	}
	var sid, csrf *http.Cookie
	for _, c := range rec.Result().Cookies() {
		switch c.Name {
		case auth.SessionCookie:
			sid = c
		case auth.CSRFCookie:
			csrf = c
		}
	}
	if sid == nil || csrf == nil {
		t.Fatalf("missing portal cookies: %v", rec.Result().Cookies())
	}
	return sid, csrf
}

// TestStudentAuthAndScopeTwoSchools covers M8R.33 end-to-end across K-12 School A (student_login_enabled=false)
// and University B (student_login_enabled=true).
func TestStudentAuthAndScopeTwoSchools(t *testing.T) {
	appURL, platURL := os.Getenv("TEST_APP_URL"), os.Getenv("TEST_PLATFORM_URL")
	if appURL == "" || platURL == "" {
		t.Skip("TEST_APP_URL / TEST_PLATFORM_URL not set")
	}
	ctx := t.Context()
	plat, err := platformdb.Open(ctx, config.Secret(platURL), db.Options{Name: "test-student-plat", MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(plat.Close)
	app, err := db.OpenApp(ctx, config.Secret(appURL), db.Options{Name: "test-student-app", MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	inPlat := func(ctx context.Context, fn func(pgx.Tx) error) error { return platformdb.InPlatform(ctx, plat, fn) }

	keys := testOTPKeys(t)
	newRouter := func(sw features.Switches) http.Handler {
		r := chi.NewRouter()
		mountAPI(r, auth.Deps{DB: db.Bind(app), OTP: keys, Origins: []string{testOrigin}}, adminauth.Deps{}, routes.Deps{}, nil, "", sw)
		return r
	}
	h := newRouter(features.Switches{LiveLocation: true})
	pwHash, err := argon2id.Hash("OwnerPass#12345")
	if err != nil {
		t.Fatal(err)
	}

	suffix := strings.ToLower(rand.Text()[:8])
	codeA, codeB := "sch-a-"+suffix, "uni-b-"+suffix
	var (
		tA, campusA, routeA, studentA                                                                int64
		tB, campusB, otherCampusB, busB1, busB2, routeB1, routeB2, stopB1                            int64
		studentB1, studentB2, studentNoAccess, studentNoTransport, guardianEnabled, guardianDisabled int64
		tripB1, tripB2, parentAbsB1, noticeOwnB, noticeOtherCampusB, ownerB                          int64
	)
	sharedMobile := "9820000101"
	rateLimitMobile := "9820000202"
	otherStudentMobile := "9820000303"
	noAccessMobile := "9820000404"
	noTransportMobile := "9820000505"
	schoolAMobile := "9820000606"

	err = inPlat(ctx, func(tx pgx.Tx) error {
		// School A: K-12, student_login_enabled = false, live_location = false.
		if err := tx.QueryRow(ctx, `INSERT INTO tenants (code, legal_name, display_name, short_name, state_code,
			contact_name, contact_mobile, institution_kind) VALUES ($1, $1, 'School A', 'SA', '24', 'Owner', '9800000001', 'school')
			RETURNING id`, codeA).Scan(&tA); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO tenant_settings (tenant_id, student_login_enabled, student_self_absence, live_location)
			VALUES ($1, false, false, false)`, tA); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO campuses (tenant_id, code, name, lat, lon)
			VALUES ($1, 'MAIN', 'Main A', 23.03, 72.58) RETURNING id`, tA).Scan(&campusA); err != nil {
			return err
		}
		var busA int64
		if err := tx.QueryRow(ctx, `INSERT INTO vehicles (tenant_id, campus_id, reg_no, label, seats)
			VALUES ($1, $2, 'GJ01AA0001', 'Bus A1', 40) RETURNING id`, tA, campusA).Scan(&busA); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO routes (tenant_id, campus_id, code, name, direction, vehicle_id, planned_start)
			VALUES ($1, $2, 'RA-1', 'Route A1', 'to_school', $3, '07:00') RETURNING id`, tA, campusA, busA).Scan(&routeA); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, to_route_id, mobile, app_access, language)
			VALUES ($1, $2, 'A-1', 'Aarav Patel', 'Grade 10', $3, $4, true, 'en') RETURNING id`,
			tA, campusA, routeA, schoolAMobile).Scan(&studentA); err != nil {
			return err
		}

		// University B: student_login_enabled = true, student_self_absence = true, live_location = true.
		if err := tx.QueryRow(ctx, `INSERT INTO tenants (code, legal_name, display_name, short_name, state_code,
			contact_name, contact_mobile, institution_kind, board) VALUES ($1, $1, 'Uni B', 'UB', '24', 'Registrar', '9800000002', 'university', 'UGC')
			RETURNING id`, codeB).Scan(&tB); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO tenant_settings (tenant_id, student_login_enabled, student_self_absence, live_location)
			VALUES ($1, true, true, true)`, tB); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO users (tenant_id, name, mobile, role, password_hash)
			VALUES ($1, 'Dean', '9700000002', 'owner', $2) RETURNING id`, tB, pwHash).Scan(&ownerB); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO campuses (tenant_id, code, name, lat, lon)
			VALUES ($1, 'ENG', 'Engineering', 23.04, 72.59) RETURNING id`, tB).Scan(&campusB); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO campuses (tenant_id, code, name, lat, lon)
			VALUES ($1, 'LAW', 'Law Campus', 23.05, 72.60) RETURNING id`, tB).Scan(&otherCampusB); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO vehicles (tenant_id, campus_id, reg_no, label, seats)
			VALUES ($1, $2, 'GJ01UB0001', 'Shuttle 1', 40) RETURNING id`, tB, campusB).Scan(&busB1); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO vehicles (tenant_id, campus_id, reg_no, label, seats)
			VALUES ($1, $2, 'GJ01UB0002', 'Shuttle 2', 40) RETURNING id`, tB, campusB).Scan(&busB2); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO routes (tenant_id, campus_id, code, name, direction, vehicle_id, planned_start, polyline)
			VALUES ($1, $2, 'U-1', 'North Loop', 'to_school', $3, '07:30', 'abc') RETURNING id`, tB, campusB, busB1).Scan(&routeB1); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO routes (tenant_id, campus_id, code, name, direction, vehicle_id, planned_start)
			VALUES ($1, $2, 'U-2', 'South Loop', 'to_school', $3, '07:30') RETURNING id`, tB, campusB, busB2).Scan(&routeB2); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO stops (tenant_id, route_id, seq, name, lat, lon, planned_offset_s)
			VALUES ($1, $2, 1, 'Hostel Gate', 23.041, 72.591, 300) RETURNING id`, tB, routeB1).Scan(&stopB1); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, section, to_route_id, to_stop_id, mobile, app_access, language)
			VALUES ($1, $2, 'U-101', 'Diya Shah', 'BTech Y2', 'A', $3, $4, $5, true, 'gu') RETURNING id`,
			tB, campusB, routeB1, stopB1, sharedMobile).Scan(&studentB1); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO rfid_cards (tenant_id, student_id, uid) VALUES ($1, $2, 'E2000017221101441890ABCD')`,
			tB, studentB1); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, to_route_id, mobile, app_access, language)
			VALUES ($1, $2, 'U-102', 'Rohan Mehta', 'BTech Y2', $3, $4, true, 'hi') RETURNING id`,
			tB, campusB, routeB2, otherStudentMobile).Scan(&studentB2); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, to_route_id, mobile, app_access)
			VALUES ($1, $2, 'U-103', 'No Access', 'BTech Y1', $3, $4, false) RETURNING id`,
			tB, campusB, routeB1, noAccessMobile).Scan(&studentNoAccess); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, transport, mobile, app_access)
			VALUES ($1, $2, 'U-104', 'No Transport', 'BTech Y1', false, $3, true) RETURNING id`,
			tB, campusB, noTransportMobile).Scan(&studentNoTransport); err != nil {
			return err
		}
		// Shared household mobile guardian + disabled guardian linked to studentB1.
		if err := tx.QueryRow(ctx, `INSERT INTO guardians (tenant_id, name, mobile, app_enabled)
			VALUES ($1, 'Parent Enabled', $2, true) RETURNING id`, tB, sharedMobile).Scan(&guardianEnabled); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO guardians (tenant_id, name, mobile, app_enabled)
			VALUES ($1, 'Parent Disabled', '9820000999', false) RETURNING id`, tB).Scan(&guardianDisabled); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO guardians (tenant_id, name, mobile, app_enabled)
			VALUES ($1, 'Rate Limit Parent', $2, true)`, tB, rateLimitMobile); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, to_route_id, mobile, app_access)
			VALUES ($1, $2, 'U-105', 'Rate Student', 'BTech Y3', $3, $4, true)`, tB, campusB, routeB1, rateLimitMobile); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO student_guardians (tenant_id, student_id, guardian_id, relation, is_primary)
			VALUES ($1, $2, $3, 'mother', true), ($1, $2, $4, 'father', false)`, tB, studentB1, guardianEnabled, guardianDisabled); err != nil {
			return err
		}
		// Trips today + boardings for both studentB1 and studentB2 on routeB1 trip to verify peer privacy.
		if err := tx.QueryRow(ctx, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, status, started_at, started_by)
			VALUES ($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date, $3, 'started', now(), 'auto') RETURNING id`,
			tB, routeB1, busB1).Scan(&tripB1); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, status, started_at, started_by)
			VALUES ($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date, $3, 'started', now(), 'auto') RETURNING id`,
			tB, routeB2, busB2).Scan(&tripB2); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO boardings (tenant_id, trip_id, student_id, kind, method, at, source_key)
			VALUES ($1, $2, $3, 'board', 'scan', now(), 'u:1'), ($1, $2, $4, 'board', 'scan', now(), 'u:2')`,
			tB, tripB1, studentB1, studentB2); err != nil {
			return err
		}
		// Parent-marked absence for studentB1 (day+2).
		if err := tx.QueryRow(ctx, `INSERT INTO absences (tenant_id, student_id, on_date, direction, guardian_id, by_student)
			VALUES ($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date + 2, 'both', $3, false) RETURNING id`,
			tB, studentB1, guardianEnabled).Scan(&parentAbsB1); err != nil {
			return err
		}
		// Notices: one for studentB1's campus, one for LAW campus (out of scope).
		if err := tx.QueryRow(ctx, `INSERT INTO announcements (tenant_id, campus_id, title, body, created_by)
			VALUES ($1, $2, 'Eng notice', 'Body', $3) RETURNING id`, tB, campusB, ownerB).Scan(&noticeOwnB); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO announcements (tenant_id, campus_id, title, body, created_by)
			VALUES ($1, $2, 'Law notice', 'Body', $3) RETURNING id`, tB, otherCampusB, ownerB).Scan(&noticeOtherCampusB); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatalf("seed: %v", err)
	}

	// 1. Anti-oracle OTP send returns 200 and queues zero SMS for ineligible targets.
	for name, body := range map[string]map[string]string{
		"unknown school":           {"school_code": "no-such-school", "mobile": sharedMobile},
		"school A toggle off":      {"school_code": codeA, "mobile": schoolAMobile},
		"student app_access=false": {"school_code": codeB, "mobile": noAccessMobile},
		"student transport=false":  {"school_code": codeB, "mobile": noTransportMobile},
		"unknown mobile":           {"school_code": codeB, "mobile": "9820000888"},
	} {
		rec := serve(h, http.MethodPost, auth.PathStudentOTPSend, body, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("anti-oracle %s: got %d %s, want 200", name, rec.Code, rec.Body.String())
		}
	}
	var smsIneligible int
	_ = inPlat(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE tenant_id IN ($1, $2) AND event = 'otp' AND student_id IS NOT NULL`, tA, tB).Scan(&smsIneligible)
	})
	if smsIneligible != 0 {
		t.Fatalf("SMS queued for ineligible students: %d", smsIneligible)
	}

	// 2. Cross-role OTP replay rejection on shared household mobile.
	if rec := serve(h, http.MethodPost, auth.PathOTP, map[string]string{"school_code": codeB, "mobile": sharedMobile}, nil); rec.Code != http.StatusAccepted {
		t.Fatalf("parent OTP send: %d %s", rec.Code, rec.Body.String())
	}
	parentCode, err := sentCode(ctx, keys, inPlat, tB, guardianEnabled)
	if err != nil {
		t.Fatal(err)
	}
	if rec := serve(h, http.MethodPost, auth.PathStudentOTPSend, map[string]string{"school_code": codeB, "mobile": sharedMobile}, nil); rec.Code != http.StatusOK {
		t.Fatalf("student OTP send: %d %s", rec.Code, rec.Body.String())
	}
	studentCode, err := sentStudentCode(ctx, keys, inPlat, tB, studentB1)
	if err != nil {
		t.Fatal(err)
	}
	if parentCode != studentCode {
		if rec := serve(h, http.MethodPost, auth.PathStudentOTPVerify, map[string]string{
			"school_code": codeB, "mobile": sharedMobile, "code": parentCode, "install_id": "stud-install-111111",
		}, nil); rec.Code != http.StatusUnauthorized {
			t.Fatalf("parent OTP accepted on student verify: %d %s", rec.Code, rec.Body.String())
		}
		if rec := serve(h, http.MethodPost, auth.PathOTPVerify, map[string]string{
			"school_code": codeB, "mobile": sharedMobile, "code": studentCode, "install_id": "par-install-111111",
		}, nil); rec.Code != http.StatusUnauthorized {
			t.Fatalf("student OTP accepted on parent verify: %d %s", rec.Code, rec.Body.String())
		}
	}

	// 3. Shared per-mobile hourly SMS limit across parent + student scopes (2 parent + 1 student = 3, 4th blocked).
	for range 2 {
		serve(h, http.MethodPost, auth.PathOTP, map[string]string{"school_code": codeB, "mobile": rateLimitMobile}, nil)
	}
	serve(h, http.MethodPost, auth.PathStudentOTPSend, map[string]string{"school_code": codeB, "mobile": rateLimitMobile}, nil)
	serve(h, http.MethodPost, auth.PathStudentOTPSend, map[string]string{"school_code": codeB, "mobile": rateLimitMobile}, nil)
	var rateCount int
	_ = inPlat(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM otp_challenges WHERE tenant_id = $1 AND mobile = $2`, tB, rateLimitMobile).Scan(&rateCount)
	})
	if rateCount != 3 {
		t.Fatalf("shared per-mobile OTP cap count = %d, want 3", rateCount)
	}

	// 4. Sign in as studentB1 using the valid scoped student OTP.
	installB1 := "stud-install-b1-0001"
	rec := serve(h, http.MethodPost, auth.PathStudentOTPVerify, map[string]string{
		"school_code": codeB, "mobile": sharedMobile, "code": studentCode, "install_id": installB1,
	}, nil)
	var vOut struct {
		Token   string `json:"token"`
		Client  string `json:"client"`
		Student struct {
			ID          int64  `json:"id"`
			AdmissionNo string `json:"admission_no"`
		} `json:"student"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &vOut); err != nil || rec.Code != http.StatusOK ||
		vOut.Client != auth.ClientStudentApp || vOut.Student.ID != studentB1 || vOut.Student.AdmissionNo != "U-101" {
		t.Fatalf("student verify: %d %s", rec.Code, rec.Body.String())
	}
	hdrB1 := http.Header{"Authorization": {"Bearer " + vOut.Token}, auth.InstallHeader: {installB1}}

	// Cross-role denial: student_app cannot reach /school, /parent, or /crew.
	for _, p := range []string{"/api/school/students", "/api/school/settings", "/api/parent/home", "/api/crew/today"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, reqWithAuth(http.MethodGet, p, nil, hdrB1))
		if w.Code != http.StatusForbidden {
			t.Fatalf("student GET %s = %d, want 403", p, w.Code)
		}
	}

	// 5. GET /api/student/home, /trips/{id}, /live/{route_id}, push-token, notifications, announcements.
	w := httptest.NewRecorder()
	h.ServeHTTP(w, reqWithAuth(http.MethodGet, "/api/student/home", nil, hdrB1))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"card_last4":"ABCD"`) || !strings.Contains(w.Body.String(), `"Eng notice"`) || strings.Contains(w.Body.String(), `"Law notice"`) {
		t.Fatalf("student home: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, reqWithAuth(http.MethodGet, fmt.Sprintf("/api/student/trips/%d", tripB1), nil, hdrB1))
	if w.Code != http.StatusOK {
		t.Fatalf("student tripB1: %d %s", w.Code, w.Body.String())
	}
	var trOut struct {
		Polyline  *string `json:"polyline"`
		Boardings []struct {
			Kind string `json:"kind"`
		} `json:"boardings"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &trOut)
	if len(trOut.Boardings) != 1 || trOut.Polyline == nil {
		t.Fatalf("student tripB1 leaked other riders or omitted polyline: %s", w.Body.String())
	}
	// With live_location server switch off, stop names & polyline are omitted and /live returns 404.
	hNoLive := newRouter(features.Switches{LiveLocation: false})
	w = httptest.NewRecorder()
	hNoLive.ServeHTTP(w, reqWithAuth(http.MethodGet, fmt.Sprintf("/api/student/trips/%d", tripB1), nil, hdrB1))
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), `"Hostel Gate"`) || strings.Contains(w.Body.String(), `"polyline"`) {
		t.Fatalf("student tripB1 live off leaked location: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	hNoLive.ServeHTTP(w, reqWithAuth(http.MethodGet, fmt.Sprintf("/api/student/live/%d", routeB1), nil, hdrB1))
	if w.Code != http.StatusNotFound {
		t.Fatalf("student live off = %d, want 404", w.Code)
	}
	// With live_location on: own route -> 200; other route -> 404.
	w = httptest.NewRecorder()
	h.ServeHTTP(w, reqWithAuth(http.MethodGet, fmt.Sprintf("/api/student/live/%d", routeB1), nil, hdrB1))
	if w.Code != http.StatusOK {
		t.Fatalf("student live own route = %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, reqWithAuth(http.MethodGet, fmt.Sprintf("/api/student/live/%d", routeB2), nil, hdrB1))
	if w.Code != http.StatusNotFound {
		t.Fatalf("student live foreign route = %d, want 404", w.Code)
	}
	// Out-of-scope notice -> 404; own campus notice -> 204.
	w = httptest.NewRecorder()
	h.ServeHTTP(w, reqWithAuth(http.MethodPost, fmt.Sprintf("/api/student/announcements/%d/read", noticeOtherCampusB), nil, hdrB1))
	if w.Code != http.StatusNotFound {
		t.Fatalf("foreign notice read = %d, want 404", w.Code)
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, reqWithAuth(http.MethodPost, fmt.Sprintf("/api/student/announcements/%d/read", noticeOwnB), nil, hdrB1))
	if w.Code != http.StatusNoContent {
		t.Fatalf("own notice read = %d, want 204", w.Code)
	}
	// Push token + worker query verification.
	w = httptest.NewRecorder()
	h.ServeHTTP(w, reqWithAuth(http.MethodPost, auth.PathPushToken, map[string]string{
		"platform": "android", "fcm_token": "student-fcm-token-0123456789", "app_version": "1.0.0",
	}, hdrB1))
	if w.Code != http.StatusNoContent {
		t.Fatalf("student push token = %d %s", w.Code, w.Body.String())
	}
	if err := inPlat(ctx, func(tx pgx.Tx) error {
		pq := platformq.New(tx)
		_, err := tx.Exec(ctx, `INSERT INTO notifications (tenant_id, student_id, event, channel, title, body, dedupe_key)
			VALUES ($1, $2, 'announcement', 'push', 'Test', 'Body', $3)`, tB, studentB1, fmt.Sprintf("s%d:test:1", studentB1))
		if err != nil {
			return err
		}
		toks, err := pq.LivePushTokens(ctx, tB, nil, &studentB1, nil)
		if err != nil || len(toks) != 1 {
			return fmt.Errorf("LivePushTokens student got %d (%v)", len(toks), err)
		}
		claimed, err := pq.ClaimPush(ctx, 60, 10)
		if err != nil {
			return err
		}
		for _, c := range claimed {
			if c.StudentID != nil && *c.StudentID == studentB1 {
				if c.Language != "gu" || !c.RecipientOk {
					return fmt.Errorf("ClaimPush student = lang=%q ok=%v", c.Language, c.RecipientOk)
				}
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("worker student push: %v", err)
	}

	// 6. Student self-absence + guardian co-notification + parent-marked delete refusal.
	day3 := time.Now().In(clock.IST).AddDate(0, 0, 3).Format(time.DateOnly)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, reqWithAuth(http.MethodPost, "/api/student/absences", map[string]string{
		"date": day3, "direction": "both", "reason": "exam",
	}, hdrB1))
	if w.Code != http.StatusCreated {
		t.Fatalf("student create absence: %d %s", w.Code, w.Body.String())
	}
	var selfAbs struct {
		ID        int64 `json:"id"`
		ByStudent bool  `json:"by_student"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &selfAbs)
	if !selfAbs.ByStudent {
		t.Fatalf("expected by_student=true: %s", w.Body.String())
	}
	var ackEnabled, ackDisabled int
	_ = inPlat(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND guardian_id = $2 AND event = 'absence_ack' AND dedupe_key LIKE $3`,
			tB, guardianEnabled, fmt.Sprintf("s%d:absence_ack:%d:%%", studentB1, selfAbs.ID)).Scan(&ackEnabled); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND guardian_id = $2 AND event = 'absence_ack'`,
			tB, guardianDisabled).Scan(&ackDisabled)
	})
	if ackEnabled != 1 || ackDisabled != 0 {
		t.Fatalf("guardian co-notifications enabled=%d disabled=%d, want 1/0", ackEnabled, ackDisabled)
	}
	// Parent-marked absence refused with 409; own student-marked cancelled with 204.
	w = httptest.NewRecorder()
	h.ServeHTTP(w, reqWithAuth(http.MethodDelete, fmt.Sprintf("/api/student/absences/%d", parentAbsB1), nil, hdrB1))
	if w.Code != http.StatusConflict {
		t.Fatalf("delete parent-marked absence = %d %s, want 409", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, reqWithAuth(http.MethodDelete, fmt.Sprintf("/api/student/absences/%d", selfAbs.ID), nil, hdrB1))
	if w.Code != http.StatusNoContent {
		t.Fatalf("delete own absence = %d %s, want 204", w.Code, w.Body.String())
	}
	// Guardian receives atomic co-notification on student self-absence cancellation too (/hack Finding 3).
	var cancelPushCount int
	if err := inPlat(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM notifications
			WHERE tenant_id = $1 AND guardian_id = $2
			  AND dedupe_key = $3 AND (data->>'cancelled')::boolean = true AND (data->>'by_student')::boolean = true`,
			tB, guardianEnabled, fmt.Sprintf("s%d:absence_cancel:%d:%d", studentB1, selfAbs.ID, guardianEnabled)).Scan(&cancelPushCount)
	}); err != nil {
		t.Fatal(err)
	}
	if cancelPushCount != 1 {
		t.Fatalf("guardian cancel co-notification count = %d, want 1", cancelPushCount)
	}

	// 7. Portal duplicate mobile check + instant session revocation (app_access=false, student_login_enabled=false).
	sid, csrf := portalLoginCookies(t, h, codeB, "9700000002", "OwnerPass#12345")
	portalHdr := http.Header{"Origin": {testOrigin}, auth.CSRFHeader: {csrf.Value}}
	// Duplicate active mobile -> 409 duplicate.
	w = httptest.NewRecorder()
	h.ServeHTTP(w, reqWithAuth(http.MethodPost, "/api/school/students", map[string]any{
		"campus_id": campusB, "admission_no": "U-DUP", "name": "Dup Student", "class_name": "BTech Y1",
		"section": "A", "transport": true, "status": "active", "mobile": sharedMobile, "app_access": true,
	}, portalHdr, sid, csrf))
	if w.Code != http.StatusConflict {
		t.Fatalf("duplicate active student mobile = %d %s, want 409", w.Code, w.Body.String())
	}
	// Same mobile allowed when app_access=false.
	w = httptest.NewRecorder()
	h.ServeHTTP(w, reqWithAuth(http.MethodPost, "/api/school/students", map[string]any{
		"campus_id": campusB, "admission_no": "U-INACT", "name": "No Login", "class_name": "BTech Y1",
		"section": "A", "transport": true, "status": "active", "mobile": sharedMobile, "app_access": false,
	}, portalHdr, sid, csrf))
	if w.Code != http.StatusCreated {
		t.Fatalf("same mobile with app_access=false = %d %s, want 201", w.Code, w.Body.String())
	}
	// Turning app_access off on studentB1 immediately revokes its active session.
	w = httptest.NewRecorder()
	h.ServeHTTP(w, reqWithAuth(http.MethodPatch, fmt.Sprintf("/api/school/students/%d", studentB1), map[string]any{
		"version": 1, "campus_id": campusB, "admission_no": "U-101", "name": "Diya Shah", "class_name": "BTech Y2",
		"section": "A", "transport": true, "to_route_id": routeB1, "to_stop_id": stopB1,
		"status": "active", "mobile": sharedMobile, "app_access": false, "language": "gu",
	}, portalHdr, sid, csrf))
	if w.Code != http.StatusOK {
		t.Fatalf("disable app_access = %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, reqWithAuth(http.MethodGet, "/api/student/home", nil, hdrB1))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("revoked student session after app_access=false = %d, want 401", w.Code)
	}
	// Re-enable studentB1, sign in studentB2, test mobile rotation instant revocation (/hack Finding 1) & audit redaction (/hack Finding 2), then flip tenant student_login_enabled=false -> instant 401.
	tokB2, err := studentOTPSignIn(ctx, h, keys, inPlat, tB, studentB2, "stud-install-b2-0001")
	if err != nil {
		t.Fatal(err)
	}
	hdrB2 := http.Header{"Authorization": {"Bearer " + tokB2}, auth.InstallHeader: {"stud-install-b2-0001"}}
	rotatedMobile := "9811122233"
	w = httptest.NewRecorder()
	h.ServeHTTP(w, reqWithAuth(http.MethodPatch, fmt.Sprintf("/api/school/students/%d", studentB2), map[string]any{
		"version": 1, "campus_id": campusB, "admission_no": "U-102", "name": "Rohan Mehta", "class_name": "BTech Y2",
		"section": "B", "transport": true, "to_route_id": routeB1, "to_stop_id": stopB1,
		"status": "active", "mobile": rotatedMobile, "app_access": true, "language": "hi",
	}, portalHdr, sid, csrf))
	if w.Code != http.StatusOK {
		t.Fatalf("rotate studentB2 mobile = %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, reqWithAuth(http.MethodGet, "/api/student/home", nil, hdrB2))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("revoked student session after mobile rotation = %d, want 401", w.Code)
	}
	// Audit trail never contains raw 10-digit student mobile numbers (/hack Finding 2, docs/07 §3).
	var leakedMobiles int
	if err := inPlat(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM audit_log
			WHERE tenant_id = $1 AND entity = 'student'
			  AND (changes::text LIKE '%' || $2 || '%' OR changes::text LIKE '%' || $3 || '%')`,
			tB, sharedMobile, rotatedMobile).Scan(&leakedMobiles)
	}); err != nil {
		t.Fatal(err)
	}
	if leakedMobiles != 0 {
		t.Fatalf("raw student mobile leaked into audit_log %d times, want 0", leakedMobiles)
	}
	// Sign in studentB2 on rotated mobile, then flip tenant student_login_enabled=false -> instant 401.
	tokB2, err = studentOTPSignIn(ctx, h, keys, inPlat, tB, studentB2, "stud-install-b2-0002")
	if err != nil {
		t.Fatal(err)
	}
	hdrB2 = http.Header{"Authorization": {"Bearer " + tokB2}, auth.InstallHeader: {"stud-install-b2-0002"}}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, reqWithAuth(http.MethodPatch, "/api/school/settings", map[string]bool{
		"student_login_enabled": false, "student_self_absence": false,
	}, portalHdr, sid, csrf))
	if w.Code != http.StatusOK {
		t.Fatalf("disable tenant student_login_enabled = %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, reqWithAuth(http.MethodGet, "/api/student/home", nil, hdrB2))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("revoked student session after tenant toggle off = %d, want 401", w.Code)
	}

	_ = studentA
	_ = studentNoAccess
	_ = studentNoTransport
	_ = tripB2
}

// TestStudentAppWalker walks every /api/student/* endpoint registered by registerAPI against another student's
// IDs (same university) and another tenant's IDs (other school).
func TestStudentAppWalker(t *testing.T) {
	appURL, platURL := os.Getenv("TEST_APP_URL"), os.Getenv("TEST_PLATFORM_URL")
	if appURL == "" || platURL == "" {
		t.Skip("TEST_APP_URL / TEST_PLATFORM_URL not set")
	}
	ctx := t.Context()
	plat, err := platformdb.Open(ctx, config.Secret(platURL), db.Options{Name: "test-student-walk-plat", MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(plat.Close)
	app, err := db.OpenApp(ctx, config.Secret(appURL), db.Options{Name: "test-student-walk-app", MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	inPlat := func(ctx context.Context, fn func(pgx.Tx) error) error { return platformdb.InPlatform(ctx, plat, fn) }

	var a, b, c isolation.Principal
	suffix := strings.ToLower(rand.Text()[:8])
	err = inPlat(ctx, func(tx pgx.Tx) error {
		t1, camp1, _, err := seedSchool(ctx, tx, "sw-u1-"+suffix)
		if err != nil {
			return err
		}
		t2, camp2, _, err := seedSchool(ctx, tx, "sw-u2-"+suffix)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO tenant_settings (tenant_id, student_login_enabled, student_self_absence, live_location)
			VALUES ($1, true, true, true), ($2, true, true, true)`, t1, t2); err != nil {
			return err
		}
		seedOne := func(name string, tenant, camp int64, n int) (isolation.Principal, error) {
			p := isolation.Principal{Name: name, Tenant: tenant, IDs: isolation.IDs{}}
			var veh, route, st, trip, abs, ann int64
			if err := tx.QueryRow(ctx, `INSERT INTO vehicles (tenant_id, campus_id, reg_no, label, seats)
				VALUES ($1, $2, $3, $4, 40) RETURNING id`, tenant, camp, fmt.Sprintf("GJ01ST%04d", n), fmt.Sprintf("Bus %d", n)).Scan(&veh); err != nil {
				return p, err
			}
			if err := tx.QueryRow(ctx, `INSERT INTO routes (tenant_id, campus_id, code, name, direction, vehicle_id, planned_start)
				VALUES ($1, $2, $3, 'Route', 'to_school', $4, '07:00') RETURNING id`, tenant, camp, fmt.Sprintf("SR-%d", n), veh).Scan(&route); err != nil {
				return p, err
			}
			if err := tx.QueryRow(ctx, `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, to_route_id, mobile, app_access)
				VALUES ($1, $2, $3, 'Student', 'Y1', $4, $5, true) RETURNING id`,
				tenant, camp, fmt.Sprintf("ST-%03d", n), route, fmt.Sprintf("98900001%02d", n)).Scan(&st); err != nil {
				return p, err
			}
			if err := tx.QueryRow(ctx, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, status, started_at, started_by)
				VALUES ($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date, $3, 'started', now(), 'auto') RETURNING id`,
				tenant, route, veh).Scan(&trip); err != nil {
				return p, err
			}
			if err := tx.QueryRow(ctx, `INSERT INTO absences (tenant_id, student_id, on_date, direction, by_student)
				VALUES ($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date + 1, 'both', true) RETURNING id`,
				tenant, st).Scan(&abs); err != nil {
				return p, err
			}
			if err := tx.QueryRow(ctx, `WITH u AS (INSERT INTO users (tenant_id, name, mobile, role, password_hash)
					VALUES ($1, 'Admin', $3, 'admin', 'x') RETURNING id)
				INSERT INTO announcements (tenant_id, route_id, title, body, created_by)
				SELECT $1, $2, 'Notice', 'b', id FROM u RETURNING id`,
				tenant, route, fmt.Sprintf("97900001%02d", n)).Scan(&ann); err != nil {
				return p, err
			}
			p.Guardian = st // key for Auth map below
			p.IDs = isolation.IDs{isolation.Student: st, isolation.Route: route, isolation.Trip: trip, isolation.Absence: abs, isolation.Announcement: ann}
			return p, nil
		}
		if a, err = seedOne("A", t1, camp1, 1); err != nil {
			return err
		}
		if b, err = seedOne("B (same tenant)", t1, camp1, 2); err != nil {
			return err
		}
		if c, err = seedOne("C (other tenant)", t2, camp2, 1); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatalf("seed walker: %v", err)
	}

	keys := testOTPKeys(t)
	r := chi.NewRouter()
	mountAPI(r, auth.Deps{DB: db.Bind(app), OTP: keys}, adminauth.Deps{}, routes.Deps{}, nil, "", features.Switches{LiveLocation: true})
	headers := map[int64]http.Header{}
	for _, p := range []isolation.Principal{a, b, c} {
		install := "stwalk-" + strings.ToLower(rand.Text())
		tok, err := studentOTPSignIn(ctx, r, keys, inPlat, p.Tenant, p.IDs[isolation.Student], install)
		if err != nil {
			t.Fatalf("sign-in %s: %v", p.Name, err)
		}
		headers[p.Guardian] = http.Header{"Authorization": {"Bearer " + tok}, auth.InstallHeader: {install}}
	}
	w := isolation.Walk{
		API:     httpx.NewSpecAPI(apiTitle, apiVersion),
		Handler: r,
		Prefixes: []string{
			"/api/student/me",
			"/api/student/home",
			"/api/student/trips",
			"/api/student/live",
			"/api/student/absences",
			"/api/student/announcements",
			"/api/student/notifications",
		},
		Me:     a,
		Others: []isolation.Principal{b, c},
		NoIDs: map[string]string{
			"student-me":             "returns Principal from session only",
			"student-home":           "scoped strictly to session StudentID",
			"student-absences":       "filtered by session StudentID",
			"student-absence-create": "writes only for session StudentID",
			"student-notifications":  "filtered by session StudentID",
		},
		Bodies: map[string]isolation.Body{
			"student-absence-create": {Kinds: []isolation.Kind{}, Make: func(_ isolation.IDs) any {
				day := time.Now().In(clock.IST).AddDate(0, 0, 4).Format(time.DateOnly)
				return map[string]any{"date": day, "direction": "both"}
			}},
		},
		Auth: func(p isolation.Principal) http.Header { return headers[p.Guardian].Clone() },
	}
	registerAPI(w.API)
	if problems := w.Check(ctx); len(problems) > 0 {
		t.Fatalf("student scope walker:\n%s", strings.Join(problems, "\n"))
	}

	// Also walk every non-student OpenAPI operation with student A's session and assert refusal.
	allowedNonStudent := map[string]bool{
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
	doc := w.API.OpenAPI()
	for pth, item := range doc.Paths {
		if strings.HasPrefix(pth, "/api/student/") {
			continue
		}
		for _, m := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
			var hasOp bool
			switch m {
			case http.MethodGet:
				hasOp = item.Get != nil
			case http.MethodPost:
				hasOp = item.Post != nil
			case http.MethodPut:
				hasOp = item.Put != nil
			case http.MethodPatch:
				hasOp = item.Patch != nil
			case http.MethodDelete:
				hasOp = item.Delete != nil
			}
			if !hasOp || allowedNonStudent[m+" "+pth] {
				continue
			}
			concrete := strings.NewReplacer("{id}", "1", "{route_id}", "1", "{package_id}", "1", "{card_id}", "1", "{user_id}", "1").Replace(pth)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, reqWithAuth(m, concrete, nil, headers[a.Guardian]))
			if !refused[rec.Code] {
				t.Fatalf("student session allowed on %s %s: status=%d body=%s", m, pth, rec.Code, rec.Body.String())
			}
		}
	}
}
