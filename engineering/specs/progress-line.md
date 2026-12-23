# The progress line

**Date**: 2026-10-02

**Status**: implemented

## Summary

`retro`, `wake` and `brief` show a one-line status on stderr while they wait
on the LLM. The line shows only on a terminal. It reads the call phases from
the [LLM client](llm-client.md) observer.

`capture` shows the same line while it sweeps. A source names its work
through `source.ReportPhase`, which feeds `Reporter.Phase`.
`Reporter.Println` prints a full line without tearing the status line.

## The reporter

`progress.New(streams, flags)` returns a `*Reporter`. `WithReporter` and
`FromContext` carry it in the `context.Context`. So `Summarize`, `RunAuto`,
`RunInteractive` and `Synthesize` need no reporter parameter.

Every method of `*Reporter` is safe on a nil receiver. `New` returns nil when
progress is off, and also for nil streams or a nil `streams.Err`. A verb
never checks for nil.

`Reporter.Observer()` returns an `llm.Observer` that only updates state under
a mutex.

## When the line shows

`New` returns a reporter only when all of these are true:

- `--json` is not set.
- `TERM` is not `dumb`.
- `streams.Err` is an `*os.File` whose `Stat()` mode has `os.ModeCharDevice`.

`--verbose` does not override any of these rules. A user who sends stderr to a
file and passes `--verbose` gets no status lines. The e2e tests run the binary
with stderr in a `bytes.Buffer`, so the reporter is off there.

The check uses the standard library, and clast takes no `golang.org/x/term`
dependency for it. A character device is not always a terminal: `/dev/null`
is one, so `2>/dev/null` turns the reporter on. It then writes harmlessly to
`/dev/null`. A fix for the width limit below would need `x/term` or a
`TIOCGWINSZ` call, so this choice can come back.

## One line, redrawn in place

The line is `<frame> <label> · <phase> · <elapsed>`. The frame is a braille
spinner. The line starts with `\r\x1b[K` and has no newline.

- `Status` draws one frame at once, under the mutex, so a short wait still
  shows a line.
- A goroutine redraws the line every 100 ms. It starts on the first `Status`
  and runs until `Stop`.
- `Clear` only stops the drawing. It does not end the goroutine, so a verb can
  alternate `Status` and `Clear` with no goroutine churn. Every verb that
  builds a reporter must `defer Stop`.
- `Stop` closes the quit channel once. It waits for the goroutine outside the
  mutex, and it does not wait when the goroutine never started.
- `Status` resets the phase and the delta count on every call, also when the
  label is the same.
- The reporter ignores an unknown `llm.Phase`.

## A verb clears the line before it prints anything

Each verb calls `Clear` before any output on the same stream and before any
error return. The cleared line is `\r\x1b[K`, so the next write starts on a
clean row. Without `Clear`, a diagnostic lands on the status line.

## Phase text and the character count

The phase shows after the label:

- `thinking` shows for reasoning deltas.
- `receiving` shows a character count (`receiving · 1985 chars`) once Delta
  events arrive. A JSON reply shows `receiving` without a count.
- `retrying in 4s (2/3)` shows between attempts.
- `connecting` and `connected` last less than one 100 ms tick against a fast
  host, so they rarely show.

## The width comes from `COLUMNS`

`draw` reads `COLUMNS` on every draw. A value below 2, or one that is not a
number, falls back to 80. The line is cut to `width-1` runes, frame included.

Most shells do not export `COLUMNS` to child processes, so the width is
usually 80. On a terminal narrower than 80, a long line wraps, and the clear
leaves the first row on screen. A real fix needs the window size from
`x/term` or a `TIOCGWINSZ` call. This is an open question for the owner.

## What each verb shows

### retro

`retro` shows counters, not phases, for its parallel passes. Four workers run
at once, so one phase line would flip between unrelated calls.

- The summary pass shows `summarizing N/M`, with ` · K cached` and
  ` · F failed` added only when K or F is above zero.
- The digest pass shows `digesting days N/M`, with ` · F failed` added only
  when F is above zero.
- The window pass is one call. It shows `rolling up the window` with the call
  phases.

The summary label comes from the unexported `statusLabel`. `Summarize` calls
`defer rep.Clear()` right after it reads the reporter. So every return path,
the first-error cancel included, clears the line before `RunE` prints. Jobs
that are in flight and succeed after a failure still update the counter.

`defer rep.Stop()` is inside the `HasEntries` block in `command.go`, so it
runs when `RunE` returns. `Summarize` has already cleared the line by then.

### wake --auto

`wake --auto` shows `drafting N/M · <project>` and the call phases. The
command builds the reporter after `llm.NewClient`, `Hostname` and `ParseDay`,
just before the auto or interactive branch. An empty working set returns
earlier, so it never creates a reporter.

`RunAuto` attaches `rep.Observer()` to the context of `Draft` only. It calls
`Clear` right after `Draft` returns, before the error branch. The elapsed time
restarts for each session. The command also stores the reporter in the
context with `WithReporter`, which `RunInteractive` reads.

### wake, interactive

`RunInteractive` shows `drafting · <project>` with no N/M, because the
`== Session i/n ==` header already carries the count. The full draft still
prints with the menu; the draft text is not streamed.

The Edit case of `disposition` shows `redrafting · <project>`. It computes the
label after the feedback-EOF return, so that path draws nothing. `Clear` runs
right after each `Draft` or `DraftWithFeedback`, before the failure diagnostic
and before the menu reprint. The draft and the menu reprint are
byte-identical with and without a live reporter. A test covers success and a
failed redraft.

### brief

`brief` shows `synthesizing brief · <slug>` and the call phases. The command
builds the reporter after the empty-brief return and after `llm.NewClient`, so
an empty brief or a bad config never creates one. It calls `Clear` before the
error return and before the JSON or human output. The brief text goes to
stdout.

## Known limits

- **Narrow terminals.** See "The width comes from `COLUMNS`" above.
- **The mutex is held during the write.** The draw loop holds the reporter
  mutex while it writes to the terminal. The observer needs the same mutex,
  and observer time counts toward `IdleTimeout`. So a terminal that blocks for
  longer than 30s would stall the call. Any fix must keep the write order: a
  frame built before `Clear` must not reach the terminal after the erase of
  `Clear`, or a status line stays under the next verb output. Two options: a
  separate write mutex plus a generation check, or an observer that updates
  the phase through its own lock or atomics, so it never waits on terminal
  I/O.
- **Test gaps.** No verb test reads what the reporter draws, so a test
  does not notice when a verb loses its status line. See
  [Testing the LLM client and the progress line](../implementation/llm-testing.md).
