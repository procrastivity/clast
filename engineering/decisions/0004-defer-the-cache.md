# ADR-0004: Defer the cache, and keep every query fact in JSON

**Status**: accepted

**Date**: 2026-09-11

**Decision-Makers**: Beau Simensen (owner)

## Context

Files are the truth in clast, and a derived cache is allowed. A query
index would make queries faster. But a cache that ships before its truth
layer settles makes the schema hard to change.

## Decision

clast ships no query cache. It answers every query with a walk of
`sessions/` that parses the small JSON documents. For a realistic corpus
(thousands of sessions), a Go tree walk is fast enough for interactive
use. Only the verbs that show turns open a transcript.

The constraint that comes with this decision: nothing in the truth layer
may assume that it is the only reader. Every fact that a query needs must
be in `session.json` or `curation.json`. No query fact comes from a new
read of the transcript. So a later SQLite index (modernc, per C1.1) at
`$XDG_CACHE_HOME/clast/index.db` can be built from the JSON documents
alone, and deleted at any time.

## Consequences

### Positive

- The record schema can change without a cache migration.
- A later index needs no transcript parsing.

### Negative

- Every query pays for a full tree walk.

### Neutral

- `$XDG_CACHE_HOME/clast/` holds private caches that are not a query
  index: the retro summary cache (`retro/`) and the amp scan checkpoints
  (`amp/`).

---

## Notes

- Rejected: ship the index in v1. Rejected until a walk is measurably
  slow.
- Related to [ADR-0001](0001-the-tree-is-the-log.md) and
  [ADR-0005](0005-store-bytes-not-semantics.md).

## Amendments

### 2026-12-22 - Two query facts come from other files

**Author**: Beau Simensen · **Approved by**: Beau Simensen

This amendment replaces "Every fact that a query needs must be in
`session.json` or `curation.json`." and "can be built from the JSON
documents alone". Two facts live elsewhere in the session directory:

- `title` is read from the frontmatter of `entry.md`.
- `subagents` is a count of the `subagents/*.meta.json` files.

So a later index must read those too. The rest of the rule stands: no
query fact comes from a new read of the transcript.
