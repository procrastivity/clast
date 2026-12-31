# retro — flow

Render a project→day retrospective: for each project active on the
target day (or window), each day's sessions as one bullet apiece, the
curated ones condensed into short summaries, and the project's
breadcrumbs. This flow writes nothing — it
renders a document, it does not curate.

## §1 — Gather the window

Run `clast plumbing retro --json`, which defaults `<day>` to the
`retro.default_day` config key (`today`, `yesterday` or `-Nd`; shipped
as `yesterday`);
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

Every session and entry row carries `duration_s`, `subagents` and `noise`,
and a noise row also carries `noise_reason`. Take `noise` as given; do not
recompute it. A session is noise when it is dismissed, not substantive, or
has at most one user prompt and was either interrupted or shorter than 15
seconds — the payload has already applied that rule.

A row may also carry `refs`: the forge links found in that session's
transcript, each with a short `ref` (`!N` for a GitLab MR, `#N` for a
GitHub PR or an issue or work item on either forge), a `kind` (`mr`,
`pr`, `issue` or `work_item`) and its `url`. Refs are only for linking
the rendered text (§4); never put them in a summary prompt.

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
  is a single day). Rows carry no day: in a wider window it is the date in
  `started_at` as written there, or the date before it when the clock time
  is earlier than the `day_cutoff` config key (shipped as `04:00`).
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

*Non-normative (verb form):* one failed LLM request does not end the
run. The verb retries first. When the request still fails, it skips
that session and goes on. §3 then shows the session's title with
`(summary failed)`. The verb never caches a failure, so a rerun asks
only for the failed items.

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
  - A stale session is marked: ` (stale)` after a title, or `, stale`
    after a state.

  No session id or date in any heading, and no separate sessions list.
- The project's breadcrumbs after its days, under `**Breadcrumbs**`.
- A `## Global breadcrumbs` section after every project.
- When any session was noise, one footer line: `Not listed: N sessions
  with no real work (<count> <reason>, …)`, reasons in the order
  dismissed, not substantive, interrupted, judged noise.
- When any LLM request failed (verb form), one last line counts the
  failures by kind and says to rerun: `_2 LLM requests failed
  (1 session summary, 1 day digest). Rerun to fill them in._`
  The verb then exits 1 (`retro.llm-partial`) after it writes the whole
  document. With `--json`, a `failures` array lists them.
- One blank line between blocks, never more.

Link the references in the rendered text from the sessions' `refs` (§1),
after the summaries exist:

- In a bullet, find `MR !N`, `PR #N`, `!N` and `#N`, bold or not. `!N`
  and `MR !N` match only a ref of kind `mr`, and `PR #N` only kind `pr`.
  A bare `#N` matches kind `pr`, `issue` or `work_item`. `MR #N` and
  `PR !N` match nothing.
- Use that bullet's session's refs. Link a token only when exactly one
  ref (one URL) matches it. Otherwise leave it plain: a wrong link is
  worse than no link.
- Never link inside a code span, an existing link, an HTML comment or a
  URL, or a token joined to a word (`abc#12`, `#12a`).
- Write reference-style links: `[MR !2960]` in the text, and the
  definitions (`[MR !2960]: <url>`) as one block at the end of the
  project section that first used them. Define a label once. When the
  same label needs a second URL, qualify it with the repository name:
  `[#22][widget #22]` and `[widget #22]: <url>`.
- When the link would start a line and be followed by `:`, or is
  followed by `(` or `[`, write the collapsed form `[#12][]`.

*Non-normative (verb form):* plain `clast plumbing retro` human output
does not link; `clast retro` does. For a reference in a bullet that the
session's `refs` do not hold, the verb asks the forge (`glab` or `gh`)
whether the session's own project has that item, and links it only then.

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

## §5 — Roll up (optional)

Roll up the document only when the user asks for it (the verb form's
`--rollup`). The roll-up replaces §4's per-session bullets with merged
items, and adds a summary at the top and a list of open work at the end.
It has two levels.

### §5.1 — Digest each project's day

For each project and each day, take that day's cards with `Kind: work`
or `Kind: research` (and older summaries, as human work), in start order.

- No such card: the day gets no digest.
- One card: the card is the digest, with no LLM call.
- Two or more: merge them with the day-digest prompt pair, resolved through
  `plumbing asset`: `prompts/retro-day-digest-system.md` and
  `prompts/retro-day-digest-user.md`. Fill `{{project}}` with the
  registered slug, or the full working directory for an unregistered group
  (the `cwd` of its rows), never the display name; fill `{{day}}`, and
  `{{cards}}` with one block per card:
  `[<short id>] driver: <d>, kind: <k>`, the headline, then one
  `Open: <item>` line per Open item.

The answer is one item per line: `- [<id>,…] [🤖 ]<text>`. Keep 🤖 only
when every merged card is agent-driven. When an answer leaves out any
card, discard it and use one item per card.

Cards with `Kind: review` never go into a digest. They become the
project's review table. When agent-run sessions are hidden, leave agent
cards out before this step. Digest items never show Open lines, so
`--agent-sessions full` reads like `line` in a roll-up.

### §5.2 — Roll up the window

For a window of more than one day, merge the digests with the roll-up
prompt pair: `prompts/retro-rollup-system.md` and
`prompts/retro-rollup-user.md`. The answer has an `## At a glance`
section (at most one bullet per project) and a `## Carry-over` section
(open items still open at the window end). A single-day window skips
this level.

### §5.3 — Render the roll-up

- The `# Retro:` heading, and the 🤖 legend when a 🤖 item is shown.
- `## At a glance` (multi-day only, and only when it has bullets), then
  a `---` line.
- One `## <project>` section per project with digests, reviews or
  breadcrumbs: the day labels as in §4, one bullet per digest item ending
  in its session ids as an HTML comment, then a `**Reviews**` table with
  the columns `Day | Review`, then the project's breadcrumbs.
- Global breadcrumbs as in §4, then a `---` line and `## Carry-over`
  (multi-day only, and only when it has bullets).
- The noise footer and the `Hidden:` line as in §4. Count noise in Go or
  by hand; the model never counts.
- Link references as in §4. A digest item uses the refs of all its
  sessions, and a review row uses its session's refs. At a glance and
  Carry-over use the refs of every session in the window. Put At a
  glance's definitions before its `---` line, and Carry-over's after its
  list.

*Non-normative (verb form):* each day digest is cached under
`$XDG_CACHE_HOME/clast/retro/digest/`, keyed by that day's rendered
prompt, so a closed day is not sent again when a later, wider window
contains it. The window pass is cached under `…/retro/rollup/`, keyed by
its own rendered prompt. The days in that prompt are the days that have a
digest or a review, so widening the window over empty days asks for
nothing new. An answer without a section heading is not cached, so the
next run asks again.

*Non-normative (verb form):* a failed day digest shows one bullet per
card, with a failed session's title as its text. A failed window pass
leaves out At a glance and Carry-over. The verb never caches either
failure. The failure footer comes last, as in §4.
