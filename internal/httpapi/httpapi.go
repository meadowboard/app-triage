// Package httpapi serves the app's HTTP endpoints: the manifest and
// catalogues the Meadowboard server fetches, and the endpoints it calls.
package httpapi

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/meadowboard/app-triage/internal/manifest"
	"github.com/meadowboard/app-triage/internal/triage"
	"github.com/meadowboard/app-triage/locales"
	"github.com/meadowboard/sdk-go/meadowboard"
	"github.com/meadowboard/sdk-go/webhooks"
)

// Server holds what the handlers need.
type Server struct {
	Manifest manifest.Manifest
	Catalog  *locales.Catalog
	Log      *slog.Logger
	// Verifier checks the signatures of requests from the server. It is
	// nil until the app is configured with its installation's signing
	// secret; signed endpoints answer 503 until then.
	Verifier *webhooks.Verifier
	// Queue triages new items in the background.
	Queue Enqueuer
	// Triager answers the UI and tools. It is set together with Verifier.
	Triager *triage.Triager
	// APIURL and ClientOptions make the client a tool call acts with.
	APIURL        string
	ClientOptions []meadowboard.Option
	// CallerAPI replaces the API a tool call uses, for tests.
	CallerAPI func(*meadowboard.Client) triage.API

	seen seenIDs
}

// Handler returns the app's routes.
func (s *Server) Handler() http.Handler {
	if s.seen.now == nil {
		s.seen.now = time.Now
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /manifest.json", s.serveManifest)
	mux.HandleFunc("GET /locales/{file}", s.serveCatalog)
	mux.HandleFunc("POST "+manifest.WebhookPath, s.handleWebhook)
	mux.HandleFunc("POST "+manifest.PanelPath, s.handlePanel)
	mux.HandleFunc("POST "+manifest.RequestPanelPath, s.handleRequestPanel)
	mux.HandleFunc("POST "+manifest.SettingsPath, s.handleSettings)
	mux.HandleFunc("POST "+manifest.TriageItemToolPath, s.handleTools)
	return mux
}

func (s *Server) serveManifest(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.Manifest)
}

func (s *Server) serveCatalog(w http.ResponseWriter, r *http.Request) {
	locale, ok := strings.CutSuffix(r.PathValue("file"), ".json")
	data, found := s.Catalog.File(locale)
	if !ok || !found {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(data) //nolint:gosec // an embedded catalogue, served as JSON; nothing from the request is in it
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
