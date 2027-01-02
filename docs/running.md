# Running Triage

Triage is one Go binary that serves HTTP. The Meadowboard server must reach it over `https`, so run it behind a TLS-terminating proxy.

```sh
go build -o meadowboard-triage ./cmd/meadowboard-triage
TRIAGE_BASE_URL=https://triage.example.com ./meadowboard-triage
```

## Settings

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

## As a container

Every commit on `main` is published as `ghcr.io/meadowboard/app-triage:main` (and `:sha-<commit>` to pin one build). To build the image yourself:

The `Dockerfile` builds a small image that runs the app as an unprivileged user on port 8080. It sets `TRIAGE_STATE_DIR` to `/var/lib/meadowboard-triage`; mount a volume there so the event feed keeps its position across container restarts.

```sh
docker build --build-arg VERSION=1.0.0 -t meadowboard-triage .
docker run -p 8080:8080 -v triage-state:/var/lib/meadowboard-triage \
  -e TRIAGE_BASE_URL=https://triage.example.com meadowboard-triage
```

If the app and Meadowboard run on the same private network, list the app's host name in the server's `MB_TRUSTED_APP_HOSTS`.

## Install

1. Start the app with only `TRIAGE_BASE_URL`, so it serves its manifest.
2. As a workspace owner or admin, install the app from `https://triage.example.com/manifest.json` and grant its scopes: `items:read` (read new items and find similar ones), `items:propose` (suggest changes), `items:write` (mark a duplicate when a person asks for it in the panel), `projects:read` (label names), `requests:read` (compare requests in the inbox with items) and `requests:write` (link a request to an item when a person asks for it in the request panel). Without `items:write`, everything but the panel's "Mark as duplicate" button works. Without `requests:read`, the request panel isn't shown, and without `requests:write` its "Link" buttons don't work.
3. Restart the app with `MEADOWBOARD_URL`, `MEADOWBOARD_CLIENT_ID`, `MEADOWBOARD_CLIENT_SECRET` and `MEADOWBOARD_SIGNING_SECRET` from the installation.

The app keeps no data of its own beyond the event feed's position in `TRIAGE_STATE_DIR`. It remembers delivery ids and triaged items in memory to drop retries; after a restart a retried delivery is triaged again, which proposes nothing new.

## Endpoints

| Path | Serves |
|---|---|
| `GET /manifest.json` | The app manifest |
| `GET /locales/<locale>.json` | The app's message catalogues |
| `POST /hooks/meadowboard` | Signed event deliveries (`item.created`) |
| `POST /ui/panel` | The item side panel (signed declarative UI calls) |
| `POST /ui/request-panel` | The request side panel in the inbox (signed declarative UI calls) |
| `POST /ui/settings` | The settings page (signed declarative UI calls) |
| `POST /mcp/triage_item` | The `triage_item` tool (signed tool calls) |
| `GET /healthz` | `204` while the app runs |

When `TRIAGE_BASE_URL` has a path, such as `https://example.com/triage`, every path above is served under it.

