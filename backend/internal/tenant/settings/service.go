package settings

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/audit"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/auth"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/tenant/perms"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
)

var errNoTx = errors.New("settings: no request transaction")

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
	return &Settings{
		LiveLocation:        r.LiveLocation,
		PhotoOnTap:          r.PhotoOnTap,
		StudentLoginEnabled: r.StudentLoginEnabled,
		StudentSelfAbsence:  r.StudentSelfAbsence,
	}, nil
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
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("settings: lock: %w", err)
	}
	prevLogin := err == nil && prev.StudentLoginEnabled
	prevSelfAbs := err == nil && prev.StudentSelfAbsence
	r, err := q.UpdateStudentLoginSettings(ctx, in.StudentLoginEnabled, in.StudentSelfAbsence)
	if err != nil {
		return nil, fmt.Errorf("settings: update: %w", err)
	}
	// Defense-in-depth: immediately revoke all open student_app sessions when student login is turned off.
	if prevLogin && !in.StudentLoginEnabled {
		if err := q.RevokeAllStudentSessions(ctx); err != nil {
			return nil, fmt.Errorf("settings: revoke student sessions: %w", err)
		}
	}
	if err := audit.Record(ctx, q, p, audit.Entry{
		Action: "settings.updated", Entity: "tenant_settings", EntityID: p.TenantID,
		Summary: fmt.Sprintf("Updated student login settings (login=%t, self_absence=%t)",
			in.StudentLoginEnabled, in.StudentSelfAbsence),
		Changes: map[string]any{
			"before": map[string]any{"student_login_enabled": prevLogin, "student_self_absence": prevSelfAbs},
			"after":  map[string]any{"student_login_enabled": r.StudentLoginEnabled, "student_self_absence": r.StudentSelfAbsence},
		},
	}); err != nil {
		return nil, err
	}
	return &Settings{
		LiveLocation:        r.LiveLocation,
		PhotoOnTap:          r.PhotoOnTap,
		StudentLoginEnabled: r.StudentLoginEnabled,
		StudentSelfAbsence:  r.StudentSelfAbsence,
	}, nil
}
