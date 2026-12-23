// Package config loads server configuration from environment variables
// and command-line flags. Flags take precedence over environment
// variables, which in turn provide the defaults.
package config

import (
	"flag"
	"fmt"
	"os"
	"strconv"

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
}

// envOr returns the environment variable value or the fallback.
func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// Load parses configuration from the environment and command-line flags.
// Flags, when explicitly set, override environment values.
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
	} {
		if err := intEnv(e.key, e.dst); err != nil {
			return nil, err
		}
	}
	if v := envOr("TRUSTED_PROXY_RANGES", ""); v != "" {
		cfg.TrustedProxyRanges = v
	}

	fs := flag.NewFlagSet("opentunnel-server", flag.ContinueOnError)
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

	if err := fs.Parse(args); err != nil {
		return nil, fmt.Errorf("parse flags: %w", err)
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
		// only supported issuer in M0
	default:
		return fmt.Errorf("invalid ISSUER %q: only \"local\" is supported", c.Issuer)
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
	} {
		if e.value < 0 {
			return fmt.Errorf("invalid %s %d: must not be negative", e.name, e.value)
		}
	}
	return nil
}
