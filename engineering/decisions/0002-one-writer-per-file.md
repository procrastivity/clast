# ADR-0002: One writer per file

**Status**: accepted

**Date**: 2026-09-11

**Decision-Makers**: Beau Simensen (owner)

## Context

Users sync the journal between machines with their own tools (syncthing,
git, iCloud). Files that two machines write at the same time do not merge
well, and clast does not run the sync.

## Decision

No two machines ever write the same file. clast promises this write
discipline, by construction, and nothing more:

- Only the machine that the session ran on writes `session.json` and
  `transcript.jsonl`. The live transcript exists only on that machine.
- The machine that curates writes `curation.json` and `entry.md`. That
  machine can be different from the capturer, but a session is curated in
  one sitting. Concurrent curation of one session on two machines is user
  error, and the conflict copy of the sync tool is an acceptable result.
- Breadcrumb files carry the machine name in the file name, so appends
  never collide. Readers glob `YYYY-MM-DD.*.jsonl`.
- clast writes `projects/<slug>/project.json` when it creates the project,
  and rarely after (slug rename, remote adoption). Each machine keeps its
  clone registrations in its own `clones.<machine>.json` (see the
  [journal store](../architecture/journal-store.md)). The only remaining
  conflict window is two machines that create the same project at the
  same time. That is rare, and a person can merge the conflict copy by
  hand.

The journal is sync-friendly because of this single-writer discipline,
not because of clever merges. clast guarantees these facts:

- Every write is atomic (temp file and rename). A sync tool never sees a
  torn document.
- No two machines append to one file.
- All truth is plain files. A person can always inspect and resolve a
  conflict copy by hand.
- The cache never lives inside the journal. A sync of the journal folder
  syncs exactly the truth.

## Consequences

### Positive

- Any file-level sync tool works. clast needs no merge logic.

### Negative

- Two machines that create the same project at the same time can leave a
  conflict copy that a person must merge.

### Neutral

- clast does not run the sync, does not merge anything automatically and
  does not detect conflict copies. `clast doctor` has no check for
  `*.sync-conflict*` files today. Such a check would be a doctor finding,
  not a rule of the model.

---

## Notes

- Related to [ADR-0001](0001-the-tree-is-the-log.md) and
  [ADR-0004](0004-defer-the-cache.md).

## Amendments

### 2026-10-09 - A network source can be captured on every machine

The amp source fetches threads from a server, so every machine can
capture the same `(amp, thread-id)`. The one-writer premise does not hold
verbatim for it. The decision stands: a conflict copy is acceptable, as
above. The artifact is the verbatim export, byte-identical for one
revision on any machine, so concurrent captures cannot diverge on
content; `session.json` differences are provenance and machine-local
correlation. See the limits in [The amp source](../specs/amp-source.md).

### 2026-12-22 - Breadcrumb appends are not atomic renames

**Author**: Beau Simensen · **Approved by**: Beau Simensen

This amendment replaces "Every write is atomic (temp file and rename). A
sync tool never sees a torn document." That is true of every document
that clast writes whole. It is not true of a breadcrumb: `breadcrumb`
appends one line to this machine's own file, with a plain append. A sync
tool can see that file before the last line is complete. The one-writer
rule is unchanged, because no other machine appends to the file.
