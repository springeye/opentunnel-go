// Command server runs the opentunnel-go tunnel server.
// M0 wires configuration, logging, the SQLite store and the /health
// endpoint; tunnel and relay features arrive in later milestones.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/springeye/opentunnel-go/internal/bridge"
	"github.com/springeye/opentunnel-go/internal/config"
	"github.com/springeye/opentunnel-go/internal/httpapi"
	"github.com/springeye/opentunnel-go/internal/logging"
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
		"database", cfg.DatabaseFile,
		"issuer", cfg.Issuer,
	)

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

	tunnels := service.NewService(st, cfg.Domain)
	bridges := bridge.NewManager(st)
	bridges.Start()
	tunnels.SetBridges(bridges)

	api := httpapi.New(st, tunnels)
	api.SetBridges(bridges)
	srv := &http.Server{
		Addr:              cfg.HTTPListen,
		Handler:           api.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		logger.Info("http api listening", "addr", cfg.HTTPListen)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case <-ctx.Done():
		logger.Info("shutdown signal received")
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	}

	// Stop the listener first, then close the store (via defer).
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("http shutdown", "err", err)
	}
	logger.Info("bye")
	return nil
}
