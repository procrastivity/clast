# ADR-0009: The label ladder, and refuse over guess

**Status**: accepted

**Date**: 2026-09-11

**Decision-Makers**: Beau Simensen (owner)

## Context

Each clone of a project needs a label that is unique within the project.
An automatic suffix such as `-2` makes the label depend on registration
order. A resolver that guesses between candidates hides mistakes.

## Decision

The default label is the clone folder's basename. When it collides
within the project, clast tries the parent folder's name, then
`<basename>-<parent>`, then **refuses**. clast never adds an automatic
suffix such as `-2`. The suggestion is a pure function of the path and
the set of taken labels, so registration order never changes the result.
clast also refuses a label that has the shape of an id, so a locator can
dispatch on its shape alone.

The same posture governs resolution everywhere: an ambiguous locator is
an error that names the candidates, never a guess.

## Consequences

### Positive

- Labels are predictable, and they do not depend on order.
- A wrong guess never reaches the journal.

### Negative

- A user must pick a label (`--label`) when the ladder runs out.

---

## Notes

- Related to [ADR-0008](0008-identity-key-and-name.md),
  [locators](../specs/locators.md) and the
  [project registry](../specs/registry.md).

## Amendments
