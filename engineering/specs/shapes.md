# The wake, brief and retro shapes

**Date**: 2026-09-11

**Status**: implemented

---

## Overview

A shape is one flow with two delivery forms: a top-level `llm` verb and a
projected skill ([ADR-0013](../decisions/0013-shapes-one-flow-two-forms.md)).
The normative flow of each shape is its flow asset, `assets/flows/<shape>.md`,
served by `clast plumbing asset flows/<shape>.md`. This page summarizes each
flow. When this page and a flow asset disagree, the flow asset is correct.

Each flow starts from the document of its plumbing verb
([ADR-0014](../decisions/0014-shape-document-verbs.md)). The fields of those
documents are in [Query verbs](query-verbs.md#the-shape-document-verbs).

**Related Documents**:

- [ADR-0013: A shape is one flow with two delivery forms](../decisions/0013-shapes-one-flow-two-forms.md)
- [ADR-0014: Every shape has a same-named plumbing document verb](../decisions/0014-shape-document-verbs.md)
- [ADR-0015: One OpenAI-compatible endpoint](../decisions/0015-one-openai-compatible-endpoint.md)
- [Curation](curation.md): the states that wake moves sessions between

---

## Behavior

### The wake shape

Wake curates the working set into journal entries.

1. Get the working set with `clast plumbing wake --json`.
2. For each session, in the order of the working set:
   1. Read `clast plumbing show <session> --transcript --max-turn-chars 2000`
      and the project's breadcrumbs of the session's own work day.
   2. Draft an entry with the wake-draft prompt pair. The skill form reads
      the pair through `plumbing asset`; the verb form resolves the same
      assets [in process](asset-verb.md).
   3. The user, or the agent's judgment in a harness, accepts, edits,
      dismisses or skips the draft. Optionally, decision, common-issue and
      workflow sections are promoted into the entry body.
   4. Accept writes through `plumbing curate`. Dismiss writes through
      `plumbing dismiss`, which refuses a session that has an entry
      ([Curation](curation.md)).
3. A summary closes the run.

A stale session is offered for re-curation, never revoked
([Curation](curation.md)). It has an entry, so it cannot be dismissed. The
interactive verb then prints "cannot dismiss" and counts the session as
skipped. No-op classification never appears in wake,
because capture does it.

`--since <-Nd|-Nw|all>` sets the working-set window for one run, in both
auto and interactive runs. Without the flag, the `since` config key sets it.
The window does not change which breadcrumbs a draft reads: they are always
those of the session's own work day, which is its `started_at` under
`day_cutoff` ([Locators](locators.md#day-and-duration-grammar)).

**Interactive mode (verb form).** Each draft shows with a number menu:
accept, edit, dismiss, skip. Edit asks for a one-line feedback description,
generates the draft again with the feedback in the request, and returns to
the same menu. A draft that fails to generate skips the session with a
stderr diagnostic, as in auto mode.

**Auto mode** (verb: `--auto`; skill: the auto section of the flow) is
non-interactive:

- A draft shorter than `wake.auto_min_chars` (default 60) is skipped: it is
  not written and not dismissed, so it stays available for a later
  interactive pass.
- A draft at or above the threshold is accepted.
- Nothing is dismissed or promoted.
- A draft that fails to generate is skipped with a stderr diagnostic.

An empty working set needs no LLM configuration: no endpoint call is made.

### The brief shape

Brief gives a working brief for one project. It is read-only: the shape
writes nothing, in either form.

1. Get the material with `clast plumbing brief [<project>] --json`. With no
   `<project>`, the project comes from the cwd, through the same resolution
   as `whereami`.
2. When `empty` is true, report the empty-state guidance and stop, with no
   LLM call.
3. Otherwise, synthesize the working brief with the brief prompt pair.

`--since <-Nd|-Nw|all>` limits only the recent curated entries. Today's
breadcrumbs and today's sessions have no window. Without the flag, the
`since` config key sets the window.

### The retro shape

Retro looks back over a day or a window.

1. Get the document with `clast plumbing retro [<day>] --json`.
2. For each session with an entry body, produce a summary with the
   retro-summary prompt pair. A noise session (dismissed, not substantive,
   or interrupted) is never summarized.
3. Group each day's sessions by issue, then by MR or PR, and render the
   document.

The default `<day>` comes from the config key `retro.default_day`
(`today`, `yesterday` or `-Nd`; shipped value `yesterday`). A positional
`<day>` always wins, and the key is read only when no positional is given.
`--since <-Nd|-Nw>` or `--days N` widens the day into a window that ends at
`<day>`.

**Verb form.** The verb form keeps a content-fingerprinted summary cache
under `$XDG_CACHE_HOME/clast/retro/`, so an unchanged session is not
summarized again. `--refresh` bypasses the cache. The cache is private state
of the verb form ([ADR-0013](../decisions/0013-shapes-one-flow-two-forms.md)).
`--rollup` renders the roll-up page: reviews stand in a table for each
project, and a window of several days also has "At a glance" and "Carry-over"
sections. `--agent-sessions line|hide|full` sets how human output shows
agent-run sessions: like any other (`line`), left out, or with their open
lines. The page does not mark them. `--json` has each card's `driver`.

**The page.** Each summary is a card. It says which issues, MRs and PRs the
session worked on, with a note for each, and a topic for work that has none.
Go sorts the cards into day, then issue, then MR or PR. No LLM call merges
sessions, so each session keeps its own note:

```markdown
**Tue Dec 29**
- **[#51] Parser 4 breaking changes**
  - [!46]
    - Replaced `getInt()`, asked for review again. <!-- claude-3e21632f -->
    - Merged. <!-- claude-8968657d -->
- **Six backlog matters**
  - Planned, built and merged six. <!-- claude-42dd52ed -->
  - [!53] rename the profile
    - Renamed it, merged.
```

- A line that names work holds only its id and title. Every note is a bullet
  below it, also when there is only one.
- An MR title that repeats its issue's title is left out.
- An MR with no known issue stands alone. When one session has two or more of
  them, they stand under the session's topic. Above six refs, the topic's line
  counts them.
- A session that names no ref shows its topic. An uncurated session shows its
  state.
- A review shows its state in parentheses, or stands in the `--rollup` table.

**The roll-up.** The review table has the columns `Day`, `Issue`, `MR`,
`State` and `Notes`. One LLM request, the window pass, writes At a glance and
Carry-over from the grouped work, with its titles. In At a glance the model
names work in words, with the id in parentheses. A Carry-over line has three
fields: project, id with a few words, and what is still open. Go reads the id
in that project and draws the line like any other item, with its title and its
issue. An id that does not exist is dropped, and the model's words stand in. A
line in another form is shown as written.

**Titles and links.** The verb asks the forge for the title and the issue of
each ref on a card, through `glab` or `gh`
([ADR-0019](../decisions/0019-retro-reads-forge-titles.md)). An id is in the
session's own project unless the card or the transcript's links say
otherwise. That project is the registered remote, else the `origin` of the
session's working directory. An id that the forge does not have, and that the
transcript never linked, is dropped. The LLM shortens a long title. Go refuses
an answer that is too long or that has a number the title lacks, and then
cuts the title instead.

A reference inside a note is only a link. One that the transcript linked needs
no lookup. Any other is linked only when the forge has it.

The answers are cached under `$XDG_CACHE_HOME/clast/forge/`, and `--refresh`
bypasses that cache too. The config key `retro.forge` (`auto` or `off`)
controls the lookup. With `off`, topics stand in for titles, and no MR stands
under its issue. `--json` makes no lookup.

**JSON.** An entry has the card's fields: `driver`, `kind`, `review_state`,
`topic`, `card_refs`, `note` and `open`. A summary in another format, from a
user's own prompt, has `headline` instead, and the page shows its text as
written. `--rollup` adds `rollup`, `days` (the grouped work) and `reviews`.
A `rollup.carry_over` item has `project`, `ref`, `topic` and `text`. A review
row has `day`, `session`, `agent`, `topic`, `refs`, `state` and `note`. The
document has no titles, so its window pass is another request than the
page's.

**Skill form.** The skill form summarizes every session fresh, with no
cache.

A window with no entry-bearing session needs no LLM configuration: no
endpoint call is made.

---

## Error Handling

| Error Condition | Error Code/Type | Recovery |
|---|---|---|
| `brief` in an unregistered cwd with no `<project>` | `refusal.unknown-clone` | Run `clast init`, or name the project |
| `brief` outside a git repository with no `<project>` | `validation.not-a-git-repo` | Name the project |
| `retro.default_day` holds a bad value (`retro`) | `validation.config` (exit 1) | Fix the key: `today`, `yesterday` or `-Nd` |
| `retro.forge` holds a bad value (`retro`) | `validation.config` (exit 1) | Fix the key: `auto` or `off` |
| `retro.title_max_chars` or `retro.label_max_chars` holds a bad value (`retro`) | `validation.config` (exit 1) | Fix the key: a whole number, at least `0` and `30` |
| A forge lookup fails (`retro`) | one stderr line, exit code unchanged | Log in with `glab` or `gh`, or set `retro.forge: off` |
| A bad `--since` value (`wake`, `brief`) | plain error (exit 2) | Fix the flag |
| A bad `since` config value (`wake`, `brief`) | `validation.config` | Fix the key |
| `brief <project>` names no registered project | `validation.unknown-locator` | Run `clast projects` for the slugs |
| A bad `wake.auto_min_chars` value (`wake`) | plain error (exit 2) | Fix the key |
| One retro LLM request still fails after its retries | `retro.llm-partial` (exit 1) | Rerun: failures are never cached, so a rerun asks only for the failed items |

`retro.default_day` refuses a `YYYY-MM-DD` date, because a fixed date in a
config file goes stale the day after it is written. It also refuses `-Nw`,
because `<day>` has no week form.

When one retro LLM request fails, the run goes on. The failed session shows
its title and "(summary failed)". A
failed window pass leaves out "At a glance" and "Carry-over". A last line
counts the failures and says to rerun.

---

## Revision History

| Version | Date | Changes |
|---|---|---|
| 1 | 2026-09-11 | The three shape flows |
| 2 | 2026-12-03 | Retro skips and reports a failed LLM request (`retro.llm-partial`) |
| 3 | 2026-12-17 | `--since` on `wake` and `brief`; `retro.default_day` |
| 4 | 2026-12-22 | A wake draft reads the breadcrumbs of the session's own day, not yesterday's |
| 5 | 2026-12-30 | `retro` looks up references on their forge; `retro.forge` |
| 6 | 2026-12-30 | `retro` groups each day by issue and MR; the day-digest pass and its prompt pair are removed |
| 7 | 2026-12-30 | The `--rollup` review table has issue, MR and state columns; At a glance and Carry-over name work by title |
