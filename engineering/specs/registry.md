# The project registry

## Overview

The registry maps clones to projects. It lives in the journal as the
projects file: a shared `project.json` per project and a per-machine
`clones.<machine>.json` ([The journal store](../architecture/journal-store.md)).
Identity, key and name are three different things
([ADR-0008](../decisions/0008-identity-key-and-name.md)), and resolution
refuses rather than guesses ([ADR-0009](../decisions/0009-refuse-over-guess.md)).

The registry verbs:

| Verb | Placement | Purpose |
|---|---|---|
| `init` | top level | register this clone; create its project when unknown |
| `projects` | top level and `plumbing` | list projects |
| `clones [<project>]` | top level and `plumbing` | list clones |
| `whereami` | top level and `plumbing` | resolve the cwd ([Query verbs](query-verbs.md)) |
| `label <new-label>` | top level only | relabel this clone (human-only) |
| `adopt` | top level only | adopt a remote key, or rewrite a legacy one (human-only) |
| `relink <clone>` | top level only | relink a moved clone (human-only) |

`projects`, `clones` and `whereami` are alias pairs: the plumbing
spellings and the top-level spellings are one implementation
([ADR-0012](../decisions/0012-plumbing-namespace.md)). `label`, `adopt`
and `relink` are human acts behind doctor offers
([Doctor](doctor.md)). No skill or flow calls them, so they are top level
only and never projected into a harness.

## The remote key

A project's key is its identity remote's URL, normalized by
`remotekey.Normalize` to `<host>/<path>`:

- No scheme, no userinfo, no port, no trailing `.git`.
- The host is lowercased. Path case is kept.
- A path segment allows `[A-Za-z0-9._~-]`. A key has at most 20 segments
  and 255 bytes.

So `ssh://git@gitlab.example.com:2222/g/p.git` and
`https://gitlab.example.com/g/p` are one project. The accepted cost: two
git servers on one host, on different ports, collide. A URL that
remotekey refuses is `validation.unparseable-remote`, with remotekey's
reason.

**Legacy keys.** A project written before the port drop can still store
a key with a port (`gitlab.example.com:2222/g/p`). Every compare of a
stored key with an observed key goes through `registry.CurrentKey`,
which reads the stored key through `remotekey.Rekey`: `init`, `adopt`,
`relink` and doctor's moved-clone check. So a legacy key still matches
its clones. `CurrentKey` never writes. `clast adopt` is the one explicit
rewrite. A stored key that `Rekey` refuses matches no clone. Doctor
reports legacy, merged and invalid stored keys ([Doctor](doctor.md)).

## Behavior

### `init` is init-or-register

`init` is one top-level verb. Run in a clone, it resolves the clone's
git common-dir and its identity remote:

- **Registered clone.** It reports `current` and writes nothing.
- **Known project** (a project whose current key equals the observed
  key): it registers this clone into `clones.<machine>.json`.
- **Unknown project:** it creates `projects/<slug>/project.json` first,
  then registers the clone.
  - The slug defaults to the owning clone directory's basename.
    `--slug <name>` overrides it.
  - Any other project at that slug refuses
    (`validation.slug-collision`), a keyless one too.
  - A ULID-shaped `--slug` refuses (`validation.slug-ulid-shaped`).
- **Outside a git repository** it fails with
  `validation.not-a-git-repo`.

The identity remote is `origin` unless `--identity-remote <name>` names
another. The name is recorded in `identity_remote`.

- A clone with no remotes at all registers keyless (`remote: ""`).
- Remotes exist, but no `origin` and no flag:
  `validation.no-identity-remote`.
- `--identity-remote` names no remote on this clone:
  `validation.unresolvable-identity-remote`.
- A remote with no URL (only a pushurl, or a config remnant) is skipped.

The label comes from the label ladder
([ADR-0009](../decisions/0009-refuse-over-guess.md)). On ladder
exhaustion `init` refuses (`validation.label-collision`), and
`--label <name>` is the override. An explicit `--label` that collides
refuses too, and the message suggests a free name. A ULID-shaped `--label`
refuses (`validation.label-ulid-shaped`).

The two ULID-shape checks cover the flags only. A folder name that has the
shape is accepted as the default slug or label. This departs from
[ADR-0009](../decisions/0009-refuse-over-guess.md) and is an open code
item.

Worktrees never register
([ADR-0010](../decisions/0010-worktrees-are-session-facts.md)): `init`
from a linked worktree registers the owning clone, named for the owning
clone's directory.

**A merge is refused.** When two or more projects have the observed key
as their current key, `init` refuses with `refusal.remote-key-merge`
(exit 3). It names the key and every slug, and it writes nothing. clast
has no merge verb: the owner merges the projects or removes all but one
by hand, then runs `clast init` again.

### `projects` and `clones` are the registry queries

- `projects` lists every project: slug, remote (or `(no remote)` for a
  keyless project), and its clone count across machines.
- `clones [<project>]` lists clones. With a project locator (id or slug),
  that project's clones. With none: the current project's clones when run
  inside a registered clone, or every project's clones otherwise. It
  reads every `clones.*.json`, names each row's machine, and marks the
  current clone's row when it can identify it.

Neither mutates anything.

### `label`, `adopt` and `relink`

All three run in a git directory (else `validation.not-a-git-repo`).
`label` and `adopt` resolve the current clone on this machine by its
common-dir. An unregistered directory refuses (`refusal.unknown-clone`,
naming `clast init`). A common-dir that is registered twice on this
machine refuses (`refusal.ambiguous-locator`). `relink` runs in the
clone's new directory, which is not registered yet.

- **`label <new-label>`** renames this clone's label in
  `clones.<machine>.json`. The same label is a no-op. A label that
  another clone of the project uses refuses
  (`validation.label-collision`, with a suggestion). A ULID-shaped label
  refuses (`validation.label-ulid-shaped`).
- **`adopt`** writes the project's stored key:
  - A keyless project adopts its identity remote, normalized. No such
    remote is `validation.no-identity-remote`.
  - A keyed project whose stored key is legacy is rewritten to the
    current key. A current key is reported and left as is.
  - Either write refuses with `refusal.repo-key-conflict` when another
    project already has that key.
  - A stored key that `Rekey` refuses is `validation.unparseable-remote`.
  - A stored key that differs from the identity remote now is never
    rebound.
- **`relink <clone>`** points a moved clone at this directory: it
  rewrites the clone's `git_common_dir` and keeps its id. `<clone>` is a
  clone id on this machine, or a label of a clone on this machine in a
  project whose current key matches one of this directory's remotes.
  - No match: `validation.unknown-locator`.
  - Several matches: `refusal.ambiguous-locator`.
  - This common-dir already registered to another clone:
    `refusal.clone-key-conflict`.

## Data Schema

### `projects/<slug>/project.json` (shared)

```json
{
  "schema_version": 1,
  "id": "01J9WXYZ…",
  "slug": "clast",
  "remote": "github.com/procrastivity/clast",
  "identity_remote": "origin"
}
```

`remote` is the key, or `""` for a keyless project.

### `projects/<slug>/clones.<machine>.json` (per machine)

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
