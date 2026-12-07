# Meadowboard Triage

A first-party [Meadowboard](https://meadowboard.com) app that triages new items. It looks for likely duplicates and suggests labels, then asks a person to review each change.

> **Pre-alpha.** Meadowboard's API is a draft and will change. Not for production.

Triage is an ordinary Meadowboard app. It uses only what every app can use: a manifest, OAuth client credentials, signed webhooks, the public API (through [`sdk-go`](https://github.com/meadowboard/sdk-go)), declarative UI and app tools for agents. Read it as an example of how to build one.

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

Then, as a workspace owner or admin, install the app from `https://triage.example.com/manifest.json`.

| Path | Serves |
|---|---|
| `GET /manifest.json` | The app manifest |
| `GET /locales/<locale>.json` | The app's message catalogues |
| `GET /healthz` | `204` while the app runs |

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
