package registry

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/procrastivity/remotekey/gitrepo"
)

// Clone is what Locate reports about the git clone containing a
// directory: gitrepo.Clone, re-exported so callers need not import
// remotekey/gitrepo themselves. CommonDir is a Clone's natural key (M15);
// Worktree is "" for the main worktree (or an ordinary clone with none)
// and the linked worktree's own name otherwise (M17).
type Clone = gitrepo.Clone

// Locate discovers the clone containing dir in one git call: its
// absolute git-common-dir, git-dir, toplevel and linked-worktree name.
// It works from any subdirectory, from a linked worktree and on a fresh
// `git init` with no commits or remotes.
//
// It wraps remotekey/gitrepo.Locate in its default mode: GIT_* variables
// inherited from the environment are stripped (a leaked GIT_DIR cannot
// redirect it away from dir), while the user's global and system git
// configuration still apply. Errors are *gitrepo.Error values, which
// carry no git stderr text.
func Locate(ctx context.Context, dir string) (Clone, error) {
	return gitrepo.Locate(ctx, dir)
}

// CommonDir reports dir's absolute git-common-dir — a Clone's natural key
// (M15). It resolves identically from a subdirectory and from a linked
// worktree, which is the load-bearing property the whole registry model
// rests on.
//
// It wraps remotekey/gitrepo.Locate (see Locate); a caller that also
// needs GitDir or the worktree name should call Locate once instead.
func CommonDir(ctx context.Context, dir string) (string, error) {
	c, err := Locate(ctx, dir)
	if err != nil {
		return "", err
	}
	return c.CommonDir, nil
}

// GitDir reports dir's absolute git-dir. It differs from CommonDir
// exactly when dir is a linked worktree: GitDir then names that
// worktree's own `<main>/.git/worktrees/<name>` directory, while
// CommonDir still names the main clone's `.git`. Comparing the two is how
// a caller tells "this is the main worktree (or an ordinary clone with
// none)" from "this is a linked worktree, and its name is GitDir's own
// basename" — the name M17 records as a session's worktree fact
// (Locate's Clone.Worktree already carries that comparison's result).
//
// It wraps remotekey/gitrepo.Locate (see Locate).
func GitDir(ctx context.Context, dir string) (string, error) {
	c, err := Locate(ctx, dir)
	if err != nil {
		return "", err
	}
	return c.GitDir, nil
}

// Branch runs `git branch --show-current` in dir and returns the current
// branch name — "" when HEAD is detached, the same "no name to report"
// sentinel M17 already gives the main worktree (empty, not the literal
// string a linked worktree would otherwise be confused for).
//
// This deliberately does not use `git rev-parse --abbrev-ref HEAD`, which
// reports the literal string "HEAD" for a detached checkout: a caller
// would then have to know to treat that one string as a magic sentinel
// rather than a real branch name (git refuses to let a real branch be
// named "HEAD", but the special-case string is still ours to invent or
// avoid). `--show-current` reports "" instead, so the empty string is
// this package's one sentinel for "no fact to report" across both Branch
// and CurrentClone.Worktree. It also resolves on a brand-new repo with no
// commits yet (an "unborn HEAD", still on its default branch) — rev-parse
// errors there instead, which would make Branch fail on a directory init
// itself succeeds against.
//
// remotekey/gitrepo has no branch query, so Branch runs git itself, with
// the same environment cleanup gitrepo applies (see runGit).
//
// No wip prior art exists for this: wip's model keys only on Repo/Clone/
// Worktree (git-common-dir/git-dir) and never asked what the current
// branch is (see internal/registry/resolve.go's top comment for the
// other wip-vs-clast divergences this package already carries).
func Branch(ctx context.Context, dir string) (string, error) {
	return runGit(ctx, dir, "branch", "--show-current")
}

// Remotes lists dir's configured remotes by name, each mapped to its
// Resolved URL (remotekey/gitrepo.RemoteURL in Resolved mode: the first
// written URL, with the user's insteadOf rules applied, as `git remote
// get-url` reports it) — the raw input identity and adoption feed through
// remote-key normalization.
//
// A remote with no URL to report (one that carries only a pushurl, or a
// config remnant; gitrepo.ErrorKindNoRemote) is omitted from the map
// silently, so it cannot fail discovery for a clone whose other remotes
// are healthy. gitrepo.Remotes fails the whole map on such a remote, which
// is why the names are listed here and resolved one by one. If the
// omitted remote is the one a caller asked for, the caller sees it as
// absent. Any other error fails the call.
func Remotes(ctx context.Context, dir string) (map[string]string, error) {
	out, err := runGit(ctx, dir, "remote")
	if err != nil {
		return nil, err
	}
	remotes := map[string]string{}
	for _, name := range strings.Split(out, "\n") {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		u, err := gitrepo.RemoteURL(ctx, dir, name, gitrepo.Resolved)
		if err != nil {
			var gerr *gitrepo.Error
			if errors.As(err, &gerr) && gerr.Kind == gitrepo.ErrorKindNoRemote {
				continue
			}
			return nil, err
		}
		remotes[name] = u
	}
	return remotes, nil
}

// runGit runs git with args in dir and returns its trimmed stdout. Its
// environment matches remotekey/gitrepo's (see gitEnv), so Branch and
// Remotes' name listing see dir the same way Locate does.
func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = gitEnv()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("registry: git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(stdout.String()), nil
}

// gitEnv builds runGit's child environment the way remotekey/gitrepo's
// default (non-hermetic) mode does: every inherited GIT_* variable is
// dropped (GIT_DIR, GIT_WORK_TREE, GIT_CONFIG_COUNT and the like would
// redirect or reconfigure a call scoped to an explicit dir), LC_ALL is
// forced to C, and GIT_TERMINAL_PROMPT=0 makes git fail rather than block
// on a prompt. The user's global and system configuration still apply.
func gitEnv() []string {
	inherited := os.Environ()
	env := make([]string, 0, len(inherited)+2)
	for _, kv := range inherited {
		if i := strings.IndexByte(kv, '='); i > 0 {
			name := kv[:i]
			if strings.HasPrefix(name, "GIT_") || name == "LC_ALL" {
				continue
			}
		}
		env = append(env, kv)
	}
	return append(env, "LC_ALL=C", "GIT_TERMINAL_PROMPT=0")
}
