# ADR-0006: A session is its harness and native id

**Status**: accepted

**Date**: 2026-09-11

**Decision-Makers**: Beau Simensen (owner)

## Context

clast captures sessions from more than one harness. Native id formats are
local to each harness (claude uuid, codex uuidv7, hermes
`YYYYMMDD_HHMMSS_<8hex>`, …). No harness promises that its ids are unique
across harnesses.

## Decision

A session's identity is the pair `(harness, native id)`. The harness is a
first-class part of identity. clast records it in `session.json` and in
the session folder name, `<harness>-<native-id>`. Every query key and
cache key carries the pair.

## Consequences

### Positive

- Ids from two harnesses never collide.
- The tree describes itself to a human and to doctor.

### Negative

- Session locators are longer (see [locators](../specs/locators.md)).

---

## Notes

- Rejected: bare `<native-id>` folders, with the harness only in
  `session.json`. The explicit prefix costs nothing and makes the tree
  self-describing.

## Amendments
