// Command server runs the opentunnel-go tunnel server:
// the HTTP API, the :8443 SNI relay (API-domain TLS plus blind
// tunneling), the local CA certificate issuer and renewals (M3).
package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/springeye/opentunnel-go/internal/bridge"
	"github.com/springeye/opentunnel-go/internal/cert"
	"github.com/springeye/opentunnel-go/internal/config"
	"github.com/springeye/opentunnel-go/internal/httpapi"
	"github.com/springeye/opentunnel-go/internal/limits"
	"github.com/springeye/opentunnel-go/internal/logging"
	"github.com/springeye/opentunnel-go/internal/relay"
	"github.com/springeye/opentunnel-go/internal/service"
	"github.com/springeye/opentunnel-go/internal/store"
)

func main() {
	if err := run(); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load(os.Args[1:])
	if err != nil {
		return err
	}
	logger := logging.New(cfg.LogLevel, cfg.LogFormat)
	slog.SetDefault(logger)
	logger.Info("starting opentunnel-go",
		"domain", cfg.Domain,
		"tls_listen", cfg.TLSListen,
		"http_listen", cfg.HTTPListen,
		"http_mode", cfg.HTTPMode,
		"database", cfg.DatabaseFile,
		"issuer", cfg.Issuer,
	)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Ensure the database directory exists before opening SQLite.
	if dir := filepath.Dir(cfg.DatabaseFile); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}

	st, err := store.Open(cfg.DatabaseFile)
	if err != nil {
		return err
	}
	defer st.Close()

	// The insecure local test CA (upstream: a loud warning, since
	// anyone with the database can mint trusted certificates).
	if cfg.Issuer != "local" {
		return fmt.Errorf("unsupported ISSUER %q", cfg.Issuer)
	}
	logger.Warn("using the INSECURE local test CA to sign certificates")
	ca, err := cert.LoadLocalCA(ctx, st, cfg.LocalCAValidityDays)
	if err != nil {
		return err
	}
	if err := writeLocalCAFile(cfg.LocalCAFile, ca.CertificatePEM()); err != nil {
		return err
	}
	logger.Info("local CA certificate written", "path", cfg.LocalCAFile)

	tunnels := service.NewService(st, cfg.Domain)
	tunnels.SetIssuer(ca)
	tunnels.StartRenewalScan(ctx)
	bridges := bridge.NewManager(st)
	bridges.SetBufferedLimit(cfg.BufferedBytesLimit)
	bridges.IdleTimeout = time.Duration(cfg.ConnectionIdleTimeoutMS) * time.Millisecond
	bridges.HalfCloseTimeout = time.Duration(cfg.HalfCloseTimeoutMS) * time.Millisecond
	bridges.OnAttached = tunnels.AfterAttach
	bridges.Start()
	tunnels.SetBridges(bridges)

	// Rate limits (M4): create per client address, new certificates
	// per tunnel, and the issuance backlog, all in the rate_limits
	// table (pruned every five minutes).
	proxies, err := limits.ParseTrustedProxies(cfg.TrustedProxyRanges)
	if err != nil {
		return err
	}
	limiter := limits.New(st, proxies,
		int64(cfg.CreateRatePerHour), int64(cfg.CreateRateBurst),
		int64(cfg.IssuanceRatePerDay), int64(cfg.IssuanceRateBurst),
		int64(cfg.IssuanceBacklogLimit))
	limiter.Start(ctx)
	tunnels.SetLimits(limiter)

	api := httpapi.New(st, tunnels)
	api.SetBridges(bridges)
	api.SetLimits(limiter)

	// The API domain's certificate: explicit files win, otherwise the
	// local CA signs a key generated at startup (upstream serves the
	// domain certificate through the same issuance jobs; the local
	// path needs no persistence, since clients trust the CA file).
	serverCert := &cert.ServerCertificate{}
	tlsConfig := &tls.Config{
		MinVersion:         tls.VersionTLS12,
		GetCertificate:     func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return serverCert.Certificate(), nil },
		NextProtos:         []string{"h2", "http/1.1"},
	}
	if err := installAPICertificate(cfg, ca, serverCert); err != nil {
		return err
	}

	relayServer := relay.NewServer(cfg.Domain, bridges, tlsConfig, api.Handler(), logger)
	relayListener, err := net.Listen("tcp", cfg.TLSListen)
	if err != nil {
		return err
	}
	relayErr := make(chan error, 1)
	go func() {
		logger.Info("tls relay listening", "addr", cfg.TLSListen)
		relayErr <- relayServer.Serve(relayListener)
	}()

	// The plaintext HTTP listener: serve the API (M1 behavior) or
	// redirect to HTTPS; "off" disables it.
	var httpSrv *http.Server
	httpErr := make(chan error, 1)
	if cfg.HTTPListen != "off" {
		var handler http.Handler = api.Handler()
		if cfg.HTTPMode == "redirect" {
			handler = httpapi.RedirectHandler(cfg.Domain)
		}
		httpSrv = &http.Server{
			Addr:              cfg.HTTPListen,
			Handler:           handler,
			ReadHeaderTimeout: 10 * time.Second,
		}
		go func() {
			logger.Info("http listening", "addr", cfg.HTTPListen, "mode", cfg.HTTPMode)
			httpErr <- httpSrv.ListenAndServe()
		}()
	}

	select {
	case <-ctx.Done():
		logger.Info("shutdown signal received")
	case err := <-relayErr:
		if err != nil {
			return err
		}
	case err := <-httpErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	}

	// Graceful shutdown of both listeners.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	relayServer.Close()
	if httpSrv != nil {
		if err := httpSrv.Shutdown(shutdownCtx); err != nil {
			logger.Error("http shutdown", "err", err)
		}
	}
	logger.Info("bye")
	return nil
}

// installAPICertificate installs the API domain's certificate on the
// resolver: TLS_CERT_FILE/TLS_KEY_FILE when given, otherwise a fresh
// key signed by the local CA.
func installAPICertificate(cfg *config.Config, ca *cert.LocalCa, resolver *cert.ServerCertificate) error {
	if cfg.TLSCertFile != "" {
		chain, err := os.ReadFile(cfg.TLSCertFile)
		if err != nil {
			return err
		}
		key, err := os.ReadFile(cfg.TLSKeyFile)
		if err != nil {
			return err
		}
		if err := resolver.Install(string(chain), string(key)); err != nil {
			return err
		}
		slog.Info("serving the configured certificate for the API domain")
		return nil
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	der, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return err
	}
	keyCSR, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	if err != nil {
		return err
	}
	spec := cert.LeafSpec{DNSNames: []string{cfg.Domain}}
	if cfg.Domain == "localhost" {
		spec.IPAddress = []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")}
	}
	issued, err := ca.SignLeaf(spec, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: keyCSR})))
	if err != nil {
		return fmt.Errorf("issue the API domain certificate: %w", err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der})
	if err := resolver.Install(issued.Certificate+issued.Chain, string(keyPEM)); err != nil {
		return err
	}
	slog.Info("the local CA issued the API domain certificate", "domain", cfg.Domain, "expiry", issued.Expiry)
	return nil
}

// writeLocalCAFile writes the CA certificate PEM so clients can trust
// locally signed certificates (upstream main.rs writes server.local_ca).
func writeLocalCAFile(path, pemText string) error {
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return os.WriteFile(path, []byte(pemText), 0o644)
}
