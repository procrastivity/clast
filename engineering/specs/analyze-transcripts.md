# The analyze transcript view

**Date**: 2026-09-29

**Status**: implemented

## Overview

While `clast analyze` serves, each session has a transcript page at
`/t/<session-id>`. It shows the full conversation, with tool calls
folded, and links each subagent transcript. Transcripts exist only in
serve mode: the `--out` file holds no transcript content.

The page reads the captured transcript through the session source's
structured reader ([ADR-0018](../decisions/0018-transcript-reader.md)),
so the verb holds no knowledge of a harness format.

**Related Documents**:

- [The analyze verb](analyze.md): the window, serve mode and the
  overview page
- [ADR-0018](../decisions/0018-transcript-reader.md): the reader seam
- [Session sources](../architecture/sources.md)
- [Output and exit codes](output-and-exit.md): the `analyze.*` codes

## Behavior

### Transcripts are serve-only

The owner decided on 2026-09-29 that transcripts exist only while
`clast analyze` serves. `--out` still writes one static file, and that
file holds no transcript content.

Each session card links to `/t/<session-id>` when the session's
`transcript.lines` is greater than zero. A static file cannot follow the
link, so the card also shows a hint: the transcript needs the server.

The served overview and the `--out` file stay byte-identical
([The analyze verb](analyze.md)). So both outputs carry the link and the
hint. A small script removes the hint when the page does not load from a
`file:` URL. The check runs on the client only: the server sends the same
bytes.

### Lookup scope

The handler gathers the window on each request, as the overview does,
and finds the session in that window. So a transcript is reachable only
from a page the user could have clicked. A session outside the window
gives a 404 that names the window.

The overview `Session` supplies the header facts, because `session.json`
has no title. `GatherTranscript(sessionDir, sess, agentID)` takes that
`Session`:

1. It reads `session.json` and resolves the reader for its
   `transcript.format` through `registry.LookupTranscriptReader`.
2. It lists the subagents with the reader's `ListSubagents`.
3. With an empty `agentID`, it reads the session's transcript artifact
   (`transcript.artifact`, default `transcript.jsonl`) and fills the
   subagent list. With an `agentID`, it reads that subagent's file.

`Session` carries an unexported `dir` field, set from
`journal.SessionDir`. No template can read it, and a test asserts that no
path appears in the overview.

## Data Schema

### The event model

`ReadTranscript` returns source-agnostic `Event` values. The kinds are:

- `prompt`
- `assistant`
- `thinking`, with `Redacted` set when the block has no readable text
- `tool_call`, which holds its paired `ToolResult`
- `tool_result`, only for a result with no call
- `meta`, with a `Label` that names the sub-kind

Every record that is not conversation becomes `meta`. The label keeps the
sub-kind, so the page can show what it hid. Meta records far outnumber
prompts (a survey of a live journal counted 42,706 meta events against
1,100 prompts), so the page hides meta by default.

### The claude reader's rules

The claude reader (`internal/source/claude/read.go`) classifies records
with four rules:

1. Results pair to calls by `tool_use_id`. An unpaired result becomes an
   orphan `tool_result` event.
2. Thinking with a signature and no text is `Redacted`. Most thinking
   blocks in real data are (4,537 of 5,088 in the survey). The page folds
   them into one muted line.
3. An injected user turn is `meta`, not a prompt. This covers `isMeta`
   records and non-human origins such as `task-notification`, `peer` and
   `auto-continuation`. The label is `user:<origin>` or `user:meta`, and
   the text stays.
4. The reader drops a repeated `uuid` of a `user` or `assistant` record.
   Other record types are not checked. Forked history repeats records
   ([Constraints every source obeys](source-constraints.md)). The rule
   matches the identity rule in `scan.go`.

Each real assistant entry holds one block, so one event per block needs
no merging. Main transcripts hold no sidechain entries. Subagent files
are all sidechain, and the reader keeps them.

A bad JSON line is skipped. A line over 16 MiB stops the scanner; the
reader then returns the events read so far with the error.

### Subagents

`Subagent` holds `ID`, `Path`, `AgentType`, `Description` and
`ToolUseID`. `Path` is relative to the session directory.

`ListSubagents` sits on the reader because the subagent layout is
specific to each source. claude reads `subagents/agent-<id>.jsonl` and its
`.meta.json`, whose `toolUseId` links the subagent to the Agent call of
its parent. A missing or bad meta file still lists the transcript, with
empty fields. The amp, devin and pi readers return no subagents: amp
exports carry no subagent transcripts, devin's subagents are chains in
the same export, and pi writes none.

The Agent call on the parent page links to `/t/<id>/agents/<agent-id>`.
The subagent page links back to `/t/<id>#call-<tool-id>`.

### The URL scheme

All paths are absolute and use `url.PathEscape`:

| Helper | Result |
| --- | --- |
| `TranscriptURL` | `/t/<id>` |
| `AgentURL` | `/t/<id>/agents/<agent-id>` |
| `OverviewURL` | `/#s-<id>` |
| `CallAnchor` | `call-<tool-id>` |

## Rendering

The page template is `assets/analyze/transcript.html`. A user can
override it, as with `index.html`.

- Prompts and assistant turns show as markdown prose.
- Thinking and each tool call sit in a closed `<details>`. The summary
  line names the tool and a digest of its most telling input. A digest
  holds at most 120 runes.
- Meta records are hidden. A hidden `#showmeta` checkbox and sibling CSS
  toggle them, so the toggle needs no script.

### Output caps

The page caps every tool result and every pretty-printed input at 200
lines or 20 KiB. A note marks each cut, and the cut is safe for UTF-8.
The caps apply to inputs too, because a `Write` call carries a whole
file. Without caps, one result can swamp the page.

### Markdown safety

The only `template.HTML` in the package comes from `markdownHTML`. It
escapes the text first, then adds markup for a small subset. It links
`http` and `https` URLs only. Transcript text is untrusted, so no other
path may emit raw HTML.

## Edge Cases

### Routes are parsed by hand

The handler reads the route from `EscapedPath`. It does not use the Go
1.22 `ServeMux` patterns, because the mux has two behaviors this view
cannot accept:

- It answers a cleaned path such as `/t/x/agents/../../etc` with a 301
  redirect.
- It decodes `%2f` inside a wildcard.

With hand parsing, the handler sees the raw segments and can refuse them.

### Path safety

- The handler refuses an id that is empty, `.` or `..`.
- It refuses an id that holds a slash, a backslash or a NUL byte after
  unescaping.
- It never joins the agent id into a path. It matches the id against the
  list from `ListSubagents` and uses the `Path` that the list returns.
- It refuses a listed `Path` that leaves the session directory
  (`filepath.IsLocal`).

## Error Handling

| Condition | Response |
| --- | --- |
| A malformed `/t/` path | 404 |
| Session outside the window | 404 that names the window |
| `analyze.agent-not-found` | 404 |
| The read failed before any event | 500 |
| A clean read of an empty transcript | 200 with no events |
| Partial read | 200 with a warning banner |
| Other failure (`analyze.transcript-unavailable`, for example no reader for the format) | 500, logged |

A partial read renders what it got. The banner text is generic, and the
handler logs the real error.

## Tests

- `TestAnalyze_Overview_CarriesNoTranscriptContent` puts a marker in a
  prompt, a tool result and a thinking block. The marker never appears in
  `/` or in the `--out` file, and it does appear at `/t/<id>`. The marker
  sits in the second prompt, because the first prompt feeds the session
  title. `/` still equals the `--out` file byte for byte.
- `TestAnalyze_Serve_TranscriptPagesEndToEnd` drives the transcript and
  subagent routes through the built binary.
- `TestGatherAndRenderTranscript_Large` uses a generated transcript of more
  than 3 MB with 2,000 tool pairs. The output is smaller than the input,
  it shows 200 truncation notes, and no `<pre>` block exceeds 200 lines or
  40 KB of escaped bytes. The repo uses neither `testing.Short` nor timing
  assertions, so the test has none.

## Revision History

- 2026-09-29: transcript pages, subagent pages and the reader seam.
