package worker

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Shubhamf0073/previa-school-fleet/backend/internal/config"
	base "github.com/Shubhamf0073/previa-school-fleet/backend/platform/config"
)

func newWA(t *testing.T, srv *httptest.Server, buf *bytes.Buffer) *WhatsAppCloud {
	t.Helper()
	log := slog.New(slog.NewJSONHandler(buf, nil))
	return &WhatsAppCloud{Token: "tok-xyz", PhoneNumberID: "1098765", Template: "sumarg_login_code", Lang: "en",
		Allowed: map[string]bool{"9876500011": true}, Fallback: StubSMS{Log: log}, Log: log,
		Client: srv.Client(), BaseURL: srv.URL}
}

func TestWhatsAppRequestShape(t *testing.T) {
	var got waRequest
	var hdr http.Header
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hdr, path = r.Header.Clone(), r.URL.Path
		_ = json.NewDecoder(r.Body).Decode(&got)
		_, _ = w.Write([]byte(`{"messaging_product":"whatsapp","messages":[{"id":"wamid.ABC"}]}`))
	}))
	defer srv.Close()
	var buf bytes.Buffer
	if err := newWA(t, srv, &buf).SendOTP(t.Context(), OTPSMS{Mobile: "9876500011", Code: "482913", School: "DPS"}); err != nil {
		t.Fatal(err)
	}
	if path != "/v24.0/1098765/messages" || hdr.Get("Authorization") != "Bearer tok-xyz" {
		t.Fatalf("path %q auth %q", path, hdr.Get("Authorization"))
	}
	c := got.Template.Components
	if got.To != "919876500011" || got.Type != "template" || got.Template.Name != "sumarg_login_code" ||
		got.Template.Language.Code != "en" || len(c) != 2 || c[0].Type != "body" || c[0].Parameters[0].Text != "482913" ||
		c[1].SubType != "url" || c[1].Index != "0" || c[1].Parameters[0].Text != "482913" {
		t.Fatalf("request: %+v", got)
	}
	// One channel per code: a successful WhatsApp send never also logs the code, and logs the number masked.
	if out := buf.String(); strings.Contains(out, "482913") || strings.Contains(out, "9876500011") || !strings.Contains(out, "******0011") {
		t.Fatalf("log: %s", out)
	}
}

func TestWhatsAppNotAllowlistedUsesStubWithoutHTTP(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1) }))
	defer srv.Close()
	var buf bytes.Buffer
	if err := newWA(t, srv, &buf).SendOTP(t.Context(), OTPSMS{Mobile: "9100000001", Code: "111222"}); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if calls.Load() != 0 || !strings.Contains(out, "not_allowlisted") || !strings.Contains(out, "111222") {
		t.Fatalf("calls %d log %s", calls.Load(), out)
	}
}

func TestWhatsAppFailureFallsBackAndRedacts(t *testing.T) {
	for name, tc := range map[string]struct {
		h    http.HandlerFunc
		want string // proves the server was reached and only the status + numeric code surface
	}{
		"meta error echoing the number": {want: "http 400 code 131030", h: func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"code":131030,"message":"Recipient 919876500011 not in allowed list","error_data":{"details":"777333"}}}`))
		}},
		"2xx without message id": {want: "http 200 code 0", h: func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"messages":[]}`))
		}},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(tc.h)
			defer srv.Close()
			var buf bytes.Buffer
			wa := newWA(t, srv, &buf)
			if err := wa.send(t.Context(), OTPSMS{Mobile: "9876500011", Code: "777333"}); err == nil || !strings.Contains(err.Error(), tc.want) ||
				strings.Contains(err.Error(), "9876500011") || strings.Contains(err.Error(), "777333") {
				t.Fatalf("send err: %v", err)
			}
			// SendOTP falls back to the stub log so the demo never dead-ends.
			if err := wa.SendOTP(t.Context(), OTPSMS{Mobile: "9876500011", Code: "777333"}); err != nil {
				t.Fatal(err)
			}
			if out := buf.String(); !strings.Contains(out, "wa_error") || strings.Contains(out, "9876500011") {
				t.Fatalf("log: %s", out)
			}
		})
	}
}

func TestWhatsAppInviteStaysOnStub(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1) }))
	defer srv.Close()
	var buf bytes.Buffer
	if err := newWA(t, srv, &buf).SendInvite(t.Context(), InviteSMS{Mobile: "9876500011", School: "DPS", Code: "dps"}); err != nil || calls.Load() != 0 {
		t.Fatalf("err %v calls %d", err, calls.Load())
	}
}

// Demo schools: the OTP worker skips real gateways but not the stub or the WhatsApp tester channel.
func TestDemoGuardSenders(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	for s, want := range map[SMSSender]bool{StubSMS{Log: log}: true, &StubSMS{Log: log}: true,
		&WhatsAppCloud{}: true, &MSG91{}: false} {
		if reachesOnlyTesters(s) != want {
			t.Errorf("%T: want %v", s, want)
		}
	}
}

func TestNewWhatsAppSender(t *testing.T) {
	cfg := config.Config{SMSProvider: config.SMSWhatsApp, WhatsAppAllowedTo: []string{"+91 98765 00011"},
		WhatsAppToken: "tok-secret-9"}
	cfg.AppEnv = base.EnvStaging
	s, err := NewSMSSender(cfg, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	wa, ok := s.(*WhatsAppCloud)
	if !ok || !wa.Allowed["9876500011"] {
		t.Fatal("not a WhatsApp sender with the normalized allowlist")
	}
	// L1: the token never prints, whatever the verb.
	if out := fmt.Sprintf("%v %+v %#v", wa, wa, wa); strings.Contains(out, "tok-secret-9") {
		t.Fatalf("token leaked: %s", out)
	}
	// L2: the constructor itself refuses production even if config validation were bypassed.
	cfg.AppEnv = base.EnvProduction
	if _, err := NewSMSSender(cfg, slog.New(slog.DiscardHandler)); err == nil {
		t.Fatal("whatsapp sender built for production")
	}
}

// L3: masks keep only the last four digits and never panic on short input.
func TestMaskMobile(t *testing.T) {
	for in, want := range map[string]string{"9876500011": "******0011", "12": "******", "": "******"} {
		if got := maskMobile(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

// L4: a redirect is never followed (the bearer token stays on one host).
func TestWhatsAppRefusesRedirect(t *testing.T) {
	var hits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	var buf bytes.Buffer
	wa := newWA(t, srv, &buf)
	wa.Client = &http.Client{CheckRedirect: noRedirect}
	if err := wa.send(t.Context(), OTPSMS{Mobile: "9876500011", Code: "123123"}); err == nil || hits.Load() != 0 {
		t.Fatalf("err %v hits %d", err, hits.Load())
	}
}
