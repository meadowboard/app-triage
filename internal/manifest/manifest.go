// Package manifest builds the app manifest that the Meadowboard server
// fetches at install time and once a day (specs/app-manifest.md).
package manifest

import "net/url"

// ID is the app's reverse-DNS id. It never changes: the server knows an
// installed app by it.
const ID = "com.meadowboard.triage"

// WebhookPath is where the server delivers events, relative to the base URL.
const WebhookPath = "/hooks/meadowboard"

// Manifest is the subset of AppManifest that this app declares.
type Manifest struct {
	ManifestVersion int       `json:"manifest_version"`
	ID              string    `json:"id"`
	NameKey         string    `json:"name_key"`
	DescriptionKey  string    `json:"description_key"`
	Publisher       Publisher `json:"publisher"`
	Version         string    `json:"version"`
	License         string    `json:"license"`
	BaseURL         string    `json:"base_url"`
	Locales         []string  `json:"locales"`
	Scopes          []string  `json:"scopes"`
	Events          []string  `json:"events,omitempty"`
	Webhook         *Webhook  `json:"webhook,omitempty"`
}

// Webhook is where the server delivers the events the app subscribes to.
type Webhook struct {
	URL string `json:"url"`
}

// Publisher says who publishes the app.
type Publisher struct {
	Name    string `json:"name"`
	URL     string `json:"url"`
	Contact string `json:"contact"`
}

// Build returns the manifest for an app served at base, in version, with
// catalogues for locales.
func Build(base *url.URL, version string, locales []string) Manifest {
	return Manifest{
		ManifestVersion: 1,
		ID:              ID,
		NameKey:         "app.name",
		DescriptionKey:  "app.description",
		Publisher: Publisher{
			Name:    "Meadowboard",
			URL:     "https://meadowboard.com",
			Contact: "hi@meadowboard.com",
		},
		Version: version,
		License: "Apache-2.0",
		BaseURL: base.String(),
		Locales: locales,
		// items:read to read new items and find similar ones, items:propose
		// to suggest changes, projects:read for the names of labels.
		Scopes:  []string{"items:read", "items:propose", "projects:read"},
		Events:  []string{"item.created"},
		Webhook: &Webhook{URL: abs(base, WebhookPath)},
	}
}

// abs returns the absolute URL of path under base. The manifest uses
// absolute URLs: a path starting with "/" would resolve against the host
// alone and lose a base URL's own path.
func abs(base *url.URL, path string) string {
	return base.String() + path
}
