package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"

	base "github.com/Shubhamf0073/previa-school-fleet/backend/platform/config"
)

// WhatsApp Cloud API (docs/02 A43): the staging-only login-code channel until DLT SMS is live. It sends from Meta's
// free test business number, which itself reaches only the ≤5 recipients verified in the Meta dashboard; our own
// allowlist (WHATSAPP_ALLOWED_TO) is a second gate. Every other number, every failed call and every invite goes to
// the logging stub instead, so seeded demo numbers keep working and staging never messages an unknown person.

// waGraphVersion: v24.0 is supported until Feb 2028 (v21.0 sunsets Jan 2027).
const (
	waGraphVersion = "v24.0"
	waGraphURL     = "https://graph.facebook.com"
)

// WhatsAppCloud sends the code with an approved AUTHENTICATION-category copy-code template: the body's {{1}} and
// the copy-code button both carry the code, and nothing else (no school, child or route, docs/07 §3).
type WhatsAppCloud struct {
	Token         base.Secret // prints as [redacted]; revealed only into the Authorization header
	PhoneNumberID string
	Template      string
	Lang          string
	Allowed       map[string]bool // 10-digit mobiles
	Fallback      StubSMS
	Log           *slog.Logger
	Client        *http.Client
	BaseURL       string // tests; empty = graph.facebook.com
}

// onlyReachesConsentedTesters: this sender messages only allowlisted testers (everyone else gets the stub log), so
// demo schools may use it (worker.OTPSender's demo guard). Unexported so no type outside this package can opt in.
func (w *WhatsAppCloud) onlyReachesConsentedTesters() bool { return true }

func (w *WhatsAppCloud) SendOTP(ctx context.Context, m OTPSMS) error {
	if !w.Allowed[m.Mobile] {
		w.Log.InfoContext(ctx, "whatsapp otp: number not allowlisted, using stub log",
			slog.String("reason", "not_allowlisted"), slog.String("mobile", maskMobile(m.Mobile)))
		return w.Fallback.SendOTP(ctx, m)
	}
	if err := w.send(ctx, m); err != nil {
		// A live demo must not dead-end: the code still reaches the operator through the stub log.
		w.Log.WarnContext(ctx, "whatsapp otp failed, using stub log", slog.String("reason", "wa_error"),
			slog.String("mobile", maskMobile(m.Mobile)), slog.String("error", err.Error()))
		return w.Fallback.SendOTP(ctx, m)
	}
	// Delivered to Meta: the code is deliberately not logged (one channel per code).
	w.Log.InfoContext(ctx, "whatsapp otp sent", slog.String("mobile", maskMobile(m.Mobile)))
	return nil
}

// SendInvite: invites carry school context and have no approved template, so they stay on the stub log (A43).
func (w *WhatsAppCloud) SendInvite(ctx context.Context, m InviteSMS) error {
	return w.Fallback.SendInvite(ctx, m)
}

type waParam struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type waComponent struct {
	Type       string    `json:"type"`
	SubType    string    `json:"sub_type,omitempty"`
	Index      string    `json:"index,omitempty"`
	Parameters []waParam `json:"parameters"`
}

type waRequest struct {
	MessagingProduct string `json:"messaging_product"`
	To               string `json:"to"`
	Type             string `json:"type"`
	Template         struct {
		Name     string `json:"name"`
		Language struct {
			Code string `json:"code"`
		} `json:"language"`
		Components []waComponent `json:"components"`
	} `json:"template"`
}

func (w *WhatsAppCloud) send(ctx context.Context, m OTPSMS) error {
	var body waRequest
	body.MessagingProduct = "whatsapp"
	body.To = "91" + m.Mobile
	body.Type = "template"
	body.Template.Name = w.Template
	body.Template.Language.Code = w.Lang
	code := []waParam{{Type: "text", Text: m.Code}}
	body.Template.Components = []waComponent{
		{Type: "body", Parameters: code},
		{Type: "button", SubType: "url", Index: "0", Parameters: code},
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("whatsapp: encode: %w", err)
	}
	base := w.BaseURL
	if base == "" {
		base = waGraphURL
	}
	url := base + "/" + waGraphVersion + "/" + w.PhoneNumberID + "/messages"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("whatsapp: request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+w.Token.Reveal())
	req.Header.Set("Content-Type", "application/json")
	resp, err := w.Client.Do(req)
	if err != nil {
		// Transport errors carry the URL (phone number ID) only, never the body or the token.
		return fmt.Errorf("whatsapp: send: %w", err)
	}
	defer resp.Body.Close()
	defer func() { _, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096)) }() // drain for connection reuse
	// Only the message id and Meta's numeric error code are read: error.message and error_data can echo the number.
	var out struct {
		Messages []struct {
			ID string `json:"id"`
		} `json:"messages"`
		Error struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&out)
	if resp.StatusCode/100 != 2 || len(out.Messages) == 0 || out.Messages[0].ID == "" {
		return fmt.Errorf("whatsapp: http %d code %d: %w", resp.StatusCode, out.Error.Code, errSMSRejected)
	}
	return nil
}

// maskMobile keeps only the last four digits, the same mask as the stub log, so two log lines never combine into
// more of the number.
func maskMobile(m string) string {
	if len(m) < 4 {
		return "******"
	}
	return "******" + m[len(m)-4:]
}

// noRedirect: Meta's Graph API never redirects a send; refusing redirects keeps the bearer token on one host.
func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
