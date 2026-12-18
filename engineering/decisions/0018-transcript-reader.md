# ADR-0018: Sources read transcript events through an optional interface

**Status**: accepted

**Date**: 2026-09-29

**Decision-Makers**: Beau Simensen (owner)

## Context

The analyze transcript view shows a whole conversation: prompts, replies,
thinking, tool calls with their results, meta records and subagent
transcripts. A survey of a live journal (2026-09-29) showed what the view
must handle:

- 180 transcripts and 348 subagent files. The largest file was 3.9 MB.
- About 25 record types. `attachment` was the most numerous, with 24,000
  records.
- `tool_use` and `tool_result` blocks pair by id. Each appeared 17,346
  times.
- `subagents/agent-<id>.meta.json` holds a `toolUseId`. It links a
  subagent to the Agent call of its parent.

`source.TranscriptRenderer`, which `show --transcript` uses, returns only
`Role` and `Text`. It drops tool calls, thinking, sidechains and meta
records. That output is too thin for the view.

## Decision

Sources read structured transcript events through the optional interface
`source.TranscriptReader`, beside `TranscriptRenderer`. It has these
methods:

- `TranscriptFormats`
- `ReadTranscript(io.Reader) ([]Event, error)`
- `ListSubagents(sessionDir) ([]Subagent, error)`

`registry.LookupTranscriptReader(format)` resolves a reader by
`transcript.format`, the same way the registry resolves a renderer. A
verb that needs structured events asks the registry. It never parses a
harness format itself.

We rejected parsing claude-jsonl inside the analyze verb. That would put
source-specific knowledge in a verb. The seam keeps it in the source.

## Consequences

### Positive

- Format knowledge stays in each source package
  ([Session sources](../architecture/sources.md)).
- A new source gets the transcript view by implementing the interface.
  claude, amp, devin and pi all implement it today.

### Negative

- Each source carries two read paths, the renderer and the reader.

### Neutral

- `show --transcript` is unchanged and still uses `TranscriptRenderer`.
- The interface is optional: a format with no reader gives
  `analyze.transcript-unavailable`.
- `ListSubagents` sits on the reader because the subagent layout is
  specific to each source. Sources with no subagent files return none.

---

## Notes

- Related to [ADR-0005](0005-store-bytes-not-semantics.md): the journal
  stores bytes, and the source turns them into meaning.
- The event model, the claude reader's rules and the routes are in
  [The analyze transcript view](../specs/analyze-transcripts.md).

## Amendments
