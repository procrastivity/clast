# Testing the LLM client and the progress line

## Tests

- `llmtest.Script(replies ...Reply)` queues one reply per request:
  a status, a body, headers, a first-byte delay, or a connection reset.
  After the queue is empty, the stub answers in its normal mode.
- `internal/llm` tests inject the sleep and the jitter, so no test waits
  for real backoff.
- Test configs that use a failing stub outside `internal/llm` set
  `retries: 0`.

## The test stub gained stream modes and delays

`llmtest` can answer with SSE (`SetStream`), with raw SSE bytes
(`SetStreamRaw`), and with delays (`SetDelay`). The default behavior is
byte-identical to before. The stub cannot send `text/event-stream; charset=utf-8`
or SSE with a non-2xx status. The tests that need those use a local
`httptest.NewServer`.

`TestTimeout_LongStreamNotCut` uses a total limit of 5s, not 1s. The total limit
also covers the dial, and one loopback stall of about 1s on the WSL2 development
machine failed a 1s version. The test still proves that the first-byte and idle
limits do not cut a long stream.

## A rare 1s stall is a known flake source

In about 1,100 stress runs, the verifier saw one unexplained failure and a few
stalls of about 1.03s. 900 targeted runs gave no failure. The likely cause is a
SYN retransmit on WSL2 loopback. It is not proven. A test with a tight time
bound can flake for this reason.

## Verification came from pty probes, not from tests

The reporter is nil in every unit test and e2e test, and `progress` has no
writer seam. Probes with `script` on a stub, and the smoke check below on the
live endpoint, are the only evidence for the verb wiring.


- Test gap. No unit test and no e2e test fails when the verb wiring is removed
  (`Status`, `Clear`, or the observer). A possible fix is an exported test seam
  in `internal/progress`, for example a context-injected writer, so verb tests
  can assert that `Clear` comes before the next write. Three smaller gaps remain.
  No test covers a non-terminal `*os.File` stderr (a regular file or a pipe). No
  test checks that `Stop` waits for the goroutine. No in-package test covers
  `statusLabel`.
