// Package manifest builds the app manifest that the Meadowboard server
// fetches at install time and once a day (specs/app-manifest.md).
package manifest

import "net/url"

// ID is the app's reverse-DNS id. It never changes: the server knows an
// installed app by it.
const ID = "com.meadowboard.triage"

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
		Scopes:  []string{},
	}
}
