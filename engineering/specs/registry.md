# The project registry

- **V26 — `init` is init-or-register, one verb, top level.** Run
  in a clone, it resolves the normalized remote (M15): known
  project → registers this clone into `clones.<machine>.json`;
  unknown → creates `projects/<slug>/project.json` first (slug
  defaults to the repo basename; `--slug <name>` overrides;
  `--identity-remote <name>` as in wip; a remoteless project
  registers keyless — adoption is tier-2). The label comes from the
  M16 ladder; on ladder exhaustion it refuses
  (`validation.label-collision`) and `--label <name>` is the
  override. Re-running `init` in a registered clone reports
  `current` and writes nothing. Worktrees never register (S7):
  `init` from a linked worktree registers the owning clone.

- **V23 — `projects` and `clones` are the two registry queries.**
  `projects` lists every project: slug, remote (or `(no remote)`),
  clone count across machines. `clones [<project>]` lists clones —
  the current project's when run inside one without an argument,
  all otherwise — reading every `clones.*.json` and marking each
  row's machine. Neither mutates anything. (The mutating registry
  verb, `init`, is porcelain — V26.)
- **V24 — tier-2 names are reserved, not built.** `label`
  (explicit relabel), `adopt` (remote adoption for keyless
  projects), and a moved-clone relink live behind doctor findings
  per M17. v1 ships none; docs and doctor messages may name them as
  planned, help does not list them. No verb ships disabled.
  *Amendment (2026-09-14, owner call):* placement per the V1 pair
  heuristic, decided now, built with tier-2 (BDS-202): `whereami`,
  `projects`, and `clones` become alias pairs — the plumbing
  spellings stay, top-level spellings join them. `label`, `adopt`,
  and the relink land top-level only: human acts behind doctor
  offers, which no skill or flow calls. Names stay reserved;
  nothing ships before that sitting.

## `projects/<slug>/project.json` (shared) and `clones.<machine>.json` (per machine)

```json
{
  "schema_version": 1,
  "id": "01J9WXYZ…",
  "slug": "clast",
  "remote": "github.com/procrastivity/clast",
  "identity_remote": "origin"
}
```

```json
{
  "schema_version": 1,
  "machine": "framework",
  "clones": [
    {"id": "01J9WABC…", "git_common_dir": "/home/dev/Code/clast/.git", "label": "dev"},
    {"id": "01J9WDEF…", "git_common_dir": "/home/dev/Code/clast-perf/.git", "label": "perf"}
  ]
}
```
