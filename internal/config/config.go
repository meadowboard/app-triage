// Package config reads the app's settings from environment variables.
package config

import (
	"fmt"
	"net/url"
	"strings"
)

// Config holds the app's settings.
type Config struct {
	// ListenAddr is where the HTTP server listens (TRIAGE_LISTEN_ADDR,
	// default ":8080").
	ListenAddr string
	// BaseURL is the public https URL the app is reached at
	// (TRIAGE_BASE_URL). The manifest's relative URLs resolve against it.
	BaseURL *url.URL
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
	return c, nil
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
