# The analyze verb

**Date**: 2026-09-28

**Status**: implemented

## Overview

`clast analyze [<day>]` shows a window of the journal as one HTML page:
the days, their sessions with entries and cached retro summaries, and
their breadcrumbs. It serves the page by default, or writes it to one
file with `--out`. It never calls the LLM.

Each session card links to the session's transcript page, which only the
server can show: see [The analyze transcript view](analyze-transcripts.md).

**Related Documents**:

- [clast CLI](../reference/cli.md): the flags, and why `analyze` is a
  top-level verb of kind plumbing
- [Output and exit codes](output-and-exit.md): the `analyze.*` codes
- [ADR-0013](../decisions/0013-shapes-one-flow-two-forms.md): its
  2026-09-28 amendment records that analyze reads the retro summary
  cache
- [The analyze transcript view](analyze-transcripts.md)

## Behavior

### The window

The default window is the seven days that end today: `<day>` defaults to
`today`, and `--since` defaults to `-6d`. Retro defaults to one day,
`yesterday`. The difference is deliberate: an explorer browses a stretch
of days, and a retro renders one day.

`--since` is a real flag default, not a special case:

- `clast analyze 2026-09-20` shows the seven days that end on the 20th.
- `--since -0d` shows one day.

### Serve mode

Without `--out`, the verb serves the page:

1. It binds `--addr` (default `127.0.0.1:0`) with the standard library
   `net/http`.
2. It prints the bound URL to stdout. With `--json`, it prints one
   `{"url": ...}` line.
3. It blocks until the user stops it.

The verb never opens a browser. The URL is the interface. On a remote
host, the user forwards the port.

The handler gathers the window again on every page request, so a reload
always shows the current journal and cache. It answers `/` (the
overview) and the transcript routes under `/t/` only. Any other path is
a 404. It accepts `GET` and `HEAD` only; any other method gets a 405
with `Allow: GET, HEAD`. Every page carries `Cache-Control: no-store`.

The root command context is not signal-aware: `ExecuteC` receives
`context.Background()`. So serve mode wraps the context in
`signal.NotifyContext` for `SIGINT` and `SIGTERM`. A stop shuts the
server down with a 5-second grace period, and the verb exits 0. The
server sets a `ReadHeaderTimeout` of 10 seconds.

### `--out` mode

`--out file.html` writes the page to one static file and exits. It
writes a temporary file and renames it, so a reader never sees half a
page. No shared atomic-write helper exists, so the verb has its own.

On success it prints `wrote <path>`. With `--json`, it prints
`{"out": ..., "window_start": ..., "day": ...}`. With `-v`, one stderr
line gives the window, the day count, the session count and the count of
unsummarized sessions.

`--out` and `--addr` are mutually exclusive. Cobra enforces this with
`MarkFlagsMutuallyExclusive`, so the rule applies only when the user sets
both flags.

### One render path

`renderPage` is the single render path: the serve handler and the `--out`
writer both call it. So the served overview and the `--out` file are
byte-identical for one window.
`TestAnalyze_Serve_MatchesOutAndStopsOnSIGINT` compares the two and
requires equal bytes.

### Summaries come from the cache only

Analyze never calls the LLM. It reads summaries from the retro cache
under `$XDG_CACHE_HOME/clast/retro/` and never writes it. A session with
an entry but no cached summary shows "not summarized — run
`clast retro <day>`". A missing `llm.model` setting makes every lookup
miss: the page shows the hint, and the verb does not fail. Retro never
summarizes a noise session, so the hint never clears for a noise session
that has an entry.

## Data Schema

### The retro cache key

Analyze must compute the same cache key as retro. It does not import the
retro verb form (`retroverb`), so the cache code lives in
`internal/retrocache`, below both verbs. It holds `Dir`, `Fingerprint`,
`Get`, `Put`, `Entry`, `EntryFor` and `EntryKey`.

Analyze does import the plumbing document package `verbs/retro`, for the
sessions of the window. The package it must not import is `retroverb`.

- `Entry` takes plain fields, not a retro row type. Retro and analyze both
  build it with `EntryFor`, so the two verbs cannot key one session
  differently. Retro renders its real prompt and its key from the same
  `Entry`.
- `EntryKey` blanks the project before it fingerprints the rendered
  retro-summary prompt pair. So one summary serves a session in any
  project, and a session whose project is backfilled later keeps its
  cached summary.
- `Day` is always the session's own day. Retro's `{{day}}` is the top day
  only for a single-day window, and there the session's day equals the
  top day. So analyze keys an entry without knowing retro's window.
- The model comes from `llm.ConfiguredModel`. It reads the same config as
  the LLM client but needs no `base_url` and no API key. Its value equals
  the model retro sends.

`TestEntryKey_IsFingerprintOfBlankedPair` and `TestEntryKey_IgnoresProject`
pin this key. `TestAnalyze_FindsSummariesRetroCachedInAnotherWindow`
seeds the cache with a real `clast retro` run against the LLM stub. It
then breaks the stub and clears the API key, and the `--out` run still
succeeds.

### The page model

The page model is in `internal/verbs/analyzeverb/page.go`. It holds raw
facts. Derived values, such as word counts and labels, are methods, so an
override template can reach them.

Word counts are `strings.Fields` over the raw markdown, markers included.
This keeps verbosity baselines comparable with counts taken before the
verb existed.

Gather converts times to local time before it builds the page. The
template formats them in the zone they carry. Breadcrumb days use
`cutoff.DayOf` on the original timestamp, then `.Local()` for display.

## Rendering

`html/template` renders the nav, the overview, and every session and
breadcrumbs view on the server. The page works without script. Views
switch on the CSS `:target` selector, and the default view is the
overview. The only script on the overview highlights the active nav
link, and removes the transcript hint when the page does not load from a
`file:` URL (see [The analyze transcript view](analyze-transcripts.md)).

Anchors:

- Each session has `#s-<session-id>`. The transcript page links back to
  it, so do not rename it without the transcript view.
- Each day with breadcrumbs has `#crumbs-<day>`.

The template is `assets/analyze/index.html`. The build embeds it, and a
user can override it with a file under `$XDG_CONFIG_HOME/clast/` (the
[asset chain](../decisions/0011-assets-resolve-live.md)). `Render`
executes into a buffer first, so a template error gives
`analyze.page-unavailable` and never a half-written page.

Entry and summary markdown converts to HTML in `markdown.go`. It cuts out
code spans before bold and link handling, so markup inside backticks
stays literal. A card does not point at the harness's original
transcript file: the journal holds its own copy.

## Error Handling

| Condition | Result |
| --- | --- |
| `--addr` cannot bind | `analyze.listen-failed` |
| `--out` cannot be written | `analyze.write-failed` |
| The template fails | `analyze.page-unavailable` |
| `--out` and `--addr` both set | usage error from Cobra |
| A gather or render error in serve mode | a plain-text 500, and one line on stderr |

## Implementation Notes

`analyze` is top level with kind plumbing ([clast CLI](../reference/cli.md)).
The generated skill table lists `clast plumbing …` verbs only, so
`skilltable_test` names `analyze` in `nonPlumbingVerbs`: the test then
proves the table never lists it.

## Revision History

- 2026-09-28: the verb, the window, serve and `--out` modes, and the
  shared retro cache key.
- 2026-09-29: transcript routes under `/t/`
  ([The analyze transcript view](analyze-transcripts.md)).
