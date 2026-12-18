# Curation

One explicit machine, single-sourced in the session directory (§3):

```
                    capture
   (live session) ─────────► captured ──► curated
                                 │            ▲ (re-curate after
                                 ▼            │  transcript growth)
                             dismissed ───────┘
                              (undismiss ► captured)
```

- `captured` — in the journal, awaiting a decision. The default state.
- `curated` — an entry exists. Records the transcript fingerprint at
  curation time; **stale** is derived by comparing it with the current
  capture's fingerprint (M7). A stale session is still `curated` — wake
  offers re-curation, it does not revoke the entry.
- `dismissed` — deliberately excluded, with a reason. Reversible;
  undismissing returns the session to `captured`.

- **M3 — no-op auto-dismissal happens at capture time.** Capture
  computes the deterministic `substantive` flag (Claude replied at
  least once); when a session is not substantive and
  `capture.auto_dismiss_noop` is on (default), capture writes the
  dismissal itself, reason `auto:no-op`. Wake never re-derives this,
  and its old "step 2a" disappears.
  *Alternative:* keep auto-dismissal in wake. Rejected: the
  classification is deterministic and known at capture; deferring it
  spread state logic across two layers, which is the old model's
  central defect.

## `curation.json` (curation-owned; absent = `captured`)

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
M3, free text otherwise), no `transcript_at_curation`, no `entry.md`.

- **M7 — staleness is a comparison, never a flag.** `stale` =
  `curated && transcript != transcript_at_curation`. Recapture updates
  `session.json`'s fingerprint; nothing ever writes "stale: true"
  anywhere, so nothing can forget to clear it.
  *[Amended 2026-10-09, amp-source BDS-262 (owner call): what the
  fingerprint covers is per-`transcript.format`, not always the raw
  artifact bytes. A source whose native artifact mixes conversation
  content with volatile bookkeeping in one document — amp's export
  churns `v`/`updatedAt`/`archived`/`pinned`/`title`/`lkas`/`readAt`
  without a single message changing — may define a deterministic
  content projection instead: `transcript.sha256` then hashes the
  projection's canonical bytes and `transcript.lines` carries the
  projection's own unit count (for amp: the message count), so
  `stale` means "the conversation changed" and an archive flip or
  rename cannot stale a curation. The artifact itself is still stored
  verbatim — the projection is derivation, never a replacement — and
  which fields it includes or drops is the source's to pin in its
  format documentation. A recorded fingerprint remains reproducible
  offline from the stored artifact. For `amp-export` the projection
  is one canonical JSON line per `messages[]` element —
  `{id, role, state, content}` in array order, `id` =
  `protocolMessageID` else `mid:<messageId>`; content re-encoded with
  sorted keys and compact separators — hashed with sha256.]*

## `entry.md`

Markdown with minimal YAML frontmatter: `title`, `tags`, and nothing
that duplicates `session.json` (the context lives one file over).
Promoted items (decision / common issue / workflow) remain `##`
sections inside the body, as today — separate stores stay deferred.

- **V14 — `curate` is the entry writer, valid from every state.**
  `curate <session>` reads a complete `entry.md` document —
  frontmatter included — from stdin or `--file <path>`, writes it
  atomically, and writes `curation.json` with the transcript
  fingerprint (M7). From `captured` it curates; from `curated` it
  re-curates (the stale flow); from `dismissed` it revives straight
  to `curated`, replacing the dismissal — the M-§2 diagram draws
  this edge, and requiring `undismiss` first would be ceremony.
  clast validates only that frontmatter parses and `title` is
  present; the body is the user's.
  *Alternative:* refuse on dismissed, require `undismiss` first.
  Rejected: the caller's intent is unambiguous, and the two-step
  dance would land in every flow's error handling.
- **V15 — `dismiss` and `undismiss` are state transitions.**
  `dismiss <session>` takes `--reason <text>` (default `"manual"`;
  `auto:no-op` is reserved to capture, M3) and refuses on a curated
  session (`validation.curated` — the entry would be orphaned;
  delete is not a v1 surface). `undismiss <session>` requires state
  `dismissed` (`validation.not-dismissed` otherwise).
- **V16 — no `entries` verb.** Listing is
  `sessions --state curated`, reading is `show`, writing is
  `curate`. (Old Q7's promotion stores stay deferred, MODEL §9;
  nothing reserves the name.)
