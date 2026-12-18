# ADR-0015: One OpenAI-compatible endpoint

**Status**: accepted

**Date**: 2026-09-11

**Decision-Makers**: Beau Simensen (owner)

## Context

The verb forms of the shapes (`wake`, `brief`, `retro`) call an LLM. The
skill forms do not: in a harness, the agent is the LLM
([ADR-0013](0013-shapes-one-flow-two-forms.md)). The verb forms need one
provider surface that does not depend on any harness.

## Decision

**The verb forms speak `POST /chat/completions`** against `llm.base_url`
with `llm.model`, authenticated by the env variable `CLAST_LLM_API_KEY`
([clast configuration](../reference/configuration.md)). There is no provider
abstraction and no `llm.provider` key until a second provider exists. All
calls go through one client, `internal/llm`.

### Alternatives considered

- **Drive `claude -p` as the engine.** Rejected: it makes the verb forms
  depend on the CLI and the login state of one harness, which is exactly
  what the verb form exists to avoid.

## Consequences

### Positive

- Any OpenAI-compatible endpoint works, for example a LiteLLM proxy.
- The verb forms have no harness dependency.

### Neutral

- An Anthropic-native provider can arrive later as an additive config key.

---

## Notes

- The config keys of the `llm:` section: [clast configuration](../reference/configuration.md).

## Amendments

### 2026-10-02 - Streaming and three time limits

`Complete` streams by default: the request carries `"stream": true` unless
`llm.stream` is `false`. The client chooses the reader from the reply
`Content-Type`, so an endpoint that ignores `stream: true` and replies with
JSON still works. `Complete` reports its call phases to an optional
observer in the context, and the progress line of `retro`, `wake` and
`brief` reads them.

Three limits replace the one whole-request timeout, because a whole-request
timeout cuts a long stream in the middle of the body: a first-byte limit
(30s), an idle limit between body reads (30s), and a total limit per call
(5m). See [the LLM client spec](../specs/llm-client.md).

### 2026-12-03 - Retries live in the client

`Complete` retries a transient failure, so every verb gets retries with no
code change in the verb. A transient failure is a transport error before a
response, the first-byte timeout, the idle stall, HTTP 429 or a 5xx. The
wait grows exponentially with jitter, up to 30s, and a `Retry-After` of 60s
or less sets the wait. `llm.retries` (default 2) sets the number of retries,
and `llm.first_byte_timeout` (default `30s`) replaces the fixed first-byte
limit. The total limit now applies per attempt. `retro` skips an item that
still fails after its retries, reports it, and exits 1
(`retro.llm-partial`). See [the LLM client spec](../specs/llm-client.md) and
[LLM failures](../specs/llm-failures.md).
