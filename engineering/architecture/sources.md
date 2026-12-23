# Session sources

## Overview

A source is the per-harness reader. clast has one Go package per harness
under `internal/source/<harness>/`, registered in one table,
`internal/source/registry` (the same one-list-many-readers shape as
C4.2). The table lists the implemented sources in this order: `claude`,
`amp`, `devin`, `pi`. The shape of the source seam follows the owner's
prior art, ported and not linked
([ADR-0007](../decisions/0007-port-and-diverge.md)).

## The three duties

Each source implements three separable duties:

- **Discover** — enumerate the sessions on this machine (paths, native
  ids, mtimes).
- **Correlate** — bind a session to a working directory (and thence to a
  slug via the projects file). Correlation is its own duty because the
  evidence differs per harness:
  - claude: the `cwd` field in the transcript beats path-segment
    decoding.
  - pi: the `cwd` of the header line (line 1 only).
  - devin: the `working_directory` column of its sessions table.
  - amp: the thread's creation environment, used only when the thread's
    installation id matches this machine's amp install.
  - cursor (not implemented): the session id exists only in the file
    name.

  An empty result means unknown. A session without a directory is still
  capturable, but projectless.
- **Capture** — copy the transcript (per the storage model below) and
  extract the `session.json` facts
  ([ADR-0005](../decisions/0005-store-bytes-not-semantics.md)). One fact
  is not the source's: the capture verb computes `refs` from the
  committed copies ([Capture](../specs/capture.md)).

All parsing is tolerant: unknown fields are ignored, and unparseable
lines are counted and skipped, never fatal. The claude source reads
transcripts under `${CLAUDE_CONFIG_DIR:-~/.claude}/projects/`.
`sessions-index.json`, `history.jsonl` and the live
`~/.claude/sessions/<pid>.json` registry stay unconsumed.

## The optional interfaces

A source can implement more interfaces, all in `internal/source`. Without
one, the caller uses the default:

| Interface | Implemented by | Default without it |
|---|---|---|
| `Presence` | all four | an explicit request on absent storage exits 0 quietly |
| `Unchanged` | amp, devin | capture hashes the file at the discovered path |
| `JournalScope` | amp | the source is not told the journal root |
| `Supersede` | amp | a successful capture always replaces the committed one |
| `Rescan` | claude, pi | the facts it would recompute keep their zero value |
| `TranscriptRenderer` | all four | `show --transcript` refuses the format |
| `TranscriptReader` | all four | `analyze` cannot show the transcript |

A source can also call `source.ReportPhase` to name the work in flight for
the [progress line](../specs/progress-line.md). Only amp does.

**Limit of the default check.** The hash covers the main transcript only.
When a claude subagent file grows alone, capture does not copy it again
until the main transcript changes.

## The table and the capture selection

The table is the sole authority for *implemented* formats. Readers
resolve `transcript.format` through it unconditionally. The table is not
the capture-selection set:

- A bare sweep walks `implemented && !excluded && (local || opted-in)`.
- `capture.exclude` names implemented sources to skip.
- A network-transport source (`Model() == network`) joins sweeps only
  under its `capture.<name>.auto` opt-in.
- `capture --harness <name>` bypasses exclusion and is itself the
  authorization for that one invocation. Nothing persists.

Exclusion filters a *copy* of the walk set inside the capture verb.
`All`, `Names` and `Lookup` are never mutated, so capture policy can
never disable reading existing journal artifacts. The capture side of
this contract is in [Capture](../specs/capture.md).

## Discover's result contract

- An absent storage root is `nil, nil, nil` (quiet).
- A root that exists but cannot be enumerated is a real error.
- Per-item failures stay diagnostics.

An optional `Presence` interface (`Present(ctx) error`) tells absent
storage apart from present-but-empty storage. It returns nil when the
storage is present. Otherwise the error names the probed root and the
reason verbatim. All four sources implement it. Its only caller is the
explicit-request path. Sweeps never probe.

A Discover error is a source-level failure. A sweep reports it on stderr,
continues the other sources, and still exits 0. An explicit request exits
1 with `capture.source-unavailable`. Cancellation stays fatal and is
never folded into per-source failure.

No source may prompt, read stdin, or run a login or consent flow inside
any duty. Hook and cron paths are non-interactive by contract.

## Capture posture follows the storage model

The capture posture follows the harness's storage model, not the harness.
What "verbatim copy" means per class:

- **file-tail** (claude, pi; codex): copy the JSONL file(s) verbatim,
  sidecars included. Recapture re-copies grown files.
- **sqlite-export** (devin; opencode, hermes): no per-session file
  exists, so capture writes a deterministic rows-as-JSON export of that
  session's rows. The export is the capture artifact, and
  `transcript.format` names it.
- **snapshot** (cursor): the harness rewrites the document whole, and it
  carries no tool results. Capture replaces the copy wholesale and never
  assumes append-only growth.
- **network** (amp): capture fetches the session document read-only over
  the source's declared transport and writes the fetched artifact
  verbatim. `transcript.format` names the fetched format. The bounds are
  authorization, not transport:
  - A network source joins a bare sweep only under its
    `capture.<name>.auto` opt-in (default off).
  - `capture --harness <name>` authorizes that one invocation only.
  - The harness being installed or logged in is never authorization.
  - No capture path may prompt.

  Everything else about amp stays source-owned: transport mechanics,
  account scope, scan checkpoints, transcript format and budgets.

Sources in parentheses after a semicolon are not implemented. They show
which class they would join.

## Transcript formats

`transcript.format` in `session.json` records which understanding
produced the artifact:

| Source | Model | `transcript.format` |
|---|---|---|
| claude | file-tail | `claude-jsonl` |
| amp | network | `amp-export` |
| devin | sqlite-export | `devin-export-v1` |
| pi | file-tail | `pi-jsonl-v3` |

## Project facts freeze at first resolution

A session's project facts are recorded, not looked up live
([ADR-0008](../decisions/0008-identity-key-and-name.md)). They freeze at
the first capture that *resolves* them, not the first capture ever. A
session captured before its project was registered is retried on every
sweep that still lists it, unchanged transcript or not. Its
`session.json` is backfilled in place once resolution succeeds
([Capture](../specs/capture.md)).

The freeze holds while the transcript is unchanged. When a transcript
changes, the recapture looks the project up again and writes the new
answer, even an empty one. This departs from ADR-0008 and is an open code
item.
