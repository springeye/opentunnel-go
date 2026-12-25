// The configuration file (M9): data/config.json, written by the web
// setup wizard so a browser-only NAS deployment works without editing
// compose files or the environment.
//
// Priority (highest first), documented in README and docs/deploy-reference.md:
//  1. explicitly set environment variables (compose keeps these
//     working; an env var wins over the file),
//  2. non-empty values from the config file,
//  3. built-in defaults.
package config

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

// DefaultConfigFile returns the default config file path: config.json
// next to the database file.
func DefaultConfigFile(databaseFile string) string {
	return filepath.Join(filepath.Dir(databaseFile), "config.json")
}

// FileConfig is the config file's shape: exactly the items the setup
// wizard collects. Empty values are ignored (the priority list above
// applies).
type FileConfig struct {
	// Issuer is "local" or "acme"; the wizard writes "acme".
	Issuer string `json:"issuer,omitempty"`
	// Domain is OPENTUNNEL_DOMAIN.
	Domain string `json:"domain,omitempty"`
	// ACMEEmail is ACME_EMAIL.
	ACMEEmail string `json:"acme_email,omitempty"`
	// DNSProvider is DNS_PROVIDER.
	DNSProvider string `json:"dns_provider,omitempty"`

	// ACME_URL, when the operator points at a different CA.
	ACMEURL string `json:"acme_url,omitempty"`
	// ACMEEABKid / ACMEEABHMACKey are the external account binding
	// credentials some CAs require (e.g. ZeroSSL), given together
	// (M11).
	ACMEEABKid     string `json:"acme_eab_kid,omitempty"`
	ACMEEABHMACKey string `json:"acme_eab_hmac_key,omitempty"`

	// DNS provider credentials, mirroring the environment variables
	// one to one.
	DNSHook                string `json:"dns_hook,omitempty"`
	CloudflareZoneID       string `json:"cloudflare_zone_id,omitempty"`
	CloudflareAPIToken     string `json:"cloudflare_api_token,omitempty"`
	DNSPodID               string `json:"dnspod_id,omitempty"`
	DNSPodKey              string `json:"dnspod_key,omitempty"`
	AliyunAccessKeyID      string `json:"aliyun_access_key_id,omitempty"`
	AliyunAccessKeySecret  string `json:"aliyun_access_key_secret,omitempty"`
	AWSAccessKeyID         string `json:"aws_access_key_id,omitempty"`
	AWSSecretAccessKey     string `json:"aws_secret_access_key,omitempty"`
	AWSSessionToken        string `json:"aws_session_token,omitempty"`
	AWSRoute53HostedZoneID string `json:"aws_route53_hosted_zone_id,omitempty"`
	HuaweiAccessKey        string `json:"huawei_access_key,omitempty"`
	HuaweiSecretKey        string `json:"huawei_secret_key,omitempty"`
	HuaweiZoneID           string `json:"huawei_zone_id,omitempty"`

	// AdminListen, for deployments that enable the console only
	// through the wizard.
	AdminListen string `json:"admin_listen,omitempty"`
}

// applyConfigFile overlays the config file onto cfg under the
// documented priority: a value applies only when the environment did
// not explicitly set its variable and its flag was not explicitly
// given. A missing file is a no-op; a malformed one is an error (a
// broken file should stop the server, not be silently ignored).
func applyConfigFile(cfg *Config, fs *flag.FlagSet) error {
	path := cfg.ConfigFilePath
	if path == "" {
		path = DefaultConfigFile(cfg.DatabaseFile)
	}
	cfg.ConfigFilePath = path
	fc, found, err := LoadFileConfig(path)
	if err != nil {
		return err
	}
	if !found {
		return nil
	}
	changed := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { changed[f.Name] = true })
	overlay := func(envKey, flagName, fileVal string, dst *string) {
		if fileVal == "" || changed[flagName] || os.Getenv(envKey) != "" {
			return
		}
		*dst = fileVal
	}
	overlay("ISSUER", "issuer", fc.Issuer, &cfg.Issuer)
	overlay("OPENTUNNEL_DOMAIN", "domain", fc.Domain, &cfg.Domain)
	overlay("ACME_EMAIL", "acme-email", fc.ACMEEmail, &cfg.ACMEEmail)
	overlay("ACME_URL", "acme-url", fc.ACMEURL, &cfg.ACMEURL)
	overlay("ACME_EAB_KID", "acme-eab-kid", fc.ACMEEABKid, &cfg.ACMEEABKid)
	overlay("ACME_EAB_HMAC_KEY", "acme-eab-hmac-key", fc.ACMEEABHMACKey, &cfg.ACMEEABHMACKey)
	overlay("DNS_PROVIDER", "dns-provider", fc.DNSProvider, &cfg.DNSProvider)
	overlay("DNS_HOOK", "dns-hook", fc.DNSHook, &cfg.DNSHook)
	overlay("CLOUDFLARE_ZONE_ID", "cloudflare-zone-id", fc.CloudflareZoneID, &cfg.CloudflareZoneID)
	overlay("CLOUDFLARE_API_TOKEN", "cloudflare-api-token", fc.CloudflareAPIToken, &cfg.CloudflareAPIToken)
	overlay("DNSPOD_ID", "dnspod-id", fc.DNSPodID, &cfg.DNSPodID)
	overlay("DNSPOD_KEY", "dnspod-key", fc.DNSPodKey, &cfg.DNSPodKey)
	overlay("ALIYUN_ACCESS_KEY_ID", "aliyun-access-key-id", fc.AliyunAccessKeyID, &cfg.AliyunAccessKeyID)
	overlay("ALIYUN_ACCESS_KEY_SECRET", "aliyun-access-key-secret", fc.AliyunAccessKeySecret, &cfg.AliyunAccessKeySecret)
	overlay("AWS_ACCESS_KEY_ID", "aws-access-key-id", fc.AWSAccessKeyID, &cfg.AWSAccessKeyID)
	overlay("AWS_SECRET_ACCESS_KEY", "aws-secret-access-key", fc.AWSSecretAccessKey, &cfg.AWSSecretAccessKey)
	overlay("AWS_SESSION_TOKEN", "aws-session-token", fc.AWSSessionToken, &cfg.AWSSessionToken)
	overlay("AWS_ROUTE53_HOSTED_ZONE_ID", "aws-route53-hosted-zone-id", fc.AWSRoute53HostedZoneID, &cfg.AWSRoute53HostedZoneID)
	overlay("HUAWEI_ACCESS_KEY", "huawei-access-key", fc.HuaweiAccessKey, &cfg.HuaweiAccessKey)
	overlay("HUAWEI_SECRET_KEY", "huawei-secret-key", fc.HuaweiSecretKey, &cfg.HuaweiSecretKey)
	overlay("HUAWEI_ZONE_ID", "huawei-zone-id", fc.HuaweiZoneID, &cfg.HuaweiZoneID)
	overlay("ADMIN_LISTEN", "admin-listen", fc.AdminListen, &cfg.AdminListen)
	cfg.LoadedFromFile = true
	return nil
}

// LoadFileConfig reads the config file. The second result is false
// when the file does not exist (any other read error is returned).
func LoadFileConfig(path string) (*FileConfig, bool, error) {
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("read config file %s: %w", path, err)
	}
	var fc FileConfig
	if err := json.Unmarshal(raw, &fc); err != nil {
		return nil, true, fmt.Errorf("parse config file %s: %w", path, err)
	}
	return &fc, true, nil
}

// WriteFileConfig atomically writes the config file (write + rename),
// creating the parent directory, mode 0600: it holds DNS credentials.
func WriteFileConfig(path string, fc *FileConfig) error {
	raw, err := json.MarshalIndent(fc, "", "  ")
	if err != nil {
		return fmt.Errorf("encode config file: %w", err)
	}
	raw = append(raw, '\n')
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return fmt.Errorf("write config file %s: %w", path, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("move config file %s into place: %w", path, err)
	}
	return nil
}
