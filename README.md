# Meadowboard Triage

A first-party [Meadowboard](https://meadowboard.com) app that triages new items. It looks for likely duplicates and suggests labels, then asks a person to review each change.

> **Pre-alpha.** Meadowboard's API is a draft and will change. Not for production.

Triage is an ordinary Meadowboard app. It uses only what every app can use: a manifest, OAuth client credentials, signed webhooks, the public API (through [`sdk-go`](https://github.com/meadowboard/sdk-go)), declarative UI and app tools for agents. Read it as an example of how to build one.

## What it does

When an item is created, the server sends the app a signed webhook. Triage asks the server for the most similar items in the same project (semantic search with the workspace's own embedding model) and then:

- **Duplicates.** If the closest item scores at least `TRIAGE_DUPLICATE_MIN_SCORE`, it proposes a "duplicates" link between them.
- **Labels.** Among the closest items that score at least `TRIAGE_LABEL_MIN_SCORE` (up to `TRIAGE_LABEL_NEIGHBOURS` of them), a label that at least `TRIAGE_LABEL_MIN_VOTES` of them carry, and more than half, is proposed for the new item.

Every suggestion is a proposal: a person approves or rejects it in the review queue, and its rationale says why it was made. Triage never proposes the same change twice, including one a person rejected, and never proposes what the item already has. It ignores confidential and embargoed items entirely, because who may see them depends on access it can't check.

On every item, the **Triage panel** lists the most similar items of the project with their similarity and the status of what Triage proposed. A person can mark one of them as a duplicate right there, and "Check again" triages the item again. The app's **settings page** shows the settings it runs with.

Similarity search needs an embedding provider configured for the workspace. Without one, Triage skips new items and logs why.

## Run it

Triage is one Go binary that serves HTTP. The Meadowboard server must reach it over `https`, so run it behind a TLS-terminating proxy.

```sh
go build -o meadowboard-triage ./cmd/meadowboard-triage
TRIAGE_BASE_URL=https://triage.example.com ./meadowboard-triage
```

| Variable | Meaning |
|---|---|
| `TRIAGE_BASE_URL` | Required. The public `https` URL the app is served at. The manifest's URLs resolve against it. |
| `TRIAGE_LISTEN_ADDR` | Where the HTTP server listens. Default `:8080`. |
| `MEADOWBOARD_URL` | The Meadowboard API URL, including `/v1`. |
| `MEADOWBOARD_CLIENT_ID`, `MEADOWBOARD_CLIENT_SECRET` | The app's OAuth client, returned once when the app is installed. |
| `MEADOWBOARD_SIGNING_SECRET` | The app's signing secret (`whsec_…`), returned once when the app is installed. During a rotation, give the new and the previous secret, separated by a space. |
| `TRIAGE_LOCALE` | The language of proposal rationales. Default `en`. |
| `TRIAGE_DUPLICATE_MIN_SCORE` | Similarity (0 to 1) at which the closest item is proposed as a duplicate. Default `0.9`. |
| `TRIAGE_LABEL_MIN_SCORE` | Similarity (0 to 1) at which an item's labels count. Default `0.8`. |
| `TRIAGE_LABEL_NEIGHBOURS` | How many of the closest items are considered for labels. Default `10`. |
| `TRIAGE_LABEL_MIN_VOTES` | How many of them must carry a label for it to be suggested. Default `3`. |

### Install

1. Start the app with only `TRIAGE_BASE_URL`, so it serves its manifest.
2. As a workspace owner or admin, install the app from `https://triage.example.com/manifest.json` and grant its scopes: `items:read` (read new items and find similar ones), `items:propose` (suggest changes), `items:write` (mark a duplicate when a person asks for it in the panel) and `projects:read` (label names). Without `items:write`, everything but the panel's "Mark as duplicate" button works.
3. Restart the app with `MEADOWBOARD_URL`, `MEADOWBOARD_CLIENT_ID`, `MEADOWBOARD_CLIENT_SECRET` and `MEADOWBOARD_SIGNING_SECRET` from the installation.

The app keeps no data of its own. It remembers delivery ids in memory to drop retries; after a restart a retried delivery is triaged again, which proposes nothing new.

| Path | Serves |
|---|---|
| `GET /manifest.json` | The app manifest |
| `GET /locales/<locale>.json` | The app's message catalogues |
| `POST /hooks/meadowboard` | Signed event deliveries (`item.created`) |
| `POST /ui/panel` | The item side panel (signed declarative UI calls) |
| `POST /ui/settings` | The settings page (signed declarative UI calls) |
| `GET /healthz` | `204` while the app runs |

When `TRIAGE_BASE_URL` has a path, such as `https://example.com/triage`, every path above is served under it.

## Develop

Requires Go 1.27.

```sh
make specs   # fetch the specs pinned in SPECS_VERSION into .specs/
make test    # unit and contract tests
make lint    # golangci-lint
```

The contract tests validate the manifest, UI trees and tool results against the schemas in the pinned specs. `SPECS_VERSION` names the `meadowboard/server` release or commit they come from.

Messages live in `locales/` as ICU MessageFormat. Add new keys to `en.json` only; translations come from Weblate.

## License

Apache License 2.0. See `LICENSE` and `NOTICE`.
