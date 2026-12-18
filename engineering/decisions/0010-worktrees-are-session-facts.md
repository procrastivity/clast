# Worktrees are session facts, not registry rows

| # | Decision |
|---|---|
| S7 | Two registry tiers (Project, Clone); worktree is a per-session fact (`worktree` + `branch` in session.json). |

- **M17 — worktrees are session facts, not registry rows (S7).**
  Capture resolves the clone by common-dir (worktree-invariant), then
  records `worktree` in `session.json`: `""` for the main worktree,
  git's worktree name (the `git worktree add` path basename — not the
  branch) for a linked one. Sessions from different worktrees of one
  clone are always distinguishable by `worktree` + `branch`, including
  worktrees an agent spun up on its own. clast keeps no per-worktree
  state, so it needs no worktree tier.
  Tier-2, deferred with no migration cost (identity is never the
  path): remote **adoption** for keyless projects, moved-clone
  **relink** behind a doctor offer, and explicit relabel.
