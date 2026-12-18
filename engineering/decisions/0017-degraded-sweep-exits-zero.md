# ADR-0017: A source failure is a disclosure, never a failed sweep

**Status**: accepted

**Date**: 2026-10-08

**Decision-Makers**: Beau Simensen (owner)

## Context

A bare capture sweep walks several sources. One of them can fail as a
whole: its storage root cannot be enumerated, or its transport or auth
fails. Hook and cron runs read only the exit code. The recommended design
was a new exit-1 code, `capture.incomplete`, for a sweep that lost a
source.

## Decision

A source whose `Discover` cannot enumerate at all is collected as a
`SourceFailure`, and the sweep continues. One broken source never denies
another source's valid capture. The sweep discloses each failure and
still exits 0. `capture.incomplete` is rejected, not added.

`capture.Run` returns `([]Captured, []Diagnostic, []SourceFailure,
error)`. The failure list is the disclosure:

- one `capture: <name>: <err>` line on stderr for each failed source
- an additive `unavailable` array in the `--json` payload, present only
  when a source failed

## Consequences

### Positive

- A broken or logged-out source never stops the capture of the others.
- Hook and cron runs stay quiet and successful on a degraded machine.

### Negative

- Exit 0 does not prove that every source ran. A caller that needs to
  know reads stderr or the `unavailable` array.

### Neutral

- The explicit path is different: `capture --harness <name>` on absent
  or failed storage exits 1 with `capture.source-unavailable`. An
  explicit request never implies successful work.
- Cancellation and journal-write failures stay fatal (`internal.capture`,
  exit 4). They are never folded into a source failure.

---

## Notes

- The full outcome table is in [Capture](../specs/capture.md) and the
  codes are in [Output and exit codes](../specs/output-and-exit.md).
- The probe that separates absent from present-but-empty storage is in
  [The capture selection policy](../specs/capture-policy.md).

## Amendments
