# The capture selection policy

**Status**: implemented

## Overview

This page holds the implementation rules of capture's source selection.
The contract itself is on other pages:

- the selection predicate, `--harness` authorization and the reader
  independence rule: [Session sources](../architecture/sources.md) and
  [Capture](capture.md)
- the outcome table (sweep versus explicit request): [Capture](capture.md)
  and [ADR-0017](../decisions/0017-degraded-sweep-exits-zero.md)
- the `capture` config keys and the shallow merge:
  [clast configuration](../reference/configuration.md)

## The walk set

A bare `clast plumbing capture` walks:

    implemented(name) && !excluded(name) && (local(name) || opted-in(name))

- Implemented means a row in `internal/source/registry.All`.
- Local versus network uses the existing `Model()` axis of the source.
  `source.Network` is the only model that a sweep gates on. There is no
  separate transport flag. `Model()` is a required member of
  `source.Source`, so no source can forget the declaration.
- Opted in means `capture.<name>.auto: true`. It defaults to off at read
  time. On a local source it has no effect.

`selectSweep` (`internal/verbs/capture`) builds the walk set as a new
slice over `registry.All`. It never mutates the table, and no row carries
a skip flag. `sessions`, `show` and `analyze` resolve through the same
table whatever the exclusion.

Installation or login state is never authorization. Only
`capture.<name>.auto` (for sweeps) and `--harness` (for one invocation)
admit a source.

## The `Presence` probe

`source.Presence` is an optional interface beside `source.Source`, like
`TranscriptRenderer` and `TranscriptReader`:

    type Presence interface {
        Present(ctx context.Context) error
    }

- `Present` is cheap and has no side effects: it does no enumeration, no
  prompt and no fetch.
- A source without it falls back to a quiet exit 0 on the explicit path.
- Every registered source implements it. `All` is a static table, so a
  missing probe is a test failure (`TestAllRowsImplementPresence`), not a
  runtime gap.
- claude's probe reads the same `<configDir>/projects` root that
  `Discover` enumerates, so the two verdicts cannot disagree. A
  `projects/` folder that exists but cannot be enumerated is a `Discover`
  error. An absent one stays quiet.

## Cancellation

Cancellation is fatal everywhere in capture:

- `Run` checks the context before each source and each session, and it
  checks every returned error with `errors.Is(err, context.Canceled)` or
  `context.DeadlineExceeded`. A cancellation is never a source failure or
  an item diagnostic.
- The store writes, the journal walk and cancellation abort the run as
  `internal.capture` (exit 4).
- On the explicit path, `checkPresence` checks `ctx.Err()` before the
  probe, and it checks the probe's own error with `isCancellation`. Both
  give `internal.capture`, the same verdict as cancellation inside the
  sweep. A network source's credential check can return context teardown,
  so this order matters. `TestCheckPresence` pins it.

## Config keys

Each `capture` key applies its own default when it is absent:
`auto_dismiss_noop` stays true, `exclude` stays empty and `<name>.auto`
stays off, even when the user wrote only one of them. A mistyped known
value is `validation.config` naming the key. An unimplemented source name
in `exclude`, or as a `capture.<name>` section, is an error that names the
value and the implemented set. Only a bare sweep reads these source keys,
so a `--harness` run does not report a bad name in them. Unknown scalar
keys stay silently ignored (P6).
