# ADR-0001: The tree is the log

**Status**: accepted

**Date**: 2026-09-11

**Decision-Makers**: Beau Simensen (owner)

## Context

clast must answer "what has been captured". A central manifest beside the
session files would be a second source of truth. It needs append and
dedupe machinery, and a corrupt manifest needs a rebuild step. The word
"manifest" is also reserved by the toolsmith contract (C3.5).

## Decision

There is no manifest. The `sessions/` tree answers "what has been
captured". Every query walks the tree, or a cache derived from it (see
[ADR-0004](0004-defer-the-cache.md)).

## Consequences

### Positive

- There is no central file to corrupt.
- There is no append or dedupe machinery, and no rebuild step. `clast
  doctor` has no `--fix` flag for one.
- The C3.5 name collision does not occur.

### Negative

- A "what changed since" query must walk the tree. It cannot read a log.

---

## Notes

- Rejected: an append-only event log beside the tree for cheap "what
  changed since" queries. It brings back a second source of truth. If
  incremental queries ever matter, the cache is the place for them.
- Related to [ADR-0004](0004-defer-the-cache.md) and the
  [journal store](../architecture/journal-store.md).

## Amendments
