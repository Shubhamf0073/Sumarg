//go:build integration

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/platformq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/settings"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/money"
)

func decodeSettings(t *testing.T, r resp) settings.Settings {
	t.Helper()
	var s settings.Settings
	if err := json.Unmarshal([]byte(r.raw), &s); err != nil {
		t.Fatalf("decode settings (%s): %v", r.raw, err)
	}
	return s
}

func assertSettingsEqual(t *testing.T, label string, got, want settings.Settings) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s: settings = %+v, want %+v", label, got, want)
	}
}

func assertDefaultSettings(t *testing.T, label string, got settings.Settings) {
	t.Helper()
	assertSettingsEqual(t, label, got, settings.Settings{
		Version:                    1,
		ApproachMinutes:            5,
		DelayAlertMinutes:          10,
		SpeedLimitKmph:             40,
		SchoolDays:                 []int32{1, 2, 3, 4, 5},
		NotifyTripStarted:          true,
		NotifyApproaching:          true,
		NotifyBoarded:              true,
		NotifyAlighted:             true,
		NotifyArrivedSchool:        true,
		NotifyDelay:                true,
		SMSFallback:                false,
		PositionRetentionDays:      30,
		PhotoRetentionDays:         30,
		StudentLoginEnabled:        false,
		StudentSelfAbsence:         false,
		WorkOrderApprovalPaise:     money.Paise(500000),
		DefaultServiceIntervalDays: 90,
		DefaultServiceIntervalKm:   5000,
		LiveLocation:               false,
		PhotoOnTap:                 false,
	})
}

// TestSchoolSettingsFullTwoSchools verifies M12.1 full school settings across two schools:
// default read, role/campus/read-only permissions, full & partial updates, optimistic locking (409),
// bounds validation (422), two-school isolation, immediate photo retention shortening, and audit diffs.
func TestSchoolSettingsFullTwoSchools(t *testing.T) {
	e, a, b := newAuthEnv(t)
	oa, ob := e.owner(t, a), e.owner(t, b)
	mainA := e.campusOf(t, a)
	campusAdminA := e.staffSession(t, a, "admin", &mainA)
	tmA := e.staffSession(t, a, "transport_manager", nil)

	// 1. Default Read & Role/Campus Permissions.
	r := e.do(t, schoolCall(oa, http.MethodGet, settings.Path, nil))
	wantCode(t, "owner A GET defaults", r, http.StatusOK, "")
	assertDefaultSettings(t, "owner A defaults", decodeSettings(t, r))

	r = e.do(t, schoolCall(campusAdminA, http.MethodGet, settings.Path, nil))
	wantCode(t, "campus admin A GET defaults", r, http.StatusOK, "")
	assertDefaultSettings(t, "campus admin A defaults", decodeSettings(t, r))

	wantCode(t, "campus admin A PATCH denied",
		e.do(t, schoolCall(campusAdminA, http.MethodPatch, settings.Path, map[string]any{"approach_minutes": 7})),
		http.StatusForbidden, "")

	wantCode(t, "transport_manager A GET denied",
		e.do(t, schoolCall(tmA, http.MethodGet, settings.Path, nil)),
		http.StatusForbidden, "")
	wantCode(t, "transport_manager A PATCH denied",
		e.do(t, schoolCall(tmA, http.MethodPatch, settings.Path, map[string]any{"approach_minutes": 7})),
		http.StatusForbidden, "")

	// Suspended / read-only tenant gets 423 on PATCH without mutating settings or audit_log.
	e.exec(t, `UPDATE tenants SET status = 'suspended' WHERE id = $1`, a.id)
	wantCode(t, "suspended A GET allowed",
		e.do(t, schoolCall(oa, http.MethodGet, settings.Path, nil)),
		http.StatusOK, "")
	wantCode(t, "suspended A PATCH locked",
		e.do(t, schoolCall(oa, http.MethodPatch, settings.Path, map[string]any{"approach_minutes": 7})),
		http.StatusLocked, "tenant_read_only")
	var auditCount int
	e.q(t, `SELECT count(*) FROM audit_log WHERE tenant_id = $1 AND action = 'settings.updated'`, &auditCount, a.id)
	if auditCount != 0 {
		t.Fatalf("suspended PATCH created %d audit rows, want 0", auditCount)
	}
	e.exec(t, `UPDATE tenants SET status = 'active' WHERE id = $1`, a.id)

	// 2. Full & Partial Updates + Optimistic Lock (409 settings_changed) + Bounds (422).
	fullPatch := map[string]any{
		"version":                       1,
		"approach_minutes":              8,
		"delay_alert_minutes":           15,
		"speed_limit_kmph":              55,
		"school_days":                   []int{6, 1, 3},
		"notify_trip_started":           false,
		"notify_approaching":            true,
		"notify_boarded":                false,
		"notify_alighted":               true,
		"notify_arrived_school":         false,
		"notify_delay":                  true,
		"sms_fallback":                  false,
		"position_retention_days":       45,
		"photo_retention_days":          20,
		"work_order_approval_paise":     750000,
		"default_service_interval_days": 60,
		"default_service_interval_km":   3000,
	}
	r = e.do(t, schoolCall(oa, http.MethodPatch, settings.Path, fullPatch))
	wantCode(t, "owner A full PATCH", r, http.StatusOK, "")
	gotV2 := decodeSettings(t, r)
	wantV2 := settings.Settings{
		Version:                    2,
		ApproachMinutes:            8,
		DelayAlertMinutes:          15,
		SpeedLimitKmph:             55,
		SchoolDays:                 []int32{1, 3, 6},
		NotifyTripStarted:          false,
		NotifyApproaching:          true,
		NotifyBoarded:              false,
		NotifyAlighted:             true,
		NotifyArrivedSchool:        false,
		NotifyDelay:                true,
		SMSFallback:                false,
		PositionRetentionDays:      45,
		PhotoRetentionDays:         20,
		StudentLoginEnabled:        false,
		StudentSelfAbsence:         false,
		WorkOrderApprovalPaise:     money.Paise(750000),
		DefaultServiceIntervalDays: 60,
		DefaultServiceIntervalKm:   3000,
		LiveLocation:               false,
		PhotoOnTap:                 false,
	}
	assertSettingsEqual(t, "full PATCH", gotV2, wantV2)

	// Stale version returns 409 settings_changed and leaves version 2 untouched.
	wantCode(t, "stale version PATCH",
		e.do(t, schoolCall(oa, http.MethodPatch, settings.Path, map[string]any{
			"version":          1,
			"approach_minutes": 12,
		})),
		http.StatusConflict, "settings_changed")
	r = e.do(t, schoolCall(oa, http.MethodGet, settings.Path, nil))
	wantCode(t, "GET after stale 409", r, http.StatusOK, "")
	if afterStale := decodeSettings(t, r); afterStale.Version != 2 || afterStale.ApproachMinutes != 8 {
		t.Fatalf("stale 409 mutated settings: %+v", afterStale)
	}

	// Partial PATCH with version 2 updates only sms_fallback and preserves everything else.
	r = e.do(t, schoolCall(oa, http.MethodPatch, settings.Path, map[string]any{
		"version":      2,
		"sms_fallback": true,
	}))
	wantCode(t, "partial PATCH sms_fallback", r, http.StatusOK, "")
	gotV3 := decodeSettings(t, r)
	wantV3 := wantV2
	wantV3.Version = 3
	wantV3.SMSFallback = true
	assertSettingsEqual(t, "partial PATCH", gotV3, wantV3)

	// Out-of-range inputs return 400 validation_failed (or 422 value_invalid for school_days element range)
	// and leave version 3 untouched.
	badInputs := []struct {
		name   string
		body   map[string]any
		status int
		code   string
	}{
		{"approach_minutes=0", map[string]any{"approach_minutes": 0}, http.StatusBadRequest, "validation_failed"},
		{"delay_alert_minutes=2", map[string]any{"delay_alert_minutes": 2}, http.StatusBadRequest, "validation_failed"},
		{"speed_limit_kmph=99", map[string]any{"speed_limit_kmph": 99}, http.StatusBadRequest, "validation_failed"},
		{"school_days=[]", map[string]any{"school_days": []int{}}, http.StatusBadRequest, "validation_failed"},
		{"school_days=[8]", map[string]any{"school_days": []int{8}}, http.StatusUnprocessableEntity, "value_invalid"},
		{"position_retention_days=3", map[string]any{"position_retention_days": 3}, http.StatusBadRequest, "validation_failed"},
		{"photo_retention_days=0", map[string]any{"photo_retention_days": 0}, http.StatusBadRequest, "validation_failed"},
		{"work_order_approval_paise=-1", map[string]any{"work_order_approval_paise": -1}, http.StatusBadRequest, "validation_failed"},
		{"work_order_approval_paise=100000000000", map[string]any{"work_order_approval_paise": int64(100_000_000_000)}, http.StatusBadRequest, "validation_failed"},
		{"default_service_interval_days=3", map[string]any{"default_service_interval_days": 3}, http.StatusBadRequest, "validation_failed"},
		{"default_service_interval_km=100", map[string]any{"default_service_interval_km": 100}, http.StatusBadRequest, "validation_failed"},
	}
	for _, tc := range badInputs {
		wantCode(t, "invalid "+tc.name,
			e.do(t, schoolCall(oa, http.MethodPatch, settings.Path, tc.body)),
			tc.status, tc.code)
	}
	r = e.do(t, schoolCall(oa, http.MethodGet, settings.Path, nil))
	wantCode(t, "GET after invalid inputs", r, http.StatusOK, "")
	if afterBad := decodeSettings(t, r); afterBad.Version != 3 {
		t.Fatalf("invalid inputs bumped version to %d, want 3", afterBad.Version)
	}

	// 3. Two-School Isolation, Immediate Photo Retention Shortening & Audit Diff.
	var fileA1, fileA2, fileB1 int64
	e.q(t, `INSERT INTO files (tenant_id, kind, storage_key, content_type, bytes, sha256, created_at, expires_at)
		VALUES ($1, 'boarding_photo', $2, 'image/jpeg', 1234, '\x01020304', now(), now() + interval '30 days')
		RETURNING id`, &fileA1, a.id, fmt.Sprintf("%d/boarding_photo/2026-11-21/a1.jpg", a.id))
	e.q(t, `INSERT INTO files (tenant_id, kind, storage_key, content_type, bytes, sha256, created_at, expires_at)
		VALUES ($1, 'incident_photo', $2, 'image/jpeg', 2345, '\x05060708', now(), now() + interval '30 days')
		RETURNING id`, &fileA2, a.id, fmt.Sprintf("%d/incident_photo/2026-11-21/a2.jpg", a.id))
	e.q(t, `INSERT INTO files (tenant_id, kind, storage_key, content_type, bytes, sha256, created_at, expires_at)
		VALUES ($1, 'boarding_photo', $2, 'image/jpeg', 3456, '\x090a0b0c', now(), now() + interval '30 days')
		RETURNING id`, &fileB1, b.id, fmt.Sprintf("%d/boarding_photo/2026-11-21/b1.jpg", b.id))

	r = e.do(t, schoolCall(oa, http.MethodPatch, settings.Path, map[string]any{
		"version":              3,
		"photo_retention_days": 5,
	}))
	wantCode(t, "shorten A photo retention", r, http.StatusOK, "")
	gotV4 := decodeSettings(t, r)
	if gotV4.Version != 4 || gotV4.PhotoRetentionDays != 5 {
		t.Fatalf("shortened PATCH = %+v, want version 4 and photo_retention_days 5", gotV4)
	}

	// Verify School A photos shortened to <= created_at + 5 days, while School B photo remains at ~30 days.
	for _, fid := range []int64{fileA1, fileA2} {
		var createdAt, expiresAt time.Time
		e.q(t, `SELECT created_at FROM files WHERE id = $1`, &createdAt, fid)
		e.q(t, `SELECT expires_at FROM files WHERE id = $1`, &expiresAt, fid)
		limit := createdAt.Add(5*24*time.Hour + time.Second)
		if expiresAt.After(limit) {
			t.Fatalf("file %d expires_at = %s, want <= %s", fid, expiresAt, limit)
		}
	}
	var createdB, expiresB time.Time
	e.q(t, `SELECT created_at FROM files WHERE id = $1`, &createdB, fileB1)
	e.q(t, `SELECT expires_at FROM files WHERE id = $1`, &expiresB, fileB1)
	minB := createdB.Add(29 * 24 * time.Hour)
	if expiresB.Before(minB) {
		t.Fatalf("School B file %d expires_at shortened to %s, want >= %s", fileB1, expiresB, minB)
	}

	// Verify School B settings are 100% untouched.
	r = e.do(t, schoolCall(ob, http.MethodGet, settings.Path, nil))
	wantCode(t, "owner B GET untouched defaults", r, http.StatusOK, "")
	assertDefaultSettings(t, "owner B untouched", decodeSettings(t, r))

	// Verify School A audit_log contains settings.updated with before/after diff and photos_shortened = 2.
	var changesRaw string
	e.q(t, `SELECT changes::text FROM audit_log
		WHERE tenant_id = $1 AND action = 'settings.updated' AND entity = 'tenant_settings' AND entity_id = $1
		ORDER BY id DESC LIMIT 1`, &changesRaw, a.id)
	var changes struct {
		Before struct {
			PhotoRetentionDays int32 `json:"photo_retention_days"`
		} `json:"before"`
		After struct {
			PhotoRetentionDays int32 `json:"photo_retention_days"`
		} `json:"after"`
		PhotosShortened int64 `json:"photos_shortened"`
	}
	if err := json.Unmarshal([]byte(changesRaw), &changes); err != nil {
		t.Fatalf("decode audit changes %q: %v", changesRaw, err)
	}
	if changes.Before.PhotoRetentionDays != 20 || changes.After.PhotoRetentionDays != 5 || changes.PhotosShortened != 2 {
		t.Fatalf("audit changes = %+v (raw: %s), want before=20 after=5 photos_shortened=2", changes, changesRaw)
	}

	// 4. Calendar SetSchoolDays bumps tenant_settings.version so a stale /settings PATCH returns 409 settings_changed.
	wantCode(t, "calendar PUT school-days",
		e.do(t, schoolCall(oa, http.MethodPut, schoolDaysPath, map[string]any{"school_days": []int{1, 2, 3, 4, 5, 6}})),
		http.StatusOK, "")
	wantCode(t, "stale /settings PATCH after calendar update",
		e.do(t, schoolCall(oa, http.MethodPatch, settings.Path, map[string]any{
			"version":          4,
			"approach_minutes": 9,
		})),
		http.StatusConflict, "settings_changed")
	r = e.do(t, schoolCall(oa, http.MethodGet, settings.Path, nil))
	wantCode(t, "GET after calendar update", r, http.StatusOK, "")
	if afterCal := decodeSettings(t, r); afterCal.Version != 5 || !reflect.DeepEqual(afterCal.SchoolDays, []int32{1, 2, 3, 4, 5, 6}) {
		t.Fatalf("after calendar update = %+v, want version 5 and school_days [1 2 3 4 5 6]", afterCal)
	}
}

// TestSchoolSettingsNotificationSwitchesTwoSchools proves that notify_trip_started, notify_arrived_school, and
// notify_delay switches saved via PATCH /api/school/settings gate every tenantq and platformq guardian producer
// independently per school (School A off → 0 queued, School B on → expected rows queued).
func TestSchoolSettingsNotificationSwitchesTwoSchools(t *testing.T) {
	e, a, b := newAuthEnv(t)
	oa := e.owner(t, a)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)

	// Disable the three switches on School A; leave School B on defaults (all true).
	wantCode(t, "owner A disable notification switches",
		e.do(t, schoolCall(oa, http.MethodPatch, settings.Path, map[string]any{
			"notify_trip_started":   false,
			"notify_arrived_school": false,
			"notify_delay":          false,
		})),
		http.StatusOK, "")

	type fx struct {
		s                           school
		campusLat, campusLon        float64
		toTripApp, toTripUnit       int64
		toEndApp, toEndUnit         int64
		fromBoardApp, fromBoardUnit int64
		delayStopID                 int64
	}
	setup := func(s school, tag string) fx {
		t.Helper()
		x := fx{s: s}
		campus := e.campusOf(t, s)
		e.q(t, `SELECT lat FROM campuses WHERE id = $1`, &x.campusLat, campus)
		e.q(t, `SELECT lon FROM campuses WHERE id = $1`, &x.campusLon, campus)

		newBus := func(i int) (int64, int64) {
			var vid, uid int64
			e.q(t, `INSERT INTO vehicles (tenant_id, campus_id, reg_no, label, seats)
				VALUES ($1, $2, $3, $4, 30) RETURNING id`, &vid, s.id, campus, fmt.Sprintf("GJ01%s%s%04d", tag, tag, i), fmt.Sprintf("Bus %s-%d", tag, i))
			e.q(t, `INSERT INTO bus_units (uid, hw_rev, secret_hash, tenant_id, vehicle_id, status, allocated_at, installed_at)
				VALUES ($1, 'C1', 'x', $2, $3, 'installed', now() - interval '1 day', now() - interval '1 day') RETURNING id`,
				&uid, randomUID(t), s.id, vid)
			return vid, uid
		}
		newRoute := func(code, dir string, vid int64) (int64, int64) {
			var rid, sid int64
			e.q(t, `INSERT INTO routes (tenant_id, campus_id, code, name, direction, vehicle_id, planned_start)
				VALUES ($1, $2, $3, $3, $4, $5, '07:00'::time) RETURNING id`, &rid, s.id, campus, code, dir, vid)
			e.q(t, `INSERT INTO stops (tenant_id, route_id, seq, name, lat, lon, planned_offset_s)
				VALUES ($1, $2, 1, 'Stop 1', $3, $4, 600) RETURNING id`, &sid, s.id, rid, x.campusLat+0.01, x.campusLon)
			return rid, sid
		}
		newStudent := func(adm string, toRoute, toStop, fromRoute, fromStop *int64) int64 {
			var id int64
			e.q(t, `INSERT INTO students (tenant_id, campus_id, admission_no, name, class_name, to_route_id, to_stop_id, from_route_id, from_stop_id)
				VALUES ($1, $2, $3, $3, 'Grade 4', $4, $5, $6, $7) RETURNING id`,
				&id, s.id, campus, adm, toRoute, toStop, fromRoute, fromStop)
			g := e.guardian(t, s, randomMobile(t), true)
			e.exec(t, `INSERT INTO student_guardians (tenant_id, student_id, guardian_id, relation, is_primary)
				VALUES ($1, $2, $3, 'mother', true)`, s.id, id, g)
			return id
		}
		newTrip := func(rid, vid int64, status string, started, ended *time.Time) int64 {
			var tid int64
			e.q(t, `INSERT INTO trips (tenant_id, route_id, service_date, vehicle_id, status, started_at, ended_at)
				VALUES ($1, $2, (now() AT TIME ZONE 'Asia/Kolkata')::date, $3, $4, $5, $6) RETURNING id`,
				&tid, s.id, rid, vid, status, started, ended)
			return tid
		}
		newBoard := func(tid, sid int64, key string) int64 {
			var bid int64
			e.q(t, `INSERT INTO boardings (tenant_id, trip_id, student_id, kind, method, by_user_id, at, source_key)
				VALUES ($1, $2, $3, 'board', 'manual', $4, $5, $6) RETURNING id`,
				&bid, s.id, tid, sid, s.ownerID, now.Add(-5*time.Minute), key)
			return bid
		}

		// 1. to-school started (tenantq + DelayTripStops + QueueDelayPush)
		v1, u1 := newBus(1)
		r1, s1 := newRoute("TA-"+tag, "to_school", v1)
		x.delayStopID = s1
		newStudent("STA-"+tag, &r1, &s1, nil, nil)
		st1 := now.Add(-15 * time.Minute)
		x.toTripApp = newTrip(r1, v1, "started", &st1, nil)
		e.exec(t, `INSERT INTO vehicle_live (tenant_id, vehicle_id, unit_id, trip_id, at, lat, lon, online)
			VALUES ($1, $2, $3, $4, $5, $6, $7, true)`, s.id, v1, u1, x.toTripApp, now, x.campusLat+0.01, x.campusLon)

		// 2. to-school started (platformq)
		v2, _ := newBus(2)
		r2, s2 := newRoute("TU-"+tag, "to_school", v2)
		newStudent("STU-"+tag, &r2, &s2, nil, nil)
		x.toTripUnit = newTrip(r2, v2, "started", &st1, nil)

		// 3. from-school manual start (tenantq)
		v3, _ := newBus(3)
		r3, s3 := newRoute("FA-"+tag, "from_school", v3)
		kidFA := newStudent("SFA-"+tag, nil, nil, &r3, &s3)
		ftApp := newTrip(r3, v3, "started", &st1, nil)
		x.fromBoardApp = newBoard(ftApp, kidFA, tag+":fa")

		// 4. from-school unit start (platformq)
		v4, _ := newBus(4)
		r4, s4 := newRoute("FU-"+tag, "from_school", v4)
		kidFU := newStudent("SFU-"+tag, nil, nil, &r4, &s4)
		ftUnit := newTrip(r4, v4, "started", &st1, nil)
		x.fromBoardUnit = newBoard(ftUnit, kidFU, tag+":fu")

		// 5. to-school arrived (tenantq)
		v5, u5 := newBus(5)
		r5, s5 := newRoute("AA-"+tag, "to_school", v5)
		kidAA := newStudent("SAA-"+tag, &r5, &s5, nil, nil)
		endAt := now.Add(-2 * time.Minute)
		x.toEndApp = newTrip(r5, v5, "completed", &st1, &endAt)
		newBoard(x.toEndApp, kidAA, tag+":aa")
		e.exec(t, `INSERT INTO positions (tenant_id, unit_id, vehicle_id, trip_id, seq, at, lat, lon, speed_kmh)
			VALUES ($1, $2, $3, $4, 1, $5, $6, $7, 0)`, s.id, u5, v5, x.toEndApp, endAt.Add(-time.Minute), x.campusLat, x.campusLon)

		// 6. to-school arrived (platformq)
		v6, _ := newBus(6)
		r6, s6 := newRoute("AU-"+tag, "to_school", v6)
		kidAU := newStudent("SAU-"+tag, &r6, &s6, nil, nil)
		x.toEndUnit = newTrip(r6, v6, "completed", &st1, &endAt)
		newBoard(x.toEndUnit, kidAU, tag+":au")

		return x
	}

	A := setup(a, "A")
	B := setup(b, "B")

	run := func(x fx, want int64) {
		t.Helper()
		var n int64
		inTenant := func(label string, fn func(context.Context, *tenantq.Queries) (int64, error)) {
			t.Helper()
			if err := e.appDB.InTenant(ctx, x.s.id, func(tx pgx.Tx) error {
				var err error
				n, err = fn(ctx, tenantq.New(tx))
				return err
			}); err != nil {
				t.Fatalf("%s (tenant %d): %v", label, x.s.id, err)
			}
			if n != want {
				t.Fatalf("%s (tenant %d) queued %d, want %d", label, x.s.id, n, want)
			}
		}
		inPlat := func(label string, fn func(context.Context, *platformq.Queries) (int64, error)) {
			t.Helper()
			if err := e.plat(ctx, func(tx pgx.Tx) error {
				var err error
				n, err = fn(ctx, platformq.New(tx))
				return err
			}); err != nil {
				t.Fatalf("%s (tenant %d): %v", label, x.s.id, err)
			}
			if n != want {
				t.Fatalf("%s (tenant %d) queued %d, want %d", label, x.s.id, n, want)
			}
		}

		inTenant("QueueTripStarted", func(ctx context.Context, q *tenantq.Queries) (int64, error) {
			return q.QueueTripStarted(ctx, x.toTripApp)
		})
		inPlat("QueueTripStartedPlatform", func(ctx context.Context, q *platformq.Queries) (int64, error) {
			return q.QueueTripStartedPlatform(ctx, x.s.id, x.toTripUnit)
		})
		inTenant("QueueManualFromSchoolStarted", func(ctx context.Context, q *tenantq.Queries) (int64, error) {
			return q.QueueManualFromSchoolStarted(ctx, x.fromBoardApp)
		})
		inPlat("QueueFromSchoolStarted", func(ctx context.Context, q *platformq.Queries) (int64, error) {
			return q.QueueFromSchoolStarted(ctx, x.s.id, x.fromBoardUnit)
		})
		inTenant("QueueArrivedSchool", func(ctx context.Context, q *tenantq.Queries) (int64, error) {
			return q.QueueArrivedSchool(ctx, x.toEndApp)
		})
		inPlat("QueueArrivedSchoolPlatform", func(ctx context.Context, q *platformq.Queries) (int64, error) {
			lat, lon := x.campusLat, x.campusLon
			return q.QueueArrivedSchoolPlatform(ctx, &lat, &lon, x.s.id, x.toEndUnit)
		})

		stopsJSON, err := json.Marshal([]map[string]any{
			{"stop_id": x.delayStopID, "late_min": 15, "eta": now.Add(5 * time.Minute)},
		})
		if err != nil {
			t.Fatalf("marshal delay stops: %v", err)
		}
		inPlat("QueueDelayPush", func(ctx context.Context, q *platformq.Queries) (int64, error) {
			return q.QueueDelayPush(ctx, stopsJSON, x.s.id, x.toTripApp)
		})
	}

	run(A, 0)
	run(B, 1)

	// Confirm DelayTripStops exposes notify_delay = false for School A and true for School B.
	var delayRows []platformq.DelayTripStopsRow
	if err := e.plat(ctx, func(tx pgx.Tx) error {
		var err error
		delayRows, err = platformq.New(tx).DelayTripStops(ctx, now.Add(-2*time.Minute))
		return err
	}); err != nil {
		t.Fatalf("DelayTripStops: %v", err)
	}
	seenA, seenB := false, false
	for _, r := range delayRows {
		if r.TripID == A.toTripApp {
			seenA = true
			if r.NotifyDelay {
				t.Fatalf("School A DelayTripStops NotifyDelay = true, want false")
			}
		}
		if r.TripID == B.toTripApp {
			seenB = true
			if !r.NotifyDelay {
				t.Fatalf("School B DelayTripStops NotifyDelay = false, want true")
			}
		}
	}
	if !seenA || !seenB {
		t.Fatalf("DelayTripStops missing trip rows: seenA=%v seenB=%v", seenA, seenB)
	}

	// Final stored notification counts per school.
	if gotA := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event IN ('trip_started', 'arrived_school', 'delay')`, a.id); gotA != 0 {
		t.Fatalf("School A stored notifications = %d, want 0", gotA)
	}
	if gotB := e.count(t, `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND event IN ('trip_started', 'arrived_school', 'delay')`, b.id); gotB != 7 {
		t.Fatalf("School B stored notifications = %d, want 7", gotB)
	}
}
