# retro — flow

Render a project→day retrospective: for each project active on the
target day (or window), each day's work grouped by issue and by MR or PR,
with one short note per session, and the project's breadcrumbs. This flow
writes nothing — it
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
`pr`, `issue` or `work_item`) and its `url`. Refs are only for placing and
linking the work (§3, §4); never put them in a summary prompt.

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
line, a `Kind:` line, a `State:` line for a review, a `Topic:` line, one
`Ref: <id> | <note>` line for each issue, MR or PR that the session worked
on, a `Note:` line for the whole session, and zero to two `Open:` lines.

*Non-normative (verb form):* one failed LLM request does not end the
run. The verb retries first. When the request still fails, it skips
that session and goes on. §4 then shows the session's title with
`(summary failed)`. The verb never caches a failure, so a rerun asks
only for the failed items.

**Decision:** a session with no entry body (an uncurated session in the
window's `sessions` list) is listed by state in §3, but produces no
summary here — there is nothing curated to condense. A noise session
produces no summary either, curated or not.

## §3 — Group the work

Keep the payload's own order of projects: registered groups alphabetical
by project slug, then unregistered groups, then the no-project bucket.
Leave noise sessions out of the groups and
count them by `noise_reason`. A session whose card says `Kind: noise`
(the model judged it no real work) is noise too: leave it out and count
it under the reason `judged noise`, after the other reasons.

Inside a project, take each day by itself, and its sessions in start
order. Place each card by its `Ref:` lines:

- **Find each ref's title and issue.** Ask the forge (`glab` or `gh`),
  read-only. An MR's issue is the `#N` that starts its title, else the
  issue that the forge says it closes. An id with a name in front
  (`widget!12`) is in that repository; any other is in the session's own
  project. Drop an id that the forge does not have and that the session's
  `refs` (§1) do not hold. When you cannot ask the forge, use the ids and
  the topics alone.
- **Drop an issue** from a card that also lists an MR of that issue.
- **An MR with an issue** stands under that issue. An issue that a session
  worked on directly is an item of its own.
- **An MR with no issue** stands alone. When one session has two to six of
  them, list them under the session's topic. When it has more than six
  refs with no issue, do not list them: count them on the topic's line.
- **A card with no ref** is an item with its topic as the name.
- **Several sessions on one ref** share its item. Never merge their notes.

A session with one ref gives it the card's `Note`. With several, each ref
gets the note of its own `Ref:` line, and the topic, when there is one, gets
the card's `Note`.

## §4 — Render the document

Render the document in this shape, as this flow's output:

- A `# Retro: <day>` heading, or `# Retro: <start> to <day>` for a window.
- One `## <project>` section per group that has work or a
  breadcrumb, in the payload's order.
- Inside a project, one bold day label per day that has work
  (`**Tue Nov 17**`), oldest first. A single-day window has no day labels.
- Under each day, one bullet per item, in the order of the first session
  that worked on it:

  ```markdown
  - **[#51] Parser 4 breaking changes**
    - [!46]
      - Replaced `getInt()`. <!-- claude-3e21632f -->
      - Merged. <!-- claude-8968657d -->
  - **[!32] one home for the settings**
    - Dropped the sync script. <!-- claude-dedce2b0 -->
  - **Six backlog matters**
    - Planned, built and merged six. <!-- claude-42dd52ed -->
    - [!53] rename the profile
      - Renamed it, merged.
  ```

  - A line that names work holds only the id and the title, or the topic.
    The top one is bold.
  - Every note is a bullet of its own under that line, also when there is
    only one. It ends in the short session id as an HTML comment. The notes
    of the refs under a topic need no id: the topic's own note has it.
  - Shorten a title that is over 60 characters. Leave out draft marks, the
    issue number and tags. Leave the title out when the MR's title says the
    same as its issue's. With no title, use the topic.
  - More than six refs: `**<topic>** (21 MRs, !58 to !80)`, or
    `(#47 to #51, widget!9)` when they are few runs.
  - Do not mark agent-run sessions.
  - After the title of a review, put its state in parentheses: `(approved)`,
    `(changes)`, `(comment)`, or `(not posted)` for `none`.
  - Open lines are not shown.
  - A summary in another format: the entry title on the bullet, with the
    trimmed summary nested under it.
  - An uncurated session: its state, in parentheses.
  - A stale session is marked: ` (stale)` after its note or title, or
    `, stale` after a state.

  No session id or date in any heading, and no separate sessions list.
- The project's breadcrumbs after its days, under `**Breadcrumbs**`.
- A `## Global breadcrumbs` section after every project.
- When any session was noise, one footer line: `Not listed: N sessions
  with no real work (<count> <reason>, …)`, reasons in the order
  dismissed, not substantive, interrupted, judged noise.
- When any LLM request failed (verb form), one last line counts the
  failures by kind and says to rerun: `_2 LLM requests failed
  (1 session summary, window pass). Rerun to fill them in._`
  The verb then exits 1 (`retro.llm-partial`) after it writes the whole
  document. With `--json`, a `failures` array lists them.
- One blank line between blocks, never more.

Link the id on each line that names work. Then link the references in the
notes from the sessions' `refs` (§1), after the summaries exist:

- In a note, find `MR !N`, `PR #N`, `!N` and `#N`, bold or not. `!N`
  and `MR !N` match only a ref of kind `mr`, and `PR #N` only kind `pr`.
  A bare `#N` matches kind `pr`, `issue` or `work_item`. `MR #N` and
  `PR !N` match nothing.
- Use that note's session's refs. Link a token only when exactly one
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
does not link; `clast retro` does. For a reference in a note that the
session's `refs` do not hold, the verb asks the forge (`glab` or `gh`)
whether the session's own project has that item, and links it only then.
The config key `retro.forge: off` stops every lookup, and `--json` makes
none. `retro.title_max_chars` and `retro.label_max_chars` set the length
of a title.

The user can ask for agent-run sessions another way (the verb form's
`--agent-sessions line|hide|full`; default `line`, as above):

- **hide**: leave agent-run sessions out, and after the footer add one
  line: `Hidden: N agent-run sessions (--agent-sessions line to show)`.
  A project or day left with no work gets no heading.
- **full**: add each Open line of an agent-run session after its first
  note, as `- Open: <item>`. Human and
  mixed sessions still show no Open lines.

The `--json` payload is the same whatever this choice is.

*Non-normative (skill form):* show agent-run sessions like any other
unless the user asks to hide them or to see their open lines.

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
`--rollup`). The roll-up keeps §3's work, moves reviews to a table, and
adds a summary at the top and a list of open work at the end.

### §5.1 — Take the reviews out

Cards with `Kind: review` do not go into the day's work. They become the
project's review table. When agent-run sessions are hidden, leave agent
cards out before this step. An uncurated session is not listed.

### §5.2 — Roll up the window

For a window of more than one day, send the work to the roll-up
prompt pair: `prompts/retro-rollup-system.md` and
`prompts/retro-rollup-user.md`. Fill `{{start}}` and `{{end}}` with the first
and last day that has work or a review. Fill `{{work}}` with one block per
project: `Project: <name>`, `Reviews: <n>` when it has any, then for each day
its date and one line per note, `- <id and title>: <note>`. Use the title
that §4 shows, or the topic when there is none. After the title of an MR or
PR, name its issue: `(issue #51)`. Fill
`{{open}}` with one line per Open item, `- <project>, <day>: <item>`, or
`none`. Name a project by its registered slug, or by the full working
directory for an unregistered group (the `cwd` of its rows).

The answer has an `## At a glance`
section (at most one bullet per project) and a `## Carry-over` section
(open items still open at the window end). A Carry-over line is
`- <project> | <id> <words> | <what is still open>`, with no id when the work
has none. A single-day window skips this step.

### §5.3 — Render the roll-up

- The `# Retro:` heading, as in §4.
- `## At a glance` (multi-day only, and only when it has bullets), then
  a `---` line.
- One `## <project>` section per project with work, reviews or
  breadcrumbs: the days as in §4, then a `**Reviews**` table with
  the columns `Day | Issue | MR | State | Notes`, then the project's
  breadcrumbs. One row per review session:
  - **Issue**: the issue that the MR belongs to, in bold. Blank when there is
    none.
  - **MR**: the MR and its title, as in §4. With no MR, the topic. Bold when
    the Issue cell is blank.
  - **State**: `None`, `Comment`, `Changes` or `Approved`.
  - **Notes**: the card's `Note`, then the other issues on the card, as
    `(also #56)`.
- Global breadcrumbs as in §4, then a `---` line and `## Carry-over`
  (multi-day only, and only when it has bullets). Draw each line as an item of
  §4, with its project in parentheses after the heading. Lines on one issue
  share its bullet. Show a line in another form as written:

  ```markdown
  - **[#37] Move the mailer to Parser 3** (widget)
    - [!57]
      - The last review thread is open.
  - **Release v0.2** (gadget)
    - Not started.
  ```
- The noise footer and the `Hidden:` line as in §4. Count noise in Go or
  by hand; the model never counts.
- Link references as in §4. A review row uses its session's refs. At a
  glance and Carry-over use the refs of the project that the line names. Put At a
  glance's definitions before its `---` line, and Carry-over's after its
  list.

*Non-normative (verb form):* the window pass is cached under
`$XDG_CACHE_HOME/clast/retro/rollup/`, keyed by its rendered prompt. That
prompt holds the titles, so a changed title asks once more. Widening the
window over empty days asks for nothing new. An answer without a section
heading is not cached, so the next run asks again. A failed window pass
leaves out At a glance and Carry-over, and is never cached.
