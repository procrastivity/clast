# Query verbs

**Date**: 2026-09-11

**Status**: implemented

---

## Overview

The query verbs read the journal and the registry, and write nothing. They
live in the plumbing namespace ([ADR-0012](../decisions/0012-plumbing-namespace.md)):
`sessions`, `show`, `stats`, `whereami`, and the three shape document verbs.
`whereami` is also a top-level alias pair. None of them calls an LLM. The
registry queries `projects` and `clones` are in
[The project registry](registry.md), and `breadcrumbs` is in
[Breadcrumbs](breadcrumbs.md).

**Related Documents**:

- [ADR-0012: One binary, and a plumbing namespace](../decisions/0012-plumbing-namespace.md)
- [ADR-0014: Every shape has a same-named plumbing document verb](../decisions/0014-shape-document-verbs.md)
- [ADR-0004: Defer the cache](../decisions/0004-defer-the-cache.md): every query walks the tree
- [Locators and day grammar](locators.md): the `<session>`, `<project>` and `<day>` arguments
- [Output and exit codes](output-and-exit.md): which payloads have a filled schema

---

## Behavior

### `sessions`

`sessions` is the one query verb over the session tree. It lists sessions
newest-first by `started_at`. The filters compose:

- `--state captured|curated|dismissed` (repeatable)
- `--stale`: derived as [Curation](curation.md) defines it. It composes with
  `--state curated` and does not replace it.
- `--project <slug>`, `--harness <h>`, `--machine <name>`
- `--day <day>`
- `--since <duration|all>`: default, the `since` config key
  ([clast configuration](../reference/configuration.md))

Human output is one line per session: locator, day, project/label, state
(with `stale`), and the title when the session is curated. Human output has
no byte promise. `--json` emits the full fact set: the `session.json` fields
plus `state`, `stale` and `title`. Its schema is filled.

### `show`

`show <session>` is the single-session view. By default, it prints the
facts, the curation state (with staleness), and the entry body when one
exists. `--json` emits `{session, curation, stale, entry}`, and its schema
is filled.

`--transcript` renders the turns instead, through the renderer that the
session's `transcript.format` selects
([ADR-0005](../decisions/0005-store-bytes-not-semantics.md),
[Session sources](../architecture/sources.md)). It is the only query verb
that opens a transcript ([ADR-0004](../decisions/0004-defer-the-cache.md));
outside this namespace, [analyze](analyze-transcripts.md) does too. With
`--transcript`, `--json` emits `{turns}`. `--max-turn-chars <n>` caps the
text of each turn at that many runes, for prompt budgets
([ADR-0013](../decisions/0013-shapes-one-flow-two-forms.md)).

### `stats`

`stats` counts sessions by curation state, harness, project and day, in one
walk over the small JSON documents ([ADR-0004](../decisions/0004-defer-the-cache.md)).
`--since <duration|all>` restricts the walk. Its default is `all`, not the
`since` config key.

`stats` stays although `sessions --json | jq` can count ad hoc. It costs
almost nothing, and it is the quick check that the journal is healthy.

### `whereami`

`whereami` answers, for the cwd:

- the project: id, slug, remote
- the clone: id, label, git common-dir
- the worktree: `""` for the main worktree
  ([ADR-0010](../decisions/0010-worktrees-are-session-facts.md))
- the branch: empty for a detached HEAD
- the machine

It is the debugging face of `registry.ResolveCurrentClone`, the same
resolution that `init` and capture use. No flow calls it. `--json` has a
filled schema.

### The shape document verbs

`plumbing wake`, `plumbing brief` and `plumbing retro` emit the starting
document of each shape ([ADR-0014](../decisions/0014-shape-document-verbs.md)).
They are pure queries: no writes, no LLM calls. Human output is a readable
Markdown document. `--json` is the structure, and its schema is filled.

#### `plumbing wake`

The working set: every session in state `captured`, plus every curated
session that is stale. A curated session that is not stale, and a dismissed
session, never appear.

- `--since <duration|all>` restricts the set. Its default is the `since`
  config key, through the same resolution that `sessions` uses.
- The order is project-grouped, the most recently active project first, and
  chronological within each group. The order is a plumbing fact, not
  presentation.
- `--json` emits the sessions in the shape that `sessions --json` embeds,
  plus the merged `auto_min_chars` value that the auto section of the wake
  flow reads.

#### `plumbing brief`

`plumbing brief [<project>]` emits the gathered material for one project:

- recent curated entries, grouped by workspace (the clone label, or the
  branch when there is no label), with the current workspace first, capped
  at 3 per group and 8 in total
- today's breadcrumbs for the project
- today's sessions for the project

`<project>` is a registry locator (id or slug). With none, the project comes
from the cwd, through the `whereami` resolution. `--since <duration|all>`
restricts only the recent-entries window. Its default is the `since` config
key. There is no `--limit`: the caps are owned here. `empty` is `true` when
the entries, the breadcrumbs and the sessions are all empty.

#### `plumbing retro`

`plumbing retro [<day>]` emits the project→day document: per project, the
sessions of the window with state and titles, the entry body of each session
that has one, and the breadcrumbs of the window.

- The default `<day>` comes from the config key `retro.default_day`
  (`today`, `yesterday` or `-Nd`; shipped value `yesterday`). A positional
  `<day>` always wins.
- `--since <-Nd|-Nw>` widens the day into a window from `<day>` minus the
  duration through `<day>`, inclusive. `--days N` gives the same window in
  days: N days that end at `<day>`. `--days 1` is exactly `<day>`, and
  `--days 15` is `--since -14d`. The two flags do not combine.
- `all` is not accepted. The window is anchored to a fixed day, never to
  now, and breadcrumbs have no unbounded reader.
- Each session row carries derived facts: `duration_s`, `subagents` and
  `noise`. `noise_reason` (dismissed, not substantive, or interrupted) is
  present only when `noise` is true.
  Session and entry rows also carry the `refs` of `session.json` when
  capture found any.
- A project that only a breadcrumb names still gets its own group. A
  breadcrumb with a null slug is reported separately, outside every project
  group (`global_breadcrumbs`).
- Groups sort alphabetically by project slug: registered projects, then
  unregistered clones, then the no-project bucket last.
- Noise sessions stay in `--json` (`noise: true`). Human output leaves them
  out and counts them on a last line.

The summary cache belongs to the `retro` verb form, never to this verb
([ADR-0013](../decisions/0013-shapes-one-flow-two-forms.md)).

---

## Error Handling

| Error Condition | Error Code/Type | Recovery |
|---|---|---|
| `show` on a format with no renderer in this build | `validation.unknown-transcript-format` | Use a build that has the source |
| `whereami`, or `plumbing brief` with no `<project>`, in an unregistered cwd | `refusal.unknown-clone`, naming `clast init` | Run `clast init` |
| `whereami`, or `plumbing brief` with no `<project>`, outside a git repository | `validation.not-a-git-repo` | Run it inside a clone, or name the project |
| `show` with a prefix that matches no session | `not-found.session` | List the names with `plumbing sessions` |
| `show` with a prefix that matches several sessions | `validation.ambiguous-locator` | Use a longer prefix |
| `plumbing brief <project>` names no registered project | `validation.unknown-locator` | List the slugs with `plumbing projects` |
| `sessions --state` with an unknown state | `validation.unknown-state` | Use `captured`, `curated` or `dismissed` |
| `sessions --harness` with an unknown source | `validation.unknown-harness` | Use an implemented source |
| `plumbing retro` with a bad `retro.default_day` | plain error (exit 2) | Fix the key |
| A bad `since` config value (`sessions`, `plumbing wake`, `plumbing brief`) | plain error (exit 2) | Fix the key |

---

## Revision History

| Version | Date | Changes |
|---|---|---|
| 1 | 2026-09-11 | The query verbs |
| 2 | 2026-09-12 | `plumbing wake --json` carries `auto_min_chars` |
| 3 | 2026-12-03 | `plumbing retro` is project→day, takes `--days`, and adds derived session facts |
| 4 | 2026-12-17 | `plumbing retro` reads `retro.default_day` |
