package settings

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/audit"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/perms"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/money"
)

const maxWorkOrderApprovalPaise = money.Paise(99_999_999_999)

var (
	errNoTx            = errors.New("settings: no request transaction")
	errSettingsChanged = httpx.NewError(http.StatusConflict, "settings_changed",
		"These settings were updated by someone else. Reload and try again.")
	errValue = httpx.NewError(http.StatusUnprocessableEntity, "value_invalid",
		"One of the settings values is outside its allowed range.")
)

func defaultSettings() Settings {
	return Settings{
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
		WorkOrderApprovalPaise:     500000,
		DefaultServiceIntervalDays: 90,
		DefaultServiceIntervalKm:   5000,
		LiveLocation:               false,
		PhotoOnTap:                 false,
	}
}

func fromInt16Slice(in []int16) []int32 {
	out := make([]int32, len(in))
	for i, v := range in {
		out[i] = int32(v)
	}
	slices.Sort(out)
	return out
}

func toInt16Slice(in []int32) []int16 {
	out := make([]int16, len(in))
	for i, v := range in {
		out[i] = int16(v) //nolint:gosec // normalizeSchoolDays bounds every element to 1..7
	}
	return out
}

func normalizeSchoolDays(days []int32) ([]int32, bool) {
	if len(days) == 0 || len(days) > 7 {
		return nil, false
	}
	out := slices.Clone(days)
	slices.Sort(out)
	if out[0] < 1 || out[len(out)-1] > 7 {
		return nil, false
	}
	for i := 1; i < len(out); i++ {
		if out[i] == out[i-1] {
			return nil, false
		}
	}
	return out, true
}

func invalidField(msg string) error {
	return httpx.NewError(http.StatusUnprocessableEntity, "value_invalid", msg)
}

func mergeAndValidate(cur Settings, in SettingsUpdate) (Settings, error) {
	next := cur
	if in.Version != nil && *in.Version < 1 {
		return Settings{}, invalidField("version must be at least 1.")
	}
	if in.ApproachMinutes != nil {
		if *in.ApproachMinutes < 1 || *in.ApproachMinutes > 30 {
			return Settings{}, invalidField("approach_minutes must be between 1 and 30.")
		}
		next.ApproachMinutes = *in.ApproachMinutes
	}
	if in.DelayAlertMinutes != nil {
		if *in.DelayAlertMinutes < 3 || *in.DelayAlertMinutes > 60 {
			return Settings{}, invalidField("delay_alert_minutes must be between 3 and 60.")
		}
		next.DelayAlertMinutes = *in.DelayAlertMinutes
	}
	if in.SpeedLimitKmph != nil {
		if *in.SpeedLimitKmph < 20 || *in.SpeedLimitKmph > 80 {
			return Settings{}, invalidField("speed_limit_kmph must be between 20 and 80.")
		}
		next.SpeedLimitKmph = *in.SpeedLimitKmph
	}
	if in.SchoolDays != nil {
		norm, ok := normalizeSchoolDays(in.SchoolDays)
		if !ok {
			return Settings{}, invalidField("school_days must be a non-empty unique subset of 1..7.")
		}
		next.SchoolDays = norm
	}
	if in.NotifyTripStarted != nil {
		next.NotifyTripStarted = *in.NotifyTripStarted
	}
	if in.NotifyApproaching != nil {
		next.NotifyApproaching = *in.NotifyApproaching
	}
	if in.NotifyBoarded != nil {
		next.NotifyBoarded = *in.NotifyBoarded
	}
	if in.NotifyAlighted != nil {
		next.NotifyAlighted = *in.NotifyAlighted
	}
	if in.NotifyArrivedSchool != nil {
		next.NotifyArrivedSchool = *in.NotifyArrivedSchool
	}
	if in.NotifyDelay != nil {
		next.NotifyDelay = *in.NotifyDelay
	}
	if in.SMSFallback != nil {
		next.SMSFallback = *in.SMSFallback
	}
	if in.PositionRetentionDays != nil {
		if *in.PositionRetentionDays < 7 || *in.PositionRetentionDays > 90 {
			return Settings{}, invalidField("position_retention_days must be between 7 and 90.")
		}
		next.PositionRetentionDays = *in.PositionRetentionDays
	}
	if in.PhotoRetentionDays != nil {
		if *in.PhotoRetentionDays < 1 || *in.PhotoRetentionDays > 90 {
			return Settings{}, invalidField("photo_retention_days must be between 1 and 90.")
		}
		next.PhotoRetentionDays = *in.PhotoRetentionDays
	}
	if in.StudentLoginEnabled != nil {
		next.StudentLoginEnabled = *in.StudentLoginEnabled
	}
	if in.StudentSelfAbsence != nil {
		next.StudentSelfAbsence = *in.StudentSelfAbsence
	}
	if in.WorkOrderApprovalPaise != nil {
		if *in.WorkOrderApprovalPaise < 0 || *in.WorkOrderApprovalPaise > maxWorkOrderApprovalPaise {
			return Settings{}, invalidField("work_order_approval_paise must be between 0 and 99999999999.")
		}
		next.WorkOrderApprovalPaise = *in.WorkOrderApprovalPaise
	}
	if in.DefaultServiceIntervalDays != nil {
		if *in.DefaultServiceIntervalDays < 7 || *in.DefaultServiceIntervalDays > 730 {
			return Settings{}, invalidField("default_service_interval_days must be between 7 and 730.")
		}
		next.DefaultServiceIntervalDays = *in.DefaultServiceIntervalDays
	}
	if in.DefaultServiceIntervalKm != nil {
		if *in.DefaultServiceIntervalKm < 500 || *in.DefaultServiceIntervalKm > 50000 {
			return Settings{}, invalidField("default_service_interval_km must be between 500 and 50000.")
		}
		next.DefaultServiceIntervalKm = *in.DefaultServiceIntervalKm
	}
	return next, nil
}

func diffSettings(before, after Settings) (map[string]any, map[string]any, []string) {
	b := map[string]any{}
	a := map[string]any{}
	var fields []string
	record := func(name string, bv, av any) {
		b[name] = bv
		a[name] = av
		fields = append(fields, name)
	}
	if before.ApproachMinutes != after.ApproachMinutes {
		record("approach_minutes", before.ApproachMinutes, after.ApproachMinutes)
	}
	if before.DelayAlertMinutes != after.DelayAlertMinutes {
		record("delay_alert_minutes", before.DelayAlertMinutes, after.DelayAlertMinutes)
	}
	if before.SpeedLimitKmph != after.SpeedLimitKmph {
		record("speed_limit_kmph", before.SpeedLimitKmph, after.SpeedLimitKmph)
	}
	if !slices.Equal(before.SchoolDays, after.SchoolDays) {
		record("school_days", before.SchoolDays, after.SchoolDays)
	}
	if before.NotifyTripStarted != after.NotifyTripStarted {
		record("notify_trip_started", before.NotifyTripStarted, after.NotifyTripStarted)
	}
	if before.NotifyApproaching != after.NotifyApproaching {
		record("notify_approaching", before.NotifyApproaching, after.NotifyApproaching)
	}
	if before.NotifyBoarded != after.NotifyBoarded {
		record("notify_boarded", before.NotifyBoarded, after.NotifyBoarded)
	}
	if before.NotifyAlighted != after.NotifyAlighted {
		record("notify_alighted", before.NotifyAlighted, after.NotifyAlighted)
	}
	if before.NotifyArrivedSchool != after.NotifyArrivedSchool {
		record("notify_arrived_school", before.NotifyArrivedSchool, after.NotifyArrivedSchool)
	}
	if before.NotifyDelay != after.NotifyDelay {
		record("notify_delay", before.NotifyDelay, after.NotifyDelay)
	}
	if before.SMSFallback != after.SMSFallback {
		record("sms_fallback", before.SMSFallback, after.SMSFallback)
	}
	if before.PositionRetentionDays != after.PositionRetentionDays {
		record("position_retention_days", before.PositionRetentionDays, after.PositionRetentionDays)
	}
	if before.PhotoRetentionDays != after.PhotoRetentionDays {
		record("photo_retention_days", before.PhotoRetentionDays, after.PhotoRetentionDays)
	}
	if before.StudentLoginEnabled != after.StudentLoginEnabled {
		record("student_login_enabled", before.StudentLoginEnabled, after.StudentLoginEnabled)
	}
	if before.StudentSelfAbsence != after.StudentSelfAbsence {
		record("student_self_absence", before.StudentSelfAbsence, after.StudentSelfAbsence)
	}
	if before.WorkOrderApprovalPaise != after.WorkOrderApprovalPaise {
		record("work_order_approval_paise", before.WorkOrderApprovalPaise, after.WorkOrderApprovalPaise)
	}
	if before.DefaultServiceIntervalDays != after.DefaultServiceIntervalDays {
		record("default_service_interval_days", before.DefaultServiceIntervalDays, after.DefaultServiceIntervalDays)
	}
	if before.DefaultServiceIntervalKm != after.DefaultServiceIntervalKm {
		record("default_service_interval_km", before.DefaultServiceIntervalKm, after.DefaultServiceIntervalKm)
	}
	return b, a, fields
}

func fromGetRow(r tenantq.GetTenantSettingsRow) Settings {
	return Settings{
		Version:                    r.Version,
		ApproachMinutes:            int32(r.ApproachMinutes),
		DelayAlertMinutes:          int32(r.DelayAlertMinutes),
		SpeedLimitKmph:             int32(r.SpeedLimitKmph),
		SchoolDays:                 fromInt16Slice(r.SchoolDays),
		NotifyTripStarted:          r.NotifyTripStarted,
		NotifyApproaching:          r.NotifyApproaching,
		NotifyBoarded:              r.NotifyBoarded,
		NotifyAlighted:             r.NotifyAlighted,
		NotifyArrivedSchool:        r.NotifyArrivedSchool,
		NotifyDelay:                r.NotifyDelay,
		SMSFallback:                r.SmsFallback,
		PositionRetentionDays:      int32(r.PositionRetentionDays),
		PhotoRetentionDays:         int32(r.PhotoRetentionDays),
		StudentLoginEnabled:        r.StudentLoginEnabled,
		StudentSelfAbsence:         r.StudentSelfAbsence,
		WorkOrderApprovalPaise:     money.Paise(r.WorkOrderApprovalPaise),
		DefaultServiceIntervalDays: r.DefaultServiceIntervalDays,
		DefaultServiceIntervalKm:   r.DefaultServiceIntervalKm,
		LiveLocation:               r.LiveLocation,
		PhotoOnTap:                 r.PhotoOnTap,
	}
}

func fromLockRow(r tenantq.LockTenantSettingsRow) Settings {
	return Settings{
		Version:                    r.Version,
		ApproachMinutes:            int32(r.ApproachMinutes),
		DelayAlertMinutes:          int32(r.DelayAlertMinutes),
		SpeedLimitKmph:             int32(r.SpeedLimitKmph),
		SchoolDays:                 fromInt16Slice(r.SchoolDays),
		NotifyTripStarted:          r.NotifyTripStarted,
		NotifyApproaching:          r.NotifyApproaching,
		NotifyBoarded:              r.NotifyBoarded,
		NotifyAlighted:             r.NotifyAlighted,
		NotifyArrivedSchool:        r.NotifyArrivedSchool,
		NotifyDelay:                r.NotifyDelay,
		SMSFallback:                r.SmsFallback,
		PositionRetentionDays:      int32(r.PositionRetentionDays),
		PhotoRetentionDays:         int32(r.PhotoRetentionDays),
		StudentLoginEnabled:        r.StudentLoginEnabled,
		StudentSelfAbsence:         r.StudentSelfAbsence,
		WorkOrderApprovalPaise:     r.WorkOrderApprovalPaise,
		DefaultServiceIntervalDays: r.DefaultServiceIntervalDays,
		DefaultServiceIntervalKm:   r.DefaultServiceIntervalKm,
		LiveLocation:               r.LiveLocation,
		PhotoOnTap:                 r.PhotoOnTap,
	}
}

func fromUpdateRow(r tenantq.UpdateTenantSettingsRow) Settings {
	return Settings{
		Version:                    r.Version,
		ApproachMinutes:            int32(r.ApproachMinutes),
		DelayAlertMinutes:          int32(r.DelayAlertMinutes),
		SpeedLimitKmph:             int32(r.SpeedLimitKmph),
		SchoolDays:                 fromInt16Slice(r.SchoolDays),
		NotifyTripStarted:          r.NotifyTripStarted,
		NotifyApproaching:          r.NotifyApproaching,
		NotifyBoarded:              r.NotifyBoarded,
		NotifyAlighted:             r.NotifyAlighted,
		NotifyArrivedSchool:        r.NotifyArrivedSchool,
		NotifyDelay:                r.NotifyDelay,
		SMSFallback:                r.SmsFallback,
		PositionRetentionDays:      int32(r.PositionRetentionDays),
		PhotoRetentionDays:         int32(r.PhotoRetentionDays),
		StudentLoginEnabled:        r.StudentLoginEnabled,
		StudentSelfAbsence:         r.StudentSelfAbsence,
		WorkOrderApprovalPaise:     r.WorkOrderApprovalPaise,
		DefaultServiceIntervalDays: r.DefaultServiceIntervalDays,
		DefaultServiceIntervalKm:   r.DefaultServiceIntervalKm,
		LiveLocation:               r.LiveLocation,
		PhotoOnTap:                 r.PhotoOnTap,
	}
}

func getSettings(ctx context.Context) (*Settings, error) {
	if _, err := auth.Require(ctx, perms.Settings); err != nil {
		return nil, err
	}
	tx, ok := db.TxFrom(ctx)
	if !ok {
		return nil, errNoTx
	}
	r, err := tenantq.New(tx).GetTenantSettings(ctx)
	if err != nil {
		return nil, fmt.Errorf("settings: get: %w", err)
	}
	s := fromGetRow(r)
	return &s, nil
}

func updateSettings(ctx context.Context, in SettingsUpdate) (*Settings, error) {
	p, err := auth.RequireWrite(ctx, perms.Settings)
	if err != nil {
		return nil, err
	}
	if err := p.RequireAllCampuses(); err != nil {
		return nil, err
	}
	tx, ok := db.TxFrom(ctx)
	if !ok {
		return nil, errNoTx
	}
	q := tenantq.New(tx)
	prev, err := q.LockTenantSettings(ctx)
	cur := defaultSettings()
	switch {
	case err == nil:
		cur = fromLockRow(prev)
	case errors.Is(err, pgx.ErrNoRows):
	default:
		return nil, fmt.Errorf("settings: lock: %w", err)
	}
	next, err := mergeAndValidate(cur, in)
	if err != nil {
		return nil, err
	}
	if in.Version != nil && *in.Version != cur.Version {
		return nil, errSettingsChanged
	}
	r, err := q.UpdateTenantSettings(ctx, tenantq.UpdateTenantSettingsParams{
		ApproachMinutes:            int16(next.ApproachMinutes),   //nolint:gosec // validated 1..30
		DelayAlertMinutes:          int16(next.DelayAlertMinutes), //nolint:gosec // validated 3..60
		SpeedLimitKmph:             int16(next.SpeedLimitKmph),    //nolint:gosec // validated 20..80
		SchoolDays:                 toInt16Slice(next.SchoolDays), // validated subset of 1..7
		NotifyTripStarted:          next.NotifyTripStarted,
		NotifyApproaching:          next.NotifyApproaching,
		NotifyBoarded:              next.NotifyBoarded,
		NotifyAlighted:             next.NotifyAlighted,
		NotifyArrivedSchool:        next.NotifyArrivedSchool,
		NotifyDelay:                next.NotifyDelay,
		SmsFallback:                next.SMSFallback,
		PositionRetentionDays:      int16(next.PositionRetentionDays), //nolint:gosec // validated 7..90
		PhotoRetentionDays:         int16(next.PhotoRetentionDays),    //nolint:gosec // validated 1..90
		StudentLoginEnabled:        next.StudentLoginEnabled,
		StudentSelfAbsence:         next.StudentSelfAbsence,
		WorkOrderApprovalPaise:     int64(next.WorkOrderApprovalPaise),
		DefaultServiceIntervalDays: next.DefaultServiceIntervalDays,
		DefaultServiceIntervalKm:   next.DefaultServiceIntervalKm,
		NextVersion:                cur.Version + 1,
		ExpectedVersion:            cur.Version,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errSettingsChanged
	}
	if err != nil {
		return nil, dbError(err)
	}
	out := fromUpdateRow(r)

	// Defense-in-depth: immediately revoke all open student_app sessions when student login is turned off.
	if cur.StudentLoginEnabled && !out.StudentLoginEnabled {
		if err := q.RevokeAllStudentSessions(ctx); err != nil {
			return nil, fmt.Errorf("settings: revoke student sessions: %w", err)
		}
	}
	var photosShortened int64
	if out.PhotoRetentionDays < cur.PhotoRetentionDays {
		n, err := q.ShortenPhotoRetention(ctx, out.PhotoRetentionDays)
		if err != nil {
			return nil, fmt.Errorf("settings: shorten photo retention: %w", err)
		}
		photosShortened = n
	}

	before, after, changed := diffSettings(cur, out)
	changes := map[string]any{"before": before, "after": after}
	summary := "Saved school settings (no field values changed)"
	if len(changed) > 0 {
		summary = "Updated school settings: " + strings.Join(changed, ", ")
	}
	if photosShortened > 0 {
		changes["photos_shortened"] = photosShortened
		summary += fmt.Sprintf(" (%d photos shortened)", photosShortened)
	}
	if err := audit.Record(ctx, q, p, audit.Entry{
		Action: "settings.updated", Entity: "tenant_settings", EntityID: p.TenantID,
		Summary: summary,
		Changes: changes,
	}); err != nil {
		return nil, err
	}
	return &out, nil
}

func dbError(err error) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return fmt.Errorf("settings: update: %w", err)
	}
	if pg.Code == "23514" {
		return errValue
	}
	return fmt.Errorf("settings: sqlstate %s constraint %q", pg.Code, pg.ConstraintName)
}
