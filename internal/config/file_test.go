// Config file loading and the env > file > default priority (M9).
package config

import (
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func TestConfigFileAppliesOverDefaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	write(t, path, `{
		"issuer": "acme",
		"domain": "tunnel.example.com",
		"acme_email": "ops@example.com",
		"dns_provider": "dnspod",
		"dnspod_id": "id-value",
		"dnspod_key": "key-value",
		"admin_listen": ":9090"
	}`)
	t.Setenv("CONFIG_FILE", path)
	// Without any env vars set, file values win over defaults.
	cfg, err := Load(nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.LoadedFromFile || cfg.ConfigFilePath != path {
		t.Fatalf("LoadedFromFile=%v path=%q", cfg.LoadedFromFile, cfg.ConfigFilePath)
	}
	if cfg.Issuer != "acme" || cfg.Domain != "tunnel.example.com" {
		t.Fatalf("issuer/domain = %s/%s", cfg.Issuer, cfg.Domain)
	}
	if cfg.ACMEEmail != "ops@example.com" || cfg.DNSProvider != "dnspod" {
		t.Fatalf("acme = %s/%s", cfg.ACMEEmail, cfg.DNSProvider)
	}
	if cfg.DNSPodID != "id-value" || cfg.DNSPodKey != "key-value" {
		t.Fatalf("dnspod = %s/%s", cfg.DNSPodID, cfg.DNSPodKey)
	}
	if cfg.AdminListen != ":9090" {
		t.Fatalf("admin listen = %s", cfg.AdminListen)
	}
}

func TestExplicitEnvBeatsConfigFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	write(t, path, `{"issuer": "acme", "domain": "file.example.com", "acme_email": "file@example.com", "dns_provider": "dnspod"}`)
	t.Setenv("CONFIG_FILE", path)
	// The explicit env var wins over the file value.
	t.Setenv("OPENTUNNEL_DOMAIN", "env.example.com")
	cfg, err := Load(nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Domain != "env.example.com" {
		t.Fatalf("domain = %s, want the env value", cfg.Domain)
	}
	if cfg.ACMEEmail != "file@example.com" {
		t.Fatalf("acme email = %s, want the file value (env unset)", cfg.ACMEEmail)
	}
}

func TestEmptyConfigFileValueFallsBackToDefault(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	write(t, path, `{"domain": "", "acme_email": ""}`)
	t.Setenv("CONFIG_FILE", path)
	cfg, err := Load(nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Domain != "localhost" {
		t.Fatalf("domain = %s, want the default localhost", cfg.Domain)
	}
}

func TestMissingConfigFileIsNoop(t *testing.T) {
	t.Setenv("CONFIG_FILE", filepath.Join(t.TempDir(), "absent.json"))
	cfg, err := Load(nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.LoadedFromFile {
		t.Fatalf("LoadedFromFile with an absent file")
	}
	if cfg.Issuer != "local" {
		t.Fatalf("issuer = %s, want the default local", cfg.Issuer)
	}
}

func TestBrokenConfigFileIsAnError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	write(t, path, `{not json`)
	t.Setenv("CONFIG_FILE", path)
	if _, err := Load(nil); err == nil {
		t.Fatalf("Load accepted a broken config file")
	}
}

func TestDefaultConfigFileSitsNextToDatabase(t *testing.T) {
	if got := DefaultConfigFile("./data/opentunnel.db"); got != filepath.Join("data", "config.json") {
		t.Fatalf("DefaultConfigFile = %s", got)
	}
	if got := DefaultConfigFile("/data/opentunnel.db"); got != "/data/config.json" {
		t.Fatalf("DefaultConfigFile = %s", got)
	}
}

func TestFlagBeatsConfigFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	write(t, path, `{"domain": "file.example.com"}`)
	t.Setenv("CONFIG_FILE", path)
	cfg, err := Load([]string{"-domain", "flag.example.com"})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Domain != "flag.example.com" {
		t.Fatalf("domain = %s, want the flag value", cfg.Domain)
	}
}

func TestWriteFileConfigRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "config.json")
	fc := &FileConfig{Issuer: "acme", Domain: "tunnel.example.com", DNSProvider: "dnspod", DNSPodID: "i", DNSPodKey: "k"}
	if err := WriteFileConfig(path, fc); err != nil {
		t.Fatalf("WriteFileConfig: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("config file mode = %o, want 600 (it holds credentials)", perm)
	}
	loaded, found, err := LoadFileConfig(path)
	if err != nil || !found {
		t.Fatalf("LoadFileConfig: %v %v", loaded, found)
	}
	if loaded != nil && (*loaded != *fc) {
		t.Fatalf("round trip mismatch: %+v", *loaded)
	}
	// No temporary file is left behind.
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("the tmp file survived the write")
	}
}
