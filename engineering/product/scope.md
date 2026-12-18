# Scope and non-goals

## Sources

clast implements four sources:

- **claude** — the primary source (file-tail).
- **pi** — file-tail.
- **devin** — sqlite-export; correlation reads the `working_directory`
  column of its global `sessions.db`.
- **amp** — the network source. A bare sweep includes it only under the
  `capture.amp.auto` opt-in, and `capture --harness amp` authorizes one
  run. No capture path prompts ([Capture](../specs/capture.md)). The amp
  source owns its transport mechanics, account scope, checkpoints,
  transcript format and budgets. The shared capture contract owns only
  selection, authorization, the absent-versus-failed distinction,
  disclosure and reader independence.

pi and devin are also the proof that the source registry and the
file-tail and sqlite-export postures hold beyond one case
([Session sources](../architecture/sources.md)).

Deferred: codex, opencode (the TypeScript `OpenCodeHub` reader is the
spec), cursor and hermes ([Harness storage map](../reference/harness-storage.md)).

**Constraint:** nothing in the truth layer, the query verbs or the cache
design may assume Claude-shaped transcripts or uuid-shaped session ids.
Session identity ([ADR-0006](../decisions/0006-session-identity.md)) and
the per-storage-model capture postures
([Session sources](../architecture/sources.md)) carry this constraint.

## Non-Goals

- **No import from the old journal.** The journal started empty. clast
  never migrates or touches the journal of the bash tool that came before
  it ([ADR-0003](../decisions/0003-journal-default-location.md)).
- **No standalone entries.** Entries are session-bound. A "note to the
  journal" without a session is a breadcrumb.
- **No separate stores for promoted items.** Decisions, common issues and
  workflows stay folded into entry bodies as `##` sections.
- **No sync engine**, and no conflict resolution beyond doctor warnings
  ([ADR-0002](../decisions/0002-one-writer-per-file.md)).
- **No slug-rename or history-rewrite tooling** until a rename actually
  hurts.
- **No secret redaction at capture.** Transcripts contain secrets, and
  captures inherit them. The journal stays in the same trust domain as
  the originals ([Constraints every source obeys](../specs/source-constraints.md)).
  This is revisited only if captures ever leave the machine.
