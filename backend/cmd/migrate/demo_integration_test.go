//go:build integration

package main

import (
	"crypto/rand"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/admin/adminauth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/argon2id"
)

// Two demo schools seeded side by side: each holds the planned shape, every row it made carries its own tenant,
// a second run changes nothing, the history has no photos, and the shared password and PIN verify.
// (Run on the platform role, BYPASSRLS like sf_owner; runSeed itself insists on sf_owner and staging.)
func TestSeedDemo(t *testing.T) {
	url := os.Getenv("TEST_PLATFORM_URL")
	if url == "" {
		t.Skip("TEST_PLATFORM_URL not set")
	}
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })
	pwHash, err := argon2id.Hash("demo-password-123")
	if err != nil {
		t.Fatal(err)
	}
	pinHash, err := argon2id.Hash("042917")
	if err != nil {
		t.Fatal(err)
	}
	// Wednesday 16 Dec 2026, 10:00 IST: the history is 9–11 and 14–15 Dec.
	now := time.Date(2026, 12, 16, 4, 30, 0, 0, time.UTC)

	var ids []int64
	for range 2 {
		code := "demo-it-" + strings.ToLower(rand.Text()[:8])
		sum, err := seedDemo(ctx, conn, code, now, pwHash, pinHash)
		if err != nil {
			t.Fatal(err)
		}
		if !sum.Created || sum.Students != 64 || sum.Trips != 40 || sum.Days != 5 {
			t.Fatalf("%s: %+v", code, sum)
		}
		again, err := seedDemo(ctx, conn, code, now, pwHash, pinHash)
		if err != nil || again.Created || again.TenantID != sum.TenantID {
			t.Fatalf("second run: %+v %v", again, err)
		}
		ids = append(ids, sum.TenantID)

		var n struct {
			campuses, buses, routes, stops, staff, crew, guardians, boardings, photos, absences, alerts,
			open, incidents, requests, announcements, dates int
		}
		if err := conn.QueryRow(ctx, `SELECT
			(SELECT count(*) FROM campuses WHERE tenant_id = $1),
			(SELECT count(*) FROM vehicles WHERE tenant_id = $1),
			(SELECT count(*) FROM routes WHERE tenant_id = $1),
			(SELECT count(*) FROM stops WHERE tenant_id = $1),
			(SELECT count(*) FROM users WHERE tenant_id = $1 AND password_hash IS NOT NULL),
			(SELECT count(*) FROM crew WHERE tenant_id = $1),
			(SELECT count(*) FROM guardians WHERE tenant_id = $1),
			(SELECT count(*) FROM boardings WHERE tenant_id = $1),
			(SELECT count(*) FROM boardings WHERE tenant_id = $1 AND photo_file_id IS NOT NULL),
			(SELECT count(*) FROM absences WHERE tenant_id = $1),
			(SELECT count(*) FROM alerts WHERE tenant_id = $1),
			(SELECT count(*) FROM alerts WHERE tenant_id = $1 AND status = 'open'),
			(SELECT count(*) FROM incidents WHERE tenant_id = $1),
			(SELECT count(*) FROM requests WHERE tenant_id = $1),
			(SELECT count(*) FROM announcements WHERE tenant_id = $1),
			(SELECT count(DISTINCT service_date) FROM trips WHERE tenant_id = $1
			   AND service_date IN ('2026-12-09','2026-12-10','2026-12-11','2026-12-14','2026-12-15'))`,
			sum.TenantID).Scan(&n.campuses, &n.buses, &n.routes, &n.stops, &n.staff, &n.crew, &n.guardians,
			&n.boardings, &n.photos, &n.absences, &n.alerts, &n.open, &n.incidents, &n.requests, &n.announcements,
			&n.dates); err != nil {
			t.Fatal(err)
		}
		// 64 riders × 2 trips × 2 events × 5 days, minus 2 absent riders a day (4 events each), minus the one missed
		// alight of the not_dropped alert.
		if n.campuses != 2 || n.buses != 4 || n.routes != 8 || n.stops != 40 || n.staff != 4 || n.crew != 8 ||
			n.boardings != 64*2*2*5-2*4*5-1 || n.boardings != sum.Boardings || n.photos != 0 || n.absences != 11 ||
			n.alerts != 5 || n.open != 1 || n.incidents != 3 || n.requests != 4 || n.announcements != 3 ||
			n.dates != 5 || n.guardians != sum.Guardians {
			t.Fatalf("%s: counts %+v (summary %+v)", code, n, sum)
		}

		// Siblings share both parents: no child lacks a guardian linked to a sibling with the same primary guardian.
		var unlinked int
		if err := conn.QueryRow(ctx, `SELECT count(*) FROM student_guardians a
			JOIN student_guardians p1 ON p1.tenant_id = a.tenant_id AND p1.student_id = a.student_id AND p1.is_primary
			JOIN student_guardians p2 ON p2.tenant_id = a.tenant_id AND p2.guardian_id = p1.guardian_id AND p2.is_primary
			  AND p2.student_id <> a.student_id
			WHERE a.tenant_id = $1 AND NOT EXISTS (SELECT 1 FROM student_guardians b WHERE b.tenant_id = a.tenant_id
			  AND b.student_id = p2.student_id AND b.guardian_id = a.guardian_id)`, sum.TenantID).Scan(&unlinked); err != nil {
			t.Fatal(err)
		}
		if unlinked != 0 {
			t.Fatalf("%d guardian links missing on siblings", unlinked)
		}
		// The not_dropped alert's rider has no alight on that trip.
		var contradict int
		if err := conn.QueryRow(ctx, `SELECT count(*) FROM alerts a JOIN boardings b ON b.tenant_id = a.tenant_id
			AND b.trip_id = a.trip_id AND b.student_id = a.student_id AND b.kind = 'alight'
			WHERE a.tenant_id = $1 AND a.kind = 'not_dropped'`, sum.TenantID).Scan(&contradict); err != nil {
			t.Fatal(err)
		}
		if contradict != 0 {
			t.Fatal("the not_dropped rider has an alight boarding")
		}

		// The shared secrets verify against what was stored.
		var pw, pin string
		if err := conn.QueryRow(ctx, `SELECT
			(SELECT password_hash FROM users WHERE tenant_id = $1 AND mobile = '9800000001'),
			(SELECT pin_hash FROM users WHERE tenant_id = $1 AND mobile = '9800000101')`, sum.TenantID).
			Scan(&pw, &pin); err != nil {
			t.Fatal(err)
		}
		if ok, err := argon2id.Verify("demo-password-123", pw); err != nil || !ok {
			t.Fatalf("owner password does not verify: %v", err)
		}
		if ok, err := argon2id.Verify("042917", pin); err != nil || !ok {
			t.Fatalf("driver PIN does not verify: %v", err)
		}
	}

	// Nothing either school made points at the other: every trip's route, student's stop and boarding's trip is
	// in the same school (the composite FKs enforce it; this proves the seed named the right tenant).
	var cross int
	if err := conn.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM boardings b JOIN trips t ON t.id = b.trip_id WHERE b.tenant_id = ANY($1)
		   AND t.tenant_id <> b.tenant_id) +
		(SELECT count(*) FROM students s JOIN stops st ON st.id = s.to_stop_id WHERE s.tenant_id = ANY($1)
		   AND st.tenant_id <> s.tenant_id) +
		(SELECT count(*) FROM requests r JOIN guardians g ON g.id = r.guardian_id WHERE r.tenant_id = ANY($1)
		   AND g.tenant_id <> r.tenant_id)`, ids).Scan(&cross); err != nil {
		t.Fatal(err)
	}
	if cross != 0 {
		t.Fatalf("%d rows cross between the two demo schools", cross)
	}
}

// The marker can't be written, and the seed's guard refuses, while a real school exists — also one still in trial.
func TestStagingGuardRefusesLiveSchool(t *testing.T) {
	url := os.Getenv("TEST_PLATFORM_URL")
	if url == "" {
		t.Skip("TEST_PLATFORM_URL not set")
	}
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })
	code := "live-it-" + strings.ToLower(rand.Text()[:8])
	if _, err := conn.Exec(ctx, `INSERT INTO tenants (code, legal_name, display_name, short_name, state_code,
		contact_name, contact_mobile, status) VALUES ($1, 'Live', 'Live', 'Live', '24', 'X', '9000000000', 'trial')`,
		code); err != nil {
		t.Fatal(err)
	}
	if err := markStaging(ctx, conn); err == nil || !strings.Contains(err.Error(), "live (real, not cancelled) school") {
		t.Fatalf("markStaging with a live school: %v", err)
	}
	if err := stagingGuard(ctx, conn); err == nil {
		t.Fatal("stagingGuard passed with a live school")
	}
	// The seed never writes into a real school that happens to have the demo code.
	if _, err := seedDemo(ctx, conn, code, time.Now(), "x", "y"); err == nil || !strings.Contains(err.Error(), "not a demo") {
		t.Fatalf("seedDemo over a real school: %v", err)
	}
	if _, err := seedUniversityDemo(ctx, conn, code, time.Now(), "x", "y"); err == nil || !strings.Contains(err.Error(), "not a demo") {
		t.Fatalf("seedUniversityDemo over a real school: %v", err)
	}
}

// TestSeedUniversityDemo verifies M8R.37: two UGC university demo tenants seeded side by side with
// institution_kind = 'university', student_login_enabled + student_self_absence, 32 app_access students with
// 10-digit mobiles and 24-hex UHF EPC cards, standing by_student self-absence, zero photos, idempotency, and
// strict tenant isolation.
func TestSeedUniversityDemo(t *testing.T) {
	url := os.Getenv("TEST_PLATFORM_URL")
	if url == "" {
		t.Skip("TEST_PLATFORM_URL not set")
	}
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })
	pwHash, err := argon2id.Hash("demo-password-123")
	if err != nil {
		t.Fatal(err)
	}
	pinHash, err := argon2id.Hash("042917")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 16, 4, 30, 0, 0, time.UTC)

	var ids []int64
	for range 2 {
		code := "demo-uni-it-" + strings.ToLower(rand.Text()[:8])
		sum, err := seedUniversityDemo(ctx, conn, code, now, pwHash, pinHash)
		if err != nil {
			t.Fatal(err)
		}
		if !sum.Created || sum.Students != 32 || sum.Trips != 20 || sum.Days != 5 {
			t.Fatalf("%s: %+v", code, sum)
		}
		again, err := seedUniversityDemo(ctx, conn, code, now, pwHash, pinHash)
		if err != nil || again.Created || again.TenantID != sum.TenantID {
			t.Fatalf("second run: %+v %v", again, err)
		}
		ids = append(ids, sum.TenantID)

		var kind, board string
		var loginOn, selfAbsOn bool
		var appStudents, epc24Cards, selfAbsences, photos, openAlerts int
		if err := conn.QueryRow(ctx, `SELECT
			t.institution_kind, coalesce(t.board, ''),
			ts.student_login_enabled, ts.student_self_absence,
			(SELECT count(*) FROM students s WHERE s.tenant_id = t.id AND s.app_access AND s.mobile ~ '^92000[0-9]{5}$'),
			(SELECT count(*) FROM rfid_cards rc WHERE rc.tenant_id = t.id AND length(rc.uid) = 24),
			(SELECT count(*) FROM absences a WHERE a.tenant_id = t.id AND a.by_student AND a.guardian_id IS NULL),
			(SELECT count(*) FROM boardings b WHERE b.tenant_id = t.id AND b.photo_file_id IS NOT NULL),
			(SELECT count(*) FROM alerts al WHERE al.tenant_id = t.id AND al.status = 'open')
			FROM tenants t JOIN tenant_settings ts ON ts.tenant_id = t.id
			WHERE t.id = $1`, sum.TenantID).Scan(&kind, &board, &loginOn, &selfAbsOn, &appStudents, &epc24Cards,
			&selfAbsences, &photos, &openAlerts); err != nil {
			t.Fatal(err)
		}
		if kind != "university" || board != "UGC" || !loginOn || !selfAbsOn ||
			appStudents != 32 || epc24Cards != 32 || selfAbsences != 1 || photos != 0 || openAlerts != 1 {
			t.Fatalf("%s university shape wrong: kind=%s board=%s login=%v selfAbs=%v appStudents=%d epc24=%d selfAbsences=%d photos=%d open=%d",
				code, kind, board, loginOn, selfAbsOn, appStudents, epc24Cards, selfAbsences, photos, openAlerts)
		}
	}

	var cross int
	if err := conn.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM boardings b JOIN trips t ON t.id = b.trip_id WHERE b.tenant_id = ANY($1)
		   AND t.tenant_id <> b.tenant_id) +
		(SELECT count(*) FROM students s JOIN stops st ON st.id = s.to_stop_id WHERE s.tenant_id = ANY($1)
		   AND st.tenant_id <> s.tenant_id)`, ids).Scan(&cross); err != nil {
		t.Fatal(err)
	}
	if cross != 0 {
		t.Fatalf("%d cross-tenant rows in university demo", cross)
	}
}

// TestRefreshDemoLive verifies that refreshDemoLive switches live_location on, installs 4-antenna online simulator
// units, starts today's morning trips even on a Sunday, populates vehicle_live with fixes newer than trip start,
// stays idempotent on repeat runs, and preserves two-school tenant isolation.
func TestRefreshDemoLive(t *testing.T) {
	url := os.Getenv("TEST_PLATFORM_URL")
	if url == "" {
		t.Skip("TEST_PLATFORM_URL not set")
	}
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })
	pwHash, err := argon2id.Hash("demo-password-123")
	if err != nil {
		t.Fatal(err)
	}
	pinHash, err := argon2id.Hash("042917")
	if err != nil {
		t.Fatal(err)
	}
	// Sunday 27 Dec 2026, 13:15 IST = 07:45 UTC.
	sunday := time.Date(2026, 12, 27, 7, 45, 0, 0, time.UTC)

	k12Code := "demo-live-" + strings.ToLower(rand.Text()[:8])
	uniCode := "demo-uni-live-" + strings.ToLower(rand.Text()[:8])
	k12, err := seedDemo(ctx, conn, k12Code, sunday, pwHash, pinHash)
	if err != nil {
		t.Fatal(err)
	}
	uni, err := seedUniversityDemo(ctx, conn, uniCode, sunday, pwHash, pinHash)
	if err != nil {
		t.Fatal(err)
	}

	for range 2 { // idempotent across re-runs
		if err := refreshDemoLive(ctx, conn, k12.TenantID, sunday, pwHash); err != nil {
			t.Fatalf("refreshDemoLive k12: %v", err)
		}
		if err := refreshDemoLive(ctx, conn, uni.TenantID, sunday, pwHash); err != nil {
			t.Fatalf("refreshDemoLive uni: %v", err)
		}
	}

	for _, tc := range []struct {
		name     string
		tenantID int64
		wantBus  int
	}{
		{"k12", k12.TenantID, 4},
		{"uni", uni.TenantID, 2},
	} {
		var liveOn bool
		var units, startedTrips, liveFixes, liveBoardings int
		if err := conn.QueryRow(ctx, `SELECT
			(SELECT live_location FROM tenant_settings WHERE tenant_id = $1),
			(SELECT count(*) FROM bus_units WHERE tenant_id = $1 AND status = 'installed'
			   AND coalesce(last_status->>'online' = 'true', false)),
			(SELECT count(*) FROM trips WHERE tenant_id = $1 AND status = 'started' AND service_date = '2026-12-27'),
			(SELECT count(*) FROM vehicle_live vl JOIN trips tr ON tr.tenant_id = vl.tenant_id AND tr.id = vl.trip_id
			   WHERE vl.tenant_id = $1 AND vl.online AND vl.at >= tr.started_at),
			(SELECT count(*) FROM boardings WHERE tenant_id = $1 AND source_key LIKE 'demo-live:%')`,
			tc.tenantID).Scan(&liveOn, &units, &startedTrips, &liveFixes, &liveBoardings); err != nil {
			t.Fatal(err)
		}
		if !liveOn || units != tc.wantBus || startedTrips != tc.wantBus || liveFixes != tc.wantBus || liveBoardings == 0 {
			t.Fatalf("%s live state wrong: liveOn=%v units=%d started=%d fixes=%d boardings=%d (want %d buses)",
				tc.name, liveOn, units, startedTrips, liveFixes, liveBoardings, tc.wantBus)
		}
	}
}

// TestSeedStagingAdmin verifies M12.0: admin@staging.sumarg.previasoftwares.com is seeded idempotently in
// platform_users as an active superadmin.
func TestSeedStagingAdmin(t *testing.T) {
	url := os.Getenv("TEST_PLATFORM_URL")
	if url == "" {
		t.Skip("TEST_PLATFORM_URL not set")
	}
	ctx := t.Context()
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })

	first, err := seedStagingAdmin(ctx, conn)
	if err != nil {
		t.Fatalf("first seedStagingAdmin: %v", err)
	}
	second, err := seedStagingAdmin(ctx, conn)
	if err != nil {
		t.Fatalf("second seedStagingAdmin: %v", err)
	}
	if first.ID != second.ID || first.Email != StagingAdminEmail || first.Role != adminauth.RoleSuperadmin {
		t.Fatalf("unexpected staging admin rows: first=%+v second=%+v", first, second)
	}

	var count int
	var role string
	var active bool
	if err := conn.QueryRow(ctx, `SELECT count(*), min(role), bool_and(is_active)
		FROM platform_users WHERE email = $1`, StagingAdminEmail).Scan(&count, &role, &active); err != nil {
		t.Fatal(err)
	}
	if count != 1 || role != adminauth.RoleSuperadmin || !active {
		t.Fatalf("platform_users staging admin: count=%d role=%q active=%v", count, role, active)
	}
}
