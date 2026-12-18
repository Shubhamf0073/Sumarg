package worker

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/config"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
)

// PushMessage is one notification to one device.
type PushMessage struct {
	Token    string
	Platform string // android | ios
	Title    string
	Body     string
	Data     map[string]string // deep link: screen and ids only (docs/07 §3)
	Channel  string            // Android notification channel (pushChannel*); the app creates them (M5.3)
	Urgent   bool              // SOS: iOS time-sensitive interruption level
}

// PushSender delivers one push. ErrTokenInvalid: the token will never work again (the caller marks it invalid);
// any other error may be retried. Errors never carry the token or the text.
type PushSender interface {
	Send(ctx context.Context, m PushMessage) error
}

// ErrTokenInvalid: FCM said the token is unregistered or not one of this project's (an iOS APNs device token
// registered before the app moved to FCM tokens lands here too).
var ErrTokenInvalid = errors.New("push token invalid")

// Android notification channels (the app registers the same ids, M5.3): SOS rings at high importance with sound,
// staff alerts at high importance, every trip update on the default one.
const (
	pushChannelSOS    = "sos"
	pushChannelAlerts = "alerts"
	pushChannelTrip   = "trip"
)

// NewPushSender builds the FCM sender from the service-account file, or a stub that only logs when FCM_PROJECT_ID is
// empty (config allows that only in APP_ENV=local and staging).
func NewPushSender(cfg config.Config, log *slog.Logger, clk clock.Clock) (PushSender, error) {
	if cfg.FCMProjectID == "" {
		return StubPush{Log: log}, nil
	}
	// #nosec G304 -- the path is the operator's FCM_SERVICE_ACCOUNT_FILE setting, not request input.
	raw, err := os.ReadFile(cfg.FCMServiceAccountFile)
	if err != nil {
		return nil, fmt.Errorf("fcm: read service account file: %w", err)
	}
	return NewFCM(cfg.FCMProjectID, raw, clk)
}

// StubPush logs that a push would have gone out, without the token or the text.
type StubPush struct{ Log *slog.Logger }

func (s StubPush) Send(ctx context.Context, m PushMessage) error {
	s.Log.InfoContext(ctx, "stub push (FCM_PROJECT_ID empty, APP_ENV=local or staging)", slog.String("platform", m.Platform),
		slog.String("screen", m.Data["screen"]), slog.String("channel", m.Channel))
	return nil
}

// FCM sends through the FCM HTTP v1 API (docs/02 A10) with an OAuth2 access token it gets from Google for the
// service account (a signed JWT, RFC 7523) and keeps until 5 min before it expires (~55 min).
type FCM struct {
	ProjectID   string
	ClientEmail string
	Key         *rsa.PrivateKey
	Client      *http.Client
	Clock       clock.Clock
	TokenURL    string // tests; empty = Google's token endpoint
	SendURL     string // tests; empty = fcm.googleapis.com for ProjectID

	mu       sync.Mutex
	access   string
	accessTo time.Time
}

const (
	googleTokenURL = "https://oauth2.googleapis.com/token" // #nosec G101 -- an endpoint, not a credential
	fcmScope       = "https://www.googleapis.com/auth/firebase.messaging"
	fcmTimeout     = 10 * time.Second
	// accessEarly: a cached access token is replaced this long before Google's expiry.
	accessEarly = 5 * time.Minute
)

type serviceAccount struct {
	Type        string `json:"type"`
	ClientEmail string `json:"client_email"`
	PrivateKey  string `json:"private_key"`
}

// NewFCM parses a service-account JSON key. Errors never quote the key.
func NewFCM(projectID string, serviceAccountJSON []byte, clk clock.Clock) (*FCM, error) {
	var sa serviceAccount
	if err := json.Unmarshal(serviceAccountJSON, &sa); err != nil {
		return nil, errors.New("fcm: service account file is not JSON")
	}
	if sa.Type != "service_account" || sa.ClientEmail == "" || sa.PrivateKey == "" {
		return nil, errors.New("fcm: service account file lacks type/client_email/private_key")
	}
	block, _ := pem.Decode([]byte(sa.PrivateKey))
	if block == nil {
		return nil, errors.New("fcm: service account private_key is not PEM")
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, errors.New("fcm: service account private_key is not PKCS#8")
	}
	rk, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("fcm: service account private_key is not RSA")
	}
	return &FCM{ProjectID: projectID, ClientEmail: sa.ClientEmail, Key: rk, Clock: clk,
		Client: &http.Client{Timeout: fcmTimeout}}, nil
}

// ErrPushAuth: the sender can't send at all for now — Google refused or couldn't be reached for the access token,
// or FCM refused it (a revoked key, a wrong project). Not the device's fault: the worker retries without counting a
// try (human decision 2026-12-16, after review).
var ErrPushAuth = errors.New("fcm: not authorised")

type fcmNotification struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

type fcmAndroid struct {
	Priority     string `json:"priority"`
	Notification struct {
		ChannelID string `json:"channel_id"`
	} `json:"notification"`
}

type fcmAPNS struct {
	Headers map[string]string `json:"headers"`
	Payload struct {
		APS map[string]string `json:"aps"`
	} `json:"payload"`
}

type fcmMessage struct {
	Token        string            `json:"token"`
	Notification fcmNotification   `json:"notification"`
	Data         map[string]string `json:"data,omitempty"`
	Android      fcmAndroid        `json:"android"`
	APNS         fcmAPNS           `json:"apns"`
}

// fcmBody is the v1 send request for m.
func fcmBody(m PushMessage) fcmMessage {
	out := fcmMessage{Token: m.Token, Notification: fcmNotification{Title: m.Title, Body: m.Body}, Data: m.Data}
	// Every push here is a visible, time-bound notification: high priority, so Android doesn't hold it in Doze.
	out.Android.Priority = "high"
	out.Android.Notification.ChannelID = m.Channel
	level := "active"
	if m.Urgent {
		level = "time-sensitive"
	}
	out.APNS.Headers = map[string]string{"apns-priority": "10"}
	out.APNS.Payload.APS = map[string]string{"sound": "default", "interruption-level": level}
	return out
}

func (f *FCM) Send(ctx context.Context, m PushMessage) error {
	tok, err := f.token(ctx)
	if err != nil {
		return err
	}
	body, err := json.Marshal(map[string]fcmMessage{"message": fcmBody(m)})
	if err != nil {
		return fmt.Errorf("fcm: encode: %w", err)
	}
	u := f.SendURL
	if u == "" {
		u = "https://fcm.googleapis.com/v1/projects/" + url.PathEscape(f.ProjectID) + "/messages:send"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("fcm: request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	resp, err := f.Client.Do(req)
	if err != nil {
		return fmt.Errorf("fcm: send: %w", err) // the URL only, never the body
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 == 2 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil
	}
	code, tokenBad := fcmErrorCode(io.LimitReader(resp.Body, 16384))
	if resp.StatusCode == http.StatusUnauthorized {
		f.forget(tok)
	}
	return classifyFCM(resp.StatusCode, code, tokenBad)
}

// fcmErrorCode is the FcmError errorCode in a v1 error response (UNREGISTERED, …), else its status, and whether a
// BadRequest field violation names the token (message.token). The message is not kept.
func fcmErrorCode(r io.Reader) (string, bool) {
	var out struct {
		Error struct {
			Status  string `json:"status"`
			Details []struct {
				Type            string `json:"@type"`
				ErrorCode       string `json:"errorCode"`
				FieldViolations []struct {
					Field string `json:"field"`
				} `json:"fieldViolations"`
			} `json:"details"`
		} `json:"error"`
	}
	_ = json.NewDecoder(r).Decode(&out)
	code, tokenBad := out.Error.Status, false
	for _, d := range out.Error.Details {
		if strings.HasSuffix(d.Type, "google.firebase.fcm.v1.FcmError") && d.ErrorCode != "" {
			code = d.ErrorCode
		}
		for _, v := range d.FieldViolations {
			if v.Field == "message.token" {
				tokenBad = true
			}
		}
	}
	return code, tokenBad
}

// classifyFCM maps a failed send to ErrTokenInvalid (the token is dead), ErrPushAuth (the sender can't send now) or a
// retryable error. INVALID_ARGUMENT retires the token only when FCM names the token as the bad field: otherwise it is
// our message that is wrong, and retiring tokens for it would switch off every parent's pushes.
func classifyFCM(status int, code string, tokenBad bool) error {
	switch {
	case code == "UNREGISTERED", code == "SENDER_ID_MISMATCH", code == "INVALID_ARGUMENT" && tokenBad:
		return fmt.Errorf("fcm: http %d %s: %w", status, code, ErrTokenInvalid)
	case status == http.StatusUnauthorized, code == "THIRD_PARTY_AUTH_ERROR":
		return fmt.Errorf("fcm: http %d %s: %w", status, code, ErrPushAuth)
	}
	// A 404 without an FcmError detail is the project or API (a wrong FCM_PROJECT_ID), not the token: retried.
	return fmt.Errorf("fcm: http %d %s", status, code)
}

// token is a cached access token, or a new one from Google.
func (f *FCM) token(ctx context.Context) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.Clock.Now()
	if f.access != "" && now.Before(f.accessTo) {
		return f.access, nil
	}
	tu := f.TokenURL
	if tu == "" {
		tu = googleTokenURL
	}
	assertion, err := f.assertion(now, tu)
	if err != nil {
		return "", err
	}
	form := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {assertion}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tu, strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("fcm: token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := f.Client.Do(req)
	if err != nil {
		return "", fmt.Errorf("fcm: token: %w: %w", ErrPushAuth, err)
	}
	defer resp.Body.Close()
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 16384)).Decode(&out)
	if resp.StatusCode/100 != 2 || out.AccessToken == "" {
		return "", fmt.Errorf("fcm: token: http %d: %w", resp.StatusCode, ErrPushAuth)
	}
	life := time.Duration(out.ExpiresIn) * time.Second
	if life <= accessEarly {
		life = accessEarly + time.Minute
	}
	f.access, f.accessTo = out.AccessToken, now.Add(life-accessEarly)
	return f.access, nil
}

// forget drops tok from the cache (FCM refused it), so the next send gets a new one.
func (f *FCM) forget(tok string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.access == tok {
		f.access = ""
	}
}

// assertion is the service account's signed JWT (RS256) asking for the FCM scope, valid for an hour.
func (f *FCM) assertion(now time.Time, aud string) (string, error) {
	enc := base64.RawURLEncoding
	header := enc.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims, err := json.Marshal(map[string]any{"iss": f.ClientEmail, "scope": fcmScope, "aud": aud,
		"iat": now.Unix(), "exp": now.Add(time.Hour).Unix()})
	if err != nil {
		return "", fmt.Errorf("fcm: claims: %w", err)
	}
	signing := header + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, f.Key, crypto.SHA256, sum[:])
	if err != nil {
		return "", fmt.Errorf("fcm: sign: %w", err)
	}
	return signing + "." + enc.EncodeToString(sig), nil
}
