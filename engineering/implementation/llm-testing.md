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
- `SetStream` and `SetStreamRaw` always send status 200 and a plain
  `text/event-stream`. A scripted `Reply` can send another status, a header
  such as `text/event-stream; charset=utf-8`, and an SSE body.

## Rules for tests

- `internal/llm` tests inject the sleep and the jitter, so no test waits for
  real backoff.
- Test configs that use a failing stub outside `internal/llm` set
  `retries: 0`. A test of the retry behavior itself sets `retries: 1`.
- `TestTimeout_LongStreamNotCut` uses a total limit of 5s, not 1s. The total
  limit also covers the dial, and one loopback stall of about 1s on the WSL2
  development machine failed a 1s version. The test still proves that the
  first-byte and idle limits do not cut a long stream.

## A rare 1s stall can flake a tight test

In about 1,100 stress runs, one failure had no explanation, and a few runs
stalled for about 1.03s. 900 targeted runs gave no failure. The likely cause
is a SYN retransmit on WSL2 loopback; this is not proven. A test with a tight
time bound can flake for this reason.

## Verb tests cannot see the progress line

`internal/progress/progress_test.go` tests the reporter directly, through an
unexported constructor that takes a writer. Verb tests cannot reach it. Some
`wakeverb` and `retroverb` tests run a live reporter over `/dev/null`, which
proves that the other output does not change, not what the line shows. The
reporter is off in the e2e tests. Probes with `script` against the stub, and
smoke runs against a live endpoint, are the only evidence for the verb
wiring.

- No unit test and no e2e test fails when the verb wiring is removed
  (`Status`, `Clear`, or the observer). A possible fix is an exported test
  seam in `internal/progress`, for example a writer in the context, so verb
  tests can assert that `Clear` comes before the next write.
- No test covers a non-terminal `*os.File` stderr (a regular file or a pipe).
- No in-package test covers `statusLabel`.
