// Package locales holds the app's ICU MessageFormat catalogues and looks
// messages up for a locale.
//
// Only en is maintained here. Translators add other languages through
// Weblate. The same catalogues are served at /locales/<locale>.json, where
// the Meadowboard server reads the app's name and description from them.
package locales

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	"golang.org/x/text/language"
)

//go:embed *.json
var files embed.FS

// Catalog holds every message in every available language.
type Catalog struct {
	messages map[language.Tag]map[string]string
	raw      map[string][]byte // catalogue file by locale name, as served
	tags     []language.Tag    // in matcher order
	matcher  language.Matcher
	fallback language.Tag
}

// Load reads the embedded catalogues. en is the fallback language and must
// exist.
func Load() (*Catalog, error) { return load(files) }

func load(fsys fs.FS) (*Catalog, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, err
	}
	c := &Catalog{
		messages: map[language.Tag]map[string]string{},
		raw:      map[string][]byte{},
		fallback: language.English,
	}
	tags := []language.Tag{language.English} // the matcher's first tag is its default
	for _, e := range entries {
		name := e.Name()
		if path.Ext(name) != ".json" {
			continue
		}
		locale := strings.TrimSuffix(name, ".json")
		tag, err := language.Parse(locale)
		if err != nil {
			return nil, fmt.Errorf("locales: %s: %w", name, err)
		}
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		msgs, err := decodeCatalog(data)
		if err != nil {
			return nil, fmt.Errorf("locales: %s: %w", name, err)
		}
		for key, msg := range msgs {
			if err := checkICU(msg); err != nil {
				return nil, fmt.Errorf("locales: %s: %s: %w", name, key, err)
			}
		}
		c.messages[tag] = msgs
		c.raw[locale] = data
		if tag != language.English {
			tags = append(tags, tag)
		}
	}
	if _, ok := c.messages[language.English]; !ok {
		return nil, fmt.Errorf("locales: en.json is missing")
	}
	c.tags = tags
	c.matcher = language.NewMatcher(tags)
	return c, nil
}

// Locales returns the names of the available catalogues, such as "en" and
// "cs", sorted.
func (c *Catalog) Locales() []string {
	out := make([]string, 0, len(c.raw))
	for locale := range c.raw {
		out = append(out, locale)
	}
	slices.Sort(out)
	return out
}

// File returns a catalogue as it is stored, for serving it.
func (c *Catalog) File(locale string) ([]byte, bool) {
	data, ok := c.raw[locale]
	return data, ok
}

// Keys returns every message key of the fallback language, sorted.
func (c *Catalog) Keys() []string {
	out := make([]string, 0, len(c.messages[c.fallback]))
	for key := range c.messages[c.fallback] {
		out = append(out, key)
	}
	slices.Sort(out)
	return out
}

// Has reports whether key exists in the fallback language.
func (c *Catalog) Has(key string) bool {
	_, ok := c.messages[c.fallback][key]
	return ok
}

// decodeCatalog parses a flat JSON object of messages. Unlike
// json.Unmarshal it rejects a key that appears twice, which would otherwise
// silently keep only the last message.
func decodeCatalog(data []byte) (map[string]string, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, fmt.Errorf("want a JSON object of messages")
	}
	msgs := map[string]string{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, _ := tok.(string)
		var msg string
		if err := dec.Decode(&msg); err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		if _, dup := msgs[key]; dup {
			return nil, fmt.Errorf("duplicate key %q", key)
		}
		msgs[key] = msg
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, fmt.Errorf("unexpected data after the object")
	}
	return msgs, nil
}
