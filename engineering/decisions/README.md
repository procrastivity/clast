# Decisions

This folder holds the architecture decision records (ADRs) of this
project. Each ADR records one decision, with its context and its
consequences. Maintainers read them to learn why the project works this
way. Write an ADR when a choice is expensive to reverse. Do not edit an
accepted ADR: to change the decision, write a new ADR that supersedes it.

- [ADR-0001: The tree is the log](0001-the-tree-is-the-log.md)
- [ADR-0002: One writer per file](0002-one-writer-per-file.md)
- [ADR-0003: The journal has its own default location](0003-journal-default-location.md)
- [ADR-0004: Defer the cache, and keep every query fact in JSON](0004-defer-the-cache.md)
- [ADR-0005: The journal stores a harness's bytes, not its semantics](0005-store-bytes-not-semantics.md)
- [ADR-0006: A session is its harness and native id](0006-session-identity.md)
- [ADR-0007: Port and diverge from prior art](0007-port-and-diverge.md)
- [ADR-0008: Identity, key and name are three things](0008-identity-key-and-name.md)
- [ADR-0009: The label ladder, and refuse over guess](0009-refuse-over-guess.md)
- [ADR-0010: Worktrees are session facts, not registry rows](0010-worktrees-are-session-facts.md)
- [ADR-0011: Assets resolve live through a verb](0011-assets-resolve-live.md)
- [ADR-0012: One binary, and a plumbing namespace for the audience boundary](0012-plumbing-namespace.md)
- [ADR-0013: A shape is one flow with two delivery forms](0013-shapes-one-flow-two-forms.md)
- [ADR-0014: Every shape has a same-named plumbing document verb](0014-shape-document-verbs.md)
- [ADR-0015: One OpenAI-compatible endpoint](0015-one-openai-compatible-endpoint.md)
- [ADR-0016: The amp CLI is the whole transport](0016-amp-cli-transport.md)
- [ADR-0017: A source failure is a disclosure, never a failed sweep](0017-degraded-sweep-exits-zero.md)
- [ADR-0018: Sources read transcript events through an optional interface](0018-transcript-reader.md)
- [ADR-0019: Retro reads ref titles through the forges' own CLIs](0019-retro-reads-forge-titles.md)
