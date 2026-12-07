package httpapi

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/meadowboard/app-triage/internal/manifest"
	"github.com/meadowboard/app-triage/internal/spectest"
	"github.com/meadowboard/app-triage/locales"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()
	cat, err := locales.Load()
	if err != nil {
		t.Fatal(err)
	}
	base, _ := url.Parse("https://triage.example.com")
	return &Server{
		Manifest: manifest.Build(base, "0.1.0", cat.Locales()),
		Catalog:  cat,
		Log:      slog.New(slog.DiscardHandler),
	}
}

func get(t *testing.T, h http.Handler, path string) *http.Response {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec.Result()
}

func TestManifest_IsServedAndValid(t *testing.T) {
	res := get(t, newTestServer(t).Handler(), "/manifest.json")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status %d", res.StatusCode)
	}
	var m map[string]any
	if err := json.NewDecoder(res.Body).Decode(&m); err != nil {
		t.Fatal(err)
	}
	spectest.Validate(t, "AppManifest", m)
}

func TestCatalog_IsServedForEveryManifestLocale(t *testing.T) {
	s := newTestServer(t)
	for _, locale := range s.Manifest.Locales {
		res := get(t, s.Handler(), "/locales/"+locale+".json")
		if res.StatusCode != http.StatusOK {
			t.Fatalf("%s: status %d", locale, res.StatusCode)
		}
		var msgs map[string]string
		if err := json.NewDecoder(res.Body).Decode(&msgs); err != nil {
			t.Fatalf("%s: %v", locale, err)
		}
		if msgs[s.Manifest.NameKey] == "" {
			t.Errorf("%s: no message for the app's name", locale)
		}
	}
}

func TestCatalog_UnknownLocaleIsNotFound(t *testing.T) {
	h := newTestServer(t).Handler()
	for _, path := range []string{"/locales/xx.json", "/locales/en", "/locales/..%2Fgo.mod"} {
		res := get(t, h, path)
		body, _ := io.ReadAll(res.Body)
		if res.StatusCode != http.StatusNotFound {
			t.Errorf("%s: status %d, body %q", path, res.StatusCode, body)
		}
	}
}
