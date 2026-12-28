package config

import (
	"strings"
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
	// ADMIN_TOKEN is gone (M9): the console authenticates with
	// accounts, so ADMIN_LISTEN alone configures it.
	cfg, err = Load([]string{"-admin-listen", ":9090", "-log-ring-level", "debug"})
	if err != nil {
		t.Fatalf("Load admin listen: %v", err)
	}
	if cfg.AdminListen != ":9090" || cfg.LogRingLevel != "debug" {
		t.Errorf("admin config = %q/%q", cfg.AdminListen, cfg.LogRingLevel)
	}
}

// With ISSUER=acme, every missing requirement is reported at once in a
// single aggregated error, and provider credentials are included.
func TestAcmeAggregateValidation(t *testing.T) {
	setEnv(t, "ISSUER", "acme")
	setEnv(t, "DNS_PROVIDER", "bogus")
	setEnv(t, "ACME_EAB_KID", "kid-only")
	_, err := Load([]string{})
	if err == nil {
		t.Fatal("expected aggregated error")
	}
	msg := err.Error()
	if !strings.HasPrefix(msg, "ISSUER=acme is missing required configuration: ") {
		t.Fatalf("error %q: want aggregated prefix", msg)
	}
	for _, want := range []string{
		"ACME_EMAIL (ACME account contact)",
		`DNS_PROVIDER "bogus" (one of cloudflare|dnspod|aliyun|route53|huawei|exec|challtestsrv)`,
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q: missing %q", msg, want)
		}
	}
	// The wizard alternative is offered alongside the fix (the prod
	// compose can boot with zero variables and configure through
	// /setup instead).
	if !strings.Contains(msg, "setup wizard at http://<host>:9090/setup") {
		t.Errorf("error %q: missing setup-wizard hint", msg)
	}
	if !strings.Contains(msg, "see docs/acme.md for a worked example") {
		t.Errorf("error %q: missing docs pointer", msg)
	}
	// DNS_PROVIDER=bogus was invalid in this case; the provider-credential
	// items must appear in a valid-provider case.
	setEnv(t, "DNS_PROVIDER", "cloudflare")
	setEnv(t, "ACME_EAB_KID", "")
	_, err = Load([]string{})
	if err == nil {
		t.Fatal("expected aggregated error for missing cloudflare credentials")
	}
	msg = err.Error()
	for _, want := range []string{
		"ACME_EMAIL (ACME account contact)",
		"CLOUDFLARE_ZONE_ID (required with DNS_PROVIDER=cloudflare)",
		"CLOUDFLARE_API_TOKEN (required with DNS_PROVIDER=cloudflare)",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q: missing %q", msg, want)
		}
	}

	// EAB mismatch is folded into the same list.
	setEnv(t, "CLOUDFLARE_ZONE_ID", "z")
	setEnv(t, "CLOUDFLARE_API_TOKEN", "tok")
	setEnv(t, "ACME_EMAIL", "you@example.com")
	setEnv(t, "ACME_EAB_KID", "kid-only")
	_, err = Load([]string{})
	if err == nil {
		t.Fatal("expected EAB mismatch in the aggregated list")
	}
	msg = err.Error()
	if !strings.Contains(msg, "ACME_EAB_KID and ACME_EAB_HMAC_KEY must be given together") {
		t.Errorf("error %q: missing EAB item", msg)
	}
	if strings.Contains(msg, "ACME_EMAIL") {
		t.Errorf("error %q: ACME_EMAIL was set and must not be listed", msg)
	}

	// Fully configured acme passes; challtestsrv needs its URL.
	setEnv(t, "ACME_EAB_KID", "")
	if _, err := Load([]string{}); err != nil {
		t.Fatalf("fully configured acme rejected: %v", err)
	}
	setEnv(t, "DNS_PROVIDER", "challtestsrv")
	setEnv(t, "CLOUDFLARE_ZONE_ID", "")
	setEnv(t, "CLOUDFLARE_API_TOKEN", "")
	// Clear ambient CI env (the Pebble job exports a real
	// CHALLTESTSRV_URL); the test needs it unset to be "missing".
	setEnv(t, "CHALLTESTSRV_URL", "")
	if _, err := Load([]string{}); err == nil || !strings.Contains(err.Error(), "CHALLTESTSRV_URL") {
		t.Errorf("want CHALLTESTSRV_URL in the list, got %v", err)
	}
	setEnv(t, "CHALLTESTSRV_URL", "http://challtestsrv:8055")
	if _, err := Load([]string{}); err != nil {
		t.Fatalf("challtestsrv configured acme rejected: %v", err)
	}
	// New built-in providers report their credential sets.
	setEnv(t, "DNS_PROVIDER", "dnspod")
	setEnv(t, "CHALLTESTSRV_URL", "")
	if _, err := Load([]string{}); err == nil || !strings.Contains(err.Error(), "DNSPOD_ID and DNSPOD_KEY") {
		t.Errorf("want DNSPOD credentials in the list, got %v", err)
	}
}

// ISSUER=local (and the surrounding checks) are unaffected by the
// aggregated acme validation.
func TestLocalIssuerUnaffected(t *testing.T) {
	if _, err := Load([]string{}); err != nil {
		t.Fatalf("local issuer rejected: %v", err)
	}
	setEnv(t, "ISSUER", "acme")
	setEnv(t, "ACME_EMAIL", "you@example.com")
	setEnv(t, "DNS_PROVIDER", "cloudflare")
	setEnv(t, "CLOUDFLARE_ZONE_ID", "z")
	setEnv(t, "CLOUDFLARE_API_TOKEN", "tok")
	if _, err := Load([]string{}); err != nil {
		t.Fatalf("valid acme rejected: %v", err)
	}
}
