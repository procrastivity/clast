# The wake, brief and retro shapes

- **V9 — the wake shape.** Flow (normative in `flows/wake.md`;
  summary here): get the working set (`plumbing wake`); per
  session — `show --transcript --max-turn-chars 2000`, plus
  yesterday's breadcrumbs for the project; draft an entry with the
  wake-draft prompt pair (via `plumbing asset`); the user (or agent
  judgment, in-harness) accepts / edits / dismisses / skips;
  optionally promote decision / common-issue / workflow sections
  into the entry body; accept writes through `curate`, dismissal
  through `dismiss`. Stale sessions are offered as re-curation
  (M7), never revocation. No-op classification never appears — M3
  moved it into capture. **Auto mode** (verb: `--auto`; skill: the
  flow's auto section): non-interactive; drafts below
  `wake.auto_min_chars` are skipped, not written and not dismissed;
  a summary closes the run.
- **V10 — the brief shape.** Flow: `plumbing brief [<project>]`
  (project defaults via cwd resolution, the whereami path); when
  `empty`, report the empty-state guidance and stop; otherwise
  synthesize the working brief with the brief prompt pair. Read
  only — the shape writes nothing, in either form.
- **V11 — the retro shape.** Flow: `plumbing retro [<day>]`; per
  session with an entry body, produce a summary with the
  retro-summary prompt pair; fold summaries into the document and
  render. The verb form keeps a content-fingerprinted summary cache
  under `$XDG_CACHE_HOME/clast/retro/` with `--refresh` (private
  state per V7); the skill form summarizes without one.
