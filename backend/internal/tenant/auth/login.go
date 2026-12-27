package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"strconv"
	"sync"

	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/argon2id"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/ratelimit"
)

// Session lifetimes (docs/05 §10). Portal idle (12 h) is enforced in GetSession; driver and parent app sessions renew
// on use. Staff app sessions get webSessionSecs and are not renewed (TouchSession).
const (
	webSessionSecs = 7 * 24 * 60 * 60
	appSessionSecs = 90 * 24 * 60 * 60
)

// One answer for unknown school, unknown mobile, wrong secret, wrong kind of account, inactive user and backoff.
var (
	errBadPassword = httpx.NewError(http.StatusUnauthorized, "bad_credentials",
		"The school code, mobile number or password is not right.")
	errBadPIN = httpx.NewError(http.StatusUnauthorized, "bad_credentials",
		"The school code, mobile number or PIN is not right.")
)

type secretKind int

const (
	password    secretKind = iota // portal: owner, admin, transport_manager
	pin                           // driver app: driver, attendant
	appPassword                   // staff app: owner, admin, transport_manager with the portal password (M8R.27)
)

// app: the kind signs in an app install (bearer token bound to install_id) rather than a portal browser.
func (k secretKind) app() bool { return k != password }

// client is the sessions.client the kind's sessions get.
func (k secretKind) client() string {
	switch k {
	case pin:
		return ClientDriverApp
	case appPassword:
		return ClientStaffApp
	}
	return ClientWeb
}

// ErrSetPasswordFirst: a staff user still on a password an admin set signs in to the app. The secret was right, but
// the admin saw it, so the app gets no session until the user sets their own on the portal (human decision
// 2026-12-21; the crew PIN equivalent is ErrSecretChangeRequired).
var ErrSetPasswordFirst = httpx.NewError(http.StatusForbidden, "secret_change_required",
	"Set a new password on the school portal first, then sign in here.")

type loginRequest struct {
	Kind       secretKind
	SchoolCode string
	Mobile     string
	Secret     string
	InstallID  string // app kinds only (pin, appPassword)
	Presented  string // a token the client already holds: revoked, never reused (no fixation)
	Device     string // password only: the browser's device cookie, if any (DeviceCookie)
	IP         *netip.Addr
	UserAgent  string
}

type loginResult struct {
	Token     string
	Principal Principal
	Device    string // password only: a fresh device cookie value for this browser ("" = none)
}

// hashSem keeps Argon2 (19 MiB, ~50 ms each) to two at a time per process (.claude/rules/backend.md).
var hashSem = make(chan struct{}, 2)

// dummyHash is verified when there is no real hash to check, so an unknown school or mobile costs the same time.
var dummyHash = sync.OnceValues(func() (string, error) { return argon2id.Hash("sumarg-no-such-user") })

func verify(ctx context.Context, secret, encoded string) (bool, error) {
	select {
	case hashSem <- struct{}{}:
	case <-ctx.Done():
		return false, fmt.Errorf("auth: wait for hash slot: %w", ctx.Err())
	}
	defer func() { <-hashSem }()
	ok, err := argon2id.Verify(secret, encoded)
	if err != nil {
		return false, fmt.Errorf("auth: verify: %w", err)
	}
	return ok, nil
}

func roleFits(k secretKind, role string) bool {
	switch role {
	case "owner", "admin", "transport_manager":
		return k == password || k == appPassword
	case "driver", "attendant":
		return k == pin
	}
	return false
}

// login signs a staff (password) or crew (PIN) user in. The tenant comes from the school code through
// tenant_by_code; everything after that runs under RLS for that tenant.
func login(ctx context.Context, d Deps, req loginRequest) (*loginResult, error) {
	badCreds := errBadPassword
	if req.Kind == pin {
		badCreds = errBadPIN
	}
	if !d.Limits.allow(func(l *Limits) *ratelimit.Limiter { return l.login }, req.IP) {
		return nil, ErrRateLimited
	}
	// Backoff per school code + mobile + address, claimed before any work (counted as a failure until it succeeds,
	// so parallel guesses can't all get past the 5th). Every mobile, staff or not, backs off the same way, so the
	// quick refusal says nothing about which mobiles are staff.
	key := loginKey(req.SchoolCode, req.Mobile, req.IP)
	if !d.Limits.claimLogin(key) {
		return nil, badCreds
	}

	school, schoolFound, err := schoolByCode(ctx, d, req.SchoolCode)
	if err != nil {
		return nil, err
	}

	// One read-write transaction on every path in a known school: look the user up and, if they may sign in this
	// way, claim the attempt against the user's daily cap over every address (counted as a failure until it
	// succeeds; the check and the count are one statement). When nothing is claimed, the transaction is still given
	// an id so its commit costs the same: the timing doesn't reveal which mobiles are staff. (An unknown school code
	// skips this; school codes are printed on invite links and QR codes, so they aren't secret.)
	var user tenantq.StaffForLoginRow
	var stored *string
	eligible, capReached := false, false
	deviceKey := "" // set when the daily cap is closed and a known device's try was claimed instead
	if schoolFound {
		err = d.DB.InTenant(ctx, school.TenantID, func(tx pgx.Tx) error {
			q := tenantq.New(tx)
			var err error
			user, err = q.StaffForLogin(ctx, req.Mobile)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if err == nil {
				stored = user.PasswordHash // portal and staff app
				if req.Kind == pin {
					stored = user.PinHash
				}
				eligible = user.IsActive && roleFits(req.Kind, user.Role) && stored != nil
			}
			if eligible {
				n, err := q.ClaimLoginAttempt(ctx, user.ID, loginFailuresPerDay)
				switch {
				case errors.Is(err, pgx.ErrNoRows):
					// The daily cap is reached: only the user's own phone or browser may keep trying, at a reduced
					// rate, so failures from many addresses can't lock the real user out.
					key, known, err := knownDevice(ctx, d, q, req, school.TenantID, user.ID)
					if err != nil {
						return err
					}
					if known && d.Limits.claimKnownDevice(key) {
						deviceKey = key
					} else {
						eligible = false
					}
				case err != nil:
					return err
				case n == loginFailuresPerDay:
					capReached = true // this try is the last one the window allows
				}
			}
			if !eligible {
				return q.AssignXactID(ctx)
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("auth: user: %w", err)
		}
	}
	if capReached && d.Limits.warnCap(school.TenantID, user.ID) {
		// Once per user per window: an operator should know someone is guessing (no mobile in the log).
		httpx.Logger(ctx).WarnContext(ctx, "login daily failure cap reached", slog.Int64("tenant_id", school.TenantID),
			slog.Int64("user_id", user.ID))
	}
	// Not eligible: the dummy hash is verified and the answer is the same 401, after the same work.
	encoded, err := dummyHash()
	if err != nil {
		return nil, fmt.Errorf("auth: dummy hash: %w", err)
	}
	if eligible {
		encoded = *stored
	}
	ok, err := verify(ctx, req.Secret, encoded)
	if err != nil {
		return nil, err
	}
	if !eligible || !ok {
		return nil, badCreds
	}
	d.Limits.loginSucceeded(key)
	if deviceKey != "" {
		d.Limits.knownDeviceSucceeded(deviceKey)
	}
	// Only now, with the secret proven, does the school's status show (no oracle on school codes).
	if school.Status == "cancelled" {
		return nil, ErrSchoolClosed
	}
	if req.Kind == appPassword && user.MustChangeSecret {
		// No session; the try still counts as a success (the secret was right), as it would on the portal.
		if err := d.DB.InTenant(ctx, school.TenantID, func(tx pgx.Tx) error {
			return tenantq.New(tx).StaffLoginSucceeded(ctx, deviceKey == "", user.ID)
		}); err != nil {
			return nil, fmt.Errorf("auth: login succeeded: %w", err)
		}
		return nil, ErrSetPasswordFirst
	}
	res, err := startSession(ctx, d, req, school, user, deviceKey == "")
	if err != nil {
		return nil, err
	}
	if req.Kind == password { // this browser is now known for this user (a fresh cookie each time)
		if res.Device, _, err = d.Device.issue(school.TenantID, user.ID); err != nil {
			return nil, err
		}
	}
	return res, nil
}

// knownDevice reports whether the try comes from a device this user has signed in on: for the driver and staff
// apps, an install that has had a session of that app; for the portal, a valid device cookie. key is the device's
// backoff key.
func knownDevice(ctx context.Context, d Deps, q *tenantq.Queries, req loginRequest, tenantID, userID int64) (
	string, bool, error) {
	prefix := strconv.FormatInt(tenantID, 10) + "|" + strconv.FormatInt(userID, 10) + "|"
	if req.Kind.app() {
		if req.InstallID == "" {
			return "", false, nil
		}
		client := req.Kind.client()
		ok, err := q.KnownAppInstall(ctx, &userID, client, &req.InstallID)
		if err != nil {
			return "", false, fmt.Errorf("known install: %w", err)
		}
		return client + "|" + prefix + req.InstallID, ok, nil
	}
	id, ok := d.Device.known(req.Device, tenantID, userID)
	return "web|" + prefix + id, ok, nil
}

// counted: this try was claimed against the daily cap (false for a known device's try past a closed cap).
func startSession(ctx context.Context, d Deps, req loginRequest, school tenantq.TenantByCodeRow,
	user tenantq.StaffForLoginRow, counted bool) (*loginResult, error) {
	client, lifetime := req.Kind.client(), float64(webSessionSecs)
	var installID *string
	if req.Kind.app() {
		installID = &req.InstallID
	}
	if req.Kind == pin { // the staff app keeps the portal's 7-day absolute end (human decision 2026-12-21)
		lifetime = float64(appSessionSecs)
	}
	token, hash, err := newToken(school.TenantID)
	if err != nil {
		return nil, err
	}
	res := &loginResult{Token: token, Principal: Principal{
		TenantID: school.TenantID, Client: client, UserID: user.ID, Role: user.Role, CampusID: user.CampusID,
		Name: user.Name, MustChangeSecret: user.MustChangeSecret, ReadOnly: school.Status == "suspended",
	}}
	err = d.DB.InTenant(ctx, school.TenantID, func(tx pgx.Tx) error {
		q := tenantq.New(tx)
		if err := q.StaffLoginSucceeded(ctx, counted, user.ID); err != nil {
			return err
		}
		// A session the client already holds is ended, never upgraded (no fixation). Under RLS this only reaches
		// this school's sessions. It may belong to another user of the school: the caller holds its token, so ending
		// it gives them nothing they couldn't do with logout.
		if t, oldHash, ok := parseToken(req.Presented); ok && t == school.TenantID {
			if err := q.RevokeSessionByHash(ctx, oldHash); err != nil {
				return err
			}
		}
		if req.Kind.app() { // one app session per user and app: the new phone logs the old one out
			if err := q.RevokeAppSessions(ctx, &user.ID, client); err != nil {
				return err
			}
		}
		id, err := q.CreateSession(ctx, tenantq.CreateSessionParams{
			TokenHash: hash, UserID: &user.ID, Client: client, InstallID: installID,
			ReadOnly: res.Principal.ReadOnly, LifetimeSecs: lifetime, Ip: req.IP, UserAgent: truncate(req.UserAgent, 300),
		})
		if err != nil {
			return err
		}
		res.Principal.SessionID = id
		s, err := q.CurrentSchool(ctx)
		if err != nil {
			return err
		}
		res.Principal.TenantCode, res.Principal.TenantName = s.Code, s.DisplayName
		res.Principal.TenantInstitutionKind = institutionKindOrDefault(s.InstitutionKind)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("auth: start session: %w", err)
	}
	return res, nil
}

func truncate(s string, n int) *string {
	if len(s) > n {
		s = s[:n]
	}
	return &s
}
