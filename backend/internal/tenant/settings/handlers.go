// Package settings serves the school portal's Settings screen (M8R.33, docs/04).
package settings

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
)

// Path is the settings route.
const Path = "/api/school/settings"

// Register adds the school settings operations.
func Register(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "settings-get", Method: http.MethodGet, Path: Path, Tags: []string{"school"},
		Summary: "School settings (settings): student login/self-absence toggles and current feature switches",
		Errors:  []int{http.StatusUnauthorized, http.StatusForbidden},
	}, get)
	huma.Register(api, huma.Operation{
		OperationID: "settings-update", Method: http.MethodPatch, Path: Path, Tags: []string{"school"},
		Summary: "Update school settings (settings, all-campus user); disabling student_login_enabled revokes active student sessions immediately",
		Errors:  []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusLocked},
	}, update)
}

// Settings is the school's settings view.
type Settings struct {
	LiveLocation        bool `json:"live_location" doc:"read-only here; toggled by Previa admin"`
	PhotoOnTap          bool `json:"photo_on_tap" doc:"read-only here; toggled by Previa admin"`
	StudentLoginEnabled bool `json:"student_login_enabled" doc:"allow students with app_access to sign in via OTP (M8R.33)"`
	StudentSelfAbsence  bool `json:"student_self_absence" doc:"allow signed-in students to mark and cancel their own absences (M8R.33)"`
}

// SettingsUpdate updates student-role policies.
type SettingsUpdate struct {
	StudentLoginEnabled bool `json:"student_login_enabled"`
	StudentSelfAbsence  bool `json:"student_self_absence"`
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
