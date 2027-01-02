// Package manifest builds the app manifest that the Meadowboard server
// fetches at install time and once a day (specs/app-manifest.md).
package manifest

import "net/url"

// ID is the app's reverse-DNS id. It never changes: the server knows an
// installed app by it.
const ID = "com.meadowboard.triage"

// WebhookPath is where the server delivers events, relative to the base URL.
const WebhookPath = "/hooks/meadowboard"

// Paths of the declarative UI endpoints, relative to the base URL.
const (
	PanelPath        = "/ui/panel"
	RequestPanelPath = "/ui/request-panel"
	SettingsPath     = "/ui/settings"
)

// TriageItemToolPath is the endpoint of the triage_item tool.
const TriageItemToolPath = "/mcp/triage_item"

// ToolPrefix prefixes the app's tool names for agents: triage__triage_item.
const ToolPrefix = "triage"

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
	UI              *UI       `json:"ui,omitempty"`
	MCPToolPrefix   string    `json:"mcp_tool_prefix,omitempty"`
	MCPTools        []Tool    `json:"mcp_tools,omitempty"`
}

// Tool is an MCP tool the app offers agents through the core MCP server.
type Tool struct {
	Name           string         `json:"name"`
	DescriptionKey string         `json:"description_key"`
	InputSchema    map[string]any `json:"input_schema"`
	Endpoint       string         `json:"endpoint"`
	// ActForCaller gives the app a token with the caller's access with
	// every call.
	ActForCaller bool `json:"act_for_caller"`
}

// UI declares the app's UI slots.
type UI struct {
	ItemSidePanel    *Slot `json:"item_side_panel,omitempty"`
	RequestSidePanel *Slot `json:"request_side_panel,omitempty"`
	SettingsPage     *Slot `json:"settings_page,omitempty"`
}

// Slot is a declarative UI slot: the server posts to Endpoint and renders
// the tree it answers with.
type Slot struct {
	Mode     string `json:"mode"`
	Endpoint string `json:"endpoint"`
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
		// to suggest changes, items:write to mark a duplicate when a person
		// asks for it in the panel, projects:read for the names of labels,
		// requests:read to compare requests in the inbox with items, and
		// requests:write to link one when a person asks for it there.
		Scopes:  []string{"items:read", "items:propose", "items:write", "projects:read", "requests:read", "requests:write"},
		Events:  []string{"item.created"},
		Webhook: &Webhook{URL: abs(base, WebhookPath)},
		UI: &UI{
			ItemSidePanel:    &Slot{Mode: "declarative", Endpoint: abs(base, PanelPath)},
			RequestSidePanel: &Slot{Mode: "declarative", Endpoint: abs(base, RequestPanelPath)},
			SettingsPage:     &Slot{Mode: "declarative", Endpoint: abs(base, SettingsPath)},
		},
		MCPToolPrefix: ToolPrefix,
		MCPTools: []Tool{{
			Name:           "triage_item",
			DescriptionKey: "tools.triage_item.description",
			InputSchema: map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []string{"item_id"},
				"properties": map[string]any{
					"item_id": map[string]any{"type": "string", "format": "uuid", "description": "The item to triage."},
					"propose": map[string]any{"type": "boolean", "default": false,
						"description": "Also propose the likely duplicate link and the suggested labels for a person to review."},
				},
			},
			Endpoint:     abs(base, TriageItemToolPath),
			ActForCaller: true,
		}},
	}
}

// abs returns the absolute URL of path under base. The manifest uses
// absolute URLs: a path starting with "/" would resolve against the host
// alone and lose a base URL's own path.
func abs(base *url.URL, path string) string {
	return base.String() + path
}
