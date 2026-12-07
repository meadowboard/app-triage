package locales

import (
	"testing"
	"testing/fstest"
)

func TestLoad_Embedded(t *testing.T) {
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !c.Has("app.name") {
		t.Error("en has no app.name")
	}
	if got := c.Locales(); !contains(got, "en") {
		t.Errorf("Locales() = %v, want en among them", got)
	}
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func TestLoad_RejectsBrokenCatalogues(t *testing.T) {
	for name, files := range map[string]fstest.MapFS{
		"no en":        {"cs.json": {Data: []byte(`{"a":"b"}`)}},
		"duplicate":    {"en.json": {Data: []byte(`{"a":"b","a":"c"}`)}},
		"not a string": {"en.json": {Data: []byte(`{"a":1}`)}},
		"bad ICU":      {"en.json": {Data: []byte(`{"a":"{n, plural, one {x}}"}`)}},
		"unbalanced":   {"en.json": {Data: []byte(`{"a":"x}"}`)}},
	} {
		if _, err := load(files); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestFormat(t *testing.T) {
	c, err := load(fstest.MapFS{
		"en.json": {Data: []byte(`{"n":"{count, plural, =0 {none} one {# item} other {# items}} in {project}"}`)},
		"cs.json": {Data: []byte(`{"n":"{count, plural, one {# položka} few {# položky} other {# položek}}"}`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		locale string
		count  int
		want   string
	}{
		{"en", 0, "none in Web"},
		{"en", 1, "1 item in Web"},
		{"en", 5, "5 items in Web"},
		{"cs", 3, "3 položky"},
		{"cs-CZ", 5, "5 položek"},
		{"xx", 1, "1 item in Web"},
	} {
		if got := c.Format(tc.locale, "n", map[string]any{"count": tc.count, "project": "Web"}); got != tc.want {
			t.Errorf("%s %d: %q, want %q", tc.locale, tc.count, got, tc.want)
		}
	}
	if got := c.Format("en", "missing", nil); got != "missing" {
		t.Errorf("missing key: %q", got)
	}
	if got := c.Locale("de, cs;q=0.5"); got != "cs" {
		t.Errorf("Locale = %q, want cs", got)
	}
}
