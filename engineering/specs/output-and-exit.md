# Output and exit codes

**Date**: 2026-12-17

**Status**: implemented

---

## Overview

Every verb shares one output posture: `--json` everywhere, one error
shape, and the five exit codes of C2.4, with nothing added.

---

## Exit codes

| Code | Category | Which errors |
|---|---|---|
| `0` | Success | |
| `1` | User-facing failure | Every code without the `refusal.` or `internal.` prefix: `validation.*`, `not-found.*` and verb-scoped codes |
| `2` | Usage | Bad flags or arguments, from cobra's own parse; also a plain error that a verb returns without a code |
| `3` | Refusal | Codes with the `refusal.` prefix: a guard declines to act |
| `4` | Internal | Codes with the `internal.` prefix: I/O or corruption |

The table is closed. A new exit code is added only for a real case that
fits none of these.

---

## Errors

Every error is a `clasterr.Error{Code, Message}`, written through one
`Render`:

- Human mode: one stderr line, `clast: <verb>: <message>`.
- `--json`: `{"error": {"code": "<code>", "message": "<message>"}}`.

### Verb-scoped codes

A failure that belongs to one verb's own operation can use a verb-scoped
code, `<verb>.<failure>`, in the shape of `doctor.findings-present`
(C2.5). Verb-scoped codes map to exit 1. `doctor` is the only verb that
uses `<verb>.findings-present`.

### The committed codes

The build may add codes within these prefixes. These codes are part of
the surface:

- Sessions and locators:
  - `not-found.session`
  - `validation.ambiguous-locator`
  - `validation.empty-locator`
  - `validation.unknown-locator`
  - `validation.unknown-transcript-format`
  - `validation.unknown-state` (a bad `--state` value)
- Curation:
  - `validation.curated`
  - `validation.not-dismissed`
  - `validation.reserved-reason`
  - `validation.entry-frontmatter`
  - `validation.entry-title`
  - `not-found.entry-file` (the `--file` of `curate`)
- Assets and config:
  - `not-found.asset`
  - `validation.config`
  - `validation.unknown-harness`
- Registry:
  - `refusal.unknown-clone`
  - `refusal.ambiguous-locator` (a clone locator for `relink`)
  - `refusal.repo-key-conflict`
  - `refusal.clone-key-conflict`
  - `refusal.remote-key-merge`: two or more projects match the remote key, and `init` refuses to choose
  - `validation.label-collision`
  - `validation.label-ulid-shaped`
  - `validation.slug-collision`
  - `validation.slug-ulid-shaped`
  - `validation.no-identity-remote`
  - `validation.unresolvable-identity-remote`
  - `validation.unparseable-remote`
  - `validation.not-a-git-repo`
- Install (C4.6):
  - `refusal.modified-harness-target`
  - `refusal.unowned-harness-target`
  - `refusal.incompatible-harness-target`
  - `refusal.harness-targets-refused`
  - `not-found.harness-not-installed`
  - `validation.malformed-settings`
- LLM verbs:
  - `validation.llm-not-configured`
  - `validation.llm-api-key-missing`
  - `wake.llm-request-failed`, `brief.llm-request-failed`, `retro.llm-request-failed`
  - `wake.prompt-unavailable`, `brief.prompt-unavailable`, `retro.prompt-unavailable`
  - `retro.llm-partial`: some LLM requests failed, and the output on stdout is partial
- Capture:
  - `capture.source-unavailable`: `capture --harness <name>` on absent or
    failed storage (exit 1). The message names the source and the probed
    root.
  - `internal.capture`: a fatal journal-write or store error in capture
    (exit 4). This classification is scoped to capture.
- Doctor:
  - `doctor.findings-present`
- Analyze:
  - `analyze.agent-not-found`, `analyze.page-unavailable`,
    `analyze.transcript-unavailable`, `analyze.listen-failed`,
    `analyze.write-failed`

Where clast ports a wip concept, it copies wip's spelling of the code
verbatim.

### A degraded sweep is not a failed run

A capture sweep that loses a source carries no code. It discloses the
failure through one stderr diagnostic for each failed source and the
additive `unavailable` field in `--json`, and it exits 0. A
`capture.incomplete` exit-1 code was considered and rejected
([capture](capture.md)).

---

## JSON output

Every verb honors `--json` (C2.3). `OutputSchema` (C3.7) is filled only
for the payloads that a skill or a flow parses:

- `plumbing sessions`
- `plumbing show`
- `plumbing whereami` and its alias `whereami`
- `plumbing asset`
- the three shape documents: `plumbing wake`, `plumbing brief` and
  `plumbing retro` (step 1 of every flow)

The other verbs emit stable-shaped JSON with no schema until a consumer
exists (C3.7: never speculatively). These include `capture`, `stats`,
`breadcrumbs`, `curate`, `dismiss`, `undismiss`, `projects`, `clones`,
`doctor` and `manifest`.

### Capture's `unavailable` field

Capture's payload carries
`"unavailable": [{"source": "<name>", "error": "<diagnostic>"}]` only when
a sweep met source-level failures. A clean sweep emits the payload
without the field.

---

## Open Questions

- [ ] TODO: `doctor` and `manifest` have no `OutputSchema`, although
  the design listed both among the filled schemas. Decide whether a
  consumer needs them.
