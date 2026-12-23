# How clast uses remotekey

clast keys projects and finds git clones through the shared module
`github.com/procrastivity/remotekey`
([ADR-0007](../decisions/0007-port-and-diverge.md) records why clast takes
a shared module here). This page records how clast uses it. The key
format and the registry rules are in
[ADR-0008](../decisions/0008-identity-key-and-name.md) and
[The project registry](../specs/registry.md).

## Version

clast pins remotekey v0.0.1 (`go.mod`). That tag holds the core package,
`gitrepo` and `weburl`. Its go directive is 1.23, below clast's 1.26.

## Legacy keys are read only through Rekey

A project written before the port drop can still store a key with a port,
such as `gitlab.example.com:2222/g/p`. `remotekey.Normalize` does not read
that shape. In git's scp syntax, `host:2222/g/p` means the path
`2222/g/p`, so a legacy key and an scp URL look the same. Only
`remotekey.Rekey` reads a stored key as legacy, and clast reads every
stored key through it (`registry.CurrentKey`).

## `CompareAdoption` decides the keyless case only

`remotekey.CompareAdoption` decides whether a keyless project can adopt a
remote. Doctor's adopt offer and `adopt`'s keyless write both use it.

`adopt` keeps its own branch for a project that already has a key. That
branch goes to the Rekey rewrite and must not read remotes, so a keyed
clone with no identity remote still succeeds.

clast does not report a mismatch, where the stored key differs from the
identity remote now, and it never rebinds a key.

## Discovery uses `gitrepo`, without the hermetic environment

- `registry.Locate` wraps `gitrepo.Locate`. `CommonDir` and `GitDir` wrap
  `Locate`, and `init` makes one `Locate` call.
- clast is a CLI that runs in the user's shell. So it reads remote URLs in
  `gitrepo.Resolved` mode, where the user's `insteadOf` applies as in
  `git remote -v`. It does not use `gitrepo.WithHermeticEnv`.
- `gitrepo` always strips inherited `GIT_*` variables. `registry.Branch`
  still runs git itself, and it strips them the same way: it also forces
  `LC_ALL=C` and sets `GIT_TERMINAL_PROMPT=0`. So a `GIT_DIR` that leaks in
  from a git hook cannot point clast at another repo.

## A remote with no URL is skipped

`gitrepo.Remotes` fails when one remote has no URL (only a pushurl, or a
config remnant). That would make `init` fail on a clone whose `origin` is
healthy. So `registry.Remotes` lists the remote names, calls
`gitrepo.RemoteURL` for each, and skips a remote that reports
`ErrorKindNoRemote`.

## Not used

- Host aliases (`remotekey.WithHostAliases`). Resolved mode applies the
  user's `insteadOf`, which covers a short host name. Add a config key
  when a need shows.
- Patterns and `remotekey.Select`. clast routes nothing by pattern.
- `remotekey/weburl`. clast does read GitHub and GitLab web URLs, to find
  the `refs` of a session, but with its own byte scanner
  (`internal/forgeref`).
