# Curation

## Overview

Curation moves each captured session to a decision: curated, with an
entry, or dismissed, with a reason. The state lives in one explicit
machine, single-sourced in the session directory
([The journal store](../architecture/journal-store.md)).

## Behavior

### State Machine

```
                    capture
   (live session) ─────────► captured ──► curated
                                 │            ▲ (re-curate after
                                 ▼            │  transcript growth)
                             dismissed ───────┘
                              (undismiss ► captured)
```

- `captured` — in the journal, awaiting a decision. The default state.
- `curated` — an entry exists. It records the transcript fingerprint at
  curation time. **Stale** is derived by comparing it with the current
  capture's fingerprint (see below). A stale session is still `curated`:
  wake offers re-curation, it does not revoke the entry.
- `dismissed` — deliberately excluded, with a reason. Reversible:
  undismissing returns the session to `captured`.

### No-op sessions are dismissed at capture

Capture computes the deterministic `substantive` flag: the harness's
assistant replied at least once. When a session is not substantive and
`capture.auto_dismiss_noop` is on (the default), capture writes the
dismissal itself, with the reason `auto:no-op`. Wake never re-derives
this.

- Capture auto-dismisses only a session with no curation state yet. A
  user's dismissal or entry is never touched.
- The check runs only when capture copies a transcript: a new session or a
  changed one. So a no-op session that the user undismissed stays
  `captured` until its transcript changes. Turning `auto_dismiss_noop` on
  does not dismiss sessions that are already captured.
- When a session with capture's own `auto:no-op` dismissal grows
  substantive, a later capture retracts that dismissal: the session goes
  back to `captured`. The reason is reserved to capture, so a user's
  dismissal never matches.

*Alternative:* keep auto-dismissal in wake. Rejected: the classification
is deterministic and known at capture, and deferring it spreads state
logic across two layers.

### Staleness is a comparison, never a flag

`stale` = `curated && transcript != transcript_at_curation`, compared on
`lines` and `sha256`. Recapture updates `session.json`'s fingerprint.
Nothing ever writes "stale: true" anywhere, so nothing can forget to
clear it. A curated session with no recorded fingerprint is not stale.

What the fingerprint covers is per `transcript.format`, not always the
raw artifact bytes. A source whose native artifact mixes conversation
content with volatile bookkeeping in one document may define a
deterministic content projection instead. Then `transcript.sha256`
hashes the projection's canonical bytes, and `transcript.lines` carries
the projection's own unit count. So `stale` means "the conversation
changed", and an archive flip or a rename cannot stale a curation.

- The artifact itself is still stored verbatim. The projection is
  derivation, never a replacement.
- The source pins which fields the projection includes or drops, in its
  format documentation.
- A recorded fingerprint stays reproducible offline from the stored
  artifact.

Two formats use a projection today: `amp-export` and `devin-export-v1`.
For `devin-export-v1`, `lines` is the `message_nodes` count, and the
projection is in
[The devin source](devin-source.md#freshness-is-the-fingerprint-recomputed).

The amp export churns `v`, `updatedAt`,
`archived`, `pinned`, `title`, `lkas` and `readAt` without a single
message changing. For `amp-export`:

- The projection is one canonical JSON line per `messages[]` element, in
  array order: `{content, id, role, state}`. `state` appears only when
  the message has one.
- `id` is `protocolMessageID`, else `mid:<messageId>`, else
  `idx:<array index>`.
- Content is re-encoded with sorted keys and compact separators.
- The projection is hashed with sha256, and `lines` is the message count.

## Data Schema

### `curation.json` (curation-owned; absent = `captured`)

```json
{
  "schema_version": 1,
  "state": "curated",
  "at": "2026-09-12T08:05:00-05:00",
  "machine": "laptop",
  "reason": null,
  "transcript_at_curation": {"lines": 412, "sha256": "…"}
}
```

For `dismissed`: `state: "dismissed"`, `reason` set (`"auto:no-op"` for
a capture auto-dismissal, free text otherwise), no
`transcript_at_curation`, no `entry.md`.

### `entry.md`

Markdown with minimal YAML frontmatter: `title`, `tags`, and nothing
that duplicates `session.json` (the context lives one file over).
Promoted items (decision, common issue, workflow) are `##` sections
inside the body. There are no separate stores for them
([Scope and non-goals](../product/scope.md)).

## The verbs

### `curate` writes the entry, from every state

`curate <session>` reads a complete `entry.md` document — frontmatter
included — from stdin or `--file <path>`. It writes the entry
atomically, and it writes `curation.json` with the transcript
fingerprint.

- From `captured` it curates.
- From `curated` it re-curates (the stale flow).
- From `dismissed` it revives straight to `curated`, replacing the
  dismissal. The state machine draws this edge, and requiring
  `undismiss` first would be ceremony.

clast validates only that the frontmatter parses
(`validation.entry-frontmatter`) and that `title` is present
(`validation.entry-title`). The body is the user's.

*Alternative:* refuse on dismissed, require `undismiss` first.
Rejected: the caller's intent is unambiguous, and the two-step dance
would land in every flow's error handling.

### `dismiss` and `undismiss` are state transitions

- `dismiss <session>` takes `--reason <text>` (default `"manual"`).
  - It refuses a curated session (`validation.curated`), stale or not: the
    entry would be orphaned, and clast has no delete verb. It refuses the
    same way when `entry.md` exists without `curation.json`, which a crash
    inside `curate` can leave.
  - It refuses the reason `auto:no-op`, which is reserved to capture
    (`validation.reserved-reason`).
  - Dismissing an already-dismissed session succeeds and replaces its
    reason.
- `undismiss <session>` requires state `dismissed`
  (`validation.not-dismissed` otherwise).

`<session>` is the session locator ([Locators](locators.md)).

### No `entries` verb

Listing is `sessions --state curated`, reading is `show`, writing is
`curate` ([Query verbs](query-verbs.md)). Nothing reserves the name.
