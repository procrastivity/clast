# Query verbs

- **V17 — `sessions`: one query verb over the tree.** Filters:
  `--state captured|curated|dismissed` (repeatable), `--stale`
  (derived per M7, composes with `--state curated`),
  `--project <slug>`, `--harness <h>`, `--machine <name>`,
  `--day <day>`, `--since <duration|all>` (default: the `since`
  config key, V31). Output: one line per session — locator, day,
  project/label, state (+`stale`), title when curated. `--json`
  emits the full fact set (session.json fields + `state`, `stale`,
  `title`); schema filled (V35).
- **V18 — `show`: the single-session view.** Default: facts,
  curation state (+staleness), and the entry body when one exists.
  `--transcript` renders the turns instead, through the session's
  source parser chosen by `transcript.format` (M10/M13) — the one
  sanctioned transcript read (M9); `--max-turn-chars <n>` caps each
  turn's text for prompt budgets (V7). A format with no renderer on
  this build errors `validation.unknown-transcript-format`.
  `--json` emits `{session, curation, stale, entry}`; schema
  filled.

- **V20 — the shape document verbs** (`plumbing wake`,
  `plumbing brief`, `plumbing retro`) are specified in V8; listed
  here as members of the namespace. They are pure queries — no
  writes, no LLM.
- **V21 — `stats` stays, as a cheap tree walk.** Counts by state,
  harness, project, and day range (`--since`, default `all`). One
  walk over the small JSON documents (M9).
  *Alternative:* cut it; `sessions --json | jq` covers ad-hoc
  counting. Kept because it is nearly free and it is the "is the
  journal healthy at a glance" muscle-memory query.
- **V22 — `whereami` survives, widened to the registry model.** It
  answers, for the cwd: project (id, slug, remote), clone (id,
  label, common-dir), worktree (`""` for main, M17), branch,
  machine. The debugging face of `ResolveCurrentClone` (SOURCES §6)
  and the scoping tool flows use before `sessions --project`.
  Unregistered cwd → `refusal.unknown-clone` naming `init`.
  `--json` schema filled.
