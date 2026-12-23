// Package config loads server configuration from environment variables
// and command-line flags. Flags take precedence over environment
// variables, which in turn provide the defaults.
package config

import (
	"flag"
	"fmt"
	"os"
	"strconv"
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
	}
	if v := envOr("LOCAL_CA_VALIDITY_DAYS", ""); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			return nil, fmt.Errorf("invalid LOCAL_CA_VALIDITY_DAYS %q: must be a positive number", v)
		}
		cfg.LocalCAValidityDays = n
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

	if err := fs.Parse(args); err != nil {
		return nil, fmt.Errorf("parse flags: %w", err)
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
	return nil
}
