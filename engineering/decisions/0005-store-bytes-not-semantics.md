# ADR-0005: The journal stores a harness's bytes, not its semantics

**Status**: accepted

**Date**: 2026-09-11

**Decision-Makers**: Beau Simensen (owner)

## Context

Each harness writes transcripts in its own format, and the formats
change over time. clast must still read old captures after a harness
changes its format.

## Decision

The transcript copy in the journal is harness-native. The journal never
stores a harness's semantics, only its bytes. At capture, the source
computes every derived fact (counts, substantive, branch, timestamps)
again and writes it into `session.json`.

## Consequences

### Positive

- Old captures stay readable when a harness changes format, because
  clast extracted the facts that it needs while it still understood the
  format.
- The journal's own formats do not move when a harness format moves.

### Negative

- A source must be updated when its harness format drifts.

### Neutral

- Fixtures pin each understood format version (`internal/source/*/testdata/`).
  Drift fails the fixtures, and then the source adapts.

---

## Notes

- Related to [ADR-0004](0004-defer-the-cache.md) and the
  [session sources](../architecture/sources.md).

## Amendments

### 2026-12-22 - The capture verb computes `refs`

**Author**: Beau Simensen · **Approved by**: Beau Simensen

This amendment replaces "the source computes every derived fact" for one
fact. The capture verb computes `refs`, the forge links of a session. It
scans the raw bytes of the committed transcript copies, main and
subagent, so one scan serves every source's format. The source still
computes the facts that need the harness format. The journal still stores
the harness's bytes unchanged.
