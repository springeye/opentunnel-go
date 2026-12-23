package config

import (
	"strings"
	"testing"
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
		{"redirect not implemented", "HTTP_MODE", "redirect"},
		{"bad http mode", "HTTP_MODE", "bogus"},
		{"bad log format", "LOG_FORMAT", "yaml"},
		{"bad issuer", "ISSUER", "letsencrypt"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setEnv(t, tc.key, tc.val)
			_, err := Load([]string{})
			if err == nil {
				t.Fatalf("expected error for %s=%s", tc.key, tc.val)
			}
			if tc.key == "HTTP_MODE" && tc.val == "redirect" && !strings.Contains(err.Error(), "M3") {
				t.Errorf("redirect error should mention M3, got: %v", err)
			}
		})
	}
}
