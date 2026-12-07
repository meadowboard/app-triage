// Package config reads the app's settings from environment variables.
package config

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/meadowboard/app-triage/internal/triage"
	"golang.org/x/text/language"
)

// Config holds the app's settings.
type Config struct {
	// ListenAddr is where the HTTP server listens (TRIAGE_LISTEN_ADDR,
	// default ":8080").
	ListenAddr string
	// BaseURL is the public https URL the app is reached at
	// (TRIAGE_BASE_URL). The manifest's relative URLs resolve against it.
	BaseURL *url.URL

	// Installation holds the API URL and the credentials an admin got when
	// installing the app. It is nil until they are set: the app first has
	// to serve its manifest so it can be installed.
	Installation *Installation

	// Triage tunes the suggestions.
	Triage triage.Settings
	// Locale is the language the app writes proposal rationales in
	// (TRIAGE_LOCALE, default "en").
	Locale string

	// StateDir is a directory the app may write to (TRIAGE_STATE_DIR). The
	// catch-up feed keeps its position there, so after a restart it
	// triages the items created while the app was down. Optional.
	StateDir string
	// CatchUpInterval is how often the catch-up feed looks for events
	// (TRIAGE_CATCH_UP_INTERVAL, a Go duration from 5s to 1h, default 1m).
	CatchUpInterval time.Duration
}

// Installation is what installing the app returned, plus the API URL.
type Installation struct {
	// APIURL is the Meadowboard API including /v1 (MEADOWBOARD_URL).
	APIURL string
	// ClientID and ClientSecret are the app's OAuth client
	// (MEADOWBOARD_CLIENT_ID, MEADOWBOARD_CLIENT_SECRET).
	ClientID, ClientSecret string
	// SigningSecrets verify webhooks, UI renders and tool calls
	// (MEADOWBOARD_SIGNING_SECRET). During a rotation it holds the new and
	// the previous secret, separated by a space or comma.
	SigningSecrets []string
}

// FromEnv reads the settings with getenv, such as os.Getenv.
func FromEnv(getenv func(string) string) (*Config, error) {
	c := &Config{ListenAddr: getenv("TRIAGE_LISTEN_ADDR")}
	if c.ListenAddr == "" {
		c.ListenAddr = ":8080"
	}
	base, err := baseURL(getenv("TRIAGE_BASE_URL"))
	if err != nil {
		return nil, fmt.Errorf("config: TRIAGE_BASE_URL: %w", err)
	}
	c.BaseURL = base

	inst, err := installation(getenv)
	if err != nil {
		return nil, err
	}
	c.Installation = inst

	c.Locale = getenv("TRIAGE_LOCALE")
	if c.Locale == "" {
		c.Locale = "en"
	}
	if _, err := language.Parse(c.Locale); err != nil {
		return nil, fmt.Errorf("config: TRIAGE_LOCALE: %w", err)
	}

	c.StateDir = getenv("TRIAGE_STATE_DIR")
	if c.StateDir != "" {
		if fi, err := os.Stat(c.StateDir); err != nil || !fi.IsDir() {
			return nil, fmt.Errorf("config: TRIAGE_STATE_DIR: want an existing directory")
		}
	}
	c.CatchUpInterval = time.Minute
	if v := getenv("TRIAGE_CATCH_UP_INTERVAL"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < 5*time.Second || d > time.Hour {
			return nil, fmt.Errorf("config: TRIAGE_CATCH_UP_INTERVAL: want a duration from 5s to 1h, such as 1m")
		}
		c.CatchUpInterval = d
	}

	c.Triage = triage.DefaultSettings
	for _, f := range []struct {
		name string
		dst  *float32
	}{
		{"TRIAGE_DUPLICATE_MIN_SCORE", &c.Triage.DuplicateMinScore},
		{"TRIAGE_LABEL_MIN_SCORE", &c.Triage.LabelMinScore},
	} {
		if v := getenv(f.name); v != "" {
			n, err := strconv.ParseFloat(v, 32)
			if err != nil || n < 0 || n > 1 {
				return nil, fmt.Errorf("config: %s: want a number from 0 to 1", f.name)
			}
			*f.dst = float32(n)
		}
	}
	for _, f := range []struct {
		name     string
		dst      *int
		min, max int
	}{
		{"TRIAGE_LABEL_NEIGHBOURS", &c.Triage.LabelNeighbours, 1, 50},
		{"TRIAGE_LABEL_MIN_VOTES", &c.Triage.LabelMinVotes, 1, 50},
	} {
		if v := getenv(f.name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < f.min || n > f.max {
				return nil, fmt.Errorf("config: %s: want a whole number from %d to %d", f.name, f.min, f.max)
			}
			*f.dst = n
		}
	}
	return c, nil
}

func installation(getenv func(string) string) (*Installation, error) {
	inst := &Installation{
		APIURL:       getenv("MEADOWBOARD_URL"),
		ClientID:     getenv("MEADOWBOARD_CLIENT_ID"),
		ClientSecret: getenv("MEADOWBOARD_CLIENT_SECRET"),
		SigningSecrets: strings.FieldsFunc(getenv("MEADOWBOARD_SIGNING_SECRET"), func(r rune) bool {
			return r == ',' || r == ' '
		}),
	}
	set := 0
	for _, v := range []bool{inst.APIURL != "", inst.ClientID != "", inst.ClientSecret != "", len(inst.SigningSecrets) > 0} {
		if v {
			set++
		}
	}
	switch set {
	case 0:
		return nil, nil
	case 4:
	default:
		return nil, fmt.Errorf("config: set all of MEADOWBOARD_URL, MEADOWBOARD_CLIENT_ID, MEADOWBOARD_CLIENT_SECRET and MEADOWBOARD_SIGNING_SECRET, or none of them before the app is installed")
	}
	u, err := url.Parse(inst.APIURL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, fmt.Errorf("config: MEADOWBOARD_URL: want the API URL, such as https://example.meadowboard.com/v1")
	}
	return inst, nil
}

// baseURL parses the app's public URL. The manifest requires https, and a
// base URL with a query, fragment or user info can't be resolved against.
func baseURL(s string) (*url.URL, error) {
	if s == "" {
		return nil, fmt.Errorf("required")
	}
	u, err := url.Parse(s)
	if err != nil {
		return nil, err
	}
	switch {
	case u.Scheme != "https":
		return nil, fmt.Errorf("must be an https URL")
	case u.Host == "":
		return nil, fmt.Errorf("has no host")
	case u.User != nil, u.RawQuery != "", u.Fragment != "":
		return nil, fmt.Errorf("must not have user info, a query or a fragment")
	}
	u.Path = strings.TrimSuffix(u.Path, "/")
	u.RawPath = ""
	return u, nil
}
