package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"reflect"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/shared/features"
	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/store/tenantq"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/db"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

// Paths, shared with the router in cmd/schoolfleet, which decides what each one runs behind.
const (
	PathAuthConfig = "/api/auth/config"
	PathLogin      = "/api/auth/login"
	PathPIN        = "/api/auth/app/pin"
	// PathStaffApp is the staff app's sign-in: the portal password, bound to the install (M8R.27).
	PathStaffApp = "/api/auth/app/password"
	PathLogout   = "/api/auth/logout"
	PathMe       = "/api/me"
	// PathOTP and PathOTPVerify are the parent app's sign-in (pre-session, like PathLogin and PathPIN).
	PathOTP       = "/api/auth/app/otp"
	PathOTPVerify = "/api/auth/app/otp/verify"
	// PathStudentOTPSend and PathStudentOTPVerify are the student app's OTP sign-in (M8R.33, A40).
	PathStudentOTPSend   = "/api/student/auth/otp/send"
	PathStudentOTPVerify = "/api/student/auth/otp/verify"
	PathPushToken        = "/api/auth/push-token" // #nosec G101 -- a URL path, not a credential
)

// Register adds the auth operations (docs/04 "Auth (all clients)").
func Register(api huma.API) {
	registerSetPassword(api)
	registerChangeSecret(api)
	huma.Register(api, huma.Operation{
		OperationID: "auth-config", Method: http.MethodGet, Path: PathAuthConfig, Tags: []string{"auth"},
		Summary: "Public auth policy flags (staging_disable_2fa is true only on APP_ENV=staging with STAGING_DISABLE_2FA=true and zero non-demo tenants)",
	}, authConfigHandler)
	huma.Register(api, huma.Operation{
		OperationID: "auth-login", Method: http.MethodPost, Path: PathLogin, Tags: []string{"auth"},
		Summary: "Portal sign-in: school code, mobile and password → session cookie",
		Errors:  []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusLocked},
	}, portalLogin)
	huma.Register(api, huma.Operation{
		OperationID: "auth-pin", Method: http.MethodPost, Path: PathPIN, Tags: []string{"auth"},
		Summary: "Driver/attendant app sign-in: school code, mobile and PIN → bearer token bound to the install",
		Errors:  []int{http.StatusUnauthorized, http.StatusLocked},
	}, pinLogin)
	huma.Register(api, huma.Operation{
		OperationID: "auth-staff-app", Method: http.MethodPost, Path: PathStaffApp, Tags: []string{"auth"},
		Summary: "Staff app sign-in (owner, admin, transport manager): school code, mobile and portal password → " +
			"bearer token bound to the install (7 days, not renewed); alerts inbox and pushes only",
		Errors: []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusLocked},
	}, staffAppLogin)
	otpSendSchema := huma.SchemaFromType(api.OpenAPI().Components.Schemas, reflect.TypeOf(otpSendBody{}))
	otpResponses := map[string]*huma.Response{
		"200": {Description: "Staging zero-2FA direct session", Content: map[string]*huma.MediaType{"application/json": {Schema: otpSendSchema}}},
		"202": {Description: "Accepted (empty body; SMS queued only for invited guardians)"},
	}
	studentOtpResponses := map[string]*huma.Response{
		"200": {Description: "OK (empty body anti-oracle, or staging_direct session on staging zero-2FA)", Content: map[string]*huma.MediaType{"application/json": {Schema: otpSendSchema}}},
	}
	huma.Register(api, huma.Operation{
		OperationID: "auth-otp", Method: http.MethodPost, Path: PathOTP, Tags: []string{"auth"},
		Summary: "Parent app sign-in, step 1: school code and mobile → an SMS code to invited guardians " +
			"(202 for every mobile); on staging zero-2FA with install_id returns 200 staging_direct session",
		DefaultStatus: http.StatusAccepted,
		Responses:     otpResponses,
		Errors:        []int{http.StatusUnauthorized, http.StatusLocked, http.StatusUnprocessableEntity, http.StatusTooManyRequests},
	}, otpRequestHandler)
	huma.Register(api, huma.Operation{
		OperationID: "auth-otp-verify", Method: http.MethodPost, Path: PathOTPVerify, Tags: []string{"auth"},
		Summary: "Parent app sign-in, step 2: the SMS code → bearer token bound to the install (90 days, renewed on use)",
		Errors:  []int{http.StatusUnauthorized, http.StatusLocked, http.StatusTooManyRequests},
	}, otpVerifyHandler)
	huma.Register(api, huma.Operation{
		OperationID: "student-otp-send", Method: http.MethodPost, Path: PathStudentOTPSend, Tags: []string{"student"},
		Summary: "Student app sign-in, step 1: school code and mobile → scoped SMS code when enabled and eligible " +
			"(200 always, anti-oracle); on staging zero-2FA with install_id returns 200 staging_direct session",
		DefaultStatus: http.StatusOK,
		Responses:     studentOtpResponses,
		Errors:        []int{http.StatusUnauthorized, http.StatusLocked, http.StatusUnprocessableEntity, http.StatusTooManyRequests},
	}, studentOTPSendHandler)
	huma.Register(api, huma.Operation{
		OperationID: "student-otp-verify", Method: http.MethodPost, Path: PathStudentOTPVerify, Tags: []string{"student"},
		Summary: "Student app sign-in, step 2: scoped SMS code → bearer token bound to the install (90 days, renewed on use)",
		Errors:  []int{http.StatusUnauthorized, http.StatusLocked, http.StatusTooManyRequests},
	}, studentOTPVerifyHandler)
	huma.Register(api, huma.Operation{
		OperationID: "auth-push-token", Method: http.MethodPost, Path: PathPushToken, Tags: []string{"auth"},
		Summary:       "Parent / driver / staff / student app: register this install's FCM token for the signed-in session",
		DefaultStatus: http.StatusNoContent,
		Errors:        []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests},
	}, registerPushToken)
	huma.Register(api, huma.Operation{
		OperationID: "auth-logout", Method: http.MethodPost, Path: PathLogout, Tags: []string{"auth"},
		Summary:       "Sign out: ends this session",
		DefaultStatus: http.StatusNoContent,
		Errors:        []int{http.StatusUnauthorized, http.StatusForbidden},
	}, logout)
	huma.Register(api, huma.Operation{
		OperationID: "auth-me", Method: http.MethodGet, Path: PathMe, Tags: []string{"auth"},
		Summary: "Who is signed in (decides the app's tab set and the portal's menu)",
		Errors:  []int{http.StatusUnauthorized},
	}, me)
}

// ── shapes ──

type userBody struct {
	ID               int64  `json:"id"`
	Name             string `json:"name"`
	Role             string `json:"role" enum:"owner,admin,transport_manager,driver,attendant"`
	CampusID         *int64 `json:"campus_id" doc:"null = all campuses"`
	MustChangeSecret bool   `json:"must_change_secret"`
}

type guardianBody struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type studentBody struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	AdmissionNo string `json:"admission_no"`
	ClassName   string `json:"class_name"`
	Section     string `json:"section"`
}

type schoolBody struct {
	ID              int64  `json:"id"`
	Code            string `json:"code"`
	Name            string `json:"name"`
	InstitutionKind string `json:"institution_kind" enum:"school,university,trust"`
}

type MeBody struct {
	Client      string        `json:"client" enum:"web,driver_app,parent_app,staff_app,student_app"`
	User        *userBody     `json:"user,omitempty" doc:"school staff or crew"`
	Guardian    *guardianBody `json:"guardian,omitempty" doc:"parent"`
	Student     *studentBody  `json:"student,omitempty" doc:"student"`
	School      schoolBody    `json:"school"`
	ReadOnly    bool          `json:"read_only" doc:"suspended school or Previa support view: writes are refused"`
	Permissions []string      `json:"permissions" doc:"docs/05 §2 code names; a UI hint, the API enforces them"`
	Features    *FeaturesBody `json:"features,omitempty" doc:"product switches for this school (M8R.11, M8R.33), on GET /api/me only: the apps hide what is off"`
}

// FeaturesBody is what the apps and the portal show. Live location and boarding photos are on only when both the
// server config and the school's setting are (internal/shared/features); SOS follows the config alone; student
// toggles come from tenant_settings (M8R.33).
type FeaturesBody struct {
	SOS                 bool `json:"sos" doc:"crew SOS button, portal siren (config SOS_ENABLED)"`
	LiveLocation        bool `json:"live_location" doc:"parents' and students' live map, Track the bus, stop names (config LIVE_LOCATION_ENABLED and tenant_settings.live_location)"`
	BoardingPhotos      bool `json:"boarding_photos" doc:"photo links on boardings (config BOARDING_PHOTOS_ENABLED and tenant_settings.photo_on_tap)"`
	StudentLoginEnabled bool `json:"student_login_enabled" doc:"student app OTP login enabled (tenant_settings.student_login_enabled)"`
	StudentSelfAbsence  bool `json:"student_self_absence" doc:"students may mark and cancel own absences (tenant_settings.student_self_absence)"`
}

// FeaturesFrom is the response shape of s.
func FeaturesFrom(s features.Switches) *FeaturesBody {
	return &FeaturesBody{SOS: s.SOS, LiveLocation: s.LiveLocation, BoardingPhotos: s.BoardingPhotos}
}

// MeBodyFor returns the MeBody (with Features) for the signed-in principal; used by GET /api/me and GET /api/student/me.
func MeBodyFor(ctx context.Context, p *Principal) (MeBody, error) {
	b := meFrom(p)
	sw, stLogin, stSelfAbs, err := schoolFeaturesAll(ctx)
	if err != nil {
		return MeBody{}, err
	}
	fb := FeaturesFrom(sw)
	fb.StudentLoginEnabled = stLogin
	fb.StudentSelfAbsence = stSelfAbs
	b.Features = fb
	return b, nil
}

func meFrom(p *Principal) MeBody {
	b := MeBody{Client: p.Client, ReadOnly: p.ReadOnly, Permissions: p.Permissions(),
		School: schoolBody{ID: p.TenantID, Code: p.TenantCode, Name: p.TenantName,
			InstitutionKind: institutionKindOrDefault(p.TenantInstitutionKind)}}
	switch {
	case p.GuardianID != 0:
		b.Guardian = &guardianBody{ID: p.GuardianID, Name: p.Name}
	case p.StudentID != 0:
		b.Student = &studentBody{ID: p.StudentID, Name: p.Name, AdmissionNo: p.AdmissionNo,
			ClassName: p.ClassName, Section: p.Section}
	default:
		b.User = &userBody{ID: p.UserID, Name: p.Name, Role: p.Role, CampusID: p.CampusID,
			MustChangeSecret: p.MustChangeSecret}
	}
	return b
}

// clientInfo is filled from the connection, not the body. Nginx overwrites X-Forwarded-For with the real client IP
// (infra/nginx/snippets/schoolfleet-proxy.conf); the header is believed only when the connection itself comes from
// the Nginx hop (Deps.TrustedProxies), so a client that reaches the API another way can't choose its own address.
// It is stored on the session for the audit view and keys the per-IP sign-in limits.
type clientInfo struct {
	ip        *netip.Addr
	userAgent string
}

func (c *clientInfo) resolve(ctx huma.Context) {
	c.userAgent = ctx.Header("User-Agent")
	var trusted []netip.Prefix
	if d, err := depsFrom(ctx.Context()); err == nil {
		trusted = d.TrustedProxies
	}
	c.ip = httpx.ClientIP(ctx.RemoteAddr(), ctx.Header("X-Forwarded-For"), trusted)
}

// ── public auth config (M12.0, A46) ──

type authConfigOut struct {
	Body struct {
		StagingDisable2FA bool `json:"staging_disable_2fa" doc:"true only on APP_ENV=staging with STAGING_DISABLE_2FA=true and zero non-demo tenants"`
	}
}

func authConfigHandler(ctx context.Context, _ *struct{}) (*authConfigOut, error) {
	d, err := depsFrom(ctx)
	if err != nil {
		return nil, err
	}
	enabled, err := d.StagingZero2FAEnabled(ctx)
	if err != nil {
		return nil, err
	}
	out := &authConfigOut{}
	out.Body.StagingDisable2FA = enabled
	return out, nil
}

// ── portal login ──

type portalLoginIn struct {
	Origin    string `header:"Origin"`
	Presented string `cookie:"__Host-sf_sid"`
	Device    string `cookie:"__Host-sf_dev"`
	Body      struct {
		SchoolCode string `json:"school_code" pattern:"^[A-Za-z0-9-]{3,30}$"`
		Mobile     string `json:"mobile" pattern:"^[6-9][0-9]{9}$"`
		Password   string `json:"password" minLength:"1" maxLength:"128"`
	}
	client clientInfo
}

func (in *portalLoginIn) Resolve(ctx huma.Context) []error { in.client.resolve(ctx); return nil }

type portalLoginOut struct {
	SetCookie []http.Cookie `header:"Set-Cookie"`
	Body      MeBody
}

func portalLogin(ctx context.Context, in *portalLoginIn) (*portalLoginOut, error) {
	d, err := depsFrom(ctx)
	if err != nil {
		return nil, err
	}
	// No session cookie exists yet, so SameSite can't protect this request: the Origin must be the portal's.
	if !d.originAllowed(in.Origin) {
		return nil, ErrCSRF
	}
	res, err := login(ctx, d, loginRequest{
		Kind: password, SchoolCode: in.Body.SchoolCode, Mobile: in.Body.Mobile, Secret: in.Body.Password,
		Presented: in.Presented, Device: in.Device, IP: in.client.ip, UserAgent: in.client.userAgent,
	})
	if err != nil {
		return nil, err
	}
	csrf, err := randomToken()
	if err != nil {
		return nil, err
	}
	out := &portalLoginOut{
		SetCookie: []http.Cookie{
			sessionCookie(res.Token, webSessionSecs),
			csrfCookie(csrf, webSessionSecs),
		},
		Body: meFrom(&res.Principal),
	}
	if res.Device != "" {
		out.SetCookie = append(out.SetCookie, deviceCookie(res.Device))
	}
	return out, nil
}

func sessionCookie(v string, maxAge int) http.Cookie {
	return http.Cookie{Name: SessionCookie, Value: v, Path: "/", MaxAge: maxAge, Secure: true, HttpOnly: true,
		SameSite: http.SameSiteStrictMode}
}

// csrfCookie is readable by the portal's script, which echoes it in X-CSRF-Token (frontend/src/api/client.ts).
func csrfCookie(v string, maxAge int) http.Cookie {
	// #nosec G124 -- not HttpOnly on purpose: double-submit needs the script to read it; it grants nothing alone.
	return http.Cookie{Name: CSRFCookie, Value: v, Path: "/", MaxAge: maxAge, Secure: true,
		SameSite: http.SameSiteStrictMode}
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("auth: csrf token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// ── driver app PIN ──

type pinLoginIn struct {
	Authorization string `header:"Authorization" doc:"an earlier token on this install, if any: it is revoked"`
	Body          struct {
		SchoolCode string `json:"school_code" pattern:"^[A-Za-z0-9-]{3,30}$"`
		Mobile     string `json:"mobile" pattern:"^[6-9][0-9]{9}$"`
		PIN        string `json:"pin" pattern:"^[0-9]{6}$"`
		InstallID  string `json:"install_id" pattern:"^[A-Za-z0-9-]{16,64}$" doc:"random id the app made at install; send it as X-Install-Id on every request"`
	}
	client clientInfo
}

func (in *pinLoginIn) Resolve(ctx huma.Context) []error { in.client.resolve(ctx); return nil }

type pinLoginOut struct {
	Body struct {
		Token string `json:"token" doc:"send as Authorization: Bearer <token>; keep it in expo-secure-store"`
		MeBody
	}
}

func pinLogin(ctx context.Context, in *pinLoginIn) (*pinLoginOut, error) {
	d, err := depsFrom(ctx)
	if err != nil {
		return nil, err
	}
	presented, _ := strings.CutPrefix(in.Authorization, "Bearer ")
	res, err := login(ctx, d, loginRequest{
		Kind: pin, SchoolCode: in.Body.SchoolCode, Mobile: in.Body.Mobile, Secret: in.Body.PIN,
		InstallID: in.Body.InstallID, Presented: presented, IP: in.client.ip, UserAgent: in.client.userAgent,
	})
	if err != nil {
		return nil, err
	}
	out := &pinLoginOut{}
	out.Body.Token, out.Body.MeBody = res.Token, meFrom(&res.Principal)
	return out, nil
}

// ── staff app password (M8R.27) ──

type staffAppLoginIn struct {
	Authorization string `header:"Authorization" doc:"an earlier token on this install, if any: it is revoked"`
	Body          struct {
		SchoolCode string `json:"school_code" pattern:"^[A-Za-z0-9-]{3,30}$"`
		Mobile     string `json:"mobile" pattern:"^[6-9][0-9]{9}$"`
		Password   string `json:"password" minLength:"1" maxLength:"128"`
		InstallID  string `json:"install_id" pattern:"^[A-Za-z0-9-]{16,64}$" doc:"random id the app made at install; send it as X-Install-Id on every request"`
	}
	client clientInfo
}

func (in *staffAppLoginIn) Resolve(ctx huma.Context) []error { in.client.resolve(ctx); return nil }

// staffAppLogin: the same checks, backoff and daily cap as the portal's sign-in (one count per user over both).
func staffAppLogin(ctx context.Context, in *staffAppLoginIn) (*pinLoginOut, error) {
	d, err := depsFrom(ctx)
	if err != nil {
		return nil, err
	}
	presented, _ := strings.CutPrefix(in.Authorization, "Bearer ")
	res, err := login(ctx, d, loginRequest{
		Kind: appPassword, SchoolCode: in.Body.SchoolCode, Mobile: in.Body.Mobile, Secret: in.Body.Password,
		InstallID: in.Body.InstallID, Presented: presented, IP: in.client.ip, UserAgent: in.client.userAgent,
	})
	if err != nil {
		return nil, err
	}
	out := &pinLoginOut{}
	out.Body.Token, out.Body.MeBody = res.Token, meFrom(&res.Principal)
	return out, nil
}

// ── parent app OTP ──

type otpRequestIn struct {
	Authorization string `header:"Authorization" doc:"an earlier token on this install, if any: revoked on staging direct login"`
	InstallHeader string `header:"X-Install-Id" doc:"optional fallback install id for staging zero-2FA direct login"`
	Body          struct {
		SchoolCode string `json:"school_code" pattern:"^[A-Za-z0-9-]{3,30}$"`
		Mobile     string `json:"mobile" pattern:"^[6-9][0-9]{9}$"`
		InstallID  string `json:"install_id,omitempty" pattern:"^[A-Za-z0-9-]{16,64}$" required:"false" doc:"optional install id for staging zero-2FA 1-step login (docs/02 A46)"`
	}
	client clientInfo
}

func (in *otpRequestIn) Resolve(ctx huma.Context) []error { in.client.resolve(ctx); return nil }

type otpSendBody struct {
	StagingDirect bool          `json:"staging_direct,omitempty" doc:"true when staging zero-2FA issued a session directly without sending an OTP"`
	Token         string        `json:"token,omitempty" doc:"present when staging_direct=true; same bearer token as /otp/verify"`
	Client        string        `json:"client,omitempty" enum:"web,driver_app,parent_app,staff_app,student_app"`
	Guardian      *guardianBody `json:"guardian,omitempty"`
	Student       *studentBody  `json:"student,omitempty"`
	School        *schoolBody   `json:"school,omitempty"`
	ReadOnly      *bool         `json:"read_only,omitempty"`
	Permissions   []string      `json:"permissions,omitempty"`
}

func otpStream(status int, body *otpSendBody) *huma.StreamResponse {
	return &huma.StreamResponse{
		Body: func(ctx huma.Context) {
			ctx.SetStatus(status)
			if body == nil {
				return
			}
			ctx.SetHeader("Content-Type", "application/json")
			_ = json.NewEncoder(ctx.BodyWriter()).Encode(body)
		},
	}
}

func stagingDirectBody(res *loginResult) *otpSendBody {
	m := meFrom(&res.Principal)
	ro := m.ReadOnly
	return &otpSendBody{
		StagingDirect: true,
		Token:         res.Token,
		Client:        m.Client,
		Guardian:      m.Guardian,
		Student:       m.Student,
		School:        &m.School,
		ReadOnly:      &ro,
		Permissions:   m.Permissions,
	}
}

func resolveOptionalInstallID(bodyID, headerID string) (string, error) {
	id := strings.TrimSpace(bodyID)
	if id == "" {
		id = strings.TrimSpace(headerID)
	}
	if id == "" {
		return "", nil
	}
	if !installIDRE.MatchString(id) {
		return "", errInvalidInstallID
	}
	return id, nil
}

func otpRequestHandler(ctx context.Context, in *otpRequestIn) (*huma.StreamResponse, error) {
	d, err := depsFrom(ctx)
	if err != nil {
		return nil, err
	}
	enabled, err := d.StagingZero2FAEnabled(ctx)
	if err != nil {
		return nil, err
	}
	if enabled {
		installID, err := resolveOptionalInstallID(in.Body.InstallID, in.InstallHeader)
		if err != nil {
			return nil, err
		}
		if installID != "" {
			presented, _ := strings.CutPrefix(in.Authorization, "Bearer ")
			res, err := stagingDirectParentLogin(ctx, d, otpVerify{
				SchoolCode: in.Body.SchoolCode, Mobile: in.Body.Mobile, InstallID: installID,
				Presented: presented, IP: in.client.ip, UserAgent: in.client.userAgent,
			})
			if err != nil {
				return nil, err
			}
			return otpStream(http.StatusOK, stagingDirectBody(res)), nil
		}
	}
	if err := requestOTP(ctx, d, otpRequest{SchoolCode: in.Body.SchoolCode, Mobile: in.Body.Mobile, IP: in.client.ip}); err != nil {
		return nil, err
	}
	return otpStream(http.StatusAccepted, nil), nil
}

type otpVerifyIn struct {
	Authorization string `header:"Authorization" doc:"an earlier token on this install, if any: it is revoked"`
	Body          struct {
		SchoolCode string `json:"school_code" pattern:"^[A-Za-z0-9-]{3,30}$"`
		Mobile     string `json:"mobile" pattern:"^[6-9][0-9]{9}$"`
		Code       string `json:"code" pattern:"^[0-9]{6}$"`
		InstallID  string `json:"install_id" pattern:"^[A-Za-z0-9-]{16,64}$" doc:"random id the app made at install; send it as X-Install-Id on every request"`
	}
	client clientInfo
}

func (in *otpVerifyIn) Resolve(ctx huma.Context) []error { in.client.resolve(ctx); return nil }

func otpVerifyHandler(ctx context.Context, in *otpVerifyIn) (*pinLoginOut, error) {
	d, err := depsFrom(ctx)
	if err != nil {
		return nil, err
	}
	presented, _ := strings.CutPrefix(in.Authorization, "Bearer ")
	res, err := verifyOTP(ctx, d, otpVerify{
		SchoolCode: in.Body.SchoolCode, Mobile: in.Body.Mobile, Code: in.Body.Code, InstallID: in.Body.InstallID,
		Presented: presented, IP: in.client.ip, UserAgent: in.client.userAgent,
	})
	if err != nil {
		return nil, err
	}
	out := &pinLoginOut{}
	out.Body.Token, out.Body.MeBody = res.Token, meFrom(&res.Principal)
	return out, nil
}

// ── student app OTP (M8R.33) ──

func studentOTPSendHandler(ctx context.Context, in *otpRequestIn) (*huma.StreamResponse, error) {
	d, err := depsFrom(ctx)
	if err != nil {
		return nil, err
	}
	enabled, err := d.StagingZero2FAEnabled(ctx)
	if err != nil {
		return nil, err
	}
	if enabled {
		installID, err := resolveOptionalInstallID(in.Body.InstallID, in.InstallHeader)
		if err != nil {
			return nil, err
		}
		if installID != "" {
			presented, _ := strings.CutPrefix(in.Authorization, "Bearer ")
			res, err := stagingDirectStudentLogin(ctx, d, otpVerify{
				SchoolCode: in.Body.SchoolCode, Mobile: in.Body.Mobile, InstallID: installID,
				Presented: presented, IP: in.client.ip, UserAgent: in.client.userAgent,
			})
			if err != nil {
				return nil, err
			}
			return otpStream(http.StatusOK, stagingDirectBody(res)), nil
		}
	}
	if err := requestStudentOTP(ctx, d, otpRequest{SchoolCode: in.Body.SchoolCode, Mobile: in.Body.Mobile, IP: in.client.ip}); err != nil {
		return nil, err
	}
	return otpStream(http.StatusOK, nil), nil
}

func studentOTPVerifyHandler(ctx context.Context, in *otpVerifyIn) (*pinLoginOut, error) {
	d, err := depsFrom(ctx)
	if err != nil {
		return nil, err
	}
	presented, _ := strings.CutPrefix(in.Authorization, "Bearer ")
	res, err := verifyStudentOTP(ctx, d, otpVerify{
		SchoolCode: in.Body.SchoolCode, Mobile: in.Body.Mobile, Code: in.Body.Code, InstallID: in.Body.InstallID,
		Presented: presented, IP: in.client.ip, UserAgent: in.client.userAgent,
	})
	if err != nil {
		return nil, err
	}
	out := &pinLoginOut{}
	out.Body.Token, out.Body.MeBody = res.Token, meFrom(&res.Principal)
	return out, nil
}

var errAppOnly = httpx.NewError(http.StatusForbidden, "forbidden", "Push notifications are for the mobile app.")

type pushTokenIn struct {
	Body struct {
		Platform   string `json:"platform" enum:"android,ios"`
		FCMToken   string `json:"fcm_token" minLength:"20" maxLength:"1024" pattern:"^[A-Za-z0-9_:.-]+$"`
		AppVersion string `json:"app_version" pattern:"^[0-9A-Za-z.+-]{1,32}$"`
	}
}

// registerPushToken runs in the request transaction. A read-only session (suspended school, support view) is
// answered 204 without storing anything: nothing is pushed to it, and the app needn't retry.
func registerPushToken(ctx context.Context, in *pushTokenIn) (*struct{}, error) {
	p, ok := FromContext(ctx)
	if !ok {
		return nil, ErrUnauthenticated
	}
	if p.Client == ClientWeb {
		return nil, errAppOnly
	}
	if p.ReadOnly {
		return nil, nil
	}
	d, err := depsFrom(ctx)
	if err != nil {
		return nil, err
	}
	if !d.Limits.allowPushToken(p.SessionID) {
		return nil, ErrRateLimited
	}
	tx, ok := db.TxFrom(ctx)
	if !ok {
		return nil, errors.New("auth: push token outside the request transaction")
	}
	q := tenantq.New(tx)
	id, err := q.UpsertPushToken(ctx, p.SessionID, in.Body.Platform, in.Body.FCMToken, in.Body.AppVersion)
	if err != nil {
		return nil, fmt.Errorf("auth: push token: %w", err)
	}
	if err := q.RetireOtherPushTokens(ctx, p.SessionID, id); err != nil {
		return nil, fmt.Errorf("auth: push token: %w", err)
	}
	return nil, nil
}

// ── logout and me ──

type logoutOut struct {
	SetCookie []http.Cookie `header:"Set-Cookie"`
}

// logout runs behind SessionOnly, not the request transaction: a read-only session (suspended school, support
// view) must still be able to end itself.
func logout(ctx context.Context, _ *struct{}) (*logoutOut, error) {
	d, err := depsFrom(ctx)
	if err != nil {
		return nil, err
	}
	p, ok := FromContext(ctx)
	if !ok {
		return nil, ErrUnauthenticated
	}
	if err := d.DB.InTenant(ctx, p.TenantID, func(tx pgx.Tx) error {
		return tenantq.New(tx).RevokeSession(ctx, p.SessionID)
	}); err != nil {
		return nil, fmt.Errorf("auth: logout: %w", err)
	}
	out := &logoutOut{}
	if p.Client == ClientWeb {
		out.SetCookie = []http.Cookie{sessionCookie("", -1), csrfCookie("", -1)}
	}
	return out, nil
}

type meOut struct{ Body MeBody }

func me(ctx context.Context, _ *struct{}) (*meOut, error) {
	p, ok := FromContext(ctx)
	if !ok {
		return nil, ErrUnauthenticated
	}
	b, err := MeBodyFor(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("auth: me: %w", err)
	}
	return &meOut{Body: b}, nil
}

// SchoolFeatures is the request's school's product switches: the server config (features.From) combined with the
// school's own settings, read in the request transaction. The parent and student live and photo endpoints enforce
// them (M8R.11a). Both server halves off (Phase 1): no query.
func SchoolFeatures(ctx context.Context) (features.Switches, error) {
	sw := features.From(ctx)
	if !sw.LiveLocation && !sw.BoardingPhotos {
		return sw, nil
	}
	tx, ok := db.TxFrom(ctx)
	if !ok {
		return features.Switches{}, errors.New("auth: features outside the request transaction")
	}
	st, err := tenantq.New(tx).SchoolFeatureSettings(ctx)
	if err != nil {
		return features.Switches{}, fmt.Errorf("school features: %w", err)
	}
	return sw.School(st.LiveLocation, st.PhotoOnTap), nil
}

func schoolFeaturesAll(ctx context.Context) (sw features.Switches, studentLogin, studentSelfAbsence bool, err error) {
	sw = features.From(ctx)
	tx, ok := db.TxFrom(ctx)
	if !ok {
		return features.Switches{}, false, false, errors.New("auth: features outside the request transaction")
	}
	st, err := tenantq.New(tx).SchoolFeatureSettings(ctx)
	if err != nil {
		return features.Switches{}, false, false, fmt.Errorf("school features: %w", err)
	}
	return sw.School(st.LiveLocation, st.PhotoOnTap), st.StudentLoginEnabled, st.StudentSelfAbsence, nil
}

// SessionOnly authenticates without opening the request transaction (logout).
func (d Deps) SessionOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res, err := d.Resolve(r)
		if err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		next.ServeHTTP(w, r.WithContext(res.Ctx))
	})
}
