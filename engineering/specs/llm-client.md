# The LLM client

## The event seam lands first and travels in the context

`WithObserver(ctx, o)` stores an `Observer` in the context. `Complete` reads it
from there. The `Complete` signature did not change, so the three verbs compile
without edits. `WithObserver(ctx, nil)` returns the same context.

`Complete` wraps the observer once with `serialize`, a per-call mutex. Every
emit, `PhaseStart` and `PhaseDone` included, goes through it. Callbacks for one
call never overlap, because `httptrace` callbacks can run on transport
goroutines. An observer shared across concurrent calls must lock itself. No
test covers the mutex. Review checks it.

## The phase order is a contract

`PhaseStart` comes first. `PhaseDone` comes last and only on success. An error
ends the call with no `PhaseDone`. `PhaseFirstByte` comes before any
`PhaseThinking` or `PhaseDelta`. `PhaseConnected` may repeat.

`PhaseRequestSent` is not promised. When the server answers before it reads the
whole request body, `WroteRequest` reports an error and the phase is skipped.
The call can still succeed. A consumer must not wait for it.

`PhaseDone` is emitted after the empty-choices check on the JSON path. A reply
with no choices is a failure and emits no `PhaseDone`.

## Streaming is on by default

The request carries `"stream": true` unless `llm.stream` is `false`. Beau chose
this on 2026-10-02. Streaming is what makes progress output possible, and the
opt-out keeps an unusual endpoint usable.

`llm.stream` is a new key under `llm:`, beside `base_url` and `model`. A value that is not a bool gives a plain
error that names `llm.stream`. The error comes before the API key check.
`ConfiguredModel` does not read the key.

## A JSON reply falls back by Content-Type

`Complete` chooses the reader from the reply `Content-Type`, not from what it
asked for. `text/event-stream` (any parameters) on a 2xx reply takes the SSE
reader. Anything else takes the JSON reader. A server that ignores
`stream: true` therefore works. A non-2xx reply always takes the JSON reader, so
its status and body appear in the error as before.

## A clean EOF without `[DONE]` is success

The SSE reader ends at `data: [DONE]` or at a clean end of the connection. Some
proxies close the connection without `[DONE]`. The reader treats that as
success, and it flushes an unterminated final event at EOF.

The reader stops reading as soon as it sees `[DONE]`. A first version read one
more line. A server that held the connection open made `Complete` wait, and the
idle timeout would have reported it as stalled. A regression test pins the fix.

An error event (`error.message` at the top level) ends the stream. The reader
drops the content it collected and returns the message.

## Reasoning deltas are reported, not returned

The reader takes `choices[0].delta.content`, `reasoning_content`, and
`reasoning`. Content becomes `PhaseDelta` and joins the reply. Reasoning becomes
`PhaseThinking` and never joins the reply.

`reasoning_content` wins over `reasoning`. One event gives one `PhaseThinking`.
Empty strings emit nothing. The live endpoint (LiteLLM with a vllm Qwen
reasoning model) sends many `reasoning_content` events before any content. Without
`PhaseThinking`, the progress output would be silent through the whole think.

The parser ignores the rest of the event. The parser does not handle bare CR line
ends or a lone `data` line, which the SSE spec allows. The live endpoint does not
use them.

## A stream with no content returns an empty reply

A stream that ends with no content returns `""` and no error. The JSON path
does the same for empty or null content, and it errors only when `choices` is
empty. A reasoning model that spends its whole budget on reasoning gets `""` on
both paths. Both paths stay consistent. The verbs treat an empty reply as they did before
on the JSON path. Retro caches it.

- Retro caches an empty summary. A reasoning model that spends its whole budget
  on reasoning leaves an empty cached summary for that session. This behavior
  predates this Matter.

## Three limits replace the one whole-request timeout

`DefaultTimeout` and `http.Client.Timeout` are gone. A whole-request timeout cuts
a long stream in the middle of the body.

| Constant | Value | Limit | Error text |
| --- | --- | --- | --- |
| `FirstByteTimeout` | 30s | request sent to response headers | `timeout awaiting response headers`, wrapped in `llm: calling <endpoint>` |
| `IdleTimeout` | 30s | silence between two body reads | `llm: <endpoint> stalled: no data for 30s` |
| `MaxDuration` | 5m | whole call, connect to last byte | `llm: <endpoint> exceeded 5m0s` |

The first-byte limit is `ResponseHeaderTimeout` on the transport. The idle
limit is a timer that starts after the headers arrive. Each body read that
returns data resets it. It covers both the SSE and the JSON path. The total
limit is a context deadline on the whole call.

A cancel of the parent context passes the parent's error through (wrapped),
so `errors.Is(err, context.Canceled)` holds. `classify` relabels an error only when
it is a cancellation-shaped error and the parent is still live. A malformed
event that arrives just after a timer fires keeps its own error.

## Observer time counts toward the idle limit

The observer runs inside the read loop. A slow observer delays the next read
and can trip `IdleTimeout` on a healthy stream. The `Complete` doc comment says
so. `llm-progress`'s observer only updates state under a mutex. The draw loop
holds that mutex while it writes to the terminal, so a terminal blocked for
longer than `IdleTimeout` would stall the call.

## Each client owns its transport

Each `NewClient` clones `http.DefaultTransport` so it can set
`ResponseHeaderTimeout`. Each clone has its own keep-alive pool. This is
harmless today, because each verb calls `NewClient` once. Share one transport if
that changes. `SetTimeouts` in `export_test.go` rebuilds the client for tests.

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
