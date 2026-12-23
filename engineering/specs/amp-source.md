# The amp source

**Status**: implemented

## Overview

`internal/source/amp` captures amp threads. amp keeps its threads on its
server, so this is the one network source. It drives the amp CLI and never
speaks HTTP itself ([ADR-0016](../decisions/0016-amp-cli-transport.md)).
The capture artifact is the verbatim `threads export` document, stored as
`transcript.json` with format `amp-export`.

## Call budgets

Every CLI invocation carries a `callBudget`:

| Call | Timeout | Output cap |
|---|---|---|
| `threads search` | 30s | 8 MiB |
| `threads list` | 30s | 8 MiB |
| `threads export` | 120s | 64 MiB |

- stderr is capped too.
- A per-call timeout deliberately does not unwrap
  `context.DeadlineExceeded`, so the budget of one item can never pose as
  the fatal cancellation of the run.
- stdin stays the null device. stderr text is classified (`authy`,
  `classifyExit`): an auth-flavored failure is a real error that fails
  closed fast. There is never a prompt, a login flow or a retry for it.
- `Present` is the cheap half of the same question, with no side
  effects: the binary resolves on `PATH`, and credential material exists
  (`AMP_API_KEY`, or `secrets.json`, `accounts.json` or `oauth` in amp's
  state folder). Sweeps never call it.

## Sweep admission is one `Model()` declaration

`Source.Model()` returns `source.Network`. That one line is the whole
gate. The shared predicate drops amp from every bare sweep until
`capture.amp.auto: true` opts in. `capture.exclude: [amp]` wins over the
opt-in, and `--harness amp` wins over both, for that invocation only
([The capture selection policy](capture-policy.md)). Nothing persists
authorization, and an installed or logged-in amp is never authorization.

An opted-in sweep runs the transport without a probe: it does not call
`Present`. So absent credentials surface as the CLI's own auth verdict, a
disclosed source failure with exit 0
([ADR-0017](../decisions/0017-degraded-sweep-exits-zero.md)). The explicit
path finds the same absence earlier and more precisely through the probe:
`capture.source-unavailable`, exit 1, naming what was probed.

## Completeness is proven by subdivision, not counts

`threads search` silently truncates at 100 rows, with no cursor and no
truncation marker. So a full page is only maybe complete.

- The enumeration covers `[day(floor)-1d, tomorrow)` in complementary
  7-day windows.
- A capped window splits into its days. A capped day splits on
  `archived:`, then on `pinned:`: two facets that fully partition the
  set.
- A leaf still at the cap after both splits is the named residual. Its
  rows are kept (they are real threads). The window is disclosed and
  marked dirty, so the floor never crosses it.
- `threads list` corroboration queues the ids that it saw but enumeration
  missed into the pending lane.
- Selection is driven by `updatedAt` from end to end. `list` is
  corroboration only, never the enumerator. A millisecond-precision
  post-filter does what the day-grained search syntax cannot.

Corroboration is span-aware. `list` sees the whole history of the
account, while the windows cover only the tail above the floor. So an
unemitted listed id is a real gap only when evidence puts it inside the
scanned span. The gate uses the cheapest evidence first:

1. the row's own `updated` stamp (a lower bound on `updatedAt`)
2. the journal's committed revision

An id that was never committed is always queued. Only in-span misses
enter pending. A scan with no floor queues every miss, and a run with no
journal evidence queues too. The residue that the gate accepts is a miss
whose every stamp is stale: the price of not re-checking the whole
below-floor set on each sweep.

## Scan progress is a scoped cache, and pending is emitted

`$XDG_CACHE_HOME/clast/amp/scan-state-<scope>.json` is a cache, never
truth. When it is absent, corrupt or for another scope, the run does a
full rescan from the 2025-01-01 history floor. The scope is the smallest
non-secret evidence that separates progress:

- the active user of each server in `accounts.json`, plus a digest of
  `AMP_API_KEY` when it is set; only when there is neither, a stat
  fingerprint of the credential files
- plus the `installationID` from `device-id.json`
- plus the journal root of the run

A scope with no account evidence never keeps a floor, because the floor
could hide another account's history. Every such run rescans, and pending
still records.

The floor advances only over coverage whose discoveries are committed or
recoverably queued. Every emitted id is pending until a witness settles
it:

- the journal read-back inside `Unchanged`
- a clean empty `id:` page
- a terminal verdict: the thread does not exist, the id is invalid, or
  the export is quarantined over the byte cap

The first two verdicts settle an id only when `Capture` meets them. When
`Correlate` meets one first, the id stays pending until a later sweep gets
a clean empty `id:` page. The byte-cap verdict settles in both.

Capture success deliberately does not settle an id. The artifact is
staged, and `session.json` may never commit. The pending lane heals that
crash window. The pending set is capped at 8192 ids; past the cap the
state resets to a full rescan.

A cross-process `O_EXCL` lockfile serializes the read-modify-write of
concurrent sweeps. The lock waits at most 2s and steals at most 3 times.
A lock that cannot be taken degrades to an unlocked write, so a sweep
never hangs on bookkeeping.

Two settle caches ride the same checkpoint file. Both are pure cache, and
losing them costs only refetches:

- `correlate` records each thread's correlation verdict, keyed on the
  enumerated revision and the answering host. `""` (projectless by
  evidence) is a verdict, so an unchanged projectless commit never pays a
  second `threads export`. The map is capped at 8192 entries.
- `quarantined` records the ids whose export exceeded the byte cap, and
  the cap they failed under. Exports only grow, so a recorded cap at the
  same or a smaller budget can never succeed. The id settles instead of
  retrying on every sweep, and only a raised budget reopens the fetch.
  Inside one run, a byte-cap failure is a terminal verdict: a retry at
  the same budget is wasted.

## The committed record is never worsened

The artifact is the verbatim export. The fingerprint hashes a canonical
projection of the messages, so bookkeeping churn never reports a change
that did not happen ([Curation](curation.md) defines the projection).

On recapture, `Supersedes` checks the fresh document against the committed
session. Only these can replace it:

- a document strictly ahead, with at least as many messages
- a same-revision repair of a commit flagged incomplete

Exports are append-only, so a shorter or not-ahead read proves a partial
or stale read. The staged bytes are discarded, the refusal is disclosed,
and the id stays owed for the next sweep.

`Capture` makes at most 3 export attempts, with waits of 3s and 7s between
them. It tries again after a failed fetch, and also after an export that
the completeness check calls incomplete. A terminal error is not tried
again. `Correlate` makes one attempt; when it fails, the next sweep tries
again.

## Completeness of one export

`Completeness` gives each export one of three verdicts:

| Verdict | When | Result |
|---|---|---|
| retry | no messages; a missing or non-contiguous `messageId`; an assistant message without a `complete` state; the thread reports `idle` at a message that the export lacks | fetched again, up to the attempt limit |
| flag | the thread's last known state is not `idle` (the agent is mid-turn) | captured at once, with a diagnostic |
| ok | everything else; an old export has no last known state, so the structural checks alone decide | captured |

When the attempts run out on a retry verdict, the last export is captured
with the diagnostic. In both cases `session.json` gets `incomplete: true`,
which lets a later read of the same revision repair it.

## Correlation

A thread can come from any machine, so amp's evidence for a working
directory is the thread's creation environment. The result is empty, and
the session projectless, when one of these holds:

- this machine has no amp installation id (no export is fetched)
- the thread has no creation environment, or its executor is `virtual` or
  `sandbox`
- the thread's installation id is not this machine's
- the thread's hostname differs from this machine's; an absent or
  unreadable hostname vetoes nothing

Otherwise the directory is the environment's `workingDirectory`, else the
URI of its first tree. Only a local `file://` URI with an absolute path
counts.

## Facts

- `started_at` is the thread's `created`, and `last_active_at` is its
  `updatedAt`.
- `counts.user` counts user messages that have a text block and no tool
  result. `counts.assistant` counts every assistant message.
- `substantive` means at least one assistant message.
- `branch` is always empty, because the export names a commit, not a
  branch.

## Error Handling

| Condition | Sweep | Explicit `--harness amp` |
|---|---|---|
| Binary absent | quiet; no checkpoint written | `capture.source-unavailable`, naming the `LookPath` probe |
| Credentials absent | runs the transport and takes the CLI's verdict | `capture.source-unavailable`, naming the credential probe |
| Auth rejected | one `capture: amp: …` stderr line plus an `unavailable` row in `--json`; exit 0 | `capture.source-unavailable` |
| Malformed export | a per-item stderr diagnostic naming the thread; exit 0; nothing commits; the id stays pending; a healthy sibling still captures | the same |
| Staged copy cannot be written | a per-item stderr diagnostic; exit 0; the id stays pending ([Capture](capture.md#error-handling)) | the same |
| Other journal write failure | `internal.capture`, exit 4; fatal, never a source failure | the same |
| Unknown `--harness` name | — | `validation.unknown-harness` naming the implemented set, before config is read |

## Sweep latency

The hook path never waits: the SessionStart shim runs
`clast plumbing capture` in the background
([The claude-code projection](claude-code-projection.md)). For the sweep
itself, which matters to cron, the worst case is the call structure times
the per-call ceiling:

- Enumeration: at most one search call per 7-day window between the floor
  and tomorrow (one per week since 2025-01-01 for a first scan, 1–2 for a
  daily catch-up), plus
  bounded subdivision (at most 1 + 2 + 4 calls per capped day), plus one
  `threads list`, plus one `id:` lookup per pending id. Each call takes
  at most 30s.
- Per emitted item: at most 3 export attempts (120s each) plus about 10s
  of retry waits.
- The checkpoint lock: at most 2s of waiting plus at most 3 steals.

So the network time of a catch-up sweep is about
`30s × (windows + pending) + 370s × (new or moved items)`. It is
proportional to the workload and never unbounded. A transport that hangs
to its per-call ceiling slows the run linearly and never stalls it.
`TestRealRunnerTimeout` pins the per-call bound on the real exec path.

## Limits

- **More than 100 updates in one day** cannot be enumerated below the
  day granularity of the search syntax. The residual stays honest: it is
  disclosed on each sweep, queued by corroboration, and re-probed on the
  `id:` lane until it enumerates. It is never lost and never duplicated,
  at a bounded re-check cost per sweep.
  `TestCommandAmpCappedPageConvergesThroughPending` drives 107
  equal-stamp threads through it.
- **500 threads or more** fills the `threads list` page that corroboration
  can read, so the page may be cut. The pass is skipped with a diagnostic,
  and the miss-queue safety net is gone. Windowed search alone carries the
  enumeration, which it already did; `list` was only a cross-check.
- **Equal-millisecond `updatedAt` stamps** dedupe to the freshest row and
  emit in `(ModTime, NativeID)` order. A stamp tied exactly at the
  checkpoint floor drops from the windows but stays reachable through the
  pending lane (`TestDiscoverUpdatedAtTieAtFloor`).
- **The one-writer rule** of
  [ADR-0002](../decisions/0002-one-writer-per-file.md) does not hold
  verbatim for a network source: every machine can fetch the same
  `(amp, thread-id)`. A conflict copy is acceptable, as ADR-0002 already
  allows. The artifact is the verbatim export, byte-identical for one
  revision on any machine, so concurrent captures cannot diverge on
  content. `session.json` differences are provenance (`machine`,
  `captured_at`) and machine-local correlation, and each copy is a valid
  record. Journals are machine-local, and no clast path merges roots.
  Scan progress is keyed per journal and install, so no machine trusts
  another machine's floor. No deterministic writer is needed.
- **Account scope** is everything the ambient credential can see. No
  narrower owned-thread selector exists, so a shared or service account
  sweeps everything it can see.
- **Explicit scope stays per invocation.** `--harness amp` authorizes one
  run and nothing more. Running it again is the only renewal.
