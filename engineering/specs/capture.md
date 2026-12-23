# Capture

## Overview

`clast plumbing capture` captures everything new or grown, silently. It
takes no positional. It sweeps the selected sources
([Session sources](../architecture/sources.md)), captures new sessions,
re-captures grown or rewritten ones per the source's storage model,
resolves project, clone and worktree facts
([ADR-0010](../decisions/0010-worktrees-are-session-facts.md)), writes
`session.json`, and applies the no-op auto-dismissal itself
([Curation](curation.md)). Capture is the target of the SessionStart
hook and of cron ([The claude-code projection](claude-code-projection.md)).

## Behavior

### Normal Flow

- Human output is one line per session: `captured <dir>`,
  `recaptured <dir>` or `backfilled <dir>`, with
  ` · dismissed auto:no-op` appended when capture auto-dismissed it.
- When there is nothing to do, capture prints **nothing at all**: exit 0,
  empty stdout. So hook and cron paths stay quiet without a quiet flag.
- On a terminal, a spinner on stderr tracks the sweep: the source, the
  call in flight and the elapsed time.
- Unreadable live sessions are stderr diagnostics (the tolerant-parse
  posture), never a failed run.
- Capture never prompts and never reads stdin.

### Backfill

An unchanged transcript is not copied again. Capture can still rewrite its
`session.json` in place. Only a project backfill prints a line:

- **Project backfill.** When the prior capture resolved no project,
  capture retries correlation and registry resolution. It can do so only
  while the source's sweep still lists the session. If a project
  resolves now (the clone was `init`-ed since), capture rewrites
  `session.json` in place with the frozen project and worktree facts. It
  reports one `backfilled` line (`project_backfilled` in `--json`). A
  still-unresolvable session stays silent and is retried every sweep.
- **Working-directory backfill.** The same retry records a missing or
  changed `cwd`, also when no project resolves. It is silent.
- **Facts backfill.** A session whose `facts_version` is below the
  current source facts version gets its newer facts backfilled in place,
  and the current version is stamped. It is silent. When a copy cannot be
  read, capture reports a diagnostic, leaves the version as it was and
  tries again on the next sweep.

A backfill never touches the transcript copy, its fingerprint or the
curation documents, so a curated session cannot become stale from one. A
bare run also repairs missing facts from the retained journal copies,
even for excluded or offline sources, without contacting them.
`--harness` limits repairs to the named source.

The facts backfill does not check which machine captured the session, so
it can rewrite another machine's `session.json` in a synced journal. This
departs from [ADR-0002](../decisions/0002-one-writer-per-file.md) and is an
open code item.

### Source selection

A bare sweep walks `implemented && !excluded && (local || opted-in)`:

- `capture.exclude` drops named implemented sources
  ([configuration](../reference/configuration.md)).
- A network-transport source is swept only under its
  `capture.<name>.auto` opt-in. Only amp is a network source.
- `--harness <name>` captures just that source. It bypasses exclusion
  and the opt-in gate, and it is itself the authorization for that one
  invocation. Nothing persists.

Availability means readable session storage, never whether the harness's
own binary or clast's projection is installed. Selection is a sweep input
only: exclusion never makes a captured session unreadable, and no path
deletes local history.

### The source table is the only live surface

`--harness` values validate against the source table, which carries only
implemented sources. An unknown value errors `validation.unknown-harness`
naming the implemented set. It is checked before anything
config-dependent, so a bad name reports `validation.unknown-harness` even
under a malformed config. That order holds for `capture` only:
`plumbing sessions` loads the config first. Long help on
`plumbing capture` and `plumbing sessions` names the sources: "Sources:
claude, amp, devin, pi."
There are no disabled rows and no feature flags: a source is in the table
or it does not exist (C4.2's one-list-many-readers shape).

Capture's selection layer is not a disabled row. `capture.exclude` and
`capture.<name>.auto` decide which registered sources a bare sweep
walks, inside the capture verb, over a copy of the table. `All`, `Names`
and `Lookup` never see the filter, so `--harness` validation, long help
and every reader resolve the full table. Excluding a source from capture
can never hide its captured history or make its name unknown.
`--harness <excluded>` runs anyway: explicit selection beats exclusion
for that invocation. An unimplemented name inside `capture.exclude` or
`capture.<name>.auto` is `validation.config`, naming the value and the
implemented set — never silent absence. Only a bare sweep checks this. A
`--harness` run does not read those keys.

## Error Handling

- **Source-level failure in a sweep.** A selected source cannot enumerate
  at all (unreadable root, failed auth or transport). Capture discloses it
  as one stderr diagnostic per failed source (`capture: <name>: <err>`)
  plus an `unavailable` array in the `--json` payload. The sweep still
  **exits 0**: a degraded run is not a failed run. Item-level diagnostics
  never affect the exit either.
- **Explicit request.** `capture --harness <name>` on absent or failed
  storage exits 1 with `capture.source-unavailable`, naming the source
  and the probed root. An explicit request never implies successful work.
  The source's `Present` probe tells absent storage apart from
  present-but-empty storage ([Session sources](../architecture/sources.md)).
- **Fatal.** Cancellation and journal store failures abort as
  `internal.capture` (exit 4): creating the staging folder, moving the
  copies into place, and writing `session.json` or `curation.json`.
- **Not fatal.** A write failure while the transcript copy is staged is an
  item diagnostic. The sweep goes on and exits 0. This departs from
  [ADR-0017](../decisions/0017-degraded-sweep-exits-zero.md) and is an open
  code item.

([Output and exit codes](output-and-exit.md))

## Data Schema

### The `--json` payload

```json
{"captured": [{"harness": "claude", "session_id": "…", "shard": "2026-09-11",
  "recaptured": false, "auto_dismissed": false, "project_backfilled": false}],
 "unavailable": [{"source": "<name>", "error": "<diagnostic>"}]}
```

`unavailable` is present only when a sweep met source-level failures. A
clean sweep emits exactly `{"captured": [...]}`. The schema is unfilled
until a consumer exists.

### `session.json` (capture-owned)

```json
{
  "schema_version": 1,
  "harness": "claude",
  "session_id": "…native id (uuid for claude)…",
  "machine": "framework",
  "project": {"id": "01J9WXYZ…", "slug": "clast", "clone": "01J9WABC…", "label": "dev", "path": "/home/dev/Code/clast"},
  "cwd": "/home/dev/Code/clast",
  "worktree": "",
  "branch": "main",
  "started_at": "2026-09-11T09:14:02-05:00",
  "last_active_at": "2026-09-11T11:40:51-05:00",
  "captured_at": "2026-09-11T12:00:03-05:00",
  "source_path": "/home/dev/.claude/projects/-home-dev-Code-clast/…jsonl",
  "counts": {"user": 14, "assistant": 13},
  "substantive": true,
  "transcript": {"format": "claude-jsonl", "lines": 412, "sha256": "…"},
  "facts_version": 2
}
```

- `project` is absent when the session's project did not resolve.
- `worktree` is the linked worktree's name. It is `""` for the main
  worktree, and also when no project resolved.
- Slug and label are resolved at capture time from the projects file and
  recorded. A later slug rename does not rewrite them while the transcript
  is unchanged. A recapture looks them up again
  ([Session sources](../architecture/sources.md#project-facts-freeze-at-first-resolution)).
- `cwd` is the working directory that correlation found, recorded whether
  or not the registry resolved it to a project. Absent means no cwd
  evidence.
- `transcript.artifact` (optional) is the transcript copy's
  slash-separated name relative to the session directory. It defaults to
  `transcript.jsonl` when absent. The fixed name breaks for a source
  whose capture artifact is not JSONL: the amp and devin exports are each a
  single JSON document, stored as `transcript.json`. So the record carries its
  own artifact name, and readers never re-derive it. The store layer
  validates that the value resolves inside the session directory.

These fields are additive (omitted when empty or false):

- `incomplete` — the source's own completeness check flagged the
  committed transcript as a faithful but provably partial read (a
  mid-turn prefix, a raced read past the retry bound).
- `ended_interrupted` — the session ended at a user interrupt with no
  reply after it. Retro's noise rule reads it.
- `refs` — the forge links (`{ref, kind, url}`: GitLab MRs, issues and
  work items, GitHub PRs and issues) found in the session's committed
  transcript copies, main and subagent, deduped by URL in first-seen
  order. `kind` is `mr`, `pr`, `issue` or `work_item`. The first 50 are
  kept. A GitLab host with no dot and the example hosts (`example.com`,
  `example.org`, `example.net`) are ignored. Retro links the matching
  short refs; refs never enter an LLM prompt.
- `facts_version` — the revision of the source fact rules this document
  reflects. Absent marks a document captured before facts were
  versioned.
