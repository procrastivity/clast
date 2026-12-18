# The asset verb

**Date**: 2026-09-11

**Status**: implemented

---

## Overview

`clast plumbing asset <path>` prints the resolved content of one asset. It
is the verb through which every consumer reads prompts and flows: the LLM
verbs and the projected skills alike
([ADR-0011](../decisions/0011-assets-resolve-live.md)). The provenance of
the content goes in `--json`.

**Related Documents**:

- [ADR-0011: Assets resolve live through a verb](../decisions/0011-assets-resolve-live.md)
- [ADR-0013: A shape is one flow with two delivery forms](../decisions/0013-shapes-one-flow-two-forms.md): the skill form reads its flow through this verb

---

## Behavior

### Normal Flow

The positional is the asset-relative path, for example
`prompts/wake-draft-user.md` or `flows/retro.md`. The verb resolves it
through the chain: a user override shadows the shipped default, which
shadows the fallback embedded in the binary.

- **Human mode** prints the resolved bytes on stdout and nothing else, so
  flows and scripts can consume them directly.
- **`-v`** adds one stderr line that names the link that answered.
- **`--json`** emits the payload below. Its schema is filled, because skills
  consume it.

There is no listing mode: `manifest --json` already enumerates every shipped
asset with its checksum (the toolsmith contract's C3.1 and C3.3).

---

## Data Schema

### Asset payload

```json
{"path": "flows/retro.md", "link": "override|shipped|embedded",
 "resolved_from": "/home/dev/.config/clast/flows/retro.md",
 "sha256": "…", "content": "…"}
```

| Field | Type | Required | Description |
|---|---|---|---|
| `path` | string | yes | The asset-relative path that was asked for |
| `link` | string | yes | `override`, `shipped` or `embedded`: the link that answered |
| `resolved_from` | string | yes | The file path that answered, or `"embedded"` for the fallback link |
| `sha256` | string | yes | The sha256 of the content |
| `content` | string | yes | The resolved content |

---

## Error Handling

| Error Condition | Error Code/Type | Recovery |
|---|---|---|
| The path names no asset | `not-found.asset` | Check the path against `manifest --json` |

---

## Revision History

| Version | Date | Changes |
|---|---|---|
| 1 | 2026-09-11 | The asset verb |
