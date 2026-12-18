# ADR-0010: Worktrees are session facts, not registry rows

**Status**: accepted

**Date**: 2026-09-11

**Decision-Makers**: Beau Simensen (owner)

## Context

Agents often work in linked git worktrees, and some agents create their
own. clast must tell sessions from different worktrees apart. wip keeps
a third registry tier for worktrees.

## Decision

The registry has two tiers: Project and Clone. A worktree is a fact of
each session, not a registry row.

Capture resolves the clone by its common-dir, which is the same in every
worktree. Then it records `worktree` and `branch` in `session.json`.
`worktree` is `""` for the main worktree. For a linked worktree it is
git's worktree name: the basename of the `git worktree add` path, not the
branch.

## Consequences

### Positive

- `worktree` and `branch` always tell apart sessions from different
  worktrees of one clone, including worktrees that an agent created.
- clast keeps no state per worktree, so it needs no worktree tier.

### Neutral

- Identity is never the path, so the registry acts that came later
  (remote adoption, relink of a moved clone, relabel) needed no
  migration.

---

## Notes

- Related to [ADR-0008](0008-identity-key-and-name.md) and the
  [project registry](../specs/registry.md).

## Amendments

### 2026-09-14 - The registry acts shipped

The decision deferred three registry acts. They shipped as top-level,
human-only verbs:

- `clast adopt` records a keyless project's identity remote. It also
  rewrites a legacy remote key (see
  [ADR-0008](0008-identity-key-and-name.md)).
- `clast relink <clone>` re-points a moved clone at its new folder, with
  the same id.
- `clast label <new-label>` renames the current clone's label.

`clast doctor` offers `clast adopt` and `clast relink` in its findings.
See the [project registry](../specs/registry.md).
