# ADR-0011: Assets resolve live through a verb

**Status**: accepted

**Date**: 2026-09-11

**Decision-Makers**: Beau Simensen (owner)

## Context

clast's tunable text (the draft, brief and retro prompt templates, entry
skeletons, judgment prose) ships as assets, never as string constants.
Users override assets. Both the LLM verbs and the projected skills read
them.

## Decision

Assets resolve through the three-link chain of the toolsmith contract
(C5.1, C5.2):

1. the user override, `$XDG_CONFIG_HOME/clast/<relative path>`
2. the shipped default, `<prefix>/share/clast/assets/…`
3. the embedded fallback (`//go:embed`)

An asset shadows **by name**: an override replaces the whole file and
never merges.

clast adds this on top of the contract: a plumbing verb serves the
*resolved* content (see the [asset verb](../specs/asset-verb.md)). Every
consumer, the LLM verbs and the projected skills alike, reads prompts
through that resolution. So **an override takes effect at once, with no
re-install**. The verb also names the link that answered, so "why is my
prompt different" is one command.

Assets are inputs, never state (C5.3). Nothing that clast writes at
runtime lands in the asset chain, and clast never parses generated
artifacts back.

## Consequences

### Positive

- An override applies at once to the verbs and the skills.
- The projected skills carry no second copy of text that the binary
  already resolves.

### Negative

- A skill needs the `clast` binary at use time to read its prompts.

---

## Notes

- Rejected: inline the prompts into the projected SKILL.md at install.
  Overrides would then apply only on re-install, and the projection would
  carry a second copy of the text.
- Related to [ADR-0013](0013-shapes-one-flow-two-forms.md) and the
  [claude-code projection](../specs/claude-code-projection.md).

## Amendments
