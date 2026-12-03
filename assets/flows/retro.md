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
from that entry: the project, the session's `started_at`, the top-level
`day` (when the window is a single day), the session id, and the entry
body. Call the LLM (verb form) or produce the summary directly (skill
form).

**Decision:** a session with no entry body (an uncurated session in the
window's `sessions` list) is listed by state in §3, but produces no
summary here — there is nothing curated to condense. A noise session
produces no summary either, curated or not.

## §3 — Fold summaries into the document

Attach each §2 summary to its session, within its project's group and
that session's day — so a project's section carries one bullet per
non-noise session, and, for the curated ones, a condensed summary in
place of the full entry body. Leave noise sessions out of the groups and
count them by `noise_reason`. Preserve the payload's own ordering: registered groups alphabetical
by project slug, then unregistered groups, then the no-project bucket,
global breadcrumbs reported separately from every group.

## §4 — Render the document

Render the document in this shape, as this flow's output:

- A `# Retro: <day>` heading, or `# Retro: <start> to <day>` for a window.
- One `## <project>` section per group that has a listed session or a
  breadcrumb, in the payload's order.
- Inside a project, one bold day label per day that has listed sessions
  (`**Tue Nov 17**`), oldest first. A single-day window has no day labels.
- Under each day, one bullet per session: the entry title (the state, in
  parentheses, for an uncurated session), then the short session id as
  an HTML comment (`<!-- claude-dedce2b0 -->`). The trimmed summary nests
  under the bullet. No session id or date in any heading, and no separate
  sessions list.
- The project's breadcrumbs after its days, under `**Breadcrumbs**`.
- A `## Global breadcrumbs` section after every project.
- Last, when any session was noise, one footer line: `Not listed: N
  sessions with no real work (<count> <reason>, …)`.
- One blank line between blocks, never more.

*Non-normative (verb form):* summaries are served from a
content-fingerprinted cache under `$XDG_CACHE_HOME/clast/retro/`, keyed
so an unchanged entry is not re-summarized on a later run; `--refresh`
bypasses the cache and recomputes. This cache is the verb form's own
private state (SURFACE V7/V11) — it holds no logic the skill form cannot
reproduce, only a shortcut around repeat LLM calls.

*Non-normative (skill form):* every summary is produced fresh, with no
cache — there is no `$XDG_CACHE_HOME` equivalent to check or bypass in
this form.
