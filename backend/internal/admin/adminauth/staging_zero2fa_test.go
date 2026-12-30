package adminauth

import (
	"context"
	"testing"
	"time"

	"github.com/Shubhamf0073/previa-school-fleet/backend/platform/clock"
	base "github.com/Shubhamf0073/previa-school-fleet/backend/platform/config"
)

func TestConfigureStagingZero2FAFences(t *testing.T) {
	noNonDemo := func(context.Context) (bool, error) { return false, nil }
	hasNonDemo := func(context.Context) (bool, error) { return true, nil }
	clk := clock.NewFake(time.Unix(1_700_000_000, 0))

	if _, err := NewDeps(nil, nil, "localhost", []string{"https://staging.example.com"}, 12, nil, clk, StagingConfig{
		AppEnv: string(base.EnvProduction), Enabled: true, DemoPassword: "ValidPassword123", HasNonDemoTenant: noNonDemo,
	}); err == nil {
		t.Fatal("expected NewDeps to refuse STAGING_DISABLE_2FA=true in production")
	}
	if _, err := NewDeps(nil, nil, "localhost", []string{"https://staging.example.com"}, 12, nil, clk, StagingConfig{
		AppEnv: string(base.EnvStaging), Enabled: true, DemoPassword: "ValidPassword123", HasNonDemoTenant: hasNonDemo,
	}); err == nil {
		t.Fatal("expected NewDeps to refuse STAGING_DISABLE_2FA=true when non-demo tenant exists")
	}
	if _, err := NewDeps(nil, nil, "localhost", []string{"https://staging.example.com"}, 12, nil, clk, StagingConfig{
		AppEnv: string(base.EnvStaging), Enabled: true, DemoPassword: "__GENERATE_DEMO__", HasNonDemoTenant: noNonDemo,
	}); err == nil {
		t.Fatal("expected NewDeps to refuse placeholder DEMO_PASSWORD")
	}
	d, err := NewDeps(nil, nil, "localhost", []string{"https://staging.example.com"}, 12, nil, clk, StagingConfig{
		AppEnv: string(base.EnvStaging), Enabled: true, DemoPassword: "ValidPassword123", HasNonDemoTenant: noNonDemo,
	})
	if err != nil {
		t.Fatalf("unexpected error for valid staging config: %v", err)
	}
	if ok, err := d.stagingZero2FA(context.Background()); err != nil || !ok {
		t.Fatalf("expected stagingZero2FA=true, got %v err=%v", ok, err)
	}
	// Dynamic fence flip: non-demo tenant appears at runtime -> stagingZero2FA returns false immediately.
	d.HasNonDemoTenant = hasNonDemo
	if ok, err := d.stagingZero2FA(context.Background()); err != nil || ok {
		t.Fatalf("expected stagingZero2FA=false after non-demo tenant exists, got %v err=%v", ok, err)
	}
}
