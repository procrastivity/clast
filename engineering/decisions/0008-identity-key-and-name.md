# ADR-0008: Identity, key and name are three things

**Status**: accepted

**Date**: 2026-09-11

**Decision-Makers**: Beau Simensen (owner)

## Context

clast's registry maps working folders to projects. A registry keyed by a
name breaks on a rename, a move or a fork. wip's tiers model solved this
problem, and clast ports it (see [ADR-0007](0007-port-and-diverge.md)),
re-targeted at journal files: a shared `project.json` per project and a
`clones.<machine>.json` per machine (see the
[journal store](../architecture/journal-store.md)).

## Decision

Identity, key and name are three different things. The mutable thing is
never the key, and the key is never the identity.

- A project's identity is its `id` (a ULID). Its lookup key is its
  **normalized remote**. `identity_remote` records which remote name was
  chosen, `origin` by default. A project with no remote is legal, and it
  has no key until adoption.
- A clone's identity is its `id`. Its key is its **git common-dir**, as
  `git rev-parse --path-format=absolute --git-common-dir` gives it. That
  value is the same from any subfolder and any linked worktree.
- Slug and label are names: mutable, human, never keys. A slug rename is
  a folder rename plus a field edit. Nothing else moves, because sessions
  reference the project by recorded facts, not by a live lookup.

The normalized remote is the key that `remotekey.Normalize` gives:
`<host>/<path>`. It has no scheme, no userinfo, no port and no trailing
`.git`. The host is lowercased, and the path case is kept.

## Consequences

### Positive

- A rename, a move or a fork does not corrupt the registry.
- A clone resolves from any subfolder or worktree with one lookup.

### Negative

- A project with no remote cannot be matched by key until it adopts one.

---

## Notes

- Rejected: keep the slug as the key. That is exactly the conflation that
  wip's model exists to fix.
- Related to [ADR-0009](0009-refuse-over-guess.md),
  [ADR-0010](0010-worktrees-are-session-facts.md) and the
  [project registry](../specs/registry.md).

## Amendments

### 2026-12-17 - The key drops the port

The key was `<host>[:port]/<path>`: wip's rules dropped only the default
port of a scheme. Now the key is `<host>/<path>`, with no port. Self-hosted
GitLab often serves ssh on port 2222 and https on 443 for one repo, and
those two URLs must be one project. The accepted cost: two git servers on
one host, on different ports, now collide.

- A project written before this change can still store a key with a port.
  `registry.CurrentKey` reads every stored key through `remotekey.Rekey`
  before it compares it, so a legacy key still matches its clones. It
  never writes.
- `clast adopt` is the one explicit rewrite of a stored legacy key.
- When two or more projects have the same current key, that is a merge,
  and clast refuses it: `clast init` exits 3 with
  `refusal.remote-key-merge`, and `clast doctor` reports
  `advisory.remote-key-merge`.

See [remotekey usage](../implementation/remotekey-usage.md) and
[the project registry](../specs/registry.md).
