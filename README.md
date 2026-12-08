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

Agents get one tool through Meadowboard's MCP server, `triage__triage_item`. Given an `item_id`, it returns the item's most similar items, the likely duplicate, the suggested labels and the state of Triage's proposals for them, as structured content. With `propose: true` it also makes the proposals. It answers only about items the person the agent acts for can see. Because the app can check only workspace roles and project visibility, not project or team membership, it answers guests only about public projects and members only about workspace and public projects; owners and admins can ask about any project.

Similarity search needs an embedding provider configured for the workspace. Without one, Triage skips new items and logs why.

### Missed webhooks

The server retries a webhook delivery for a while and then gives up, so an app that was down or unreachable for longer would never hear of the items created meanwhile. Triage also reads the server's event feed (`GET /v1/sync/events`) every `TRIAGE_CATCH_UP_INTERVAL` and triages every new item that no webhook reported. Each item is triaged once, whichever reports it first.

With `TRIAGE_STATE_DIR` set, the feed keeps its position in a file there, so after a restart it triages the items created while the app was down, as far back as the server keeps events (30 days by default). Without it, the feed starts at the newest event on every start and only covers deliveries missed while the app runs. The feed needs no extra scope: it reads only events the app may see.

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
| `TRIAGE_STATE_DIR` | A writable directory, such as a mounted volume, where the event feed keeps its position across restarts (see Missed webhooks). Optional, recommended. |
| `TRIAGE_CATCH_UP_INTERVAL` | How often the event feed looks for items that no webhook reported, from `5s` to `1h`. Default `1m`. |
| `TRIAGE_DUPLICATE_MIN_SCORE` | Similarity (0 to 1) at which the closest item is proposed as a duplicate. Default `0.9`. |
| `TRIAGE_LABEL_MIN_SCORE` | Similarity (0 to 1) at which an item's labels count. Default `0.8`. |
| `TRIAGE_LABEL_NEIGHBOURS` | How many of the closest items are considered for labels. Default `10`. |
| `TRIAGE_LABEL_MIN_VOTES` | How many of them must carry a label for it to be suggested. Default `3`. |

### As a container

The `Dockerfile` builds a small image that runs the app as an unprivileged user on port 8080. It sets `TRIAGE_STATE_DIR` to `/var/lib/meadowboard-triage`; mount a volume there so the event feed keeps its position across container restarts.

```sh
docker build --build-arg VERSION=1.0.0 -t meadowboard-triage .
docker run -p 8080:8080 -v triage-state:/var/lib/meadowboard-triage \
  -e TRIAGE_BASE_URL=https://triage.example.com meadowboard-triage
```

If the app and Meadowboard run on the same private network, list the app's host name in the server's `MB_TRUSTED_APP_HOSTS`.

### Install

1. Start the app with only `TRIAGE_BASE_URL`, so it serves its manifest.
2. As a workspace owner or admin, install the app from `https://triage.example.com/manifest.json` and grant its scopes: `items:read` (read new items and find similar ones), `items:propose` (suggest changes), `items:write` (mark a duplicate when a person asks for it in the panel), `projects:read` (label names and project visibility) and `members:read` (workspace roles, to check what an agent's person may see). Without `items:write`, everything but the panel's "Mark as duplicate" button works.
3. Restart the app with `MEADOWBOARD_URL`, `MEADOWBOARD_CLIENT_ID`, `MEADOWBOARD_CLIENT_SECRET` and `MEADOWBOARD_SIGNING_SECRET` from the installation.

The app keeps no data of its own beyond the event feed's position in `TRIAGE_STATE_DIR`. It remembers delivery ids and triaged items in memory to drop retries; after a restart a retried delivery is triaged again, which proposes nothing new.

| Path | Serves |
|---|---|
| `GET /manifest.json` | The app manifest |
| `GET /locales/<locale>.json` | The app's message catalogues |
| `POST /hooks/meadowboard` | Signed event deliveries (`item.created`) |
| `POST /ui/panel` | The item side panel (signed declarative UI calls) |
| `POST /ui/settings` | The settings page (signed declarative UI calls) |
| `POST /mcp/triage_item` | The `triage_item` tool (signed tool calls) |
| `GET /healthz` | `204` while the app runs |

When `TRIAGE_BASE_URL` has a path, such as `https://example.com/triage`, every path above is served under it.

## Develop

Requires Go 1.27.

```sh
make specs   # fetch the specs pinned in SPECS_VERSION into .specs/
make test    # unit and contract tests
make e2e     # end-to-end tests against a real server (needs Docker)
make lint    # golangci-lint
```

The contract tests validate the manifest, UI trees and tool results against the schemas in the pinned specs. `SPECS_VERSION` names the `meadowboard/server` release or commit they come from.

The end-to-end tests in `e2e/` build the server at the commit pinned in `e2e/SERVER_VERSION`, start it with PostgreSQL and a test mail server, sign in as the workspace owner, and install the app from its manifest. They then check what the app does through the public API: proposals for new items delivered by webhook, the side panel and settings page, the `triage_item` tool, and that confidential items never show up.

Messages live in `locales/` as ICU MessageFormat. Add new keys to `en.json` only; translations come from Weblate (see below).

## Translations

[![Translation status](https://hosted.weblate.org/widget/meadowboard/app-triage/svg-badge.svg)](https://hosted.weblate.org/projects/meadowboard/app-triage/)

Translations are managed on [Hosted Weblate](https://hosted.weblate.org/engage/meadowboard/). English (`locales/en.json`) is the source language. Czech and German are translated in Weblate only, and Weblate sends the changes back as pull requests. To help translate, sign up on Weblate and pick a language. Please don't edit the translated catalogues here by hand.

## License

Apache License 2.0. See `LICENSE` and `NOTICE`.
