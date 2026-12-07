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
	"path/filepath"
	"syscall"
	"time"

	"github.com/meadowboard/app-triage/internal/access"
	"github.com/meadowboard/app-triage/internal/catchup"
	"github.com/meadowboard/app-triage/internal/config"
	"github.com/meadowboard/app-triage/internal/httpapi"
	"github.com/meadowboard/app-triage/internal/manifest"
	"github.com/meadowboard/app-triage/internal/triage"
	"github.com/meadowboard/app-triage/locales"
	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/oauth"
	"github.com/meadowboard/sdk-go/webhooks"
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

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if inst := cfg.Installation; inst != nil {
		srv.Verifier, err = webhooks.NewVerifier(inst.SigningSecrets...)
		if err != nil {
			return err
		}
		creds, err := oauth.ClientCredentials(inst.APIURL, inst.ClientID, inst.ClientSecret)
		if err != nil {
			return err
		}
		client, err := meadowboard.New(inst.APIURL,
			meadowboard.WithTokenSource(oauth.TokenSource(creds.TokenSource(ctx))),
			meadowboard.WithUserAgent("meadowboard-triage/"+version+" "+meadowboard.DefaultUserAgent),
		)
		if err != nil {
			return err
		}
		t := &triage.Triager{
			API:      triage.NewSDK(client),
			Settings: cfg.Triage,
			Messages: cat,
			Locale:   cfg.Locale,
			Now:      time.Now,
		}
		q := triage.NewQueue(t, log, 256)
		srv.Queue, srv.Triager = q, t
		srv.Access = &access.Checker{API: access.SDK{Client: client}, Now: time.Now}
		go q.Run(ctx, 4)
		feed := &catchup.Runner{Client: client, Triage: q.TriageNow, Interval: cfg.CatchUpInterval, Log: log}
		if cfg.StateDir != "" {
			feed.Cursor = &catchup.FileCursor{Path: filepath.Join(cfg.StateDir, "catch-up.json"),
				APIURL: inst.APIURL, ClientID: inst.ClientID}
		} else {
			log.Warn("TRIAGE_STATE_DIR is not set: items created while the app is down are not triaged after a restart")
		}
		go func() { _ = feed.Run(ctx) }()
	} else {
		log.Warn("not installed yet: install the app from the manifest URL, then set MEADOWBOARD_URL, MEADOWBOARD_CLIENT_ID, MEADOWBOARD_CLIENT_SECRET and MEADOWBOARD_SIGNING_SECRET",
			"manifest_url", cfg.BaseURL.String()+"/manifest.json")
	}

	handler := srv.Handler()
	if p := cfg.BaseURL.Path; p != "" {
		// Serve under the base URL's path, as the manifest's URLs do.
		handler = http.StripPrefix(p, handler)
	}
	hs := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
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
