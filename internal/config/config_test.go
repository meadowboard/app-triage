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

func TestFromEnv_Installation(t *testing.T) {
	full := map[string]string{ //nolint:gosec // made-up values for a test
		"TRIAGE_BASE_URL":            "https://triage.example.com",
		"MEADOWBOARD_URL":            "https://example.meadowboard.com/v1",
		"MEADOWBOARD_CLIENT_ID":      "0193c9e2-0000-7000-8000-000000000001",
		"MEADOWBOARD_CLIENT_SECRET":  "mbcs_x",
		"MEADOWBOARD_SIGNING_SECRET": "whsec_bmV3, whsec_b2xk",
	}
	c, err := FromEnv(env(full))
	if err != nil {
		t.Fatal(err)
	}
	if c.Installation == nil || len(c.Installation.SigningSecrets) != 2 || c.Installation.SigningSecrets[1] != "whsec_b2xk" {
		t.Errorf("installation = %+v", c.Installation)
	}

	c, err = FromEnv(env(map[string]string{"TRIAGE_BASE_URL": "https://triage.example.com"}))
	if err != nil || c.Installation != nil {
		t.Errorf("without credentials: %+v, %v; want no installation and no error", c, err)
	}

	partial := map[string]string{}
	for k, v := range full {
		partial[k] = v
	}
	delete(partial, "MEADOWBOARD_CLIENT_SECRET")
	if _, err := FromEnv(env(partial)); err == nil {
		t.Error("partial credentials: no error")
	}

	full["MEADOWBOARD_URL"] = "example.meadowboard.com"
	if _, err := FromEnv(env(full)); err == nil {
		t.Error("API URL without a scheme: no error")
	}
}

func TestFromEnv_TriageSettings(t *testing.T) {
	c, err := FromEnv(env(map[string]string{
		"TRIAGE_BASE_URL":            "https://triage.example.com",
		"TRIAGE_DUPLICATE_MIN_SCORE": "0.93",
		"TRIAGE_LABEL_NEIGHBOURS":    "7",
		"TRIAGE_LOCALE":              "cs",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Triage.DuplicateMinScore != 0.93 || c.Triage.LabelNeighbours != 7 || c.Triage.LabelMinScore != 0.8 || c.Locale != "cs" {
		t.Errorf("settings = %+v, locale %q", c.Triage, c.Locale)
	}
	for k, v := range map[string]string{
		"TRIAGE_DUPLICATE_MIN_SCORE": "1.5",
		"TRIAGE_LABEL_MIN_SCORE":     "high",
		"TRIAGE_LABEL_NEIGHBOURS":    "0",
		"TRIAGE_LABEL_MIN_VOTES":     "51",
		"TRIAGE_LOCALE":              "not a locale!",
	} {
		if _, err := FromEnv(env(map[string]string{"TRIAGE_BASE_URL": "https://triage.example.com", k: v})); err == nil {
			t.Errorf("%s=%s: no error", k, v)
		}
	}
}

func TestFromEnv_CatchUp(t *testing.T) {
	dir := t.TempDir()
	c, err := FromEnv(env(map[string]string{"TRIAGE_BASE_URL": "https://triage.example.com"}))
	if err != nil || c.StateDir != "" || c.CatchUpInterval.String() != "1m0s" {
		t.Fatalf("defaults: %+v, %v", c, err)
	}
	c, err = FromEnv(env(map[string]string{"TRIAGE_BASE_URL": "https://triage.example.com",
		"TRIAGE_STATE_DIR": dir, "TRIAGE_CATCH_UP_INTERVAL": "30s"}))
	if err != nil || c.StateDir != dir || c.CatchUpInterval.String() != "30s" {
		t.Fatalf("set: %+v, %v", c, err)
	}
	for k, v := range map[string]string{
		"TRIAGE_STATE_DIR":         dir + "/missing",
		"TRIAGE_CATCH_UP_INTERVAL": "1s",
	} {
		if _, err := FromEnv(env(map[string]string{"TRIAGE_BASE_URL": "https://triage.example.com", k: v})); err == nil {
			t.Errorf("%s=%q: no error", k, v)
		}
	}
	for _, v := range []string{"2h", "soon"} {
		if _, err := FromEnv(env(map[string]string{"TRIAGE_BASE_URL": "https://triage.example.com", "TRIAGE_CATCH_UP_INTERVAL": v})); err == nil {
			t.Errorf("TRIAGE_CATCH_UP_INTERVAL=%q: no error", v)
		}
	}
}
