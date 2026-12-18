# LLM failures in retro, wake and brief

## Retro skips a failed item and reports it

When an LLM call still fails after its retries, retro goes on:

- A failed session summary shows the session title and
  `(summary failed)`. In JSON the entry has `"summary_failed": true`.
- A failed card goes into its day digest like an old-format summary
  (the title is the headline). On the `--rollup` page it is a plain
  digest item, so only the footer says a summary failed.
- A failed day digest falls back to one item per card.
- A failed window pass leaves out At a glance and Carry-over.
- One footer line at the end counts the failures by kind and says to
  rerun. JSON output has a `failures` array.
- The verb writes the whole document, then exits 1 with code
  `retro.llm-partial`. The exit-code table is closed, so no new code.
- A failure is never cached. A rerun asks the endpoint only for the
  failed items.

In human mode, stderr also gets one line per failed item with the error
that ended it (for example `retro: rolling up the window: llm: ...`),
before the `retro.llm-partial` line. So a run without `--verbose` still
says why. Under `--json`, stderr keeps only the error envelope, and the
`failures` array carries the errors.

The window pass is one request, and often the longest one of the run.
It has its own status line, `rolling up the window`, with the call's
phases (waiting, thinking, receiving, retrying). Before this, the screen
stayed blank after the digest step until the page came out.

A parent cancel (Ctrl-C) and a non-LLM error (`retro.prompt-unavailable`)
still stop the run at once, with no partial page.

## Wake and brief

- `wake --auto` already skipped a failed draft with a stderr line and
  exit 0 (llm-verbs seal sweep F3). It keeps that. A failed draft is now
  one that failed after the client's retries. The flow text says
  "redrafted" where it meant the reviewer loop, not transport retries.
- `brief` makes one call. A failure after retries still fails the verb.
