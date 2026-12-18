# `remotekey-adoption` — decisions this Matter made

This file records the calls that building the Matter `remotekey-adoption`
forced. The Matter came from a backlog entry (2026-12-14). clast carried
its own copy of wip's remote-key code (`registry.NormalizeRemote`) and of
wip's git discovery (`registry.CommonDir`, `GitDir`, `Remotes`). Four
other tools carried copies too, and the copies drifted apart. The shared
module `github.com/procrastivity/remotekey` replaces them.

This Matter changes part of M15: the key was `<host>[:port]/<path>`, and
now it is `<host>/<path>`. ADR-0008 records the amendment:
[engineering/decisions/0008-identity-key-and-name.md](../../engineering/decisions/0008-identity-key-and-name.md).

## Version: remotekey v0.0.1

The design named v0.1.0 for the core package and v0.2.0 for `gitrepo`.
Those tags were never made. v0.0.1 is the latest tag, and it holds the
core package, `gitrepo` and `weburl`. Its go directive is 1.23, so clast
(1.26) needs no change.

## The key drops the port

`remotekey.Normalize` gives `<host>/<path>`:

- No scheme, no userinfo, no port, no trailing `.git`.
- The host is lowercased. Path case is kept.
- A path segment allows `[A-Za-z0-9._~-]`. A key has at most 20 segments
  and 255 bytes.

So `ssh://git@gitlab.example.com:2222/g/p.git` and
`https://gitlab.example.com/g/p` are now one project. Before, they were
two. Self-hosted GitLab often serves ssh on 2222 and https on 443 for one
repo, which is why the owner dropped the port. The accepted cost: two git
servers on one host, on different ports, now collide.

A URL that remotekey refuses is still `validation.unparseable-remote`.
The message is now remotekey's reason. It names the character, the
segment or the bound.

## Legacy keys are read through Rekey, and rewritten only by `adopt`

A project written before this change can still store a key with a port
(`gitlab.example.com:2222/g/p`). `Normalize` does not read that shape. In
git's scp syntax, `host:2222/g/p` means the path `2222/g/p`, so a legacy
key and an scp URL look the same. Only `remotekey.Rekey` reads a stored
key as legacy.

- `registry.CurrentKey(stored)` returns the stored key in the current
  format. Every compare of a stored key with an observed key goes through
  it: `init`, `adopt`, `relink` and doctor's moved-clone check. So a
  legacy key still matches its clones, and `init` does not make a
  duplicate project.
- `CurrentKey` never writes. `clast adopt` is the one explicit rewrite.
  Run in a clone of the project, it rewrites a legacy key to the current
  key. When another project already has that key, it refuses with
  `refusal.repo-key-conflict`, as a keyless adopt does.
- A stored key that `Rekey` refuses matches no clone. `adopt` gives
  `validation.unparseable-remote` for it.

On 2026-12-17 this machine's journal had 39 projects. All were keyed,
none had a port, and none failed the new rules. The journal can be shared
across machines, so the Rekey path is still built and tested.

## A merge is refused, never done

Two old keys can map to one new key: for example a project keyed on the
ssh port 2222 and one keyed on the https default. That is a merge, and
clast has no merge verb.

- `clast init` refuses with `refusal.remote-key-merge` (exit 3) when two
  or more projects have the observed key as their current key. It names
  the key and every slug, and it writes nothing. The owner merges the
  projects or removes all but one by hand, then runs `clast init` again.
- `clast doctor` reports the merge before `init` meets it (next section).

## Doctor reports stored keys, journal-wide

`checks.RemoteKeyFindings(root)` reads only the journal, not the current
directory, and writes nothing. `clast doctor` runs it after the registry
check. Its findings never fail doctor.

- `advisory.legacy-remote-key`: `Rekey` changes a stored key. The message
  names the slug, the stored key and the current key. The remedy is
  `clast adopt` in a clone of that project.
- `advisory.remote-key-merge`: two or more projects share one current
  key. It names every slug. It also reports projects that already shared
  one current key (no legacy key involved), because `init` refuses them
  the same way.
- `advisory.invalid-remote-key`: `Rekey` refuses a stored key. It gives
  the reason.

## `CompareAdoption` takes over the keyless test only

`remotekey.CompareAdoption` replaces doctor's "the stored key is empty"
test, and gates `adopt`'s keyless write. `adopt` keeps its own "the
project has a key" branch, because that branch goes to the Rekey rewrite
and must not read remotes: a keyed clone with no identity remote must
still succeed. clast still does not report a mismatch (the stored key
differs from the identity remote now), and it never rebinds a key.

## Discovery uses `gitrepo`, without the hermetic environment

- `registry.Locate` wraps `gitrepo.Locate`. `CommonDir` and `GitDir` wrap
  `Locate`, so their callers do not change. `init` makes one `Locate`
  call, not two.
- clast is a CLI that runs in the user's shell. So it reads URLs in
  `gitrepo.Resolved` mode (the user's insteadOf applies, as in `git
  remote -v`), and it does not use `gitrepo.WithHermeticEnv`.
- `gitrepo` always strips inherited `GIT_*` variables. `registry.Branch`
  still runs git itself, and it now strips them the same way. A `GIT_DIR`
  that leaks in from a git hook no longer points clast at another repo.

## A remote with no URL is skipped

`gitrepo.Remotes` fails when one remote has no URL (only a pushurl, or a
config remnant). That would make `init` fail on a clone whose `origin` is
healthy. So `registry.Remotes` lists the names and calls
`gitrepo.RemoteURL` for each, and it skips a remote with no URL.

One visible change follows. Before, `git remote get-url` printed the bare
name for such a remote, so `--identity-remote <name>` gave
`validation.unparseable-remote`. Now that remote is absent, and the flag
gives `validation.unresolvable-identity-remote`.

## Not taken

- Host aliases (`remotekey.WithHostAliases`). Resolved mode applies the
  user's insteadOf, which covers a short host name. Add a config key when
  a need shows.
- Patterns and `remotekey.Select`. clast routes nothing by pattern.
- `remotekey/weburl`. clast reads no forge web URLs.
