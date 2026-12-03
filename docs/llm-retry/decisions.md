# `llm-retry` — decisions this Matter made

This file records the calls that adding retries to the LLM client, and
skip-and-report to `clast retro`, forced. The wip Matter `llm-retry` set
the intent and the contract. It came from a backlog entry: `clast retro
--days 3 --verbose` died on one session with `http2: timeout awaiting
response headers`, and the whole run stopped.

Status: steps 01–05 are done. Step 06 (dogfood) records its results as
findings on the Matter.

## Retries live in `internal/llm`, not in each verb

`Client.Complete` retries a transient failure. So `retro`, `wake`
(both modes) and `brief` get retries with no code change in the verb.

- `llm.retries` (default 2) sets how many retries follow the first
  attempt. `0` turns retries off.
- `llm.first_byte_timeout` (default `30s`) replaces the fixed first-byte
  limit. A busy proxy can queue a request for longer than 30 s.
- Both keys are in `assets/config.default.yaml`, commented out.

## What is transient

Retried:

- a transport error before a response (dial, reset, EOF, TLS),
- the first-byte timeout,
- the idle stall in the middle of a body,
- HTTP 429 and every 5xx.

Not retried:

- every other 4xx,
- a parent cancel or deadline,
- `MaxDuration` exceeded (the limit is now per attempt),
- a malformed reply, no choices, or an SSE error event,
- a certificate verification error, because a retry cannot fix it.

Once the body starts, only the idle stall is retried. Every other read
error fails at once.

The first-byte timeout is found as a `net.Error` with `Timeout()` true,
not by its message. HTTP/1 and HTTP/2 both give that shape.

Any other transport error is retried, also one that a retry cannot fix
(for example a `base_url` with no scheme). Such a config error shows
after about 1.5–3 s of backoff. This is a known cost, not a defect.

## Backoff and Retry-After

- The wait before attempt n is `d = min(1s × 2^(n-2), 30s)`, then a
  random value between `d/2` and `d`.
- A `Retry-After` header on a 429 or 5xx sets the wait exactly when it
  is 60 s or less. Both forms work: seconds and an HTTP date. A past
  date means no wait.
- A `Retry-After` over 60 s ends the call with the error and no retry.
  A number too large to parse counts as over 60 s.
- A cancel during the wait returns at once. The error satisfies
  `errors.Is(err, context.Canceled)`.
- The final error keeps its old message and adds `(after N attempts)`
  when more than one attempt ran.

## The observer reports retries

`llm.PhaseRetry` carries `Attempt`, `Attempts`, `Delay` and `Err`. The
progress status line shows `retrying in 4s (2/3)` and resets its
character count for the new attempt. `clast retro --verbose` prints one
stderr line per retry, through the reporter, so the line does not mix
with the status line.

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

## Tests

- `llmtest.Script(replies ...Reply)` queues one reply per request:
  a status, a body, headers, a first-byte delay, or a connection reset.
  After the queue is empty, the stub answers in its normal mode.
- `internal/llm` tests inject the sleep and the jitter, so no test waits
  for real backoff.
- Test configs that use a failing stub outside `internal/llm` set
  `retries: 0`.
