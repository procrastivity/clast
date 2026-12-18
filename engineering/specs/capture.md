# Capture

- **V13 — `capture`: everything new or grown, silently.** No
  positional. Capture walks every implemented source (M12),
  captures new sessions, re-captures grown or rewritten ones per
  the source's storage model (M13), resolves project / clone /
  worktree facts (M17), writes `session.json`, and applies M3's
  auto-dismissal itself. Flags: `--harness <h>`. Human output: one
  line per session captured; **nothing at all when there is nothing
  to do** — exit 0, empty stdout, so hook and cron paths stay quiet
  without a quiet flag. Unreadable live sessions are stderr
  diagnostics (tolerant-parse posture, M12), never a failed run.
  Recapture of an unchanged transcript is silent — except when the
  prior capture resolved no project: capture then retries correlation
  and registry resolution and, if a project resolves now (the clone
  was `init`-ed since), rewrites `session.json` in place with the
  frozen project and worktree facts, reported as one `backfilled`
  line (`project_backfilled` in `--json`). A still-unresolvable
  session stays silent and is retried every sweep. A backfill never
  touches the transcript copy, its fingerprint, or the curation
  documents, so a curated session cannot become stale (M7) from one.
  *Amendment (2026-10-08, source-capture-policy BDS-261 — owner calls
  P1–P6):* "every implemented source" now means the *selected* set —
  a bare sweep walks `implemented && !excluded && (local ||
  opted-in)`: `capture.exclude` (V31) drops named implemented
  sources, and a network-transport source (MODEL M13 `network`) is
  swept only under its `capture.<name>.auto` opt-in. `--harness <h>`
  bypasses exclusion and is itself the authorization for that one
  invocation. The silence contract gains one qualification: a
  *source-level* failure — a selected source cannot enumerate at all
  (unreadable root, failed auth or transport) — is disclosed as one
  stderr diagnostic per failed source plus an additive `unavailable`
  array in the `--json` payload (V35), but the sweep still **exits
  0**: a degraded run is not a failed run (owner call; the proposed
  exit-1 `capture.incomplete` code was rejected). Item-level
  diagnostics are unchanged and still never affect the exit. The one
  new failure lives on the explicit path: `capture --harness <name>`
  on absent or failed storage exits 1 `capture.source-unavailable`,
  naming the source and the probed root — an explicit request never
  implies successful work (absent vs present-but-empty is told apart
  by the source's optional `Present` probe, MODEL §7). Cancellation
  and journal-write failures stay fatal aborts; capture's store/write
  errors are classified `internal.*` (exit 4), scoped to this verb.
  Hook/cron posture stands: capture never prompts and never reads
  stdin.

- **V30 — implemented sources are the only live surface; planned
  ones are prose.** `--harness` values validate against the source
  registry table (M12), which carries only implemented sources —
  claude first, pi and devin when they land (MODEL §9). An unknown
  value errors `validation.unknown-harness` naming the implemented
  set. Long help on `plumbing capture` and `plumbing sessions`
  carries one line: "Sources: claude. Planned before 1.0: pi,
  devin." No disabled rows, no feature flags — a source is in the
  table or it does not exist (C4.2's one-list-many-readers shape).
  *Amendment (2026-10-08, source-capture-policy BDS-261):* the
  sentence stands — the table is the only live surface and carries
  implemented sources only — but capture adds a *selection* layer
  above it that is not a disabled row: `capture.exclude` and
  `capture.<name>.auto` (V31) decide which registered sources a bare
  sweep walks, inside the capture verb, over a copy of the table.
  `All`/`Names`/`Lookup` never see the filter, so `--harness`
  validation, long help, and every reader resolve the full table —
  excluding a source from capture can never hide its captured history
  or make its name unknown. `--harness <excluded>` runs anyway:
  explicit selection beats exclusion for that invocation. An
  unimplemented name inside `capture.exclude` or
  `capture.<name>.auto` is `validation.config` naming the value and
  the implemented set — never silent absence.

## `session.json` (capture-owned)

```json
{
  "schema_version": 1,
  "harness": "claude",
  "session_id": "…native id (uuid for claude)…",
  "machine": "framework",
  "project": {"id": "01J9WXYZ…", "slug": "clast", "clone": "01J9WABC…", "label": "dev", "path": "/home/dev/Code/clast"},
  "worktree": "",
  "branch": "main",
  "started_at": "2026-09-11T09:14:02-05:00",
  "last_active_at": "2026-09-11T11:40:51-05:00",
  "captured_at": "2026-09-11T12:00:03-05:00",
  "source_path": "/home/dev/.claude/projects/-home-dev-Code-clast/…jsonl",
  "counts": {"user": 14, "assistant": 13},
  "substantive": true,
  "transcript": {"format": "claude-jsonl", "lines": 412, "sha256": "…"}
}
```

Slug and label are resolved at capture time from the projects file and
recorded; a later slug rename does not rewrite history (a rename tool
can, if it ever matters — deferred).

*[Amended 2026-10-09, amp-source BDS-262: the `transcript` object gains
an optional `artifact` field — the transcript copy's slash-separated
name relative to the session directory, defaulting to
`transcript.jsonl` when absent (every §3 tree drawn so far is that
default). The fixed-name convention breaks for a source whose capture
artifact is not JSONL — amp's verbatim export is a single JSON
document, stored as `transcript.json` — so the record carries its own
artifact name and readers never re-derive it; the store layer
continues to validate that the value resolves inside the session
directory.]*
