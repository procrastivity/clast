# retro — flow

Render a project→day retrospective: for each project active on the
target day (or window), each day's sessions as one bullet apiece, the
curated ones condensed into short summaries, and the project's
breadcrumbs. This flow writes nothing — it
renders a document, it does not curate.

## §1 — Gather the window

Run `clast plumbing retro --json`, which defaults `<day>` to yesterday;
optionally name a different day: `clast plumbing retro <day> --json`,
where `<day>` is the V5 day grammar (`YYYY-MM-DD`, `today`, `yesterday`,
`-Nd`). `--days N` widens the single day into the N days ending at
`<day>`; `--since <duration>` does the same by duration (`--days 15`
equals `--since -14d`), never `all` — the window is always anchored to a
fixed day. Pass at most one of the two.
The payload groups, per project (registered projects alphabetical by
slug, then unregistered groups, then the no-project bucket last): that
project's sessions with state and title, the entry
body for every session that has one, and the project's breadcrumbs in
the window; a `global_breadcrumbs` list sits outside every group for
breadcrumbs naming no project. A session with no registered project but
a recorded working directory groups as `<basename> (unregistered)` — the
full path in place of the basename when two directories share one — so
an unregistered clone still reads as its own project.

Every session and entry row carries `duration_s`, `subagents`, `noise`
and `noise_reason`. Take `noise` as given; do not recompute it. A session
is noise when it is dismissed, not substantive, or has at most one user
prompt and was either interrupted or shorter than 15 seconds — the
payload has already applied that rule.

## §2 — Summarize each entry

For every session with an entry body — every row in a group's `entries`
list whose `noise` is false — produce a short summary using the retro-summary prompt pair,
resolved through `plumbing asset`: `clast plumbing asset
prompts/retro-summary-system.md` and `clast plumbing asset
prompts/retro-summary-user.md`. Fill the user template's placeholders
from that entry row. Every value is a fact about the one session, never
about the window:

- `{{project}}`: the group's `project` (`(no project)` for the
  no-project bucket).
- `{{day}}`: the session's own day (the top-level `day` when the window
  is a single day).
- `{{started_at}}`: `started_at`, in UTC RFC 3339.
- `{{session_id}}`: `session_id`.
- `{{title}}`: `title`.
- `{{tags}}`: `tags`, joined with `, `; `none` when the list is empty.
- `{{duration}}`: `duration_s` in whole minutes: `47 min`,
  `2 h 05 min`, `under 1 min`, or `unknown` when it is 0.
- `{{user_messages}}`: `counts.user`.
- `{{assistant_messages}}`: `counts.assistant`.
- `{{subagents}}`: `subagents`.
- `{{body}}`: `body`.

Call the LLM (verb form) or produce the summary directly (skill form).
The summary is a card in the shape the system prompt gives: a `Driver:`
line, a `Kind:` line, a bold-lead headline, and zero to two `Open:`
lines.

**Decision:** a session with no entry body (an uncurated session in the
window's `sessions` list) is listed by state in §3, but produces no
summary here — there is nothing curated to condense. A noise session
produces no summary either, curated or not.

## §3 — Fold summaries into the document

Attach each §2 summary to its session, within its project's group and
that session's day — so a project's section carries one bullet per
non-noise session, and, for the curated ones, a condensed summary in
place of the full entry body. Leave noise sessions out of the groups and
count them by `noise_reason`. A session whose card says `Kind: noise`
(the model judged it no real work) is noise too: leave it out and count
it under the reason `judged noise`, after the other reasons. Preserve the payload's own ordering: registered groups alphabetical
by project slug, then unregistered groups, then the no-project bucket,
global breadcrumbs reported separately from every group.

## §4 — Render the document

Render the document in this shape, as this flow's output:

- A `# Retro: <day>` heading, or `# Retro: <start> to <day>` for a window.
- Under the heading, only when at least one 🤖 bullet is printed, one
  legend line: `🤖 = mostly agent-run (agents built it; the user planned
  or reviewed).`
- One `## <project>` section per group that has a listed session or a
  breadcrumb, in the payload's order.
- Inside a project, one bold day label per day that has listed sessions
  (`**Tue Nov 17**`), oldest first. A single-day window has no day labels.
- Under each day, one bullet per session, ending in the short session id
  as an HTML comment (`<!-- claude-dedce2b0 -->`):
  - A `Driver: human` or `Driver: mixed` card: the card's headline. A
    headline of several lines puts its first line on the bullet and
    nests the rest under it.
  - A `Driver: agent` card: one line, `- 🤖 <headline> <!-- … -->`.
  - Open lines are not shown.
  - A summary with no `Driver:`/`Kind:` header (an older summary): the
    entry title on the bullet, with the trimmed summary nested under it.
  - An uncurated session: its state, in parentheses.

  No session id or date in any heading, and no separate sessions list.
- The project's breadcrumbs after its days, under `**Breadcrumbs**`.
- A `## Global breadcrumbs` section after every project.
- When any session was noise, one footer line: `Not listed: N sessions
  with no real work (<count> <reason>, …)`, reasons in the order
  dismissed, not substantive, interrupted, judged noise.
- One blank line between blocks, never more.

The user can ask for agent-run sessions another way (the verb form's
`--agent-sessions line|hide|full`; default `line`, the one 🤖 line
above):

- **hide**: leave agent-run sessions out, and after the footer add one
  line: `Hidden: N agent-run sessions (--agent-sessions line to show)`.
  A project or day left with no listed session gets no heading.
- **full**: keep the agent-run session's 🤖 bullet, and nest each of its
  Open lines under it as `- Open: <item>`. Human and
  mixed sessions still show no Open lines.

The `--json` payload is the same whatever this choice is.

*Non-normative (skill form):* render agent-run sessions as one 🤖 line
each unless the user asks to hide them or to see them in full.

*Non-normative (verb form):* summaries are served from a
content-fingerprinted cache under `$XDG_CACHE_HOME/clast/retro/`, keyed
so an unchanged entry is not re-summarized on a later run; `--refresh`
bypasses the cache and recomputes. This cache is the verb form's own
private state (SURFACE V7/V11) — it holds no logic the skill form cannot
reproduce, only a shortcut around repeat LLM calls.

*Non-normative (skill form):* every summary is produced fresh, with no
cache — there is no `$XDG_CACHE_HOME` equivalent to check or bypass in
this form.
