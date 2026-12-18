# ADR-0003: The journal has its own default location

**Status**: accepted

**Date**: 2026-09-11

**Decision-Makers**: Beau Simensen (owner)

## Context

clast starts with an empty journal (see [scope](../product/scope.md)). An
older bash tool kept its journal at `~/.claude/journal`. That tool
predates the `journal.json` schema marker, so it would read a clast tree
as garbage. Two writers in one folder would mix their stores.

## Decision

clast keeps its journal at its own default location,
`$XDG_DATA_HOME/clast/journal`. When `XDG_DATA_HOME` is not set, the
default is `~/.local/share/clast/journal`. clast never touches
`~/.claude/journal`.

The config key `journal_dir` moves the journal, for example to a synced
path such as `~/Sync/clast/journal`. The value must be a string. It can be
absolute, or start with `~/` (or be `~`), which expands against `$HOME`.
After expansion it must be absolute: clast refuses a relative path, so
the location never depends on the current folder. An empty value means
the default.

The env variable `CLAST_JOURNAL_DIR` overrides both. It is a test seam
only (C2.6). Production installs set `journal_dir` instead.

## Consequences

### Positive

- The old tool and clast never write the same store.

### Negative

- A user who wants a synced journal must set `journal_dir`.

---

## Notes

- Rejected: keep `~/.claude/journal` and rely on the schema marker to keep
  the tools apart. The old tool predates the marker and would scan the new
  tree as garbage.
- The key is listed in the [configuration](../reference/configuration.md)
  reference.

## Amendments
