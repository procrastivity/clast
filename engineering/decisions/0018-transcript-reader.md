# Sources read transcript events through an optional interface

## A new `TranscriptReader` interface sits beside `TranscriptRenderer`

A format survey of the live journal showed what the view must handle:

- 180 transcripts and 348 subagent files. The largest file is 3.9 MB.
- About 25 record types. `attachment` is the most numerous, with 24,000 records.
- `tool_use` and `tool_result` blocks pair by id. Each appears 17,346 times.
- `subagents/agent-<id>.meta.json` holds a `toolUseId`. It links a subagent
  to the Agent call of its parent.

`source.TranscriptRenderer` returns only `Role` and `Text`. It drops tool
calls, thinking, sidechains, and meta records. That output is too thin for
this view.

The Matter added the optional interface `source.TranscriptReader`. It has these
methods:

- `TranscriptFormats`
- `ReadTranscript(io.Reader) ([]Event, error)`
- `ListSubagents(sessionDir) ([]Subagent, error)`

`registry.LookupTranscriptReader(format)` resolves a reader by
`transcript.format`. This is how the registry resolves a renderer.

The alternative was to parse claude-jsonl inside `analyzeverb`. That would
put source-specific knowledge in a verb. The seam keeps it in the source.
`show --transcript` is unchanged and still uses `TranscriptRenderer`.
