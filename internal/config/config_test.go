package config

import "testing"

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestFromEnv_Defaults(t *testing.T) {
	c, err := FromEnv(env(map[string]string{"TRIAGE_BASE_URL": "https://triage.example.com/app/"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.ListenAddr != ":8080" {
		t.Errorf("ListenAddr = %q, want :8080", c.ListenAddr)
	}
	if got := c.BaseURL.String(); got != "https://triage.example.com/app" {
		t.Errorf("BaseURL = %q, want the URL without its trailing slash", got)
	}
}

func TestFromEnv_RejectsBadBaseURL(t *testing.T) {
	for _, base := range []string{
		"",
		"http://triage.example.com",
		"https://",
		"https://user@triage.example.com",
		"https://triage.example.com/?x=1",
		"https://triage.example.com/#top",
		"://bad",
	} {
		if _, err := FromEnv(env(map[string]string{"TRIAGE_BASE_URL": base})); err == nil {
			t.Errorf("TRIAGE_BASE_URL=%q: no error", base)
		}
	}
}
