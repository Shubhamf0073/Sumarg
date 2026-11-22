package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

// Changing one's own secret (docs/04 "Auth", docs/05 §10). Both run behind SessionOnly, not the request
// transaction: a wrong guess must stay counted against the daily cap although the request fails.
const (
	PathCrewPIN    = "/api/crew/me/pin"
	PathMePassword = "/api/me/password" // #nosec G101 -- a URL path, not a credential
)

var (
	errCurrentPINWrong = httpx.NewError(http.StatusUnprocessableEntity, "current_secret_wrong",
		"The current PIN is not right. After several tries, wait a few minutes.")
	errCurrentPasswordWrong = httpx.NewError(http.StatusUnprocessableEntity, "current_secret_wrong",
		"The current password is not right. After several tries, wait a few minutes.")
	errSameSecret = httpx.NewError(http.StatusUnprocessableEntity, "value_invalid",
		"The new one must be different from the current one.")
	errSecretChanged = httpx.NewError(http.StatusConflict, "secret_changed",
		"It was changed or reset meanwhile. Sign in again.")
	errPINAppOnly    = httpx.NewError(http.StatusForbidden, "forbidden", "The PIN is changed in the driver app.")
	errPasswordStaff = httpx.NewError(http.StatusForbidden, "forbidden", "The password is changed in the portal.")
)

func registerChangeSecret(api huma.API) {
	huma.Register(api, huma.Operation{
		OperationID: "crew-me-pin", Method: http.MethodPost, Path: PathCrewPIN, Tags: []string{"auth"},
		Summary: "Driver/attendant app: change own PIN (current + new); other sessions end, " +
			"must_change_secret clears",
		DefaultStatus: http.StatusNoContent,
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusConflict, http.StatusLocked,
			http.StatusUnprocessableEntity},
	}, changePIN)
	huma.Register(api, huma.Operation{
		OperationID: "auth-me-password", Method: http.MethodPost, Path: PathMePassword, Tags: []string{"auth"},
		Summary:       "Portal staff: change own password (current + new); other sessions end",
		DefaultStatus: http.StatusNoContent,
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusConflict, http.StatusLocked,
			http.StatusUnprocessableEntity},
	}, changePassword)
}

type changePINIn struct {
	Body struct {
		CurrentPIN string `json:"current_pin" pattern:"^[0-9]{6}$"`
		NewPIN     string `json:"new_pin" pattern:"^[0-9]{6}$"`
	}
}

func changePIN(ctx context.Context, in *changePINIn) (*struct{}, error) {
	p, ok := FromContext(ctx)
	if !ok {
		return nil, ErrUnauthenticated
	}
	if p.Client != ClientDriverApp || p.UserID == 0 {
		return nil, errPINAppOnly
	}
	return nil, changeOwnSecret(ctx, p, pin, in.Body.CurrentPIN, in.Body.NewPIN)
}

type changePasswordIn struct {
	Body struct {
		CurrentPassword string `json:"current_password" minLength:"1" maxLength:"128"`
		NewPassword     string `json:"new_password" minLength:"10" maxLength:"128"`
	}
}

func changePassword(ctx context.Context, in *changePasswordIn) (*struct{}, error) {
	p, ok := FromContext(ctx)
	if !ok {
		return nil, ErrUnauthenticated
	}
	if p.Client != ClientWeb || p.UserID == 0 {
		return nil, errPasswordStaff
	}
	return nil, changeOwnSecret(ctx, p, password, in.Body.CurrentPassword, in.Body.NewPassword)
}

// changeOwnSecret: the try is claimed (per-user backoff in process, then the user's daily sign-in cap) before any
// Argon2; past a closed cap the signed-in session counts as a known device, at the reduced rate. A wrong current
// secret, the backoff and the cap get one answer. The new hash is stored only if the verified one is still there.
func changeOwnSecret(ctx context.Context, p *Principal, k secretKind, current, next string) error {
	d, err := depsFrom(ctx)
	if err != nil {
		return err
	}
	if p.ReadOnly {
		return ErrReadOnly
	}
	wrong := errCurrentPasswordWrong
	if k == pin {
		wrong = errCurrentPINWrong
	}
	if next == current {
		return errSameSecret
	}
	who := strconv.FormatInt(p.TenantID, 10) + "|" + strconv.FormatInt(p.UserID, 10)
	key := "me:" + who // ':' never appears in a sign-in key (school codes are [A-Za-z0-9-])
	if !d.Limits.claimLogin(key) {
		return wrong
	}

	var stored *string
	counted, capReached, deviceKey := true, false, ""
	err = d.DB.InTenant(ctx, p.TenantID, func(tx pgx.Tx) error {
		q := tenantq.New(tx)
		n, err := q.ClaimLoginAttempt(ctx, p.UserID, loginFailuresPerDay)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			counted = false
			dk := "me:" + who + "|" + strconv.FormatInt(p.SessionID, 10)
			if !d.Limits.claimKnownDevice(dk) {
				return wrong
			}
			deviceKey = dk
		case err != nil:
			return err
		case n == loginFailuresPerDay:
			capReached = true
		}
		row, err := q.SecretForChange(ctx, p.UserID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnauthenticated
		}
		if err != nil {
			return err
		}
		stored = row.PasswordHash
		if k == pin {
			stored = row.PinHash
		}
		return nil
	})
	if err != nil {
		var he *httpx.Error
		if errors.As(err, &he) {
			return err
		}
		return fmt.Errorf("auth: change secret: %w", err)
	}
	if capReached && d.Limits.warnCap(p.TenantID, p.UserID) {
		httpx.Logger(ctx).WarnContext(ctx, "login daily failure cap reached", slog.Int64("tenant_id", p.TenantID),
			slog.Int64("user_id", p.UserID))
	}
	if stored == nil {
		return wrong
	}
	ok, err := verify(ctx, current, *stored)
	if err != nil {
		return err
	}
	if !ok {
		return wrong
	}
	encoded, err := hashPassword(ctx, next)
	if err != nil {
		return err
	}

	action, summary := "user.password_changed", "Changed their own password"
	if k == pin {
		action, summary = "user.pin_changed", "Changed their own PIN"
	}
	err = d.DB.InTenant(ctx, p.TenantID, func(tx pgx.Tx) error {
		q := tenantq.New(tx)
		set := q.SetOwnPassword
		if k == pin {
			set = q.SetOwnPIN
		}
		if _, err := set(ctx, &encoded, counted, p.UserID, stored); errors.Is(err, pgx.ErrNoRows) {
			return errSecretChanged
		} else if err != nil {
			return err
		}
		if err := q.RevokeOtherUserSessions(ctx, &p.UserID, p.SessionID); err != nil {
			return err
		}
		if err := q.SpendSecretLinks(ctx, p.UserID); err != nil {
			return err
		}
		rid := httpx.RequestID(ctx)
		return q.InsertAudit(ctx, tenantq.InsertAuditParams{
			UserID: &p.UserID, Action: action, Entity: "user", EntityID: &p.UserID, Summary: summary, Ip: p.IP,
			RequestID: &rid,
		})
	})
	if err != nil {
		if errors.Is(err, errSecretChanged) {
			return errSecretChanged
		}
		return fmt.Errorf("auth: change secret: %w", err)
	}
	d.Limits.loginSucceeded(key)
	if deviceKey != "" {
		d.Limits.knownDeviceSucceeded(deviceKey)
	}
	return nil
}
