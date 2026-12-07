package manifest

import (
	"net/url"
	"testing"

	"github.com/meadowboard/app-triage/internal/spectest"
)

func TestBuild_MatchesSpecs(t *testing.T) {
	base, _ := url.Parse("https://triage.example.com")
	m := Build(base, "0.1.0", []string{"en"})
	spectest.Validate(t, "AppManifest", m)
	if m.BaseURL != "https://triage.example.com" {
		t.Errorf("base_url = %q", m.BaseURL)
	}
}

func TestBuild_IsRejectedWithoutEnglish(t *testing.T) {
	// A guard that the contract test can fail: the specs require en.
	base, _ := url.Parse("https://triage.example.com")
	m := Build(base, "0.1.0", []string{"cs"})
	ft := &fakeT{TB: t}
	spectest.Validate(ft, "AppManifest", m)
	if !ft.failed {
		t.Error("a manifest without en passed validation")
	}
}

type fakeT struct {
	testing.TB
	failed bool
}

func (f *fakeT) Errorf(string, ...any) { f.failed = true }
func (f *fakeT) Helper()               {}

func TestBuild_URLsKeepTheBasePath(t *testing.T) {
	base, _ := url.Parse("https://example.com/triage")
	m := Build(base, "0.1.0", []string{"en"})
	if m.Webhook == nil || m.Webhook.URL != "https://example.com/triage/hooks/meadowboard" {
		t.Errorf("webhook = %+v", m.Webhook)
	}
}
