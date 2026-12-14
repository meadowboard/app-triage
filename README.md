<p align="center">
  <a href="https://meadowboard.com">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/meadowboard/.github/main/profile/meadowboard-logo-dark.svg">
      <img src="https://raw.githubusercontent.com/meadowboard/.github/main/profile/meadowboard-logo-light.svg" alt="Meadowboard" width="300">
    </picture>
  </a>
</p>

<p align="center">
  <strong>Triage for Meadowboard.</strong> Spots likely duplicates and suggests labels for new items,<br>
  then asks a person before anything changes.
</p>

<p align="center">
  <a href="#readme"><img src="https://img.shields.io/badge/status-pre--release-c2410c" alt="Status: pre-release"></a>
  <a href="https://github.com/meadowboard/app-triage/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/meadowboard/app-triage/ci.yml?branch=main&label=CI" alt="CI"></a>
  <a href="https://github.com/meadowboard/app-triage/pkgs/container/app-triage"><img src="https://img.shields.io/badge/image-ghcr.io%2Fmeadowboard%2Fapp-triage-2496ed" alt="Container image"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-Apache--2.0-blue" alt="License: Apache-2.0"></a>
  <a href="https://hosted.weblate.org/engage/meadowboard/"><img src="https://hosted.weblate.org/widget/meadowboard/app-triage/svg-badge.svg" alt="Translation status"></a>
</p>

<p align="center">
  <a href="https://meadowboard.com">Website</a> ·
  <a href="#quick-start">Quick start</a> ·
  <a href="docs/running.md">Settings</a> ·
  <a href="#contributing">Contributing</a> ·
  <a href="#translations">Translate</a> ·
  <a href="SECURITY.md">Security</a>
</p>

> [!WARNING]
> **Meadowboard isn't stable yet.** There is no supported release, and the API, the data model and everything built on them can still change in breaking ways from one commit to the next. Please don't trust it with work you can't afford to lose. Trying it out and telling us what breaks is very welcome.

## What's in here

Meadowboard is an open-source project tracker built for teams where coding agents do much of the work. Agents and apps go through one public API and an MCP server, and people supervise in a local-first web client. Triage is a small app that helps people keep up with what comes in.

When an item is created, Triage asks the server for the most similar items in the same project, using the workspace's own embedding model, and then:

- **Duplicates.** If one is close enough, it proposes linking the two as duplicates.
- **Labels.** If enough of the closest items share a label, it proposes that label for the new one.
- **People decide.** Every suggestion is a proposal with a rationale. A person approves or rejects it in the review queue, and Triage never proposes the same thing twice.
- **A panel on every item** lists the most similar items, and an agent can ask the same question through the `triage__triage_item` MCP tool.
- **Nothing it can't vouch for.** Confidential and embargoed items are ignored entirely, and the agent tool answers only about items the agent's person could see.

Triage is also meant to be read: it uses only what any third-party app can use (a manifest, OAuth client credentials, signed webhooks, the public API through the [Go SDK](https://github.com/meadowboard/sdk-go), declarative UI and app tools), so it doubles as an example of how to build one. [docs/how-it-works.md](docs/how-it-works.md) has the thresholds, catch-up after missed webhooks and the permission rules.

## Quick start

You need a Meadowboard workspace with an embedding provider configured, and a public `https` address for the app.

```sh
docker run -p 8080:8080 -v triage-state:/var/lib/meadowboard-triage \
  -e TRIAGE_BASE_URL=https://triage.example.com ghcr.io/meadowboard/app-triage:main
```

1. With only the base URL set, the app serves its manifest at `<base URL>/manifest.json`.
2. An owner or admin installs it from there in Meadowboard and grants its scopes. Meadowboard shows the app's credentials once.
3. Restart the app with `MEADOWBOARD_URL`, `MEADOWBOARD_CLIENT_ID`, `MEADOWBOARD_CLIENT_SECRET` and `MEADOWBOARD_SIGNING_SECRET` from the installation.

[docs/running.md](docs/running.md) lists every setting, what each scope is for, and the endpoints the app serves.

## Development

You need Go 1.27 or newer, and Docker for the end-to-end tests.

```sh
make specs   # fetch the specs pinned in SPECS_VERSION into .specs/
make test    # unit and contract tests
make e2e     # end-to-end tests against a real Meadowboard server
make lint    # golangci-lint
```

The contract tests validate the manifest, UI trees and tool results against the schemas in the pinned specs. The end-to-end tests build the server pinned in `e2e/SERVER_VERSION`, install the app from its manifest and check what it does through the public API, including that confidential items never show up.

## Contributing

You don't need anyone's permission to start. Some good ways in:

- **Report something.** A bad suggestion, a bug, a step missing from this README: [open an issue](https://github.com/meadowboard/app-triage/issues/new). Security problems go through [SECURITY.md](SECURITY.md) instead, never a public issue.
- **Fix something.** Small pull requests get reviewed fastest. For anything bigger, open an issue first so we can agree on the approach. Triage may only use what the [specs](https://github.com/meadowboard/server/tree/main/specs) give every app, so a missing capability starts there.
- **Translate.** See below.

Before your first pull request, read [CONTRIBUTING.md](CONTRIBUTING.md). Two things matter from the start: every commit is signed off under the [DCO](https://developercertificate.org/) (`git commit -s`) and [signed](CONTRIBUTING.md#signed-commits) with a GPG or SSH key so GitHub shows it as Verified, and [AGENTS.md](AGENTS.md) holds the architecture rules, which apply to people and coding agents alike. Everyone taking part follows the [code of conduct](https://github.com/meadowboard/.github/blob/main/CODE_OF_CONDUCT.md).

## Translations

[![Translation status](https://hosted.weblate.org/widget/meadowboard/app-triage/svg-badge.svg)](https://hosted.weblate.org/projects/meadowboard/app-triage/)

Meadowboard is translated on [Hosted Weblate](https://hosted.weblate.org/engage/meadowboard/). English (`locales/en.json`) is the source language. Czech and German are translated in Weblate only, and Weblate sends the changes back as pull requests. To help, sign up on Weblate and pick a language. Please don't edit the translated catalogues here by hand: Weblate would overwrite the change.

## License

[Apache License 2.0](LICENSE). Every feature is open source; nothing is held back for a paid edition.

---

<sub>Meadowboard lives in several repositories: <a href="https://github.com/meadowboard/server">server</a> · <a href="https://github.com/meadowboard/web">web</a> · <a href="https://github.com/meadowboard/sdk-go">sdk-go</a> · <a href="https://github.com/meadowboard/sdk-js">sdk-js</a> · <a href="https://github.com/meadowboard/app-github">app-github</a> · <a href="https://github.com/meadowboard/app-forgejo">app-forgejo</a> · <b>app-triage</b></sub>
