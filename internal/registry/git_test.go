package registry

import (
	"path/filepath"
	"testing"
)

// TestCommonDir_WorktreeInvariant confirms CommonDir resolves identically
// from the main clone and from a linked worktree of it — the property M15
// and M17 rest a Clone's key on.
func TestCommonDir_WorktreeInvariant(t *testing.T) {
	main := newRepo(t, "main")
	wt := addWorktree(t, main, main+"-feature", "feature")

	mainCommon, err := CommonDir(ctx, main)
	if err != nil {
		t.Fatal(err)
	}
	wtCommon, err := CommonDir(ctx, wt)
	if err != nil {
		t.Fatal(err)
	}
	if mainCommon != wtCommon {
		t.Errorf("CommonDir differs between main (%q) and linked worktree (%q)", mainCommon, wtCommon)
	}
}

// TestGitDir_DiffersForLinkedWorktree confirms GitDir agrees with
// CommonDir from the main worktree, but differs from inside a linked
// worktree — the comparison a later step (registration) uses to derive
// M17's worktree name.
func TestGitDir_DiffersForLinkedWorktree(t *testing.T) {
	main := newRepo(t, "main")
	wt := addWorktree(t, main, main+"-feature", "feature")

	commonDir, err := CommonDir(ctx, main)
	if err != nil {
		t.Fatal(err)
	}
	mainGitDir, err := GitDir(ctx, main)
	if err != nil {
		t.Fatal(err)
	}
	if mainGitDir != commonDir {
		t.Errorf("GitDir from the main worktree = %q, want it to equal CommonDir %q", mainGitDir, commonDir)
	}

	wtGitDir, err := GitDir(ctx, wt)
	if err != nil {
		t.Fatal(err)
	}
	if wtGitDir == commonDir {
		t.Error("GitDir from the linked worktree equals CommonDir, want it to differ")
	}
}

// TestBranch_NormalBranch confirms Branch reports the checked-out branch
// name, including on a brand-new repo with no commits yet (an unborn
// HEAD, still resolvable to its default branch by --show-current).
func TestBranch_NormalBranch(t *testing.T) {
	dir := newRepo(t, "repo")
	branch, err := Branch(ctx, dir)
	if err != nil {
		t.Fatalf("Branch on an unborn HEAD: %v", err)
	}
	if branch == "" {
		t.Error("Branch on a fresh repo's default branch = \"\", want a real name")
	}

	run(t, dir, "commit", "--allow-empty", "-q", "-m", "init")
	run(t, dir, "checkout", "-q", "-b", "feature")
	branch, err = Branch(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if branch != "feature" {
		t.Errorf("Branch = %q, want %q", branch, "feature")
	}
}

// TestBranch_DetachedHEAD confirms Branch reports "" for a detached HEAD —
// this package's deliberate choice (git.go's own comment), distinct from
// `git rev-parse --abbrev-ref HEAD`'s literal "HEAD".
func TestBranch_DetachedHEAD(t *testing.T) {
	dir := newRepo(t, "repo")
	run(t, dir, "commit", "--allow-empty", "-q", "-m", "init")
	run(t, dir, "checkout", "-q", "--detach", "HEAD")

	branch, err := Branch(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if branch != "" {
		t.Errorf("Branch on a detached HEAD = %q, want empty", branch)
	}
}

// TestRemotes confirms Remotes reports no remotes on a fresh repo, and the
// configured fetch URL by name once one is added.
func TestRemotes(t *testing.T) {
	dir := newRepo(t, "repo")
	if remotes, err := Remotes(ctx, dir); err != nil {
		t.Fatal(err)
	} else if len(remotes) != 0 {
		t.Errorf("Remotes on a fresh repo = %v, want empty", remotes)
	}

	addRemote(t, dir, "origin", "git@github.com:acme/widget.git")
	remotes, err := Remotes(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := remotes["origin"]; got != "git@github.com:acme/widget.git" {
		t.Errorf(`Remotes()["origin"] = %q, want %q`, got, "git@github.com:acme/widget.git")
	}
}

// TestLocate_LinkedWorktree confirms Locate reports, in one call, the same
// CommonDir and GitDir the single-fact wrappers do, and names a linked
// worktree by its own basename (the name init records, M17) while leaving
// the main worktree's name empty.
func TestLocate_LinkedWorktree(t *testing.T) {
	main := newRepo(t, "main")
	wt := addWorktree(t, main, main+"-feature", "feature")

	mainClone, err := Locate(ctx, main)
	if err != nil {
		t.Fatal(err)
	}
	if mainClone.Worktree != "" {
		t.Errorf("Locate(main).Worktree = %q, want empty", mainClone.Worktree)
	}
	if mainClone.GitDir != mainClone.CommonDir {
		t.Errorf("Locate(main): GitDir %q != CommonDir %q", mainClone.GitDir, mainClone.CommonDir)
	}

	wtClone, err := Locate(ctx, wt)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Base(wt); wtClone.Worktree != want {
		t.Errorf("Locate(worktree).Worktree = %q, want %q", wtClone.Worktree, want)
	}
	if wtClone.CommonDir != mainClone.CommonDir {
		t.Errorf("Locate(worktree).CommonDir = %q, want the main clone's %q", wtClone.CommonDir, mainClone.CommonDir)
	}
	gitDir, err := GitDir(ctx, wt)
	if err != nil {
		t.Fatal(err)
	}
	if gitDir != wtClone.GitDir {
		t.Errorf("GitDir(worktree) = %q, want Locate's %q", gitDir, wtClone.GitDir)
	}
}

// TestRemotes_SkipsURLLessRemote confirms a remote with no URL (only a
// pushurl) is omitted from the map instead of failing it, while a healthy
// remote is still reported.
func TestRemotes_SkipsURLLessRemote(t *testing.T) {
	dir := newRepo(t, "repo")
	addRemote(t, dir, "origin", "https://example.com/acme/widget.git")
	run(t, dir, "config", "remote.broken.pushurl", "https://example.org/acme/other.git")

	remotes, err := Remotes(ctx, dir)
	if err != nil {
		t.Fatalf("Remotes with a URL-less remote: %v", err)
	}
	if got := remotes["origin"]; got != "https://example.com/acme/widget.git" {
		t.Errorf(`Remotes()["origin"] = %q, want %q`, got, "https://example.com/acme/widget.git")
	}
	if u, ok := remotes["broken"]; ok {
		t.Errorf(`Remotes()["broken"] = %q, want the URL-less remote omitted`, u)
	}
}

// TestDiscovery_IgnoresLeakedGitDir confirms a GIT_DIR leaked into the
// environment (as from a git hook) does not redirect CommonDir, Branch or
// Remotes away from the directory they are given.
func TestDiscovery_IgnoresLeakedGitDir(t *testing.T) {
	dir := newRepo(t, "repo")
	run(t, dir, "commit", "--allow-empty", "-q", "-m", "init")
	run(t, dir, "checkout", "-q", "-b", "mine")
	addRemote(t, dir, "origin", "https://example.com/acme/mine.git")
	other := newRepo(t, "other")
	run(t, other, "commit", "--allow-empty", "-q", "-m", "init")
	run(t, other, "checkout", "-q", "-b", "theirs")
	addRemote(t, other, "origin", "https://example.org/acme/theirs.git")

	want, err := CommonDir(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)

	got, err := CommonDir(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("CommonDir with a leaked GIT_DIR = %q, want %q", got, want)
	}
	branch, err := Branch(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if branch != "mine" {
		t.Errorf("Branch with a leaked GIT_DIR = %q, want %q", branch, "mine")
	}
	remotes, err := Remotes(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := remotes["origin"]; got != "https://example.com/acme/mine.git" {
		t.Errorf(`Remotes()["origin"] with a leaked GIT_DIR = %q, want %q`, got, "https://example.com/acme/mine.git")
	}
}
