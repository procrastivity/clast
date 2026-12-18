# Glossary

| Term | Meaning | Fate vs old model |
|---|---|---|
| **Session** | One agent conversation, identified by `(harness, native id)` (M11). | Kept, widened beyond Claude Code. |
| **Harness** | The agent tool a session ran in: `claude`, `codex`, `pi`, `opencode`, `hermes`, `cursor`, `devin`, … v1 implements `claude` only (M12). | New. |
| **Source** | The per-harness reader: how sessions are discovered, correlated to a project, and captured (M12). | New — generalizes the old Claude-only decode/classify libs. |
| **Transcript** | The session's persisted record, in its harness's native format. | Kept, no longer Claude-shaped by definition. |
| **Capture** | The act of copying a live transcript into the journal, and the copy itself. | Renames *snapshot* (M2). |
| **Journal** | The whole durable store. | Kept — it is the product's soul. |
| **Entry** | A curated markdown record of a session, written by the user (through wake). | Kept. |
| **Breadcrumb** | A one-line in-flight note, project-scoped or global. | Kept. |
| **Project** | A logical workspace: one repo, however many clones of it exist. Stable internal **id**; keyed by its **normalized remote** when one exists; named by its **slug** (M15). | Widened — lifted from wip's Repo tier. |
| **Clone** | One concrete directory holding the project on one machine, keyed by its git common-dir, named by a **label** (dev/perf/review-style). Host-scoped (M15, S6). | New as an explicit entity — replaces path→slug registry lines. |
| **Slug / Label** | Slug names the project; label names the clone. Both are mutable human names, never keys (M15). Label defaults follow the ladder in M16. | Kept as words, re-founded on wip's identity rules. |
| **Worktree** | A linked git worktree of a clone. Not a registry entity — recorded per session as a fact (M17, S7). | New as vocabulary; agent-spawned worktrees stay distinguishable. |
| **Curation state** | `captured → curated \| dismissed`, per session, single-sourced. | New — replaces manifest flags + `.dismissed.jsonl` + entry-existence inference. |
| **Stale** | A curated session whose transcript grew after curation. Derived, never stored as a flag. | Kept as a concept, moved to derived-only. |
| **Day bucket** | The work day a session belongs to, computed from its start time and the `day_cutoff` offset (default `04:00`). | Kept. Semantics live in code, never in the tree (M8). |
| **Machine** | The hostname that performed a write. | Promoted from frontmatter trivia to a structural part of the sync story (M5). |

Dropped vocabulary: **manifest** (the append-only snapshot log — the
tree replaces it, M4; the word is contract-reserved, C3.5),
**registry** (collides with `internal/harness/registry`, C4.2 — the
docs say "the projects file"), **porcelain/plumbing** as user-facing
words (the surface doc owns the replacement framing). *[Amended
2026-09-11, Pass 2 markup (S8): SURFACE V1/V2 returns **plumbing**
as a user-facing word in exactly one place — the namespace label
`clast plumbing` — and keeps **porcelain** as a design-doc word.]*

- **M1 — the session is the unit of the model.** Everything the journal
  knows about a conversation hangs off one session directory. There are
  no cross-session logs to reconcile.
- **M2 — "capture", not "snapshot".** Capture names the act (bring a
  session into the journal) and reads as a verb the surface can use
  directly. "Snapshot" suggests a point-in-time copy of a whole store
  and collides with backup vocabulary.
  *Alternative:* keep "snapshot" for user familiarity. Rejected because
  the fresh start (S1) is precisely the moment renames are free.
