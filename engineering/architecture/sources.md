# Session sources

- **M12 — sources are a registry with three duties.** One Go package
  per harness under `internal/source/<harness>/`, registered in one
  table (the same one-list-many-readers shape as C4.2), each
  implementing three separable duties, mirroring duo's contract:
  - **Discover** — enumerate live sessions on this machine (paths,
    native ids, mtimes).
  - **Correlate** — bind a session to a working directory (and thence
    to a slug via the projects file). Correlation is its own duty
    because the evidence differs per harness (claude: cwd in the
    transcript beats segment decoding; cursor: id only in the
    filename; devin: `working_directory` column).
  - **Capture** — copy the transcript (per M13) and extract the
    `session.json` facts.
  All parsing is tolerant: unknown fields ignored, unparseable lines
  counted and skipped, never fatal. v1 sources: `claude` first
  (transcripts under `${CLAUDE_CONFIG_DIR:-~/.claude}/projects/`;
  `sessions-index.json` and `history.jsonl` stay unconsumed), then
  `pi` and `devin` as secondary v1 sources (§9).

  *[Amended 2026-10-08, source-capture-policy BDS-261 (owner calls
  P1–P6): the registry stays the sole authority for *implemented*
  formats — readers resolve `transcript.format` through it
  unconditionally — but it is not the capture-selection set. A bare
  sweep walks `implemented && !excluded && (local || opted-in)`:
  `capture.exclude` names implemented sources to skip, and a
  network-transport source (`Model() == network`, M13) joins sweeps
  only under its `capture.<name>.auto` opt-in. `capture --harness
  <name>` bypasses exclusion and is itself the authorization for that
  one invocation — nothing persists. Exclusion filters a *copy* of
  the walk set inside the capture verb; `All`/`Names`/`Lookup` are
  never mutated, so capture policy can never disable reading existing
  journal artifacts. Discover's result contract is pinned: an absent
  storage root is `nil, nil, nil` (quiet); a root that exists but
  cannot be enumerated is a real error; per-item failures stay
  Diagnostics. An OPTIONAL `Presence` interface (`Present(ctx)
  error` — nil when storage is present, otherwise the error names the
  probed root and reason verbatim) distinguishes absent from
  present-but-empty for the explicit-request path, its only caller;
  sweeps never probe. A Discover error is a source-level failure: a
  sweep reports it on stderr, continues the other sources, and still
  exits 0; an explicit request exits 1 `capture.source-unavailable`.
  Cancellation stays fatal and is never folded into per-source
  failure. No source may prompt, read stdin, or run a login/consent
  flow inside any duty — hook and cron paths are non-interactive by
  contract.]*

- **M13 — capture posture follows the storage model, not the
  harness.** What "verbatim copy" means per class:
  - **file-tail** (claude, codex, pi): copy the JSONL file(s)
    verbatim, sidecars included. Recapture re-copies grown files.
  - **sqlite-export** (opencode, hermes, devin): no per-session file
    exists, so capture writes a deterministic rows-as-JSON export of
    that session's rows (the shape the opencode fixtures already use).
    The export is the capture artifact; `transcript.format` names it.
  - **snapshot** (cursor): the document is rewritten whole by its
    harness and carries no tool results; capture replaces the copy
    wholesale and never assumes append-only growth.
  - **network** (amp): out of scope — clast captures only what is on
    disk.
    *[Amended 2026-10-08, source-capture-policy BDS-261 (owner call):
    the exclusion is lifted inside the §7 selection contract's bounds
    — `network` is a real storage model after all. Its capture
    posture: fetch the session document read-only over the source's
    declared transport and write the fetched artifact verbatim;
    `transcript.format` names the fetched format. The bounds are
    authorization, not transport: a network source joins a bare sweep
    only under its `capture.<name>.auto` opt-in (default off);
    `capture --harness <name>` authorizes that one invocation only;
    the harness being installed or logged in is never authorization;
    and no capture path may prompt — hook and cron runs are
    non-interactive. Everything else about amp stays source-owned:
    transport mechanics, account scope, scan checkpoints, transcript
    format, budgets (BDS-262).]*
  `transcript.format` in `session.json` records which understanding
  produced the artifact (`claude-jsonl`, `opencode-export-v1`, …).
  A session's project facts (recorded per M15, not looked up live)
  freeze at the first capture that *resolves* them, not the first
  capture ever: a session captured before its project was registered
  is retried on every sweep — unchanged transcript or not — and its
  `session.json` backfilled in place once resolution succeeds.
