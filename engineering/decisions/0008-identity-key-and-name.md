# Identity, key and name are three things

The registry model is lifted from wip's tiers subsystem (SOURCES.md
§6; port and diverge, S5) and re-targeted at journal files per S6:

- **M15 — identity, key, and name are three different things.** wip's
  core lesson, adopted whole: the mutable thing is never the key, and
  the key is never the identity. A project's identity is its `id`
  (ULID); its lookup key is its **normalized remote** (wip's
  normalization rules: scheme/userinfo dropped, host lowercased,
  default ports dropped, trailing `.git` stripped; `identity_remote`
  records which remote name was chosen, `origin` by default; a
  remoteless project is legal and keyless until adoption). A clone's
  identity is its `id`; its key is its **git common-dir**
  (`git rev-parse --path-format=absolute --git-common-dir` — identical
  from any subdirectory and any linked worktree). Slug and label are
  names: mutable, human, never keys. Slug rename = directory rename
  plus field edit; nothing else moves, because sessions reference the
  project by recorded facts, not by live lookup.
  *Alternative:* keep slug-as-key (old clast). Rejected: it is exactly
  the conflation wip's model exists to fix — rename, move, and fork
  all corrupt a name-keyed registry.
