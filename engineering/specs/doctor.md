# Doctor

**Date**: 2026-12-17

**Status**: implemented

---

## Overview

`clast doctor` is the one diagnostic verb. It is top level and
report-only. It writes one flat list of `{code, message}` findings (C4.7),
with no severity levels. A tool grows doctor by registering a check,
never by a second command or a second output path.

---

## Behavior

### Normal Flow

1. Report the drift state of every registered harness target (C4.5), and
   the install-drift findings.
2. When the cwd is in a git clone, run the registry checks for it.
3. Run the remote-key checks over every project in the journal.
4. Run the unregistered-session check over this machine's sessions in the
   `--since` window.
5. Print the findings and exit.

### Output

- Human mode: one line for each target (`<harness> <target>: <state> at
  <dir>`), then one `<code>: <message>` line for each finding, or `no
  issues found`.
- `--json`: `{"findings": [{code, message}…], "targets": [...]}`. The
  manifest has no `OutputSchema` for doctor.

### Exit

- A code with the `advisory.` prefix never fails the run.
- Any other code fails the run with `doctor.findings-present` (C2.5),
  exit 1, after the findings are on stdout.
- Doctor has no `--fix`. No finding has a safe mechanical repair, and the
  manifest rebuild that a fix once did does not exist
  ([ADR-0001](../decisions/0001-the-tree-is-the-log.md)). Findings name
  the verb that repairs them.

### `--since`

`doctor --since <-Nd|-Nw|all>` sets the window of the unregistered-session
check only. No other check reads a window. Without the flag, the `since`
config key sets the window. A bad value is a plain error (exit 2). Doctor
checks the flag after the harness and registry checks, but before it
writes any output.

---

## Findings

### Install drift

For the claude-code skills projection and the settings.json splice
([projection](claude-code-projection.md)):

| Code | When |
|---|---|
| `advisory.stale-harness-artifact` | One for each file that differs from what this binary installs |
| `advisory.modified-harness-target` | The installed files of a target differ from their stamp |
| `advisory.unowned-harness-target` | A target folder exists that clast did not write |
| `advisory.missing-harness-target` | A target is missing while a sibling target of the same harness is installed (a partial install) |
| `refusal.incompatible-harness-target` | The target's stamp cannot be trusted; fails the run |
| `advisory.missing-harness-splice` | The SessionStart hook entry is missing while at least one skill is installed |
| `advisory.tampered-harness-splice` | The hook entry differs from the pinned shim command |
| `advisory.orphaned-harness-splice` | The hook entry is current, but every skill is missing (an interrupted uninstall). Remove the hook from `settings.json` by hand. |
| `validation.malformed-settings` | `settings.json` is not valid JSON; fails the run |

### Registry

For the clone of the cwd ([registry](registry.md)):

| Code | When |
|---|---|
| `advisory.unknown-clone-remote-known` | The clone's remote belongs to a known project, but its git common-dir is not registered. The message names `clast relink <clone>` for each candidate, and `clast init`. |
| `advisory.keyless-project-remote-known` | A keyless project's identity remote is now present. The message names `clast adopt`. |

### Remote keys

Over every project in the journal:

| Code | When |
|---|---|
| `advisory.legacy-remote-key` | The stored key is in a legacy form (it carries a port). `clast adopt`, run in a clone of the project, rewrites it. |
| `advisory.remote-key-merge` | Two or more projects share one current remote key. `init` refuses to choose between them, and clast has no merge verb. |
| `advisory.invalid-remote-key` | The stored key cannot be normalized. It matches no clone. |

### Unregistered sessions

| Code | When |
|---|---|
| `advisory.unregistered-sessions` | This machine has sessions in the window with no project. One finding with the count. |
| `advisory.unregistered-cwd` | One for each distinct session cwd that still exists, naming `clast init` in that directory. |

When a project-less session's clone is registered with `clast init`, the
next capture sweep backfills its project ([capture](capture.md)).

---

## Open Questions

- [ ] TODO: The journal checks are not built: a missing or torn
  `session.json`, an `entry.md` without `curation.json`, unknown files in
  a session folder, and `*.sync-conflict*` files
  ([ADR-0002](../decisions/0002-one-writer-per-file.md)). Decide whether
  doctor still needs them.
