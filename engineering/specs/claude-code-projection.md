# The claude-code projection

- **V32 — the projection is three skills plus one splice, and the
  projectable set is the namespace.** `install claude-code` writes
  `~/.claude/skills/{wake,brief,retro}/SKILL.md` (stamped, C4.4)
  and splices the SessionStart hook into `~/.claude/settings.json`
  (D5, C4.8: gjson/sjson path edits, one-time `.bak`, byte-golden
  tests). The projectable filter (C4.3) is now structural:
  **exactly the `plumbing` namespace** — the install family and the
  shapes' verb forms are outside it by position, so draft 1's
  "minus self-management" carve-out dissolves. Each SKILL.md is
  thin: hand-written harness judgment (C4.4 asset under
  `assets/claude-code/skills/`) whose core instruction is *read
  `clast plumbing asset flows/<shape>.md` and follow it*, plus a
  generated table of the namespace verbs — name, usage verbatim
  (C3.8), one-line purpose — so the skill can never disagree with
  the binary about what a verb takes. Prompts and flows are never
  rendered into the skill (M18/V6): overrides apply with no
  re-install.
- **V33 — old Q6 resolved: the SessionStart shim is one inline
  command in settings.json.** No shim file on disk, no
  `--background` flag. The spliced hook entry runs a shell
  one-liner that checks `clast` is on PATH (else exits 0
  silently), backgrounds `clast plumbing capture` with all output
  discarded, and exits 0 unconditionally — session start can never
  fail on clast's account (C4.10: the smallest shim, re-expressing
  no verbs; V13 already makes capture silent and self-sufficient,
  so the shim adds nothing but detachment). Exact quoting is a
  build detail pinned by the byte-golden splice tests.
  *Alternative:* project a small script file and point the hook at
  it. Rejected: a second stamped artifact and a path-to-the-script
  concern, for no capability the one-liner lacks.
