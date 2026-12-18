# The LLM client

**Date**: 2026-10-02

**Status**: implemented

## Summary

`internal/llm` is the one client that `retro`, `wake` and `brief` use to call
the OpenAI-compatible endpoint. `Client.Complete` streams the reply by
default, reports the phases of each call to an optional observer, applies
three time limits, and retries transient failures. The decision to use one
OpenAI-compatible endpoint, and its amendments for streaming and retries, are
in [ADR-0015](../decisions/0015-one-openai-compatible-endpoint.md). The
config keys `llm.stream`, `llm.retries` and `llm.first_byte_timeout` are in
[the configuration reference](../reference/configuration.md).

## The observer seam

`WithObserver(ctx, o)` stores an `Observer` in the context, and `Complete`
reads it from there. So the `Complete` signature stays the same, and a verb
needs no other change to report progress. `WithObserver(ctx, nil)` returns
the same context.

`Complete` wraps the observer once with `serialize`, a mutex for each call.
Every emit, `PhaseStart` and `PhaseDone` included, goes through it. Callbacks
for one call never overlap, because `httptrace` callbacks can run on transport
goroutines. An observer that concurrent calls share must lock itself. No test
covers the mutex; review checks it.

## The phase order

The order of the phases is a contract:

- `PhaseStart` comes first.
- `PhaseDone` comes last, and only on success. An error ends the call with no
  `PhaseDone`.
- `PhaseFirstByte` comes before any `PhaseThinking` or `PhaseDelta`.
- `PhaseConnected` can repeat.
- Between two attempts, `PhaseRetry` comes once (see "Retries" below).

`PhaseRequestSent` is not promised. When the server answers before it reads
the whole request body, `WroteRequest` reports an error and the phase is
skipped. The call can still succeed, so a consumer must not wait for it.

On the JSON path, `PhaseDone` comes after the empty-choices check. A reply
with no choices is a failure and emits no `PhaseDone`.

## Streaming

The request carries `"stream": true` unless `llm.stream` is `false`.
Streaming is what makes progress output possible, and the opt-out keeps an
unusual endpoint usable. A value of `llm.stream` that is not a bool gives a
plain error that names `llm.stream`. That error comes before the API key
check. `ConfiguredModel` does not read the key.

### The reader follows the Content-Type

`Complete` chooses the reader from the `Content-Type` of the reply, not from
what it asked for:

- `text/event-stream` (with any parameters) on a 2xx reply takes the SSE
  reader.
- Anything else takes the JSON reader. So a server that ignores
  `stream: true` still works.
- A non-2xx reply always takes the JSON reader, so its status and body appear
  in the error.

### How a stream ends

The SSE reader ends at `data: [DONE]`, or at a clean end of the connection.
Some proxies close the connection without `[DONE]`. The reader treats that as
success, and it flushes an unterminated final event at EOF.

The reader stops as soon as it sees `[DONE]`. It does not read one more line,
because a server that holds the connection open would make `Complete` wait
until the idle limit reports a stall. A regression test pins this.

An error event (`error.message` at the top level) ends the stream. The reader
drops the content it collected and returns the message.

### Reasoning deltas are reported, not returned

The reader takes `choices[0].delta.content`, `reasoning_content` and
`reasoning`:

- Content becomes `PhaseDelta` and joins the reply.
- Reasoning becomes `PhaseThinking` and never joins the reply.
  `reasoning_content` wins over `reasoning`. One event gives one
  `PhaseThinking`. An empty string emits nothing.

A reasoning model (for example a vllm Qwen model behind LiteLLM) sends many
`reasoning_content` events before any content. Without `PhaseThinking`, the
progress output would be silent through the whole think.

The parser ignores the rest of the event. It does not handle bare CR line
ends or a lone `data` line, which the SSE spec allows.

### An empty reply

A stream that ends with no content returns `""` and no error. The JSON path
does the same for empty or null content, and it fails only when `choices` is
empty. So a reasoning model that spends its whole budget on reasoning gets
`""` on both paths. The verbs treat an empty reply the same way on both paths.
Retro caches an empty summary, so such a session keeps an empty cached
summary until the cache is refreshed.

## Time limits

There is no whole-request timeout, because it would cut a long stream in the
middle of the body. Three limits apply to each attempt:

| Limit | Default | Covers | Error text |
| --- | --- | --- | --- |
| first byte (`llm.first_byte_timeout`, `FirstByteTimeout`) | 30s | request sent to response headers | `timeout awaiting response headers`, wrapped in `llm: calling <endpoint>` |
| `IdleTimeout` | 30s | silence between two body reads | `llm: <endpoint> stalled: no data for 30s` |
| `MaxDuration` | 5m | one attempt, connect to last byte | `llm: <endpoint> exceeded 5m0s` |

- The first-byte limit is `ResponseHeaderTimeout` on the transport. The config
  key `llm.first_byte_timeout` sets it, because a busy proxy can queue a
  request for longer than 30 s; `FirstByteTimeout` is the default.
  `assets/config.default.yaml` lists `llm.retries` and
  `llm.first_byte_timeout` commented out.
- The idle limit is a timer that starts after the headers arrive. Each body
  read that returns data resets it. It covers both the SSE and the JSON path.
- The total limit is a context deadline on each attempt.

A cancel of the parent context passes the parent's error through, wrapped, so
`errors.Is(err, context.Canceled)` holds. `classify` relabels an error only
when it has the shape of a cancellation and the parent is still live. A
malformed event that arrives just after a timer fires keeps its own error.

### Observer time counts toward the idle limit

The observer runs inside the read loop. A slow observer delays the next read
and can trip `IdleTimeout` on a healthy stream. The `Complete` doc comment
says so. The [progress line](progress-line.md) observer only updates state
under a mutex, but its draw loop holds that mutex while it writes to the
terminal. So a terminal that blocks for longer than `IdleTimeout` would stall
the call.

## Each client owns its transport

Each `NewClient` clones `http.DefaultTransport` so that it can set
`ResponseHeaderTimeout`. Each clone has its own keep-alive pool. This costs
nothing today, because each verb calls `NewClient` once. When that changes,
share one transport. `SetTimeouts` in `export_test.go` rebuilds the client for
tests.

## Retries

`Client.Complete` retries a transient failure, so `retro`, `wake` (both modes)
and `brief` get retries with no code in the verb. `llm.retries` (default 2)
sets how many retries follow the first attempt; `0` turns retries off.

### What is transient

Retried:

- a transport error before a response (dial, reset, EOF, TLS)
- the first-byte timeout
- the idle stall in the middle of a body
- HTTP 429 and every 5xx

Not retried:

- every other 4xx
- a parent cancel or deadline
- `MaxDuration` exceeded
- a malformed reply, no choices, or an SSE error event
- a certificate verification error, because a retry cannot fix it

Once the body starts, only the idle stall is retried. Every other read error
fails at once.

The client finds the first-byte timeout as a `net.Error` with `Timeout()`
true, not by its message. HTTP/1 and HTTP/2 both give that shape.

Any other transport error is retried, also one that a retry cannot fix (for
example a `base_url` with no scheme). Such a config error shows after about
1.5–3 s of backoff. This is a known cost, not a defect.

### Backoff and Retry-After

- The wait before attempt n is `d = min(1s × 2^(n-2), 30s)`, then a random
  value between `d/2` and `d`.
- A `Retry-After` header on a 429 or 5xx sets the wait exactly when it is
  60 s or less. Both forms work: seconds and an HTTP date. A past date means
  no wait.
- A `Retry-After` over 60 s ends the call with the error and no retry. A
  number too large to parse counts as over 60 s.
- A cancel during the wait returns at once. The error satisfies
  `errors.Is(err, context.Canceled)`.
- The final error keeps its message and adds `(after N attempts)` when more
  than one attempt ran.

### The observer reports retries

`llm.PhaseRetry` carries `Attempt`, `Attempts`, `Delay` and `Err`. The
[progress line](progress-line.md) shows `retrying in 4s (2/3)` and resets its
character count for the new attempt. `clast retro --verbose` prints one stderr
line for each retry, through the reporter, so the line does not mix with the
status line.

## Related

- [LLM failures in retro, wake and brief](llm-failures.md): what each verb
  does when a call still fails after its retries.
- [Testing the LLM client and the progress line](../implementation/llm-testing.md).
