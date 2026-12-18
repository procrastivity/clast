// Package registry is clast's pure identity core: stored remote-key
// comparison, the clone-label ladder, git common-dir/worktree helpers, and
// the monotonic ULID generator that mints every Project and Clone id
// (ADRs 0008-0010 in engineering/decisions/). It does no file I/O of its own — no
// projects/*.json reads or writes, that stays internal/journal's job — and
// no resolution or verb logic (locating "the current clone" from a
// directory is a later step, built on top of this package).
//
// The whole package is copy-and-diverge from the sibling wip repo's
// internal/tiers and internal/store/ulid.go (see wip's
// docs/tiers/decisions.md and docs/tiers/worked-examples.md for the
// design history this code is ported from); nothing here imports or
// links wip.
//
// The natural key M15 keys a Project by is a remote key, <host>/<path>
// (no scheme, userinfo or port). github.com/procrastivity/remotekey owns
// that format: callers turn a remote URL into a key with
// remotekey.Normalize directly. key.go reads a stored key in the current
// format (CurrentKey), so a legacy key that still carries a port matches
// the clones it was recorded for. label.go is the label ladder M16 fixes: a
// Clone's default label and the two-tier collision suggestion, refusing
// rather than auto-suffixing (DefaultLabel, SuggestLabel). git.go shells
// out to git for the two raw facts M15/M17 need — a Clone's common-dir
// (its key) and the git-dir a later step compares against it to name a
// linked worktree (CommonDir, GitDir), plus a clone's configured remotes
// (Remotes). ulid.go is the monotonic ULID generator (Source, NewSource)
// and the shape test (IsIdentityShaped) label validation and locator
// dispatch read against.
//
// resolve.go is that later step: it loads the registry (every project and
// its clones, read through internal/journal's ListProjects/ListClones —
// the one package allowed to touch journal paths) into a View, resolves
// "the current clone" for a directory (ResolveCurrentClone, M15/M17), and
// dispatches a locator to a project or a clone by shape (ResolveProject,
// ResolveClone, M16) for the verb layer's later use. It raises its own
// sentinel-style errors rather than clasterr — mapping those onto clasterr
// codes is the verb layer's job, not this package's.
package registry
