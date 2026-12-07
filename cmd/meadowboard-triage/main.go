// Command meadowboard-triage runs the Triage app: an HTTP server that the
// Meadowboard server installs from /manifest.json.
//
//	TRIAGE_BASE_URL=https://triage.example.com meadowboard-triage
//
// See the README for every setting.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/meadowboard/app-triage/internal/config"
	"github.com/meadowboard/app-triage/internal/httpapi"
	"github.com/meadowboard/app-triage/internal/manifest"
	"github.com/meadowboard/app-triage/locales"
)

// version is the app version in the manifest, set at build time with
// -ldflags "-X main.version=1.2.3".
var version = "0.1.0"

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	if err := run(log); err != nil {
		log.Error("stopped", "error", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := config.FromEnv(os.Getenv)
	if err != nil {
		return err
	}
	cat, err := locales.Load()
	if err != nil {
		return err
	}
	srv := &httpapi.Server{
		Manifest: manifest.Build(cfg.BaseURL, version, cat.Locales()),
		Catalog:  cat,
		Log:      log,
	}
	hs := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errc := make(chan error, 1)
	go func() { errc <- hs.ListenAndServe() }()
	log.Info("listening", "addr", cfg.ListenAddr, "base_url", cfg.BaseURL.String(), "version", version)
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := hs.Shutdown(shutdown); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
