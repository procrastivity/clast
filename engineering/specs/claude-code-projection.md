# The claude-code projection

**Date**: 2026-12-17

**Status**: implemented

---

## Overview

`clast install claude-code` projects clast into Claude Code as three
skills and one splice. `clast uninstall claude-code` removes both.

**Related Documents**:

- [ADR-0013: a shape is one flow with two delivery forms](../decisions/0013-shapes-one-flow-two-forms.md)
- [ADR-0011: assets resolve live through a verb](../decisions/0011-assets-resolve-live.md)
- [ADR-0012: the plumbing namespace](../decisions/0012-plumbing-namespace.md)

---

## Behavior

### The skills

`install claude-code` writes `~/.claude/skills/{wake,brief,retro}/SKILL.md`.
Each skill is its own install target, stamped on its own (C4.4). Each
skill folder belongs to clast alone: nothing else may live in it.

Each SKILL.md is thin. It holds:

- a frontmatter `description`, from the asset
  `claude-code/skills/<shape>/description.txt`. It must be exactly one line
  that is not empty. Otherwise install fails with
  `validation.skill-description` (exit 1).
- the hand-written harness judgment, an asset under
  `assets/claude-code/skills/<shape>/` (C4.4), whose core instruction is:
  read `clast plumbing asset flows/<shape>.md` and follow it
- a generated table of the plumbing verbs: name, usage verbatim (C3.8)
  and a one-line purpose, so that the skill never disagrees with the
  binary about what a verb takes

All three skills carry the same table: the whole namespace, not a subset
for each shape. Prompts and flows are never rendered into the skill, so an
override applies with no re-install. The description and the judgment are
rendered at install, so an override of either needs a new
`clast install claude-code`.

### The projectable set

The projectable filter (C4.3) is structural: it is exactly the verbs in
the `plumbing` namespace. The install family, the shapes' verb forms and
the other top-level verbs (for example `analyze`, `label`, `adopt`,
`relink`) are outside it by position. The top-level spellings of the
alias pairs (`whereami`, `projects`, `clones`) are outside it too; their
plumbing spellings are in the table.

### The splice

`install claude-code` splices a SessionStart hook into
`~/.claude/settings.json` (C4.8):

- It edits the raw bytes with gjson/sjson path edits, never a map round
  trip, so every unrelated key keeps its bytes and its order.
- It searches every `hooks.SessionStart[*].hooks[*].command` for the
  exact shim command. When it finds one, it writes nothing
  (`already-spliced`). Otherwise it appends one group,
  `{"matcher":"","hooks":[{"type":"command","command":<shim>}]}`
  (`spliced`).
- A missing `settings.json` counts as `{}`.
- Before the first write to an existing file, it copies the file to a
  sibling `.bak`. It never overwrites an existing `.bak`.
- A `settings.json` that is not valid JSON is `validation.malformed-settings`.

`uninstall claude-code` removes exactly the one hook entry whose command
matches the shim byte for byte, with the same path edits (`unspliced`).
When that leaves the group, `SessionStart` or `hooks` empty, it removes the
empty container too, also one that was empty before install. With no match,
it does nothing (`not-spliced`).

Uninstall reaches the splice only after it removes every skill target. A
missing skill folder is `not-found.harness-not-installed` and stops the run
there, so the hook stays in `settings.json`.

### The SessionStart shim

The hook runs one inline shell command. No shim file is on disk, and
capture has no `--background` flag:

```sh
command -v clast >/dev/null 2>&1 && (clast plumbing capture >/dev/null 2>&1 &); exit 0
```

- When `clast` is not on PATH, the command exits 0 silently.
- It runs `clast plumbing capture` in the background and discards all of
  its output.
- It always exits 0, so a session start never fails because of clast
  (C4.10: the smallest shim, which re-expresses no verb).

[Capture](capture.md) is silent and self-sufficient, so the shim adds
only detachment. Byte-golden tests pin the exact quoting. The shim is
not a projected script file, because a script would be a second stamped
artifact, with a path to manage, for no capability the one-liner lacks.

---

## Integration Points

### With doctor

[Doctor](doctor.md) reports the drift of each skill target and of the
splice.

---

## Implementation Notes

- `CLAST_CLAUDE_SKILLS_DIR` and `CLAST_CLAUDE_SETTINGS_PATH` are test
  seams (C2.6) that redirect the two paths.
- `install --force` overwrites a target tree that was edited by hand or
  that clast did not write.
