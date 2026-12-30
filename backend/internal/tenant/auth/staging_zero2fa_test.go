package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/go-chi/chi/v5"

	base "github.com/Shubhamf0073/previa-school-fleet/backend/platform/config"
	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/httpx"
)

func TestConfigureStagingZero2FAAndConfigEndpoint(t *testing.T) {
	ctx := context.Background()
	noNonDemo := func(context.Context) (bool, error) { return false, nil }
	hasNonDemo := func(context.Context) (bool, error) { return true, nil }

	var d Deps
	if err := ConfigureStagingZero2FA(ctx, &d, StagingConfig{AppEnv: string(base.EnvProduction), Enabled: true, HasNonDemoTenant: noNonDemo}); err == nil {
		t.Fatal("expected refusal outside staging")
	}
	if err := ConfigureStagingZero2FA(ctx, &d, StagingConfig{AppEnv: string(base.EnvStaging), Enabled: true, HasNonDemoTenant: hasNonDemo}); err == nil {
		t.Fatal("expected refusal when non-demo tenant exists")
	}
	if err := ConfigureStagingZero2FA(ctx, &d, StagingConfig{AppEnv: string(base.EnvStaging), Enabled: true, HasNonDemoTenant: noNonDemo}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	r := chi.NewRouter()
	r.Use(Provide(d))
	api := httpx.NewAPI(r, "test", "1.0.0")
	Register(api)

	// Verify Huma emits an empty body (not "null") when otpSendOut.Body == nil.
	huma.Register(api, huma.Operation{
		OperationID: "test-empty-otp", Method: http.MethodPost, Path: "/_test/otp-empty", DefaultStatus: http.StatusAccepted,
	}, func(context.Context, *struct{}) (*huma.StreamResponse, error) {
		return otpStream(http.StatusAccepted, nil), nil
	})
	recEmpty := httptest.NewRecorder()
	r.ServeHTTP(recEmpty, httptest.NewRequest(http.MethodPost, "/_test/otp-empty", nil))
	if recEmpty.Code != http.StatusAccepted || recEmpty.Body.String() != "" {
		t.Fatalf("expected 202 empty body, got status=%d body=%q", recEmpty.Code, recEmpty.Body.String())
	}

	// Enabled when staging + no non-demo tenant.
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, PathAuthConfig, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		StagingDisable2FA bool `json:"staging_disable_2fa"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || !body.StagingDisable2FA {
		t.Fatalf("expected staging_disable_2fa=true, got body=%s err=%v", rec.Body.String(), err)
	}

	// Dynamic fence: non-demo tenant exists -> false.
	d2 := d
	d2.HasNonDemoTenant = hasNonDemo
	r2 := chi.NewRouter()
	r2.Use(Provide(d2))
	Register(httpx.NewAPI(r2, "test", "1.0.0"))
	rec2 := httptest.NewRecorder()
	r2.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, PathAuthConfig, nil))
	if rec2.Code != http.StatusOK {
		t.Fatalf("status=%d", rec2.Code)
	}
	if err := json.Unmarshal(rec2.Body.Bytes(), &body); err != nil || body.StagingDisable2FA {
		t.Fatalf("expected staging_disable_2fa=false, got body=%s err=%v", rec2.Body.String(), err)
	}
}
