# Testing the LLM client and the progress line

This page holds the work notes for testing the [LLM client](../specs/llm-client.md)
and the [progress line](../specs/progress-line.md).

## The test stub

`internal/llm/llmtest` is the endpoint stub.

- `Script(replies ...Reply)` queues one reply for each request: a status, a
  body, headers, a first-byte delay, or a connection reset. When the queue is
  empty, the stub answers in its normal mode.
- `SetStream` answers with SSE, `SetStreamRaw` with raw SSE bytes, and
  `SetDelay` adds delays before the first byte and between chunks. The
  default mode answers plain JSON.
- The stub cannot send `text/event-stream; charset=utf-8` or SSE with a non-2xx
  status. The tests that need those use a local `httptest.NewServer`.

## Rules for tests

- `internal/llm` tests inject the sleep and the jitter, so no test waits for
  real backoff.
- Test configs that use a failing stub outside `internal/llm` set
  `retries: 0`.
- `TestTimeout_LongStreamNotCut` uses a total limit of 5s, not 1s. The total
  limit also covers the dial, and one loopback stall of about 1s on the WSL2
  development machine failed a 1s version. The test still proves that the
  first-byte and idle limits do not cut a long stream.

## A rare 1s stall can flake a tight test

In about 1,100 stress runs, one failure had no explanation, and a few runs
stalled for about 1.03s. 900 targeted runs gave no failure. The likely cause
is a SYN retransmit on WSL2 loopback; this is not proven. A test with a tight
time bound can flake for this reason.

## The progress line has no test seam

The reporter is nil in every unit test and e2e test, and `internal/progress`
has no writer seam that verb tests can reach. Probes with `script` against the
stub, and smoke runs against a live endpoint, are the only evidence for the
verb wiring.

- No unit test and no e2e test fails when the verb wiring is removed
  (`Status`, `Clear`, or the observer). A possible fix is an exported test
  seam in `internal/progress`, for example a writer in the context, so verb
  tests can assert that `Clear` comes before the next write.
- No test covers a non-terminal `*os.File` stderr (a regular file or a pipe).
- No in-package test covers `statusLabel`.
