# clast CLI

Top level (porcelain — what bare `clast --help` shows, in this
order):

| Verb | Kind | Usage (C3.8) | Purpose |
|---|---|---|---|
| `wake` | llm | — | Curate recent sessions (shape, §3) |
| `brief` | llm | `[<project>]` | Working brief for a project (shape, §3) |
| `retro` | llm | `[<day>]` | Look back over a period (shape, §3) |
| `init` | plumbing | — | Register the current clone; creates the project when unknown |
| `breadcrumb` | plumbing | `<text>` | Jot an in-flight note (project-scoped by cwd, or `--global`) |
| `doctor` | plumbing | — | Flat findings: install drift + journal + projects-file checks |
| `install` | plumbing | `<harness>` | Project into a harness (C4.1) |
| `uninstall` | plumbing | `<harness>` | Remove the stamped projection |
| `version` | plumbing | — | Version, commit, build date |
| `plumbing` | — (group) | — | The deterministic substrate; run for its own help |
| `manifest` | plumbing | — | Machine self-description (C3.1); listed last, one-line help |

`clast plumbing` (substrate — all kind `plumbing`):

| Verb | Usage (C3.8) | Purpose |
|---|---|---|
| `capture` | — | Discover and capture live sessions (M12/M13); hook and cron target |
| `curate` | `<session>` | Write the entry; moves the session to `curated` (M-§2) |
| `dismiss` | `<session>` | Mark a session `dismissed`, with a reason |
| `undismiss` | `<session>` | Return a dismissed session to `captured` |
| `sessions` | — | List sessions with filters over state and facts |
| `show` | `<session>` | One session: facts, curation, entry; `--transcript` renders turns |
| `breadcrumbs` | — | List breadcrumbs by day and project |
| `wake` | — | The wake shape's deterministic working set (V20) |
| `brief` | `[<project>]` | The brief shape's gathered material document (V20) |
| `retro` | `[<day>]` | The retro shape's day→project document (V20) |
| `stats` | — | Counts over the journal: by state, harness, project, day range |
| `projects` | — | List projects from the projects file |
| `clones` | `[<project>]` | List clones, all machines, marking each row's machine |
| `whereami` | — | Resolve cwd → project, clone, label, worktree, branch |
| `asset` | `<path>` | Print a resolved asset; provenance on `--json` (M18) |

Global flags: `--json` and `-v/--verbose` only (C2.3; D8 already
dropped `--quiet`, `--journal-dir`, `--projects-dir`). Manifest
wrinkle: the verbs list records qualified names
(`"plumbing sessions"`) with each verb's own usage verbatim —
C3.8-conformant; nothing in C3.1 mandates a flat name space.


- **V29 — the chassis verbs.** `install <harness>` /
  `uninstall <harness>` / `version` are top level (the C4.1 triad
  is human-facing by definition). `manifest` stays a top-level
  invocation because C3.1's mechanical check runs
  `clast manifest --json` — but help lists it last with one-line
  text; it is porcelain by placement, machine-facing by nature.
  *Alternative:* hide `manifest` from help entirely (cobra
  `Hidden`). Rejected: a verb the conformance checker exercises
  should be discoverable by the human debugging it.
