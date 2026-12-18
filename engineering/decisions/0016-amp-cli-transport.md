# ADR-0016: The amp CLI is the whole transport

**Status**: accepted

**Date**: 2026-10-09

**Decision-Makers**: Beau Simensen (owner)

## Context

amp keeps its threads on its server. The local state folder holds only a
pointer, so clast must fetch each thread over the network
([Session sources](../architecture/sources.md)). clast could speak to
amp's server itself, or it could drive the amp CLI. A network source must
also never prompt and never run a login flow, because hook and cron runs
are non-interactive.

## Decision

`internal/source/amp` never speaks HTTP itself. The amp CLI is the whole
transport:

- Discovery runs `amp threads search` (windowed, `-n 100 --json`) plus one
  `threads list --include-archived --limit 500 --json` corroboration
  pass.
- Capture runs `threads export <id>` and stores the bytes verbatim.

The CLI uses its own auth ambiently: `AMP_API_KEY`, or whatever stored
credential the harness already has. clast injects nothing into the
environment of the CLI.

## Consequences

### Positive

- clast holds no amp credential and no auth code. The harness's own
  login stays the only login.
- The artifact is exactly what `threads export` gives, so clast never
  re-encodes amp's format.

### Negative

- Every call costs a process start, and each is bounded by a per-call
  budget. The budgets and the bounds of the sweep are in
  [The amp source](../specs/amp-source.md).
- `threads search` truncates at 100 rows with no cursor, so complete
  enumeration needs subdivision (see the spec).

### Neutral

- The CLI's exit and stderr are the only error signal. clast classifies
  auth-flavored stderr as a real error that fails closed fast, with no
  prompt and no retry.

---

## Notes

- Related to [ADR-0017](0017-degraded-sweep-exits-zero.md): an auth
  failure of the CLI in a sweep is a disclosed source failure.
- The capture selection rules that gate a network source are in
  [Capture](../specs/capture.md) and
  [The capture selection policy](../specs/capture-policy.md).

## Amendments
