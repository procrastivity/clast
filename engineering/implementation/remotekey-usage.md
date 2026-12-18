# How clast uses remotekey

## Version: remotekey v0.0.1

The design named v0.1.0 for the core package and v0.2.0 for `gitrepo`.
Those tags were never made. v0.0.1 is the latest tag, and it holds the
core package, `gitrepo` and `weburl`. Its go directive is 1.23, so clast
(1.26) needs no change.

## Legacy keys are read through Rekey, and rewritten only by `adopt`

A project written before this change can still store a key with a port
(`gitlab.example.com:2222/g/p`). `Normalize` does not read that shape. In
git's scp syntax, `host:2222/g/p` means the path `2222/g/p`, so a legacy
key and an scp URL look the same. Only `remotekey.Rekey` reads a stored
key as legacy.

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

## Not taken

- Host aliases (`remotekey.WithHostAliases`). Resolved mode applies the
  user's insteadOf, which covers a short host name. Add a config key when
  a need shows.
- Patterns and `remotekey.Select`. clast routes nothing by pattern.
- `remotekey/weburl`. clast reads no forge web URLs.
