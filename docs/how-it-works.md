# How Triage works

When an item is created, the server sends the app a signed webhook. Triage asks the server for the most similar items in the same project (semantic search with the workspace's own embedding model) and then:

- **Duplicates.** If the closest item scores at least `TRIAGE_DUPLICATE_MIN_SCORE`, it proposes a "duplicates" link between them.
- **Labels.** Among the closest items that score at least `TRIAGE_LABEL_MIN_SCORE` (up to `TRIAGE_LABEL_NEIGHBOURS` of them), a label that at least `TRIAGE_LABEL_MIN_VOTES` of them carry, and more than half, is proposed for the new item.

Every suggestion is a proposal: a person approves or rejects it in the review queue, and its rationale says why it was made. Triage never proposes the same change twice, including one a person rejected, and never proposes what the item already has. It ignores confidential and embargoed items entirely, because who may see them depends on access it can't check.

On every item, the **Triage panel** lists the most similar items of the project with their similarity and the status of what Triage proposed. A person can mark one of them as a duplicate right there, and "Check again" triages the item again. The app's **settings page** shows the settings it runs with.

Agents get one tool through Meadowboard's MCP server, `triage__triage_item`. Given an `item_id`, it returns the item's most similar items, the likely duplicate, the suggested labels and the state of Triage's proposals for them, as structured content. With `propose: true` it also makes the proposals. The app answers with the access of whoever calls the tool (`act_for_caller` in the manifest), so the tool works in every project the caller can see, private ones included, and in no other. A proposal made this way is recorded as made by Triage on behalf of the person the agent acts for. Confidential and embargoed items are left out even for callers who can see them, because a proposal would quote them.

Similarity search needs an embedding provider configured for the workspace. Without one, Triage skips new items and logs why.

## Missed webhooks

The server retries a webhook delivery for a while and then gives up, so an app that was down or unreachable for longer would never hear of the items created meanwhile. Triage also reads the server's event feed (`GET /v1/sync/events`) every `TRIAGE_CATCH_UP_INTERVAL` and triages every new item that no webhook reported. Each item is triaged once, whichever reports it first.

With `TRIAGE_STATE_DIR` set, the feed keeps its position in a file there, so after a restart it triages the items created while the app was down, as far back as the server keeps events (30 days by default). Without it, the feed starts at the newest event on every start and only covers deliveries missed while the app runs. The feed needs no extra scope: it reads only events the app may see.

