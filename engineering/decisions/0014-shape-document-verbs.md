# ADR-0014: Every shape has a same-named plumbing document verb

**Status**: accepted

**Date**: 2026-09-11

**Decision-Makers**: Beau Simensen (owner)

## Context

The push-down rule of [ADR-0013](0013-shapes-one-flow-two-forms.md) puts
every deterministic step of a shape below the plumbing line. Each shape
also needs one starting document: the material that its flow works on. The
choice is where the assembly of that document lives.

## Decision

**`clast plumbing <shape>` emits the deterministic core of the shape**: the
document that its flow starts from. Step 1 of every flow asset is
`clast plumbing <shape> --json`.

- `plumbing wake` emits the working set.
- `plumbing brief [<project>]` emits the gathered material for one project.
- `plumbing retro [<day>]` emits the project→day document.

Human output is a readable Markdown document. `--json` is the structure.
The fields, defaults and order of each document are in
[Query verbs](../specs/query-verbs.md#the-shape-document-verbs).

The llm/deterministic split stays: the top-level verb is the `llm` form,
and the plumbing verb is the deterministic document. The namespace
([ADR-0012](0012-plumbing-namespace.md)) gives both halves the same name.

### Alternatives considered

- **Only retro gets a document verb**, and wake and brief compose their
  material from `sessions` and `show` in the flow. Rejected: brief's
  grouping and caps were exactly the deterministic logic that drifted out
  of an earlier skill, and a divergence in wake's order was the same
  failure, smaller. Assembly logic goes below the line.

## Consequences

### Positive

- Both forms of a shape start from the same document, so the order, the
  caps and the windows are the same in both forms.

### Neutral

- A config value that the skill form needs reaches it through the document
  payload. See the 2026-09-12 amendment.

---

## Notes

- Related to [ADR-0013](0013-shapes-one-flow-two-forms.md): the push-down
  rule that this decision serves.
- The flows: [The wake, brief and retro shapes](../specs/shapes.md).

## Amendments

### 2026-09-12 - The wake document carries `auto_min_chars`

The `--json` payload of `plumbing wake` also carries the merged
`wake.auto_min_chars` value. The auto section of the wake flow reads its
threshold from that field. The skill form has no other route to the merged
config, because `plumbing asset config.default.yaml` serves only the
shipped default, and the push-down rule requires that the threshold
comparison is reachable through plumbing. This was chosen over a general
config-reading verb: it has one known consumer, and it adds no new surface.

### 2026-12-03 - The retro document is project → day

The retro document groups by project first, then by day, and each session
row carries derived facts (`duration_s`, `subagents`, `noise`). Both retro
verbs take `--days N` as a second way to give the window. The detail is in
[Query verbs](../specs/query-verbs.md#plumbing-retro).

### 2026-12-17 - Retro's default day is a config key

The default `<day>` of `plumbing retro` and `retro` was fixed at
`yesterday`, so a bare `clast retro --rollup` could never include today.
Both verbs now take their default day from the config key
`retro.default_day` (`today`, `yesterday` or `-Nd`; shipped value
`yesterday`). A positional `<day>` always wins. The detail is in
[Query verbs](../specs/query-verbs.md#plumbing-retro) and
[the window-overrides decisions](../../docs/window-overrides/decisions.md).
