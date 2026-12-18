# Constraints every source obeys

## Overview

These are verified harness facts. Every clast source, and every feature
that reads transcript content, must honor them
([Session sources](../architecture/sources.md)).

## Within a transcript, identity is the harness's entry id

claude and pi forks copy parent history verbatim, with identical entry
ids, into new sessions. Any clast feature that counts, diffs or dedupes
transcript content keys on the entry id, never on `(file, line)`.
Cross-session dedup of forked history is a consumer concern (wake's),
deliberately not the capture layer's.

## The verified constraints

1. **Fork dedup is by entry id.** claude `--fork-session` and pi
   `--fork` copy parent history verbatim with identical entry ids into
   the new transcript. Dedupe by the harness's entry id, never by
   `(file, line)`.
2. **cursor is a snapshot source.** Its JSONL is regenerated whole on
   resume (the next submit erases the interactive `turn_ended` marker),
   and it never contains tool results. Treat it as a whole document with
   rewrite awareness, never tail it
   ([Session sources](../architecture/sources.md)).
3. **opencode has no per-session files.** The only sane cursor is the
   `event` table's gapless `seq` (or the server's SSE bus). Any
   "storage tree of JSON files" assumption is dead. It is a
   sqlite-export source.
4. **Parsers are version-scoped.** Every parser pins the tool version it
   was verified against. A source that outlives that version
   re-verifies; it does not assume. Fixtures fail first
   ([ADR-0005](../decisions/0005-store-bytes-not-semantics.md)).
5. **Blocked-on-permission is invisible in every persisted
   transcript.** A pending prompt leaves no trace on disk (hooks are
   the only evidence). clast's captured facts must not pretend to know
   turn state beyond what the transcript carries.
6. **Transcripts contain secrets.** Whatever was pasted or printed is
   in the file, and captures inherit it. clast's journal is local and
   user-owned, in the same trust domain as the originals. This is
   recorded, not mitigated ([Scope and non-goals](../product/scope.md)).
