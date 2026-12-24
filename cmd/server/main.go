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

	"github.com/springeye/opentunnel-go/internal/acme"
	"github.com/springeye/opentunnel-go/internal/admin"
	"github.com/springeye/opentunnel-go/internal/bridge"
	"github.com/springeye/opentunnel-go/internal/cert"
	"github.com/springeye/opentunnel-go/internal/config"
	"github.com/springeye/opentunnel-go/internal/dns"
	"github.com/springeye/opentunnel-go/internal/httpapi"
	"github.com/springeye/opentunnel-go/internal/jobs"
	"github.com/springeye/opentunnel-go/internal/limits"
	"github.com/springeye/opentunnel-go/internal/logging"
	"github.com/springeye/opentunnel-go/internal/relay"
	"github.com/springeye/opentunnel-go/internal/service"
	"github.com/springeye/opentunnel-go/internal/store"
)

// version is stamped at release build time via
// -ldflags "-X main.version=<tag>" (the release workflow passes
// GITHUB_REF_NAME, the Dockerfile its VERSION build arg); plain
// builds report "dev". The admin console's Settings page shows it.
var version = "dev"

func main() {
	if len(os.Args) > 1 && os.Args[1] == "reset" {
		os.Exit(runReset(os.Args[2:], os.Stdin, os.Stdout))
	}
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
	// The admin console's log ring is a bypass subscriber alongside
	// the stderr handler (LOG_FORMAT/LOG_LEVEL unchanged; M7).
	ring := logging.NewRing(1000, cfg.LogRingLevel)
	logger := logging.NewWithRing(cfg.LogLevel, cfg.LogFormat, ring)
	slog.SetDefault(logger)
	logger.Info("starting opentunnel-go",
		"domain", cfg.Domain,
		"tls_listen", cfg.TLSListen,
		"http_listen", cfg.HTTPListen,
		"http_mode", cfg.HTTPMode,
		"database", cfg.DatabaseFile,
		"issuer", cfg.Issuer,
	)
	if cfg.LoadedFromFile {
		logger.Info("configuration loaded from config file", "path", cfg.ConfigFilePath)
	}
	if cfg.AdminListen != "off" {
		logger.Info("admin console accounts: the first visit to /setup creates the admin account",
			"admin_listen", cfg.AdminListen)
	}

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

	// The issuer: the insecure local test CA (ISSUER=local) or
	// standard ACME issuance (ISSUER=acme, M6).
	tunnels := service.NewService(st, cfg.Domain)
	var runner *jobs.Runner
	switch cfg.Issuer {
	case "local":
		// Anyone with the database can mint certificates its clients
		// trust; upstream warns just as loudly.
		logger.Warn("using the INSECURE local test CA to sign certificates")
		ca, err := cert.LoadLocalCA(ctx, st, cfg.LocalCAValidityDays)
		if err != nil {
			return err
		}
		if err := writeLocalCAFile(cfg.LocalCAFile, ca.CertificatePEM()); err != nil {
			return err
		}
		logger.Info("local CA certificate written", "path", cfg.LocalCAFile)
		tunnels.SetIssuer(ca)
	case "acme":
		provider, err := dns.NewProvider(cfg.DNSProvider, cfg.DNSHook, cfg.ChallTestSrvURL, dns.Credentials{
			CloudflareZoneID:       cfg.CloudflareZoneID,
			CloudflareAPIToken:     cfg.CloudflareAPIToken,
			DNSPodID:               cfg.DNSPodID,
			DNSPodKey:              cfg.DNSPodKey,
			AliyunAccessKeyID:      cfg.AliyunAccessKeyID,
			AliyunAccessKeySecret:  cfg.AliyunAccessKeySecret,
			AWSAccessKeyID:         cfg.AWSAccessKeyID,
			AWSSecretAccessKey:     cfg.AWSSecretAccessKey,
			AWSSessionToken:        cfg.AWSSessionToken,
			AWSRoute53HostedZoneID: cfg.AWSRoute53HostedZoneID,
			HuaweiAccessKey:        cfg.HuaweiAccessKey,
			HuaweiSecretKey:        cfg.HuaweiSecretKey,
			HuaweiZoneID:           cfg.HuaweiZoneID,
		})
		if err != nil {
			return err
		}
		accountKeyJWK, err := loadAccountKeyJWK(ctx, st, cfg.ACMEAccountKeyJWK)
		if err != nil {
			return err
		}
		client, err := acme.New(acme.Config{
			Directory:             cfg.ACMEURL,
			Email:                 cfg.ACMEEmail,
			EABKid:                cfg.ACMEEABKid,
			EABHMACKey:            cfg.ACMEEABHMACKey,
			AccountKeyJWK:         accountKeyJWK,
			CABundle:              cfg.ACMECABundle,
			DNSPropagationTimeout: time.Duration(cfg.ACMEDNSPropagationTimeoutMS) * time.Millisecond,
			AuthorizationPoll:     time.Duration(cfg.ACMEPollIntervalMS) * time.Millisecond,
			OrderPoll:             time.Duration(cfg.ACMEPollIntervalMS) * time.Millisecond,
		}, provider)
		if err != nil {
			return err
		}
		logger.Info("standard ACME issuance enabled", "directory", cfg.ACMEURL, "dns", cfg.DNSProvider)
		runner = jobs.NewRunner(st, tunnels, client, cfg.IssuanceConcurrency, int64(cfg.IssuanceRetryDelayMS), cfg.Domain)
		runner.SetDirectory(cfg.ACMEURL)
		go runner.Run(ctx)
	default:
		return fmt.Errorf("unsupported ISSUER %q", cfg.Issuer)
	}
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

	// The API domain's certificate: explicit files win; ISSUER=local
	// signs a key generated at startup with the local CA; ISSUER=acme
	// issues through the same jobs, serving the stored certificate
	// once issued (upstream serves the domain certificate through the
	// same issuance jobs; the local path needs no persistence, since
	// clients trust the CA file).
	serverCert := &cert.ServerCertificate{}
	// Hoisted for the admin console's reissue hook (M11): nil unless
	// the API domain's certificate goes through the issuance jobs.
	var serverCerts *jobs.ServerCertificates
	tlsConfig := &tls.Config{
		MinVersion:     tls.VersionTLS12,
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return serverCert.Certificate(), nil },
		NextProtos:     []string{"h2", "http/1.1"},
	}
	switch {
	case cfg.TLSCertFile != "":
		if err := installAPICertificateFromFiles(cfg, serverCert); err != nil {
			return err
		}
	case cfg.Issuer == "acme":
		// The API domain's certificate goes through the same jobs,
		// renewed 30 days before expiry (upstream ServerCertificates).
		serverCerts = jobs.NewServerCertificates(st, cfg.Domain, serverCert)
		serverCerts.SetDirectory(cfg.ACMEURL)
		runner.SetServerCertificates(serverCerts)
		go serverCerts.Run(ctx)
	default:
		ca, err := cert.LoadLocalCA(ctx, st, cfg.LocalCAValidityDays)
		if err != nil {
			return err
		}
		if err := installAPICertificate(cfg, ca, serverCert); err != nil {
			return err
		}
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

	// The admin console (M7): its own port, entirely absent when
	// ADMIN_LISTEN=off (M9: it authenticates with accounts and the
	// setup wizard creates the first one on first visit).
	var adminSrv *http.Server
	adminErr := make(chan error, 1)
	// The setup wizard's apply step asks for a self-restart after it
	// wrote the config file (M9).
	restartCh := make(chan struct{}, 1)
	if cfg.AdminListen != "off" {
		console, err := admin.New(admin.Options{
			Store:        st,
			Tunnels:      tunnels,
			Bridges:      bridges,
			Limits:       limiter,
			Ring:         ring,
			Domain:       cfg.Domain,
			ConfigFile:   cfg.ConfigFilePath,
			DatabaseFile: cfg.DatabaseFile,
			Version:      version,
			Issuer:       cfg.Issuer,
			ACMEURL:      cfg.ACMEURL,
			DNSProvider:  cfg.DNSProvider,
			ACMEEmail:    cfg.ACMEEmail,
			ConfigLoaded: cfg.LoadedFromFile,
			Reissue: func() (string, error) {
				if serverCerts == nil {
					return "", errors.New("reissue requires ISSUER=acme")
				}
				return serverCerts.RequestRenewal()
			},
			Restart: func() {
				select {
				case restartCh <- struct{}{}:
				default:
				}
			},
		})
		if err != nil {
			return err
		}
		adminSrv = &http.Server{
			Addr:              cfg.AdminListen,
			Handler:           console.Handler(),
			ReadHeaderTimeout: 10 * time.Second,
		}
		go func() {
			logger.Info("admin console listening", "addr", cfg.AdminListen)
			adminErr <- adminSrv.ListenAndServe()
		}()
	}

	restartRequested := false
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
	case err := <-adminErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-restartCh:
		logger.Info("restart requested by the setup wizard; re-executing")
		restartRequested = true
	}

	// A self-restart must cancel the run context BEFORE the graceful
	// shutdown below: the runner's loop (jobs.Runner.Run) only exits
	// when its context is cancelled, and WaitIdle waits for the loop
	// to exit. The signal path cancels the context via the notify
	// context; the restart path owns that cancellation, and skipping
	// it deadlocks WaitIdle forever (the process hangs with every
	// listener already closed). Order: stop (cancel) → listeners
	// close → WaitIdle.
	if restartRequested {
		stop()
	}

	// Graceful shutdown: stop the listeners first (relay, plain HTTP,
	// admin), then wait for the issuance jobs to finish before the
	// store closes (the deferred st.Close runs last).
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	relayServer.Close()
	if httpSrv != nil {
		if err := httpSrv.Shutdown(shutdownCtx); err != nil {
			logger.Error("http shutdown", "err", err)
		}
	}
	if adminSrv != nil {
		if err := adminSrv.Shutdown(shutdownCtx); err != nil {
			logger.Error("admin shutdown", "err", err)
		}
	}
	if runner != nil {
		runner.WaitIdle()
	}
	logger.Info("bye")
	if restartRequested {
		// The listeners are down; close the store too (the deferred
		// close would only run after Exec, which never returns), then
		// replace the process image with a fresh instance that reads
		// the new config file.
		if err := st.Close(); err != nil {
			logger.Error("store close before restart", "err", err)
		}
		return restartSelf()
	}
	return nil
}

// installAPICertificate installs the API domain's certificate on the
// resolver from TLS_CERT_FILE/TLS_KEY_FILE when given.
func installAPICertificateFromFiles(cfg *config.Config, resolver *cert.ServerCertificate) error {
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

// loadAccountKeyJWK reads the ACME account key: the environment's
// preset first, else the stored one, else a freshly generated one that
// is stored so the same account is reused across restarts.
func loadAccountKeyJWK(ctx context.Context, st *store.Store, preset string) (string, error) {
	if preset != "" {
		return preset, nil
	}
	const metaKey = "acme_account_key_jwk"
	stored, found, err := st.GetMeta(ctx, metaKey)
	if err != nil {
		return "", err
	}
	if found && stored != "" {
		return stored, nil
	}
	jwk, err := acme.GenerateAccountJWK()
	if err != nil {
		return "", err
	}
	if err := st.SetMeta(ctx, metaKey, jwk); err != nil {
		return "", err
	}
	return jwk, nil
}

// installAPICertificate signs a fresh key with the local CA for the
// API domain (the ISSUER=local path).
func installAPICertificate(cfg *config.Config, ca *cert.LocalCa, resolver *cert.ServerCertificate) error {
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
