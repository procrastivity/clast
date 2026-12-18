# Port and diverge from prior art

| # | Decision |
|---|---|
| S5 | Port and diverge from the owner's own prior art (duo, duo-lab, terminal-multiplexers archive, wip): read and port, never link, no shared module. |

| Project | What it is | Why clast cannot import it |
|---|---|---|
| [kenn-io/agentsview](https://github.com/kenn-io/agentsview) (agentsview.io) | Local Go binary + Svelte UI; syncs sessions from 40+ agents into SQLite/FTS5; token/cost analytics. MIT, ~5.9k stars, very active. | Parsers live in `internal/parser/` (provider pattern: `<agent>.go` + `<agent>_provider.go` per agent, `testdata/` fixtures, a capabilities system). No public package; the normalized model is only visible through its REST API. |
| [vshulcz/deja-vu](https://github.com/vshulcz/deja-vu) | Local Go binary, MIT; parses ~25 harness stores **in place** into `model.Session{Harness, ID, Project, Path, Started, Updated, Messages}` with semantic roles (`user`, `assistant`, `tool-output`, `files`, `command`, `edit`). | Parsers in `internal/sources` (uniform `Load<H>()` / `Parse<H>File` / `...FromOffset` shape). Also internal-only. Its docs carry a complete [per-agent storage table](https://vshulcz.github.io/deja-vu/guide/where-sessions-are-stored.html) — useful cross-check for §3. |
| claude-agent-sdk-go and kin | Driver SDKs — they *run* Claude Code as a subprocess. | They do not read on-disk history at all. |
| claude-code-analytics (Python/Rust), simonw/claude-code-transcripts, claude-devtools (TS) | Claude-only transcript tooling. | Wrong language, Claude-only. |
| wesm/archived-agent-session-viewer | The original viewer. | Archived; superseded by agentsview. |
| agentview/agentview (no "s") | CMS-like backend for conversational agents. | Unrelated to on-disk session reading. |

Both MIT codebases are legally forkable. Neither is worth vendoring:
their parsers are coupled to their own data models, and the owner's
own prior art (§2) is closer to clast's needs. They stay as consultable
prior art — agentsview for breadth of agent coverage, deja-vu for its
storage table and its append-only offset-parsing pattern.

The research record behind this section is `SOURCES.md` (library
landscape, per-harness storage map, verified constraints, fixture
inventory). Design posture from it: no importable library exists;
clast ports the shape of the owner's own prior art — duo's
provider/correlator split and transcript-tail's adapters — and
diverges (plan decision S5: read and port, never link).

  *Alternative:* vendor agentsview's or deja-vu's `internal/` parsers
  (both MIT). Rejected: couples clast to a foreign data model for less
  than the owner's own adapters already give (C1.5; SOURCES.md §1).
