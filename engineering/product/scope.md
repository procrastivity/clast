# Scope and non-goals

| # | Decision |
|---|---|
| S1 | Fresh start: new store starts empty; the old bash journal is never migrated or touched. |

- No import from the old journal (S1). The bash tool keeps serving it
  until cutover; afterwards it is an archive on disk.
- No standalone entries (entries are session-bound; a "note to the
  journal" without a session is a breadcrumb).
- No separate stores for promoted decisions/common-issues/workflows
  (still folded into entry bodies; old Q7 stays deferred).
- No sync engine, no conflict resolution beyond doctor warnings (§5).
- No slug-rename/history-rewrite tooling (old `migrate-slug.sh` has no
  successor until a rename actually hurts).
- **v1 sources: claude primary; pi and devin secondary.** claude
  lands first; pi (file-tail; transcript-tail adapter + duo
  `runtime/pi` to port) and devin (sqlite-export; duo `runtime/devin`
  forest walk; correlation via its global sessions.db
  `working_directory` column) follow after claude seals, before 1.0 —
  they are also the proof that M12's registry and M13's two main
  postures hold beyond one case. Deferred: codex, opencode (the TS
  `OpenCodeHub` is the spec), cursor, hermes. amp is excluded, not
  deferred (network source). **Constraint carried:** nothing in the
  truth layer, the query verbs, or the cache design may assume
  Claude-shaped transcripts or uuid-shaped session ids — M11/M13 are
  load-bearing from v1 even while claude is the only sealed source.
  *[Amended 2026-10-08, source-capture-policy BDS-261 (owner call):
  amp is no longer excluded — it joins as the network-posture source
  under the §7 capture-selection contract (opt-in sweep inclusion via
  `capture.amp.auto`, explicit-request authorization via
  `capture --harness amp`, no prompts anywhere). Its Matter (BDS-262)
  owns transport mechanics, account scope, checkpoints, transcript
  format, and budgets; the shared contract owns only selection,
  authorization, the absent-vs-failed distinction, disclosure, and
  reader independence. pi and devin stay the secondary v1 sources;
  codex, opencode, cursor, and hermes stay deferred.]*
- Secret redaction at capture (deja-vu does this at index time) — the
  journal stays in the same trust domain as the originals; recorded
  in SOURCES.md §4, revisited only if captures ever leave the
  machine.
