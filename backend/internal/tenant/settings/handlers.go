// Package settings serves the school portal's Settings screen (M8R.33, M12.1, docs/04).
package settings

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/money"
)

// Path is the settings route.
const Path = "/api/school/settings"

// Register adds the school settings operations.
func Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "settings-get", Method: http.MethodGet, Path: Path, Tags: []string{"school"},
		Summary: "School settings (settings): thresholds, notifications, retention, student app, maintenance defaults, and feature switches",
		Errors:  []int{http.StatusUnauthorized, http.StatusForbidden},
	}, get)
	huma.Register(api, huma.Operation{
		OperationID: "settings-update", Method: http.MethodPatch, Path: Path, Tags: []string{"school"},
		Summary: "Update school settings (settings, all-campus user); partial update with optional optimistic-lock version",
		Errors: []int{
			http.StatusBadRequest,
			http.StatusUnauthorized,
			http.StatusForbidden,
			http.StatusConflict,
			http.StatusUnprocessableEntity,
			http.StatusLocked,
		},
	}, update)
}

// Settings is the school's full settings view.
type Settings struct {
	Version                    int32       `json:"version" doc:"optimistic-lock version incremented on every update"`
	ApproachMinutes            int32       `json:"approach_minutes" doc:"approaching-stop push window in minutes (1–30)"`
	DelayAlertMinutes          int32       `json:"delay_alert_minutes" doc:"delay alert threshold in minutes (3–60)"`
	SpeedLimitKmph             int32       `json:"speed_limit_kmph" doc:"bus speed alert limit in km/h (20–80)"`
	SchoolDays                 []int32     `json:"school_days" doc:"ISO weekdays with trips (1 = Mon … 7 = Sun), sorted unique"`
	NotifyTripStarted          bool        `json:"notify_trip_started" doc:"notify guardians when a trip starts"`
	NotifyApproaching          bool        `json:"notify_approaching" doc:"notify guardians when the bus is approaching the stop"`
	NotifyBoarded              bool        `json:"notify_boarded" doc:"notify guardians when their child boards"`
	NotifyAlighted             bool        `json:"notify_alighted" doc:"notify guardians when their child alights"`
	NotifyArrivedSchool        bool        `json:"notify_arrived_school" doc:"notify guardians when a to-school trip arrives"`
	NotifyDelay                bool        `json:"notify_delay" doc:"notify guardians when a trip is delayed"`
	SMSFallback                bool        `json:"sms_fallback" doc:"send SMS fallback when a guardian has no app push token"`
	PositionRetentionDays      int32       `json:"position_retention_days" doc:"GPS/unit-event retention in days (7–90)"`
	PhotoRetentionDays         int32       `json:"photo_retention_days" doc:"boarding/incident photo retention in days (1–90)"`
	StudentLoginEnabled        bool        `json:"student_login_enabled" doc:"allow students with app_access to sign in via OTP (M8R.33)"`
	StudentSelfAbsence         bool        `json:"student_self_absence" doc:"allow signed-in students to mark and cancel their own absences (M8R.33)"`
	WorkOrderApprovalPaise     money.Paise `json:"work_order_approval_paise" doc:"integer paise threshold above which work orders require approval (0–99999999999)"`
	DefaultServiceIntervalDays int32       `json:"default_service_interval_days" doc:"default preventive service interval in days (7–730)"`
	DefaultServiceIntervalKm   int32       `json:"default_service_interval_km" doc:"default preventive service interval in km (500–50000)"`
	LiveLocation               bool        `json:"live_location" doc:"read-only here; toggled by Previa admin"`
	PhotoOnTap                 bool        `json:"photo_on_tap" doc:"read-only here; toggled by Previa admin"`
}

// SettingsUpdate applies a partial update to school-managed settings.
// Omitted fields keep their current stored values.
type SettingsUpdate struct {
	Version                    *int32       `json:"version,omitempty" minimum:"1" doc:"optional optimistic-lock version; returns 409 settings_changed if stale"`
	ApproachMinutes            *int32       `json:"approach_minutes,omitempty" minimum:"1" maximum:"30"`
	DelayAlertMinutes          *int32       `json:"delay_alert_minutes,omitempty" minimum:"3" maximum:"60"`
	SpeedLimitKmph             *int32       `json:"speed_limit_kmph,omitempty" minimum:"20" maximum:"80"`
	SchoolDays                 []int32      `json:"school_days,omitempty" minItems:"1" maxItems:"7" uniqueItems:"true" doc:"ISO weekdays (1 = Mon … 7 = Sun)"`
	NotifyTripStarted          *bool        `json:"notify_trip_started,omitempty"`
	NotifyApproaching          *bool        `json:"notify_approaching,omitempty"`
	NotifyBoarded              *bool        `json:"notify_boarded,omitempty"`
	NotifyAlighted             *bool        `json:"notify_alighted,omitempty"`
	NotifyArrivedSchool        *bool        `json:"notify_arrived_school,omitempty"`
	NotifyDelay                *bool        `json:"notify_delay,omitempty"`
	SMSFallback                *bool        `json:"sms_fallback,omitempty"`
	PositionRetentionDays      *int32       `json:"position_retention_days,omitempty" minimum:"7" maximum:"90"`
	PhotoRetentionDays         *int32       `json:"photo_retention_days,omitempty" minimum:"1" maximum:"90"`
	StudentLoginEnabled        *bool        `json:"student_login_enabled,omitempty"`
	StudentSelfAbsence         *bool        `json:"student_self_absence,omitempty"`
	WorkOrderApprovalPaise     *money.Paise `json:"work_order_approval_paise,omitempty" minimum:"0" maximum:"99999999999" doc:"integer paise (0–99999999999)"`
	DefaultServiceIntervalDays *int32       `json:"default_service_interval_days,omitempty" minimum:"7" maximum:"730"`
	DefaultServiceIntervalKm   *int32       `json:"default_service_interval_km,omitempty" minimum:"500" maximum:"50000"`
}

type settingsOut struct{ Body Settings }

type updateIn struct{ Body SettingsUpdate }

func get(ctx context.Context, _ *struct{}) (*settingsOut, error) {
	s, err := getSettings(ctx)
	if err != nil {
		return nil, err
	}
	return &settingsOut{Body: *s}, nil
}

func update(ctx context.Context, in *updateIn) (*settingsOut, error) {
	s, err := updateSettings(ctx, in.Body)
	if err != nil {
		return nil, err
	}
	return &settingsOut{Body: *s}, nil
}
