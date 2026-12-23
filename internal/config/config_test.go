package config

import (
	"testing"

	"github.com/springeye/opentunnel-go/internal/cert"
)

func TestDefaults(t *testing.T) {
	cfg, err := Load([]string{})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Domain != "localhost" {
		t.Errorf("Domain = %q, want localhost", cfg.Domain)
	}
	if cfg.TLSListen != ":8443" {
		t.Errorf("TLSListen = %q, want :8443", cfg.TLSListen)
	}
	if cfg.HTTPListen != ":8080" {
		t.Errorf("HTTPListen = %q, want :8080", cfg.HTTPListen)
	}
	if cfg.HTTPMode != "serve" {
		t.Errorf("HTTPMode = %q, want serve", cfg.HTTPMode)
	}
	if cfg.LogLevel != "info" {
		t.Errorf("LogLevel = %q, want info", cfg.LogLevel)
	}
	if cfg.LogFormat != "json" {
		t.Errorf("LogFormat = %q, want json", cfg.LogFormat)
	}
	if cfg.DatabaseFile != "./data/opentunnel.db" {
		t.Errorf("DatabaseFile = %q, want ./data/opentunnel.db", cfg.DatabaseFile)
	}
	if cfg.Issuer != "local" {
		t.Errorf("Issuer = %q, want local", cfg.Issuer)
	}
	if cfg.ConnectionIdleTimeoutMS != 900_000 {
		t.Errorf("ConnectionIdleTimeoutMS = %d, want 900000", cfg.ConnectionIdleTimeoutMS)
	}
	if cfg.HalfCloseTimeoutMS != 60_000 {
		t.Errorf("HalfCloseTimeoutMS = %d, want 60000", cfg.HalfCloseTimeoutMS)
	}
	if cfg.CreateRatePerHour != 30 || cfg.CreateRateBurst != 10 {
		t.Errorf("create rate = %d/%d, want 30/10", cfg.CreateRatePerHour, cfg.CreateRateBurst)
	}
	if cfg.IssuanceRatePerDay != 5 || cfg.IssuanceRateBurst != 5 {
		t.Errorf("issuance rate = %d/%d, want 5/5", cfg.IssuanceRatePerDay, cfg.IssuanceRateBurst)
	}
	if cfg.IssuanceBacklogLimit != 200 {
		t.Errorf("IssuanceBacklogLimit = %d, want 200", cfg.IssuanceBacklogLimit)
	}
	if cfg.BufferedBytesLimit != 256*1024*1024 {
		t.Errorf("BufferedBytesLimit = %d", cfg.BufferedBytesLimit)
	}
}

// A LOCAL_CA_VALIDITY_DAYS at or below the renewal window is clamped
// (renewAt would land in the past and renew in a loop).
func TestLocalCAValidityFloor(t *testing.T) {
	cfg, err := Load([]string{"-local-ca-validity-days", "10"})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.LocalCAValidityDays < cert.MinValidityDays {
		t.Errorf("validity = %d, want clamped to %d", cfg.LocalCAValidityDays, cert.MinValidityDays)
	}
	if _, err := Load([]string{"-buffered-bytes-limit", "-1"}); err == nil {
		t.Error("negative BUFFERED_BYTES_LIMIT must be rejected")
	}
}

func setEnv(t *testing.T, key, val string) {
	t.Helper()
	t.Setenv(key, val)
}

func TestEnvOverride(t *testing.T) {
	setEnv(t, "OPENTUNNEL_DOMAIN", "tun.example.com")
	setEnv(t, "TLS_LISTEN", ":9443")
	setEnv(t, "HTTP_LISTEN", ":9080")
	setEnv(t, "LOG_LEVEL", "debug")
	setEnv(t, "LOG_FORMAT", "text")
	setEnv(t, "DATABASE_FILE", "/tmp/test.db")

	cfg, err := Load([]string{})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Domain != "tun.example.com" {
		t.Errorf("Domain = %q", cfg.Domain)
	}
	if cfg.TLSListen != ":9443" {
		t.Errorf("TLSListen = %q", cfg.TLSListen)
	}
	if cfg.HTTPListen != ":9080" {
		t.Errorf("HTTPListen = %q", cfg.HTTPListen)
	}
	if cfg.LogLevel != "debug" {
		t.Errorf("LogLevel = %q", cfg.LogLevel)
	}
	if cfg.LogFormat != "text" {
		t.Errorf("LogFormat = %q", cfg.LogFormat)
	}
	if cfg.DatabaseFile != "/tmp/test.db" {
		t.Errorf("DatabaseFile = %q", cfg.DatabaseFile)
	}
}

func TestFlagOverridesEnv(t *testing.T) {
	setEnv(t, "HTTP_LISTEN", ":9080")
	cfg, err := Load([]string{"-http-listen", ":7070"})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.HTTPListen != ":7070" {
		t.Errorf("HTTPListen = %q, want flag to win", cfg.HTTPListen)
	}
}

func TestInvalidValues(t *testing.T) {
	cases := []struct {
		name string
		key  string
		val  string
	}{
		{"bad http mode", "HTTP_MODE", "bogus"},
		{"bad log format", "LOG_FORMAT", "yaml"},
		{"bad issuer", "ISSUER", "letsencrypt"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setEnv(t, tc.key, tc.val)
			if tc.key == "HTTP_MODE" && tc.val == "redirect" {
				// redirect is valid since M3
				if _, err := Load([]string{}); err != nil {
					t.Fatalf("redirect should be valid now, got: %v", err)
				}
				return
			}
			_, err := Load([]string{})
			if err == nil {
				t.Fatalf("expected error for %s=%s", tc.key, tc.val)
			}
		})
	}
}

// ADMIN_LISTEN defaults to off; enabling it without ADMIN_TOKEN is
// rejected (M7).
func TestAdminConsoleConfig(t *testing.T) {
	cfg, err := Load([]string{})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.AdminListen != "off" {
		t.Errorf("AdminListen = %q, want off", cfg.AdminListen)
	}
	if cfg.LogRingLevel != "info" {
		t.Errorf("LogRingLevel = %q, want info", cfg.LogRingLevel)
	}
	if _, err := Load([]string{"-admin-listen", ":9090"}); err == nil {
		t.Error("ADMIN_LISTEN without ADMIN_TOKEN must be rejected")
	}
	cfg, err = Load([]string{"-admin-listen", ":9090", "-admin-token", "e2eadmin", "-log-ring-level", "debug"})
	if err != nil {
		t.Fatalf("Load with token: %v", err)
	}
	if cfg.AdminListen != ":9090" || cfg.AdminToken != "e2eadmin" || cfg.LogRingLevel != "debug" {
		t.Errorf("admin config = %q/%q/%q", cfg.AdminListen, cfg.AdminToken, cfg.LogRingLevel)
	}
}
