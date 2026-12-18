# Constraints every source obeys

- **M14 — within a transcript, identity is the harness's entry id.**
  Verified constraint (SOURCES.md §4): claude and pi forks copy parent
  history verbatim with identical entry ids into new sessions. Any
  clast feature that counts, diffs, or dedupes transcript content keys
  on entry id, never on `(file, line)`. Cross-session dedup of forked
  history is a consumer concern (wake's), deliberately not the
  capture layer's.

1. **Fork dedup is by entry id.** claude `--fork-session` and pi
   `--fork` copy parent history verbatim with identical entry ids into
   the new transcript. Dedupe by the harness's entry id, never by
   `(file, line)`. → M14.
2. **cursor is a snapshot source.** Its JSONL is regenerated whole on
   resume (the interactive `turn_ended` marker is erased by the next
   submit) and never contains tool results. Treat as whole-document
   with rewrite awareness, never tail. → M13.
3. **opencode has no per-session files.** The only sane cursor is the
   `event` table's gapless `seq` (or the server's SSE bus). Any
   "storage tree of JSON files" assumption is dead. → M13
   sqlite-export.
4. **Parsers are version-scoped.** Every note pins the tool version it
   verified against; a source that outlives that version re-verifies,
   it does not assume. Fixtures fail first (M10's containment).
5. **Blocked-on-permission is invisible in every persisted
   transcript.** A pending prompt leaves no trace on disk (hooks are
   the only evidence). clast's captured facts must not pretend to know
   turn state beyond what the transcript carries.
6. **Transcripts contain secrets.** Whatever was pasted or printed is
   in the file; captures inherit that. (clast's journal is local and
   user-owned, same trust domain as the originals — recorded, not
   mitigated, in v1.)
