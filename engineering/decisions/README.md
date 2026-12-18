# Decisions

This folder holds the architecture decision records (ADRs) of this
project. Each ADR records one decision, with its context and its
consequences. Maintainers read them to learn why the project works this
way. Write an ADR when a choice is expensive to reverse. Do not edit an
accepted ADR: to change the decision, write a new ADR that supersedes it.

- [The tree is the log](0001-the-tree-is-the-log.md)
- [One writer per file](0002-one-writer-per-file.md)
- [The journal has its own default location](0003-journal-default-location.md)
- [Defer the cache, and keep every query fact in JSON](0004-defer-the-cache.md)
- [The journal stores a harness's bytes, not its semantics](0005-store-bytes-not-semantics.md)
- [A session is its harness and native id](0006-session-identity.md)
- [Port and diverge from prior art](0007-port-and-diverge.md)
- [Identity, key and name are three things](0008-identity-key-and-name.md)
- [The label ladder, and refuse over guess](0009-refuse-over-guess.md)
- [Worktrees are session facts, not registry rows](0010-worktrees-are-session-facts.md)
- [Assets resolve live through a verb](0011-assets-resolve-live.md)
- [One binary, and a plumbing namespace for the audience boundary](0012-plumbing-namespace.md)
- [A shape is one flow with two delivery forms](0013-shapes-one-flow-two-forms.md)
- [Every shape has a same-named plumbing document verb](0014-shape-document-verbs.md)
- [One OpenAI-compatible endpoint](0015-one-openai-compatible-endpoint.md)
