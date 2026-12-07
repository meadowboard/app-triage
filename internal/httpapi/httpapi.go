// Package httpapi serves the app's HTTP endpoints: the manifest and
// catalogues the Meadowboard server fetches, and the endpoints it calls.
package httpapi

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"

	"github.com/meadowboard/app-triage/internal/manifest"
	"github.com/meadowboard/app-triage/locales"
)

// Server holds what the handlers need.
type Server struct {
	Manifest manifest.Manifest
	Catalog  *locales.Catalog
	Log      *slog.Logger
}

// Handler returns the app's routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /manifest.json", s.serveManifest)
	mux.HandleFunc("GET /locales/{file}", s.serveCatalog)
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
