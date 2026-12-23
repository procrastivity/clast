# clast CLI

**Date**: 2026-12-17

---

## Synopsis

```
clast [--json] [-v] <verb> [flags] [arguments]
clast [--json] [-v] plumbing <verb> [flags] [arguments]
```

`clast` is the only binary. Bare `clast --help` lists the top-level
(porcelain) verbs. `clast plumbing --help`, or bare `clast plumbing`,
lists the plumbing verbs. [ADR-0012](../decisions/0012-plumbing-namespace.md)
records why the namespace is the audience boundary.

---

## Global Options

| Option | Short | Description | Default |
|--------|-------|-------------|---------|
| `--json` | | Emit the success payload as one JSON value | `false` |
| `--verbose` | `-v` | Extra diagnostic lines on stderr | `false` |
| `--help` | `-h` | Show help | - |

These are the only global flags (C2.3). The manifest records each
plumbing verb by its qualified name (`"plumbing sessions"`), with the
verb's own usage verbatim. This conforms to C3.8; C3.1 does not require a
flat name space.

---

## Commands

The Kind column is the C3.2 annotation in `manifest --json`: `llm` verbs
call the LLM endpoint, `plumbing` verbs are deterministic.

### Top-level verbs

In the order that `clast --help` shows them:

| Verb | Kind | Usage (C3.8) | Flags | Purpose |
|---|---|---|---|---|
| `wake` | llm | `[--auto]` | `--auto`, `--since` | Curate captured sessions into journal entries ([shape](../specs/shapes.md)) |
| `brief` | llm | `[<project>]` | `--since` | Working brief for a project ([shape](../specs/shapes.md)) |
| `retro` | llm | `[<day>]` | `--agent-sessions`, `--days`, `--refresh`, `--rollup`, `--since` | Project→day retrospective, summarized ([shape](../specs/shapes.md)) |
| `analyze` | plumbing | `[<day>]` | `--addr`, `--out`, `--since` | Explore a journal window as an HTML page |
| `init` | plumbing | — | `--identity-remote`, `--label`, `--slug` | Register this clone; create its project when it is unknown ([registry](../specs/registry.md)) |
| `breadcrumb` | plumbing | `<text>` | `--global` | Jot a one-line note, scoped to this project ([breadcrumbs](../specs/breadcrumbs.md)) |
| `whereami` | plumbing | — | | Alias of `plumbing whereami` |
| `projects` | plumbing | — | | Alias of `plumbing projects` |
| `clones` | plumbing | `[project]` | | Alias of `plumbing clones` |
| `label` | plumbing | `<new-label>` | | Rename the registered clone label (human-only) |
| `adopt` | plumbing | — | | Adopt this project's identity remote, or rewrite a legacy remote key (human-only) |
| `relink` | plumbing | `<clone>` | | Relink a moved registered clone (human-only) |
| `doctor` | plumbing | — | `--since` | Diagnose this host's clast installation ([doctor](../specs/doctor.md)) |
| `install` | plumbing | `<harness>` | `--force` | Render and install the projection into a harness (C4.1); with no harness, into every detected one |
| `uninstall` | plumbing | `<harness>` | | Remove an installed projection |
| `version` | plumbing | — | | Print version, commit and build date |
| `plumbing` | — (group) | — | | The deterministic substrate; run it for its own help |
| `manifest` | plumbing | — | | Machine self-description (C3.1); listed last |

cobra also adds `help` and `completion`.

### Plumbing verbs

In the order that `clast plumbing --help` shows them. All have kind
`plumbing`:

| Verb | Usage (C3.8) | Flags | Purpose |
|---|---|---|---|
| `capture` | — | `--harness` | Capture everything new or grown, silently ([capture](../specs/capture.md)) |
| `whereami` | — | | Report the registered project, clone, worktree and branch for the cwd |
| `projects` | — | | List every project |
| `clones` | `[project]` | | List registered clones, for one project or for all |
| `sessions` | — | `--day`, `--harness`, `--machine`, `--project`, `--since`, `--stale`, `--state` | List sessions, filtered, newest first |
| `show` | `<session>` | `--max-turn-chars`, `--transcript` | One session's facts, curation and entry, or its transcript |
| `breadcrumbs` | — | `--day`, `--global`, `--project` | List a day's breadcrumbs, across machines |
| `stats` | — | `--since` | Count sessions by state, harness, project and day |
| `curate` | `<session>` | `--file` | Write a complete `entry.md`; valid from every state ([curation](../specs/curation.md)) |
| `dismiss` | `<session>` | `--reason` | Mark a session deliberately excluded, with a reason |
| `undismiss` | `<session>` | | Return a dismissed session to `captured` |
| `asset` | `<path>` | | Print one asset's resolved content ([asset verb](../specs/asset-verb.md)) |
| `wake` | — | `--since` | The wake shape's deterministic working set ([query verbs](../specs/query-verbs.md)) |
| `brief` | `[<project>]` | `--since` | The brief shape's gathered material |
| `retro` | `[<day>]` | `--days`, `--since` | The retro shape's project→day document |

The query verbs are specified in [query verbs](../specs/query-verbs.md).
The day and locator grammar is in
[locators and day grammar](../specs/locators.md).

### Naming inside the namespace

Plumbing verb names are flat, with no noun groups. A singular verb
performs an action (`capture`, `curate`, `dismiss`, `undismiss`). A
plural verb is a read-only query (`sessions`, `projects`, `clones`,
`breadcrumbs`). `show`, `whereami`, `stats`, `asset` and the shape
documents sit outside the rule, but all of them are queries. The shape
names (`wake`, `brief`, `retro`) are reserved inside the namespace for the
shape's deterministic document and nothing else.

### Placement of the registry verbs

`whereami`, `projects` and `clones` are alias pairs: the plumbing
spelling and the top-level spelling are one implementation, with the same
flags, output, schema and kind. The manifest marks the top-level member
with `alias-of`. `label`, `adopt` and `relink` are top-level only: they are
human acts behind doctor offers, and no skill or flow calls them.

### `analyze` placement

`analyze` is a standalone top-level verb, like `init` and `doctor`. Its
kind is `plumbing`, but it is not a shape, so it has no flow asset. It is
not in the plumbing namespace, so the projected skill table does not list
it.

### The chassis verbs

`install <harness>`, `uninstall <harness>` and `version` are top level,
because the C4.1 triad is human-facing. The usage column copies the
binary's own usage text. For `install`, that text shows `<harness>` as
required, but it is optional. `manifest` stays a top-level
verb, because the C3.1 mechanical check runs `clast manifest --json`.
Help lists it last, with one line of text: it is porcelain by placement
and machine-facing by nature. `manifest` is not hidden from help (cobra
`Hidden`), because a human who debugs the conformance check must be able
to find the verb that the check runs.

---

## Environment Variables

See [configuration](configuration.md#environment).

---

## Exit Codes

| Code | Meaning |
|------|---------|
| `0` | Success |
| `1` | User-facing failure: validation, not-found, or a verb's own failure |
| `2` | Usage: bad flags or arguments |
| `3` | Refusal: a guard declines to act |
| `4` | Internal failure: I/O or corruption |

[Output and exit codes](../specs/output-and-exit.md) gives the rules.

---

## See Also

- [Configuration](configuration.md)
- [Output and exit codes](../specs/output-and-exit.md)
- [The claude-code projection](../specs/claude-code-projection.md)
