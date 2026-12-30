package config

import (
	"log/slog"
	"strings"
	"testing"

	base "github.com/Shubhamf0073/previa-school-fleet/backend/platform/config"
)

func validStagingBase() Config {
	return Config{
		Base: base.Base{
			ServiceName: "schoolfleet",
			AppEnv:      base.EnvStaging,
			LogLevel:    slog.LevelInfo,
			LogFormat:   "json",
			DatabaseURL: base.Secret("postgres://sf_app:pass@db:5432/schoolfleet"),
			DBMaxConns:  4,
		},
		PlatformDatabaseURL: base.Secret("postgres://sf_platform:pass@db:5432/schoolfleet"),
		PlatformDBMaxConns:  2,
		AppDomain:           "staging-sumarg.previasoftwares.com",
		TrustedProxies:      []string{"172.30.231.10/32"},
		AdminSessionHours:   12,
		SecretsKey:          base.Secret(strings.Repeat("ab", 32)),
		FilesDir:            "/data/files",
		MQTTPort:            8883,
		MQTTMaxUnits:        50,
		SMSProvider:         SMSStub,
		StagingDisable2FA:   true,
		DemoPassword:        base.Secret("StrongDemoPass123!"),
	}
}

func TestValidateStagingZero2FA(t *testing.T) {
	cases := []struct {
		name    string
		mut     func(*Config)
		wantErr string
	}{
		{name: "valid staging", mut: func(*Config) {}},
		{name: "refused in production", mut: func(c *Config) { c.AppEnv = base.EnvProduction }, wantErr: "STAGING_DISABLE_2FA"},
		{name: "refused in local", mut: func(c *Config) { c.AppEnv = base.EnvLocal }, wantErr: "STAGING_DISABLE_2FA"},
		{name: "empty demo password", mut: func(c *Config) { c.DemoPassword = "" }, wantErr: "DEMO_PASSWORD"},
		{name: "short demo password", mut: func(c *Config) { c.DemoPassword = "short" }, wantErr: "DEMO_PASSWORD"},
		{name: "placeholder demo password", mut: func(c *Config) { c.DemoPassword = "__GENERATE_DEMO__" }, wantErr: "DEMO_PASSWORD"},
		{name: "off in production ok", mut: func(c *Config) {
			c.StagingDisable2FA = false
			c.DemoPassword = ""
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := validStagingBase()
			tc.mut(&c)
			err := c.validateStagingZero2FA(c.AppEnv == base.EnvStaging)
			if tc.wantErr == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("want error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
}
