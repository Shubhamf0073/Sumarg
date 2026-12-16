package worker

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
)

func testServiceAccount(t *testing.T) (*rsa.PrivateKey, []byte) {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	pemKey := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	raw, _ := json.Marshal(map[string]string{"type": "service_account", "client_email": "push@proj.iam.gserviceaccount.com",
		"private_key": string(pemKey), "token_uri": "https://evil.example/token"})
	return k, raw
}

// fakeGoogle is a token endpoint that checks the JWT's signature and claims, and an FCM endpoint that answers with
// the status and body a test sets per token.
type fakeGoogle struct {
	t        *testing.T
	key      *rsa.PublicKey
	tokens   atomic.Int32
	sends    atomic.Int32
	answer   map[string]func(w http.ResponseWriter)
	lastBody map[string]any
}

func (g *fakeGoogle) server() *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
			http.Error(w, "grant", http.StatusBadRequest)
			return
		}
		parts := strings.Split(r.Form.Get("assertion"), ".")
		if len(parts) != 3 {
			http.Error(w, "jwt", http.StatusBadRequest)
			return
		}
		sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
		sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
		if rsa.VerifyPKCS1v15(g.key, crypto.SHA256, sum[:], sig) != nil {
			http.Error(w, "sig", http.StatusUnauthorized)
			return
		}
		var c map[string]any
		raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
		_ = json.Unmarshal(raw, &c)
		if c["iss"] != "push@proj.iam.gserviceaccount.com" || c["scope"] != fcmScope ||
			!strings.HasSuffix(c["aud"].(string), "/token") || c["exp"].(float64)-c["iat"].(float64) != 3600 {
			http.Error(w, "claims", http.StatusBadRequest)
			return
		}
		g.tokens.Add(1)
		_, _ = w.Write([]byte(`{"access_token":"at-` + strconv.Itoa(int(g.tokens.Load())) + `","expires_in":3600}`))
	})
	mux.HandleFunc("POST /send", func(w http.ResponseWriter, r *http.Request) {
		g.sends.Add(1)
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer at-") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var body map[string]map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		g.lastBody = body["message"]
		tok, _ := body["message"]["token"].(string)
		if a, ok := g.answer[tok]; ok {
			a(w)
			return
		}
		_, _ = w.Write([]byte(`{"name":"projects/p/messages/1"}`))
	})
	return httptest.NewServer(mux)
}

func fcmErr(status int, code, errorCode string, field ...string) func(w http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		w.WriteHeader(status)
		details := ""
		if errorCode != "" {
			details = `,"details":[{"@type":"type.googleapis.com/google.firebase.fcm.v1.FcmError","errorCode":"` + errorCode + `"}`
			for _, f := range field {
				details += `,{"@type":"type.googleapis.com/google.rpc.BadRequest","fieldViolations":[{"field":"` + f +
					`","description":"bad"}]}`
			}
			details += `]`
		}
		_, _ = w.Write([]byte(`{"error":{"code":` + strconv.Itoa(status) + `,"message":"token abc… is bad","status":"` + code + `"` + details + `}}`))
	}
}

func TestFCMSend(t *testing.T) {
	k, raw := testServiceAccount(t)
	g := &fakeGoogle{t: t, key: &k.PublicKey, answer: map[string]func(http.ResponseWriter){
		"dead-token-000000000000": fcmErr(http.StatusNotFound, "NOT_FOUND", "UNREGISTERED"),
		"apns-token-000000000000": fcmErr(http.StatusBadRequest, "INVALID_ARGUMENT", "INVALID_ARGUMENT", "message.token"),
		"bad-payload-00000000000": fcmErr(http.StatusBadRequest, "INVALID_ARGUMENT", "INVALID_ARGUMENT",
			"message.notification.body"),
		"bad-plain-0000000000000": fcmErr(http.StatusBadRequest, "INVALID_ARGUMENT", "INVALID_ARGUMENT"),
		"other-proj-000000000000": fcmErr(http.StatusForbidden, "PERMISSION_DENIED", "SENDER_ID_MISMATCH"),
		"busy-token-000000000000": fcmErr(http.StatusTooManyRequests, "RESOURCE_EXHAUSTED", "QUOTA_EXCEEDED"),
		"down-token-000000000000": fcmErr(http.StatusServiceUnavailable, "UNAVAILABLE", ""),
		"bare-404-token-00000000": func(w http.ResponseWriter) { w.WriteHeader(http.StatusNotFound) },
		"auth-fails-token-000000": fcmErr(http.StatusUnauthorized, "UNAUTHENTICATED", ""),
		"apns-auth-token-0000000": fcmErr(http.StatusUnauthorized, "UNAUTHENTICATED", "THIRD_PARTY_AUTH_ERROR"),
	}}
	srv := g.server()
	defer srv.Close()
	clk := clock.NewFake(time.Date(2026, 12, 16, 3, 0, 0, 0, time.UTC))
	f, err := NewFCM("proj", raw, clk)
	if err != nil {
		t.Fatal(err)
	}
	f.Client, f.TokenURL, f.SendURL = srv.Client(), srv.URL+"/token", srv.URL+"/send"

	msg := PushMessage{Token: "good-token-000000000000", Platform: "android", Title: "On the bus", Body: "Aarav boarded",
		Data: map[string]string{"screen": "child", "student_id": "7"}, Channel: pushChannelTrip}
	if err := f.Send(t.Context(), msg); err != nil {
		t.Fatal(err)
	}
	m := g.lastBody
	if m["token"] != msg.Token || m["notification"].(map[string]any)["title"] != "On the bus" ||
		m["data"].(map[string]any)["student_id"] != "7" {
		t.Fatalf("message %v", m)
	}
	android := m["android"].(map[string]any)
	aps := m["apns"].(map[string]any)["payload"].(map[string]any)["aps"].(map[string]any)
	if android["priority"] != "high" || android["notification"].(map[string]any)["channel_id"] != "trip" ||
		aps["interruption-level"] != "active" {
		t.Fatalf("android %v aps %v", android, aps)
	}
	msg.Urgent, msg.Channel = true, pushChannelSOS
	if err := f.Send(t.Context(), msg); err != nil {
		t.Fatal(err)
	}
	aps = g.lastBody["apns"].(map[string]any)["payload"].(map[string]any)["aps"].(map[string]any)
	if aps["interruption-level"] != "time-sensitive" {
		t.Fatalf("SOS aps %v", aps)
	}
	// The access token is reused until 5 min before it expires (55 min), then fetched again.
	if n := g.tokens.Load(); n != 1 {
		t.Fatalf("token fetched %d times, want 1", n)
	}
	clk.Advance(54 * time.Minute)
	_ = f.Send(t.Context(), msg)
	if n := g.tokens.Load(); n != 1 {
		t.Fatalf("token fetched again before 55 min")
	}
	clk.Advance(2 * time.Minute)
	_ = f.Send(t.Context(), msg)
	if n := g.tokens.Load(); n != 2 {
		t.Fatalf("token not renewed after 55 min (%d)", n)
	}

	cases := []struct {
		token         string
		invalid, auth bool
	}{
		{"dead-token-000000000000", true, false},
		{"apns-token-000000000000", true, false},
		{"other-proj-000000000000", true, false},
		{"bare-404-token-00000000", false, false}, // the project, not the token
		{"bad-payload-00000000000", false, false}, // our message, not the token: never retire tokens for it
		{"bad-plain-0000000000000", false, false},
		{"busy-token-000000000000", false, false},
		{"down-token-000000000000", false, false},
		{"apns-auth-token-0000000", false, true},
		{"auth-fails-token-000000", false, true},
	}
	for _, c := range cases {
		msg.Token = c.token
		err := f.Send(t.Context(), msg)
		if err == nil || errors.Is(err, ErrTokenInvalid) != c.invalid || errors.Is(err, ErrPushAuth) != c.auth {
			t.Fatalf("%s: err %v", c.token, err)
		}
		if strings.Contains(err.Error(), c.token) || strings.Contains(err.Error(), "abc") {
			t.Fatalf("%s: error quotes the token or FCM's message: %v", c.token, err)
		}
	}
	// A 401 drops the cached token: the next send asks Google again.
	before := g.tokens.Load()
	msg.Token = "good-token-000000000000"
	if err := f.Send(t.Context(), msg); err != nil {
		t.Fatal(err)
	}
	if g.tokens.Load() != before+1 {
		t.Fatal("token kept after FCM refused it")
	}
}

func TestFCMTokenRefused(t *testing.T) {
	_, raw := testServiceAccount(t)
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	g := &fakeGoogle{t: t, key: &other.PublicKey} // signature won't verify
	srv := g.server()
	defer srv.Close()
	f, err := NewFCM("proj", raw, clock.NewFake(time.Date(2026, 12, 16, 3, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatal(err)
	}
	f.Client, f.TokenURL, f.SendURL = srv.Client(), srv.URL+"/token", srv.URL+"/send"
	err = f.Send(t.Context(), PushMessage{Token: "good-token-000000000000"})
	if !errors.Is(err, ErrPushAuth) || errors.Is(err, ErrTokenInvalid) || g.sends.Load() != 0 {
		t.Fatalf("err %v sends %d", err, g.sends.Load())
	}
}

func TestNewFCMRejects(t *testing.T) {
	_, good := testServiceAccount(t)
	var m map[string]string
	_ = json.Unmarshal(good, &m)
	bad := func(edit func(map[string]string)) []byte {
		c := map[string]string{}
		for k, v := range m {
			c[k] = v
		}
		edit(c)
		b, _ := json.Marshal(c)
		return b
	}
	for name, raw := range map[string][]byte{
		"not json":   []byte("{"),
		"wrong type": bad(func(c map[string]string) { c["type"] = "authorized_user" }),
		"no email":   bad(func(c map[string]string) { delete(c, "client_email") }),
		"not pem":    bad(func(c map[string]string) { c["private_key"] = "secret-material" }),
	} {
		_, err := NewFCM("p", raw, clock.System{})
		if err == nil {
			t.Fatalf("%s accepted", name)
		}
		if strings.Contains(err.Error(), "secret-material") || strings.Contains(err.Error(), "PRIVATE KEY") {
			t.Fatalf("%s: error quotes the key", name)
		}
	}
}
