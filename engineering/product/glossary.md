# Glossary

## Terms

| Term | Meaning |
|---|---|
| **Session** | One agent conversation, identified by `(harness, native id)` ([ADR-0006](../decisions/0006-session-identity.md)). |
| **Harness** | The agent tool a session ran in: `claude`, `codex`, `pi`, `opencode`, `hermes`, `cursor`, `devin`, `amp`, … clast implements `claude`, `pi`, `devin` and `amp` ([Session sources](../architecture/sources.md)). |
| **Source** | The per-harness reader: how sessions are discovered, correlated to a project, and captured ([Session sources](../architecture/sources.md)). |
| **Transcript** | The session's persisted record, in its harness's native format. |
| **Capture** | The act of copying a live transcript into the journal, and the copy itself. |
| **Journal** | The whole durable store ([The journal store](../architecture/journal-store.md)). |
| **Entry** | A curated Markdown record of a session, written by the user (through wake). |
| **Breadcrumb** | A one-line in-flight note, project-scoped or global ([Breadcrumbs](../specs/breadcrumbs.md)). |
| **Project** | A logical workspace: one repo, however many clones of it exist. It has a stable internal **id**, it is keyed by its **normalized remote** when one exists, and it is named by its **slug** ([ADR-0008](../decisions/0008-identity-key-and-name.md)). |
| **Clone** | One concrete directory that holds the project on one machine. It is keyed by its git common-dir and named by a **label** (dev, perf, review and so on). A clone is host-scoped ([ADR-0008](../decisions/0008-identity-key-and-name.md), [The journal store](../architecture/journal-store.md)). |
| **Slug / Label** | The slug names the project. The label names the clone. Both are mutable human names, never keys ([ADR-0008](../decisions/0008-identity-key-and-name.md)). Label defaults follow the ladder in [ADR-0009](../decisions/0009-refuse-over-guess.md). |
| **Worktree** | A linked git worktree of a clone. It is not a registry entity. Each session records it as a fact, so agent-spawned worktrees stay distinguishable ([ADR-0010](../decisions/0010-worktrees-are-session-facts.md)). |
| **Curation state** | `captured → curated \| dismissed`, per session, single-sourced in the session directory ([Curation](../specs/curation.md)). |
| **Stale** | A curated session whose transcript fingerprint changed after curation. It is derived, never stored as a flag ([Curation](../specs/curation.md)). |
| **Day bucket** | The work day a session belongs to, computed from its start time and the `day_cutoff` offset (default `04:00`). The semantics live in code, never in the tree ([The journal store](../architecture/journal-store.md)). |
| **Machine** | The hostname that performed a write. It is a structural part of the sync story ([ADR-0002](../decisions/0002-one-writer-per-file.md)). |

## Words clast does not use

- **manifest** for the journal. The tree is the log, so no append-only
  capture log exists ([ADR-0001](../decisions/0001-the-tree-is-the-log.md)).
  The toolsmith contract reserves the word (C3.5): `clast manifest` is
  the machine self-description (C3.1).
- **registry** in user-facing text for the projects and clones files. The
  docs say "the projects file". In code, `internal/registry` holds the
  projects-file logic, and `internal/source/registry` and
  `internal/harness/registry` hold the source and harness tables (C4.2).
- **porcelain** in user-facing text. It is a design-doc word for the
  top-level verbs. **plumbing** is a user-facing word in exactly one
  place: the namespace label `clast plumbing`
  ([ADR-0012](../decisions/0012-plumbing-namespace.md)).

## Model rules

- **The session is the unit of the model.** Everything the journal
  knows about a conversation hangs off one session directory. There are
  no cross-session logs to reconcile.
- **"Capture", not "snapshot".** Capture names the act (bring a
  session into the journal) and reads as a verb the surface can use
  directly. "Snapshot" suggests a point-in-time copy of a whole store
  and collides with backup vocabulary.
  *Alternative:* keep "snapshot" for user familiarity. Rejected because
  the fresh start made renames free.
