# LLM failures in retro, wake and brief

**Date**: 2026-12-03

**Status**: implemented

## Summary

The [LLM client](llm-client.md) retries a transient failure. This page says
what each verb does when a call still fails after those retries.

## Retro skips a failed item and reports it

When an LLM call still fails after its retries, retro goes on:

- A failed session summary shows the session title and `(summary failed)`.
  In JSON the entry has `"summary_failed": true`.
- A failed card goes into its day digest like an old-format summary: the
  title is the headline. On the `--rollup` page it is a plain digest item, so
  only the footer says a summary failed.
- A failed day digest falls back to one item for each card.
- A failed window pass leaves out "At a glance" and "Carry-over".
- One footer line at the end counts the failures by kind and says to rerun.
  JSON output has a `failures` array.
- The verb writes the whole document, then exits 1 with code
  `retro.llm-partial`. The exit-code table is closed, so this adds no exit
  code (see [output and exit codes](output-and-exit.md)).
- A failure is never cached. A rerun asks the endpoint only for the failed
  items.

In human mode, stderr also gets one line for each failed item, with the error
that ended it (for example `retro: rolling up the window: llm: ...`), before
the `retro.llm-partial` line. So a run without `--verbose` still says why.
Under `--json`, stderr keeps only the error envelope, and the `failures` array
carries the errors.

The window pass is one request, and often the longest one of the run. It has
its own status line, `rolling up the window`, with the phases of the call
(waiting, thinking, receiving, retrying). See the
[progress line](progress-line.md).

A parent cancel (Ctrl-C) and a non-LLM error (`retro.prompt-unavailable`)
still stop the run at once, with no partial page.

## Wake and brief

- `wake`, auto and interactive, skips a failed draft with a stderr line,
  and exits 0. Any error while drafting counts: an LLM call that failed
  after the client's retries, a prompt asset that does not resolve
  (`wake.prompt-unavailable`), or a transcript that cannot be read. Where
  the wake flow says "redrafted", it means the reviewer loop, not transport
  retries.
- `brief` makes one call. A failure after the retries fails the verb.

See [the shapes](shapes.md) for the flows of the three verbs.
