// Package config loads server configuration from environment variables
// and command-line flags. Flags take precedence over environment
// variables, which in turn provide the defaults.
package config

import (
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/springeye/opentunnel-go/internal/cert"
)

// Config holds the full server configuration. Field names mirror the
// OPENTUNNEL_* environment variables of the upstream Rust server.
type Config struct {
	// Domain is the public domain clients connect to.
	Domain string
	// TLSListen is the listen address for the blind-TLS tunnel endpoint.
	TLSListen string
	// HTTPListen is the listen address for the HTTP API.
	HTTPListen string
	// HTTPMode is "serve" or "redirect". Only "serve" is implemented; M0.
	HTTPMode string
	// LogLevel is a slog level name (debug, info, warn, error).
	LogLevel string
	// LogFormat is "json" or "text".
	LogFormat string
	// DatabaseFile is the path to the SQLite database file.
	DatabaseFile string
	// Issuer is the certificate issuance mode. Only "local" is accepted in M0.
	Issuer string
	// TLSCertFile, with TLSKeyFile, is an explicit certificate for the
	// API domain; when both are set they win over the local CA.
	TLSCertFile string
	// TLSKeyFile is the private key for TLSCertFile. Upstream requires
	// the pair: setting one without the other is an error.
	TLSKeyFile string
	// LocalCAFile is where the local CA's certificate PEM is written
	// so clients can trust it.
	LocalCAFile string
	// LocalCAValidityDays is how long locally signed certificates
	// last (upstream default 90).
	LocalCAValidityDays int
	// ConnectionIdleTimeoutMS is how long a carried connection may go
	// without traffic in either direction before it is reset (upstream
	// CONNECTION_IDLE_TIMEOUT_MS, 15 minutes).
	ConnectionIdleTimeoutMS int
	// HalfCloseTimeoutMS is how long the other direction of a
	// connection has to move once either direction has ended (upstream
	// HALF_CLOSE_TIMEOUT_MS, 60 seconds).
	HalfCloseTimeoutMS int
	// CreateRatePerHour / CreateRateBurst limit tunnels one client
	// address (IPv6: its /64) may create: this many an hour on
	// average, the burst at once; 0 disables (upstream
	// CREATE_RATE_PER_HOUR / CREATE_RATE_BURST).
	CreateRatePerHour int
	CreateRateBurst   int
	// IssuanceRatePerDay / IssuanceRateBurst limit new certificates
	// (a bind with a new CSR) one tunnel may request per day on
	// average, and at once; 0 disables (upstream ISSUANCE_RATE_*).
	IssuanceRatePerDay int
	IssuanceRateBurst  int
	// IssuanceBacklogLimit: while more certificates are in the
	// `issuing` queue, creating tunnels and new certificates answer
	// 503; 0 disables (upstream ISSUANCE_BACKLOG_LIMIT).
	IssuanceBacklogLimit int
	// TrustedProxyRanges is the TRUSTED_PROXY_RANGES value: CIDRs,
	// comma-separated, whose CF-Connecting-IP names the client. Empty
	// or "off" trusts none (the TCP peer address is the client).
	TrustedProxyRanges string
	// BufferedBytesLimit is how many bytes of connection data this
	// machine holds in memory at once, both directions (upstream
	// BUFFERED_BYTES_LIMIT, 256 MiB).
	BufferedBytesLimit int

	// AdminListen is the listen address for the admin console (M7).
	// "off" (the default) disables the console entirely. The console
	// authenticates with accounts (M9); there is no shared token.
	AdminListen string
	// LogRingLevel is the minimum level the admin console's in-memory
	// log ring records (LOG_RING_LEVEL, default info). The stderr log
	// keeps following LOG_LEVEL; the ring is a bypass subscription.
	LogRingLevel string

	// ACME configuration (upstream config.rs ACME_* / DNS_* /
	// ISSUANCE_CONCURRENCY / ISSUANCE_RETRY_DELAY_MS). Used when
	// Issuer is "acme".
	ACMEURL                     string
	ACMEEmail                   string
	ACMEEABKid                  string
	ACMEEABHMACKey              string
	ACMEAccountKeyJWK           string
	ACMECABundle                string
	ACMEDNSPropagationTimeoutMS int
	ACMEPollIntervalMS          int
	DNSProvider                 string
	DNSHook                     string
	ChallTestSrvURL             string
	CloudflareZoneID            string
	CloudflareAPIToken          string
	DNSPodID                    string
	DNSPodKey                   string
	AliyunAccessKeyID           string
	AliyunAccessKeySecret       string
	AWSAccessKeyID              string
	AWSSecretAccessKey          string
	AWSSessionToken             string
	AWSRoute53HostedZoneID      string
	HuaweiAccessKey             string
	HuaweiSecretKey             string
	HuaweiZoneID                string
	IssuanceConcurrency         int
	IssuanceRetryDelayMS        int

	// ConfigFilePath is the config file that was consulted (M9,
	// CONFIG_FILE or config.json next to the database file).
	ConfigFilePath string
	// LoadedFromFile is true when that file existed and was applied.
	LoadedFromFile bool
}

// envOr returns the environment variable value or the fallback.
func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// Load parses configuration from the environment and command-line flags.
// Flags, when explicitly set, override environment values. The config
// file (CONFIG_FILE, default config.json next to the database file)
// sits between the two: explicitly set environment variables win over
// the file, and the file wins over the built-in defaults.
func Load(args []string) (*Config, error) {
	cfg := &Config{
		Domain:              envOr("OPENTUNNEL_DOMAIN", "localhost"),
		TLSListen:           envOr("TLS_LISTEN", ":8443"),
		HTTPListen:          envOr("HTTP_LISTEN", ":8080"),
		HTTPMode:            envOr("HTTP_MODE", "serve"),
		LogLevel:            envOr("LOG_LEVEL", "info"),
		LogFormat:           envOr("LOG_FORMAT", "json"),
		DatabaseFile:        envOr("DATABASE_FILE", "./data/opentunnel.db"),
		Issuer:              envOr("ISSUER", "local"),
		TLSCertFile:         envOr("TLS_CERT_FILE", ""),
		TLSKeyFile:          envOr("TLS_KEY_FILE", ""),
		LocalCAFile:         envOr("LOCAL_CA_FILE", "./data/local-ca.pem"),
		LocalCAValidityDays: 90,

		ConnectionIdleTimeoutMS: 900_000,
		HalfCloseTimeoutMS:      60_000,
		CreateRatePerHour:       30,
		CreateRateBurst:         10,
		IssuanceRatePerDay:      5,
		IssuanceRateBurst:       5,
		IssuanceBacklogLimit:    200,
		TrustedProxyRanges:      "",
		BufferedBytesLimit:      256 * 1024 * 1024,

		AdminListen:  envOr("ADMIN_LISTEN", "off"),
		LogRingLevel: "info",

		ACMEURL:                     envOr("ACME_URL", "https://acme-v02.api.letsencrypt.org/directory"),
		ACMEEmail:                   envOr("ACME_EMAIL", ""),
		ACMEEABKid:                  envOr("ACME_EAB_KID", ""),
		ACMEEABHMACKey:              envOr("ACME_EAB_HMAC_KEY", ""),
		ACMEAccountKeyJWK:           envOr("ACME_ACCOUNT_KEY_JWK", ""),
		ACMECABundle:                envOr("ACME_CA_BUNDLE", ""),
		ACMEDNSPropagationTimeoutMS: 10_000,
		ACMEPollIntervalMS:          5_000,
		DNSProvider:                 envOr("DNS_PROVIDER", "cloudflare"),
		DNSHook:                     envOr("DNS_HOOK", ""),
		ChallTestSrvURL:             envOr("CHALLTESTSRV_URL", ""),
		CloudflareZoneID:            envOr("CLOUDFLARE_ZONE_ID", ""),
		CloudflareAPIToken:          envOr("CLOUDFLARE_API_TOKEN", ""),
		DNSPodID:                    envOr("DNSPOD_ID", ""),
		DNSPodKey:                   envOr("DNSPOD_KEY", ""),
		AliyunAccessKeyID:           envOr("ALIYUN_ACCESS_KEY_ID", ""),
		AliyunAccessKeySecret:       envOr("ALIYUN_ACCESS_KEY_SECRET", ""),
		AWSAccessKeyID:              envOr("AWS_ACCESS_KEY_ID", ""),
		AWSSecretAccessKey:          envOr("AWS_SECRET_ACCESS_KEY", ""),
		AWSSessionToken:             envOr("AWS_SESSION_TOKEN", ""),
		AWSRoute53HostedZoneID:      envOr("AWS_ROUTE53_HOSTED_ZONE_ID", ""),
		HuaweiAccessKey:             envOr("HUAWEI_ACCESS_KEY", ""),
		HuaweiSecretKey:             envOr("HUAWEI_SECRET_KEY", ""),
		HuaweiZoneID:                envOr("HUAWEI_ZONE_ID", ""),
		IssuanceConcurrency:         4,
		IssuanceRetryDelayMS:        15_000,
	}
	if v := envOr("LOCAL_CA_VALIDITY_DAYS", ""); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return nil, fmt.Errorf("invalid LOCAL_CA_VALIDITY_DAYS %q: must be a positive number", v)
		}
		cfg.LocalCAValidityDays = n
	}
	intEnv := func(key string, dst *int) error {
		if v := envOr(key, ""); v == "" {
			return nil
		} else if n, err := strconv.Atoi(v); err != nil {
			return fmt.Errorf("invalid %s %q: must be a number", key, v)
		} else {
			*dst = n
		}
		return nil
	}
	for _, e := range []struct {
		key string
		dst *int
	}{
		{"CONNECTION_IDLE_TIMEOUT_MS", &cfg.ConnectionIdleTimeoutMS},
		{"HALF_CLOSE_TIMEOUT_MS", &cfg.HalfCloseTimeoutMS},
		{"CREATE_RATE_PER_HOUR", &cfg.CreateRatePerHour},
		{"CREATE_RATE_BURST", &cfg.CreateRateBurst},
		{"ISSUANCE_RATE_PER_DAY", &cfg.IssuanceRatePerDay},
		{"ISSUANCE_RATE_BURST", &cfg.IssuanceRateBurst},
		{"ISSUANCE_BACKLOG_LIMIT", &cfg.IssuanceBacklogLimit},
		{"BUFFERED_BYTES_LIMIT", &cfg.BufferedBytesLimit},
		{"ACME_DNS_PROPAGATION_TIMEOUT_MS", &cfg.ACMEDNSPropagationTimeoutMS},
		{"ACME_POLL_INTERVAL_MS", &cfg.ACMEPollIntervalMS},
		{"ISSUANCE_CONCURRENCY", &cfg.IssuanceConcurrency},
		{"ISSUANCE_RETRY_DELAY_MS", &cfg.IssuanceRetryDelayMS},
	} {
		if err := intEnv(e.key, e.dst); err != nil {
			return nil, err
		}
	}
	if v := envOr("TRUSTED_PROXY_RANGES", ""); v != "" {
		cfg.TrustedProxyRanges = v
	}

	fs := flag.NewFlagSet("opentunnel-server", flag.ContinueOnError)
	fs.StringVar(&cfg.ConfigFilePath, "config-file", envOr("CONFIG_FILE", ""), "configuration file written by the setup wizard (CONFIG_FILE; default: config.json next to the database file)")
	fs.StringVar(&cfg.Domain, "domain", cfg.Domain, "public domain (OPENTUNNEL_DOMAIN)")
	fs.StringVar(&cfg.TLSListen, "tls-listen", cfg.TLSListen, "TLS listen address (TLS_LISTEN)")
	fs.StringVar(&cfg.HTTPListen, "http-listen", cfg.HTTPListen, "HTTP listen address (HTTP_LISTEN)")
	fs.StringVar(&cfg.HTTPMode, "http-mode", cfg.HTTPMode, "HTTP mode: serve|redirect (HTTP_MODE)")
	fs.StringVar(&cfg.LogLevel, "log-level", cfg.LogLevel, "log level: debug|info|warn|error (LOG_LEVEL)")
	fs.StringVar(&cfg.LogFormat, "log-format", cfg.LogFormat, "log format: json|text (LOG_FORMAT)")
	fs.StringVar(&cfg.DatabaseFile, "database-file", cfg.DatabaseFile, "SQLite database path (DATABASE_FILE)")
	fs.StringVar(&cfg.Issuer, "issuer", cfg.Issuer, "certificate issuer: local (ISSUER)")
	fs.StringVar(&cfg.TLSCertFile, "tls-cert-file", cfg.TLSCertFile, "certificate PEM for the API domain (TLS_CERT_FILE)")
	fs.StringVar(&cfg.TLSKeyFile, "tls-key-file", cfg.TLSKeyFile, "private key PEM for the API domain (TLS_KEY_FILE)")
	fs.StringVar(&cfg.LocalCAFile, "local-ca-file", cfg.LocalCAFile, "where the local CA certificate is written (LOCAL_CA_FILE)")
	fs.IntVar(&cfg.LocalCAValidityDays, "local-ca-validity-days", cfg.LocalCAValidityDays, "validity of locally signed certificates in days (LOCAL_CA_VALIDITY_DAYS)")
	fs.IntVar(&cfg.ConnectionIdleTimeoutMS, "connection-idle-timeout-ms", cfg.ConnectionIdleTimeoutMS, "idle timeout for carried connections in ms (CONNECTION_IDLE_TIMEOUT_MS)")
	fs.IntVar(&cfg.HalfCloseTimeoutMS, "half-close-timeout-ms", cfg.HalfCloseTimeoutMS, "half-close timeout in ms (HALF_CLOSE_TIMEOUT_MS)")
	fs.IntVar(&cfg.CreateRatePerHour, "create-rate-per-hour", cfg.CreateRatePerHour, "tunnels one client address may create per hour on average (CREATE_RATE_PER_HOUR)")
	fs.IntVar(&cfg.CreateRateBurst, "create-rate-burst", cfg.CreateRateBurst, "tunnels one client address may create at once (CREATE_RATE_BURST)")
	fs.IntVar(&cfg.IssuanceRatePerDay, "issuance-rate-per-day", cfg.IssuanceRatePerDay, "new certificates one tunnel may request per day on average (ISSUANCE_RATE_PER_DAY)")
	fs.IntVar(&cfg.IssuanceRateBurst, "issuance-rate-burst", cfg.IssuanceRateBurst, "new certificates one tunnel may request at once (ISSUANCE_RATE_BURST)")
	fs.IntVar(&cfg.IssuanceBacklogLimit, "issuance-backlog-limit", cfg.IssuanceBacklogLimit, "issuances in flight before new ones are refused (ISSUANCE_BACKLOG_LIMIT)")
	fs.StringVar(&cfg.TrustedProxyRanges, "trusted-proxy-ranges", cfg.TrustedProxyRanges, "CIDRs whose CF-Connecting-IP names the client; off trusts none (TRUSTED_PROXY_RANGES)")
	fs.IntVar(&cfg.BufferedBytesLimit, "buffered-bytes-limit", cfg.BufferedBytesLimit, "bytes of connection data held in memory at once (BUFFERED_BYTES_LIMIT)")
	fs.StringVar(&cfg.AdminListen, "admin-listen", cfg.AdminListen, "admin console listen address, off disables it (ADMIN_LISTEN)")
	fs.StringVar(&cfg.LogRingLevel, "log-ring-level", cfg.LogRingLevel, "minimum level the admin console's log ring records (LOG_RING_LEVEL)")
	fs.StringVar(&cfg.ACMEURL, "acme-url", cfg.ACMEURL, "ACME directory URL (ACME_URL)")
	fs.StringVar(&cfg.ACMEEmail, "acme-email", cfg.ACMEEmail, "ACME account contact (ACME_EMAIL)")
	fs.StringVar(&cfg.ACMEEABKid, "acme-eab-kid", cfg.ACMEEABKid, "external account binding key ID (ACME_EAB_KID)")
	fs.StringVar(&cfg.ACMEEABHMACKey, "acme-eab-hmac-key", cfg.ACMEEABHMACKey, "external account binding HMAC key (ACME_EAB_HMAC_KEY)")
	fs.StringVar(&cfg.ACMEAccountKeyJWK, "acme-account-key-jwk", cfg.ACMEAccountKeyJWK, "the account key as a P-256 private JWK (ACME_ACCOUNT_KEY_JWK)")
	fs.StringVar(&cfg.ACMECABundle, "acme-ca-bundle", cfg.ACMECABundle, "extra PEM roots for the ACME server (ACME_CA_BUNDLE)")
	fs.IntVar(&cfg.ACMEDNSPropagationTimeoutMS, "acme-dns-propagation-timeout-ms", cfg.ACMEDNSPropagationTimeoutMS, "wait for public resolvers to see the TXT records; 0 skips (ACME_DNS_PROPAGATION_TIMEOUT_MS)")
	fs.IntVar(&cfg.ACMEPollIntervalMS, "acme-poll-interval-ms", cfg.ACMEPollIntervalMS, "pause between authorization polls in ms (ACME_POLL_INTERVAL_MS)")
	fs.StringVar(&cfg.DNSProvider, "dns-provider", cfg.DNSProvider, "DNS-01 record provider: cloudflare|dnspod|exec|challtestsrv (DNS_PROVIDER)")
	fs.StringVar(&cfg.DNSHook, "dns-hook", cfg.DNSHook, "executable that creates and deletes challenge records (DNS_HOOK)")
	fs.StringVar(&cfg.ChallTestSrvURL, "challtestsrv-url", cfg.ChallTestSrvURL, "pebble-challtestsrv management URL (CHALLTESTSRV_URL)")
	fs.StringVar(&cfg.CloudflareZoneID, "cloudflare-zone-id", cfg.CloudflareZoneID, "Cloudflare zone ID (CLOUDFLARE_ZONE_ID)")
	fs.StringVar(&cfg.CloudflareAPIToken, "cloudflare-api-token", cfg.CloudflareAPIToken, "Cloudflare API token (CLOUDFLARE_API_TOKEN)")
	fs.StringVar(&cfg.DNSPodID, "dnspod-id", cfg.DNSPodID, "DNSPod token ID (DNSPOD_ID)")
	fs.StringVar(&cfg.DNSPodKey, "dnspod-key", cfg.DNSPodKey, "DNSPod token key (DNSPOD_KEY)")
	fs.StringVar(&cfg.AliyunAccessKeyID, "aliyun-access-key-id", cfg.AliyunAccessKeyID, "Aliyun AccessKey ID (ALIYUN_ACCESS_KEY_ID)")
	fs.StringVar(&cfg.AliyunAccessKeySecret, "aliyun-access-key-secret", cfg.AliyunAccessKeySecret, "Aliyun AccessKey secret (ALIYUN_ACCESS_KEY_SECRET)")
	fs.StringVar(&cfg.AWSAccessKeyID, "aws-access-key-id", cfg.AWSAccessKeyID, "AWS AccessKey ID (AWS_ACCESS_KEY_ID)")
	fs.StringVar(&cfg.AWSSecretAccessKey, "aws-secret-access-key", cfg.AWSSecretAccessKey, "AWS secret AccessKey (AWS_SECRET_ACCESS_KEY)")
	fs.StringVar(&cfg.AWSSessionToken, "aws-session-token", cfg.AWSSessionToken, "AWS session token (AWS_SESSION_TOKEN)")
	fs.StringVar(&cfg.AWSRoute53HostedZoneID, "aws-route53-hosted-zone-id", cfg.AWSRoute53HostedZoneID, "Route 53 hosted zone ID (AWS_ROUTE53_HOSTED_ZONE_ID)")
	fs.StringVar(&cfg.HuaweiAccessKey, "huawei-access-key", cfg.HuaweiAccessKey, "Huawei Cloud access key AK (HUAWEI_ACCESS_KEY)")
	fs.StringVar(&cfg.HuaweiSecretKey, "huawei-secret-key", cfg.HuaweiSecretKey, "Huawei Cloud secret key SK (HUAWEI_SECRET_KEY)")
	fs.StringVar(&cfg.HuaweiZoneID, "huawei-zone-id", cfg.HuaweiZoneID, "Huawei Cloud DNS zone ID (HUAWEI_ZONE_ID)")
	fs.IntVar(&cfg.IssuanceConcurrency, "issuance-concurrency", cfg.IssuanceConcurrency, "ACME orders at once; one slot is kept for renewals (ISSUANCE_CONCURRENCY)")
	fs.IntVar(&cfg.IssuanceRetryDelayMS, "issuance-retry-delay-ms", cfg.IssuanceRetryDelayMS, "delay before the second issuance attempt in ms (ISSUANCE_RETRY_DELAY_MS)")

	if err := fs.Parse(args); err != nil {
		return nil, fmt.Errorf("parse flags: %w", err)
	}
	// Config file (M9): CONFIG_FILE, else -config-file, else
	// config.json next to the database file. Applied only where the
	// environment did not explicitly set the variable and the flag
	// was not explicitly given, so the documented priority holds:
	// explicit env > config file > defaults, flags above all.
	if err := applyConfigFile(cfg, fs); err != nil {
		return nil, err
	}
	// LOCAL_CA_VALIDITY_DAYS: a validity at or below the renewal
	// window (30 days) plus its spread would make renewAt land in the
	// past and renew in a loop, so it is clamped (upstream instead
	// floors the alarm at scheduling time, which issue.go does too).
	if cfg.LocalCAValidityDays < cert.MinValidityDays {
		cfg.LocalCAValidityDays = cert.MinValidityDays
	}

	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// Validate checks that the configuration is usable.
func (c *Config) Validate() error {
	switch c.HTTPMode {
	case "serve":
		// implemented in M0
	case "redirect":
		// implemented in M3
	default:
		return fmt.Errorf("invalid HTTP_MODE %q: must be serve or redirect", c.HTTPMode)
	}

	if (c.TLSCertFile == "") != (c.TLSKeyFile == "") {
		return fmt.Errorf("TLS_CERT_FILE and TLS_KEY_FILE must be given together")
	}

	switch c.LogFormat {
	case "json", "text":
	default:
		return fmt.Errorf("invalid LOG_FORMAT %q: must be json or text", c.LogFormat)
	}

	switch c.Issuer {
	case "local":
		// the M3 path: an insecure local test CA
	case "acme":
		// Standard RFC 8555 issuance (M6): collect every problem and
		// report them all at once, so self-hosters do not fix one
		// missing variable per restart.
		var missing []string
		if c.ACMEEmail == "" {
			missing = append(missing, "ACME_EMAIL (ACME account contact)")
		}
		if (c.ACMEEABKid == "") != (c.ACMEEABHMACKey == "") {
			missing = append(missing, "ACME_EAB_KID and ACME_EAB_HMAC_KEY must be given together (external account binding, e.g. ZeroSSL)")
		}
		switch c.DNSProvider {
		case "cloudflare":
			if c.CloudflareZoneID == "" {
				missing = append(missing, "CLOUDFLARE_ZONE_ID (required with DNS_PROVIDER=cloudflare)")
			}
			if c.CloudflareAPIToken == "" {
				missing = append(missing, "CLOUDFLARE_API_TOKEN (required with DNS_PROVIDER=cloudflare)")
			}
		case "dnspod":
			if c.DNSPodID == "" || c.DNSPodKey == "" {
				missing = append(missing, "DNSPOD_ID and DNSPOD_KEY (required with DNS_PROVIDER=dnspod)")
			}
		case "aliyun":
			if c.AliyunAccessKeyID == "" || c.AliyunAccessKeySecret == "" {
				missing = append(missing, "ALIYUN_ACCESS_KEY_ID and ALIYUN_ACCESS_KEY_SECRET (required with DNS_PROVIDER=aliyun)")
			}
		case "route53":
			if c.AWSAccessKeyID == "" || c.AWSSecretAccessKey == "" {
				missing = append(missing, "AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY (required with DNS_PROVIDER=route53)")
			}
		case "huawei":
			if c.HuaweiAccessKey == "" || c.HuaweiSecretKey == "" || c.HuaweiZoneID == "" {
				missing = append(missing, "HUAWEI_ACCESS_KEY, HUAWEI_SECRET_KEY and HUAWEI_ZONE_ID (required with DNS_PROVIDER=huawei)")
			}
		case "exec":
			if c.DNSHook == "" {
				missing = append(missing, "DNS_HOOK (required with DNS_PROVIDER=exec)")
			}
		case "challtestsrv":
			if c.ChallTestSrvURL == "" {
				missing = append(missing, "CHALLTESTSRV_URL (required with DNS_PROVIDER=challtestsrv)")
			}
		default:
			missing = append(missing, fmt.Sprintf("DNS_PROVIDER %q (one of cloudflare|dnspod|aliyun|route53|huawei|exec|challtestsrv)", c.DNSProvider))
		}
		if len(missing) > 0 {
			return fmt.Errorf("ISSUER=acme is missing required configuration: %s; see docs/acme.md for a worked example\n"+
				"or unset ISSUER (and the other ACME_*/DNS_* variables) and configure through the setup wizard at http://<host>:9090/setup after boot",
				strings.Join(missing, "; "))
		}
	default:
		return fmt.Errorf("invalid ISSUER %q: must be local or acme", c.Issuer)
	}
	if c.AdminListen != "off" {
		// The console authenticates with user accounts (M9); with none
		// yet the setup wizard creates the first admin on first visit.
	}
	for _, e := range []struct {
		name  string
		value int
	}{
		{"CONNECTION_IDLE_TIMEOUT_MS", c.ConnectionIdleTimeoutMS},
		{"HALF_CLOSE_TIMEOUT_MS", c.HalfCloseTimeoutMS},
		{"CREATE_RATE_PER_HOUR", c.CreateRatePerHour},
		{"CREATE_RATE_BURST", c.CreateRateBurst},
		{"ISSUANCE_RATE_PER_DAY", c.IssuanceRatePerDay},
		{"ISSUANCE_RATE_BURST", c.IssuanceRateBurst},
		{"ISSUANCE_BACKLOG_LIMIT", c.IssuanceBacklogLimit},
		{"BUFFERED_BYTES_LIMIT", c.BufferedBytesLimit},
		{"ACME_DNS_PROPAGATION_TIMEOUT_MS", c.ACMEDNSPropagationTimeoutMS},
		{"ACME_POLL_INTERVAL_MS", c.ACMEPollIntervalMS},
		{"ISSUANCE_CONCURRENCY", c.IssuanceConcurrency},
		{"ISSUANCE_RETRY_DELAY_MS", c.IssuanceRetryDelayMS},
	} {
		if e.value < 0 {
			return fmt.Errorf("invalid %s %d: must not be negative", e.name, e.value)
		}
	}
	return nil
}
