# ADR-0013: A shape is one flow with two delivery forms

**Status**: accepted

**Date**: 2026-09-11

**Decision-Makers**: Beau Simensen (owner)

## Context

clast has three shapes: `wake`, `brief` and `retro`. Each is a workflow that
a human runs as a CLI verb and that an agent runs as a harness skill. When
the two forms are written separately, they drift: deterministic logic ends
up in one form only, and the other form cannot reproduce it.

## Decision

**A shape is a named workflow that is defined once**, in a flow asset,
`assets/flows/<shape>.md`. The flow holds the numbered steps, the plumbing
calls, the prompt references, the decision points, and a marked set of
form-specific presentation details that are outside the parity promise.
Each shape has two delivery forms:

- **Verb form**: the top-level `llm` verb. Go implements the flow, cites its
  steps in comments (the toolsmith contract's C7.4), and talks to the
  endpoint ([ADR-0015](0015-one-openai-compatible-endpoint.md)).
- **Skill form**: the projected skill. It is thin harness judgment prose
  whose core instruction is *read `clast plumbing asset flows/<shape>.md`
  and follow it*. The agent is the LLM and drives the plumbing directly.

The flow resolves through the asset chain
([ADR-0011](0011-assets-resolve-live.md)). So a user can override it, and
every edit applies to both forms immediately, with no re-install. All three
shapes have both forms, so retro has a skill by construction.

**The push-down rule.** Every deterministic step that a shape needs must be
reachable through plumbing. The verb form of a shape can hold private
*state*, such as retro's summary cache, but never private *logic* that the
skill form cannot reproduce. This is where each piece of shape logic lives:

| Logic | Where it lives |
|---|---|
| Wake's per-turn transcript cap | The plumbing flag `show --transcript --max-turn-chars <n>` ([Query verbs](../specs/query-verbs.md)). The flow names the value (2000). |
| The scan window of wake | One config key, `since` ([clast configuration](../reference/configuration.md)), the default of `sessions --since`. Both forms inherit it when they do not pass the flag. |
| Wake's recorded-time header, retry menu and model timing | Verb-form presentation, marked non-normative in the flow. |
| Promotion of decision, common-issue and workflow items | Flow level, both forms: promoted items are `##` sections in the entry body ([Curation](../specs/curation.md)). |
| The per-project order of the wake working set | `plumbing wake` ([ADR-0014](0014-shape-document-verbs.md)). The order is a plumbing fact. |
| Brief's grouping, hoisting and 3/8 caps (and so no `--limit`) | `plumbing brief`. |
| Brief's empty-state short-circuit | `plumbing brief` emits `empty: true`. The flow says: when empty, report and stop, with no LLM call in either form. |
| Retro's default window | `plumbing retro` owns the default day. The porcelain does not override the default of the substrate. |
| Retro's fingerprinted summary cache | Verb-form private state in `$XDG_CACHE_HOME/clast/retro/`, outside the parity promise. The skill form summarizes fresh. |

Entries have no slug-bearing filename: an entry is `entry.md` inside the
session directory. So no shape derives a slug from the transcript.

### Alternatives considered

- **Render the flow into SKILL.md at install.** The skill is then
  self-contained offline, but overrides apply only on re-install. This is
  the trade that [ADR-0011](0011-assets-resolve-live.md) rejected for
  prompts, and it is rejected here for the same reason.

## Consequences

### Positive

- The two forms cannot drift: both read the same flow, and every
  deterministic step is a plumbing verb that both forms call.
- A flow override applies to both forms at once.

### Negative

- Each new deterministic need of a shape costs a plumbing flag, field or
  verb, even when only one form needs it today.

---

## Notes

- Related to [ADR-0012](0012-plumbing-namespace.md): a shape is a split
  pair across the namespace boundary.
- Related to [ADR-0014](0014-shape-document-verbs.md): the plumbing
  document verb of each shape.
- The flow of each shape: [The wake, brief and retro shapes](../specs/shapes.md).
- The projected skills: [The claude-code projection](../specs/claude-code-projection.md).

## Amendments

### 2026-09-28 - analyze reads the retro summary cache

`clast analyze` shows cached retro summaries beside the entries. It reads
the cache only and never calls the LLM. The cache code moved from the retro
verb into `internal/retrocache`, so both verbs compute the same key without
one verb importing the other. The cache stays retro's private state: only
the retro verb form writes it. See
[the analyze-verb decisions](../../docs/analyze-verb/decisions.md).
