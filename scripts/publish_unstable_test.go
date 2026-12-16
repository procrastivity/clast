package scripts

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Release completion starts a normal default-branch build, never a checkout
// of the release tag. Failed releases must not disable schedule/manual runs.
func TestUnstableWorkflowAfterRelease(t *testing.T) {
	body, err := os.ReadFile(filepath.Join("..", ".github", "workflows", "unstable.yml"))
	if err != nil {
		t.Fatal(err)
	}
	ci := string(body)
	for _, want := range []string{
		"  workflow_run:\n    workflows: [Release]\n    types: [completed]\n",
		"  schedule:\n    - cron:", "  workflow_dispatch:\n    inputs:",
		"      force:", "      keep:",
		"    if: github.ref == format('refs/heads/{0}', github.event.repository.default_branch || 'main') && (github.event_name != 'workflow_run' || github.event.workflow_run.conclusion == 'success')",
		"run: nix develop --command contrib/publish-unstable",
	} {
		if !strings.Contains(ci, want) {
			t.Errorf("unstable workflow lacks %q", want)
		}
	}
	if strings.Contains(ci, "head_sha") || strings.Contains(ci, "head_branch") {
		t.Error("unstable must build the default branch, not the completed release's ref")
	}
}

// The change gate of contrib/publish-unstable, run against a local bare
// repository for origin, so no network and no listening socket is used. A
// fake make stops the script at its first step after the gate (make check)
// and prints gatePassed, so each case shows only whether the gate let the
// build start. Needs bash and git on PATH. The nix build never runs this test: flake.nix
// builds only subPackages = cmd/clast, so the checkPhase skips scripts/.
const gatePassed = "GATE-PASSED"

func TestPublishUnstableGate(t *testing.T) {
	tests := []struct {
		name     string
		unstable string // "", "same", "moved", "bad-source", "no-source"
		force    bool
		wantExit int
		want     []string
		notWant  []string
	}{
		{name: "no branch builds", unstable: "", wantExit: 3, want: []string{"No unstable branch yet", gatePassed}},
		{name: "unchanged stops", unstable: "same", wantExit: 0, want: []string{"Unchanged since unstable-202601010000-abcdef0"}, notWant: []string{gatePassed}},
		{name: "unchanged with force builds", unstable: "same", force: true, wantExit: 3, want: []string{"building anyway", gatePassed}},
		{name: "head moved builds", unstable: "moved", wantExit: 3, want: []string{"Changed since", gatePassed}},
		{name: "malformed SOURCE refused", unstable: "bad-source", wantExit: 1, want: []string{"no clast <sha> line"}, notWant: []string{gatePassed, "Changed since"}},
		{name: "foreign branch refused", unstable: "no-source", wantExit: 1, want: []string{"has no SOURCE file"}, notWant: []string{gatePassed}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			env := gitTestEnv(root)

			origin := filepath.Join(root, "origin.git")
			work := filepath.Join(root, "clast")
			git(t, env, root, "init", "-q", "--bare", "-b", "main", origin)
			git(t, env, root, "init", "-q", "-b", "main", work)
			git(t, env, work, "remote", "add", "origin", origin)
			git(t, env, work, "commit", "-q", "--allow-empty", "-m", "one")
			oldRev := git(t, env, work, "rev-parse", "HEAD")
			copyPublishUnstable(t, work)
			// The script reads the nixpkgs pin before it builds anything.
			if err := os.WriteFile(filepath.Join(work, "flake.lock"), []byte("{}\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			git(t, env, work, "add", "-A")
			git(t, env, work, "commit", "-q", "-m", "two")
			rev := git(t, env, work, "rev-parse", "HEAD")
			git(t, env, work, "push", "-q", "origin", "HEAD:refs/heads/main")

			const release = "unstable-202601010000-abcdef0"
			switch tt.unstable {
			case "same":
				pushUnstableFile(t, env, work, origin, "SOURCE", "clast "+rev+"\nversion v0.0.0\nrelease "+release+"\n")
			case "moved":
				pushUnstableFile(t, env, work, origin, "SOURCE", "clast "+oldRev+"\nversion v0.0.0\nrelease "+release+"\n")
			case "bad-source":
				pushUnstableFile(t, env, work, origin, "SOURCE", "version v0.0.0\nrelease "+release+"\n")
			case "no-source":
				pushUnstableFile(t, env, work, origin, "README.md", "not ours\n")
			}

			fakeBin := filepath.Join(root, "fakebin")
			if err := os.Mkdir(fakeBin, 0o755); err != nil {
				t.Fatal(err)
			}
			writeExecutable(t, filepath.Join(fakeBin, "make"), "#!/bin/sh\necho "+gatePassed+"\nexit 3\n")
			writeExecutable(t, filepath.Join(fakeBin, "nix"), `#!/bin/sh
case "$*" in
*fromJSON*) echo aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa ;;
*) echo "unexpected nix" >&2; exit 9 ;;
esac
`)
			for _, tool := range []string{"curl", "gh"} {
				writeExecutable(t, filepath.Join(fakeBin, tool), "#!/bin/sh\necho unexpected "+tool+" >&2\nexit 9\n")
			}

			args := []string{filepath.Join(work, "contrib", "publish-unstable"), "--dry-run"}
			if tt.force {
				args = append(args, "--force")
			}
			cmd := exec.Command("bash", args...)
			cmd.Dir = work
			cmd.Env = append(env, "PATH="+fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
			out, err := cmd.CombinedOutput()
			exit := 0
			if ee, ok := err.(*exec.ExitError); ok {
				exit = ee.ExitCode()
			} else if err != nil {
				t.Fatal(err)
			}
			if exit != tt.wantExit {
				t.Fatalf("exit %d, want %d:\n%s", exit, tt.wantExit, out)
			}
			for _, w := range tt.want {
				if !strings.Contains(string(out), w) {
					t.Errorf("output lacks %q:\n%s", w, out)
				}
			}
			for _, w := range tt.notWant {
				if strings.Contains(string(out), w) {
					t.Errorf("output has %q:\n%s", w, out)
				}
			}
		})
	}
}

func TestFixtureMakeIgnoresInheritedVersion(t *testing.T) {
	t.Setenv("MAKEFLAGS", "VERSION=x")
	t.Setenv("MFLAGS", "-s")
	t.Setenv("MAKELEVEL", "7")
	t.Setenv("MAKEOVERRIDES", "VERSION=x")
	root := t.TempDir()
	makefile := "VERSION := fixture-version\nall:\n\t@printf '%s\\n' '$(VERSION)' '$(MAKELEVEL)'\n"
	if err := os.WriteFile(filepath.Join(root, "Makefile"), []byte(makefile), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("make", "--no-print-directory")
	cmd.Dir = root
	cmd.Env = gitTestEnv(root)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("fixture make: %v\n%s", err, out)
	}
	if got, want := string(out), "fixture-version\n0\n"; got != want {
		t.Fatalf("fixture make output %q, want %q", got, want)
	}
}

func gitTestEnv(root string) []string {
	// Inherit nothing that steers git or the scripts: a developer's
	// GIT_CONFIG_GLOBAL (tag.gpgSign, say) or exported DIST would change what
	// the cases see.
	var base []string
	for _, kv := range os.Environ() {
		// GITHUB_*, GH_TOKEN, CI and RUNNER_*: an Actions job exports the real
		// GITHUB_REPOSITORY, which the script prefers over the fixture's
		// repository path. The cases that need these set them explicitly.
		if strings.HasPrefix(kv, "GIT_") || strings.HasPrefix(kv, "XDG_CONFIG_HOME=") ||
			strings.HasPrefix(kv, "GITHUB_") || strings.HasPrefix(kv, "GH_TOKEN=") ||
			strings.HasPrefix(kv, "RUNNER_") || strings.HasPrefix(kv, "CI=") {
			continue
		}
		// Parent make's flags and overrides must not steer fixture makes.
		if strings.HasPrefix(kv, "MAKEFLAGS=") || strings.HasPrefix(kv, "MFLAGS=") ||
			strings.HasPrefix(kv, "MAKELEVEL=") || strings.HasPrefix(kv, "MAKEOVERRIDES=") {
			continue
		}
		base = append(base, kv)
	}
	return append(
		base,
		"HOME="+root,
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "DIST=",
		// A forced CI run exports these; the gate cases must not inherit them.
		"CLAST_UNSTABLE_FORCE=", "CLAST_UNSTABLE_KEEP=",
		// The Unstable job exports the real default branch, which the script
		// prefers over origin's HEAD. The cases that need it set it explicitly.
		"CLAST_DEFAULT_BRANCH=",
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com",
	)
}

func git(t *testing.T, env []string, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// copyPublishUnstable puts the script, its library and the flake template into the clone.
func copyPublishUnstable(t *testing.T, work string) {
	t.Helper()
	for _, rel := range []string{"publish-unstable", "lib/binary-flake.sh", "binary-flake.nix.in"} {
		body, err := os.ReadFile(filepath.Join("..", "contrib", rel))
		if err != nil {
			t.Fatal(err)
		}
		dst := filepath.Join(work, "contrib", rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		writeExecutable(t, dst, string(body))
	}
}

// pushUnstableFile pushes a one-file root commit as origin's unstable branch.
func pushUnstableFile(t *testing.T, env []string, work, origin, name, body string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "blob")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	blob := git(t, env, work, "hash-object", "-w", path)
	mk := exec.Command("git", "mktree")
	mk.Dir = work
	mk.Env = env
	mk.Stdin = strings.NewReader("100644 blob " + blob + "\t" + name + "\n")
	tree, err := mk.Output()
	if err != nil {
		t.Fatal(err)
	}
	commit := git(t, env, work, "commit-tree", strings.TrimSpace(string(tree)), "-m", "chore(unstable): test")
	git(t, env, work, "push", "-q", origin, commit+":refs/heads/unstable")
}

// A whole publishing run in a fake GitHub Actions environment, with every
// tool faked (make, nix, curl, gh) and a local bare repository for origin:
// no network and no listening socket. The fake gh logs each call and answers
// `release list` from a fixed JSON file by running the script's own --jq
// filter, so the prune selection is the real one. It needs jq on PATH.
func TestPublishUnstablePublishesAndPrunes(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not on PATH; the fake gh uses it to apply the prune filter")
	}
	root := t.TempDir()
	env := gitTestEnv(root)

	origin := filepath.Join(root, "origin.git")
	work := filepath.Join(root, "clast")
	git(t, env, root, "init", "-q", "--bare", "-b", "trunk", origin)
	git(t, env, root, "init", "-q", "-b", "trunk", work)
	git(t, env, work, "remote", "add", "origin", origin)
	copyPublishUnstable(t, work)
	if err := os.WriteFile(filepath.Join(work, "flake.lock"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, env, work, "add", "-A")
	git(t, env, work, "commit", "-q", "-m", "one")
	rev := git(t, env, work, "rev-parse", "HEAD")
	git(t, env, work, "push", "-q", "origin", "HEAD:refs/heads/trunk")

	// 12 builds, newest first by number; a stable release; a draft build.
	var releases []string
	for i := 1; i <= 12; i++ {
		releases = append(releases, fmt.Sprintf(`{"tagName":"unstable-202601%02d0000-aaaaaaa","isPrerelease":true,"isDraft":false,"createdAt":"2026-01-%02dT00:00:00Z"}`, i, i))
	}
	releases = append(releases,
		`{"tagName":"v1.0.0","isPrerelease":false,"isDraft":false,"createdAt":"2025-01-01T00:00:00Z"}`,
		`{"tagName":"unstable-draft","isPrerelease":true,"isDraft":true,"createdAt":"2025-01-01T00:00:00Z"}`,
		`{"tagName":"rc-prerelease","isPrerelease":true,"isDraft":false,"createdAt":"2025-01-01T00:00:00Z"}`)
	listFile := filepath.Join(root, "releases.json")
	if err := os.WriteFile(listFile, []byte("["+strings.Join(releases, ",")+"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ghLog := filepath.Join(root, "gh.log")

	fakeBin := filepath.Join(root, "fakebin")
	if err := os.Mkdir(fakeBin, 0o755); err != nil {
		t.Fatal(err)
	}
	writeExecutable(t, filepath.Join(fakeBin, "make"), `#!/bin/sh
case "$1" in
cross-compile)
	mkdir -p dist
	for a in clast-linux-amd64 clast-darwin-arm64; do echo "binary $a" > "dist/$a"; done
	;;
esac
`)
	writeExecutable(t, filepath.Join(fakeBin, "nix"), `#!/bin/sh
case "$*" in
*fromJSON*) echo aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa ;;
*currentSystem*) echo riscv64-linux ;;
"hash convert"*) echo "sha256-fake" ;;
esac
`)
	writeExecutable(t, filepath.Join(fakeBin, "curl"), `#!/bin/sh
out=""
while [ $# -gt 1 ]; do
	[ "$1" = -o ] && out="$2"
	last="$2"
	shift
done
cp "dist/${last##*/}" "$out"
`)
	writeExecutable(t, filepath.Join(fakeBin, "gh"), `#!/bin/sh
echo "$*" >> "$GH_LOG"
case "$1 $2" in
"release view") exit 1 ;;
"release list")
	while [ $# -gt 0 ]; do
		[ "$1" = --jq ] && filter="$2"
		shift
	done
	jq -r "$filter" "$GH_RELEASES"
	;;
esac
`)

	cmd := exec.Command("bash", filepath.Join(work, "contrib", "publish-unstable"))
	cmd.Dir = work
	cmd.Env = append(env,
		"PATH="+fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"GITHUB_ACTIONS=true", "GITHUB_REF=refs/heads/trunk", "CLAST_DEFAULT_BRANCH=trunk",
		"GITHUB_REPOSITORY=owner/clast", "GH_TOKEN=fake",
		"GH_LOG="+ghLog, "GH_RELEASES="+listFile,
		// Empty means the default of 10, not an error.
		"CLAST_UNSTABLE_KEEP=")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("publish-unstable: %v\n%s", err, out)
	}

	logBytes, err := os.ReadFile(ghLog)
	if err != nil {
		t.Fatal(err)
	}
	calls := strings.Split(strings.TrimSpace(string(logBytes)), "\n")
	var create, list string
	var deleted []string
	for _, c := range calls {
		switch {
		case strings.HasPrefix(c, "release create "):
			create = c
		case strings.HasPrefix(c, "release list "):
			list = c
		case strings.HasPrefix(c, "release delete "):
			deleted = append(deleted, c)
		}
	}
	// The notes give the install ref in the path form, as the README does.
	for _, want := range []string{"--prerelease", "--latest=false", "--target " + rev, "--repo owner/clast", "unstable-", "nix profile add 'github:owner/clast/unstable'"} {
		if !strings.Contains(create, want) {
			t.Errorf("release create lacks %q: %s", want, create)
		}
	}
	if !strings.Contains(list, "--limit 1000") {
		t.Errorf("release list does not raise the default limit of 30: %s", list)
	}
	// Newest 10 of the 12 stay; the two oldest go. The stable release, the
	// draft and the non-unstable prerelease are never selected.
	if len(deleted) != 2 {
		t.Fatalf("deleted %d releases, want 2:\n%s", len(deleted), strings.Join(deleted, "\n"))
	}
	for i, tag := range []string{"unstable-202601020000-aaaaaaa", "unstable-202601010000-aaaaaaa"} {
		want := "release delete " + tag + " --repo owner/clast --cleanup-tag --yes"
		if deleted[i] != want {
			t.Errorf("delete %d = %q, want %q", i, deleted[i], want)
		}
	}

	// The branch is a fast-forward of nothing: a root commit whose SOURCE
	// records the built commit, so the next run's gate stops, and whose
	// README names the default branch the build came from.
	source := git(t, env, work, "--git-dir", origin, "show", "unstable:SOURCE")
	if !strings.HasPrefix(source, "clast "+rev+"\n") {
		t.Errorf("unstable SOURCE = %q, want it to record %s", source, rev)
	}
	readme := git(t, env, work, "--git-dir", origin, "show", "unstable:README.md")
	assertReadmeBranch(t, readme, "trunk")
	// `nix profile add` is the current name; `install` is its old alias.
	// GitHub refs take the path form github:<owner>/<tool>/<ref>.
	if !strings.Contains(readme, "nix profile add 'github:owner/clast/unstable'") {
		t.Errorf("README lacks the path-form nix profile add command:\n%s", readme)
	}
	if strings.Contains(readme, "?ref=") || strings.Contains(create, "?ref=") {
		t.Errorf("README or notes still use the ?ref= form:\n%s\n%s", readme, create)
	}
}

// A dry run outside CI reads the default branch for the README from origin's
// HEAD, says main when origin's HEAD names no branch, and takes
// CLAST_DEFAULT_BRANCH over origin when it is set.
func TestPublishUnstableDryRunReadmeBranch(t *testing.T) {
	for _, tt := range []struct {
		name, originHead, want string
		env                    []string
	}{
		{"origin HEAD", "refs/heads/trunk", "trunk", nil},
		{"origin HEAD unborn", "refs/heads/nothing", "main", nil},
		{"CLAST_DEFAULT_BRANCH wins", "refs/heads/trunk", "release", []string{"CLAST_DEFAULT_BRANCH=release"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			env := gitTestEnv(root)

			origin := filepath.Join(root, "origin.git")
			work := filepath.Join(root, "clast")
			git(t, env, root, "init", "-q", "--bare", "-b", "main", origin)
			git(t, env, root, "init", "-q", "-b", "trunk", work)
			git(t, env, work, "remote", "add", "origin", origin)
			copyPublishUnstable(t, work)
			if err := os.WriteFile(filepath.Join(work, "flake.lock"), []byte("{}\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			git(t, env, work, "add", "-A")
			git(t, env, work, "commit", "-q", "-m", "one")
			git(t, env, work, "push", "-q", "origin", "HEAD:refs/heads/trunk")
			git(t, env, root, "--git-dir", origin, "symbolic-ref", "HEAD", tt.originHead)

			fakeBin := filepath.Join(root, "fakebin")
			if err := os.Mkdir(fakeBin, 0o755); err != nil {
				t.Fatal(err)
			}
			writeExecutable(t, filepath.Join(fakeBin, "make"), `#!/bin/sh
case "$1" in
cross-compile)
	mkdir -p dist
	for a in clast-linux-amd64 clast-darwin-arm64; do echo "binary $a" > "dist/$a"; done
	;;
esac
`)
			writeExecutable(t, filepath.Join(fakeBin, "nix"), `#!/bin/sh
case "$*" in
*fromJSON*) echo aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa ;;
*currentSystem*) echo riscv64-linux ;;
"hash convert"*) echo "sha256-fake" ;;
esac
`)
			writeExecutable(t, filepath.Join(fakeBin, "nix-store"), "#!/bin/sh\nexit 0\n")
			writeExecutable(t, filepath.Join(fakeBin, "curl"), `#!/bin/sh
out=""
while [ $# -gt 1 ]; do
	[ "$1" = -o ] && out="$2"
	last="$2"
	shift
done
cp "dist/${last##*/}" "$out"
`)
			writeExecutable(t, filepath.Join(fakeBin, "gh"), "#!/bin/sh\necho unexpected gh >&2\nexit 9\n")

			cmd := exec.Command("bash", filepath.Join(work, "contrib", "publish-unstable"), "--dry-run")
			cmd.Dir = work
			cmd.Env = append(append(env, "PATH="+fakeBin+string(os.PathListSeparator)+os.Getenv("PATH")), tt.env...)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("publish-unstable --dry-run: %v\n%s", err, out)
			}
			readme, err := os.ReadFile(filepath.Join(work, "dist", "unstable-flake", "README.md"))
			if err != nil {
				t.Fatal(err)
			}
			assertReadmeBranch(t, string(readme), tt.want)
		})
	}
}

// assertReadmeBranch checks that every branch the README names is want.
func assertReadmeBranch(t *testing.T, readme, want string) {
	t.Helper()
	for _, w := range []string{
		"Generated by `contrib/publish-unstable` on `" + want + "`.",
		"built from\n`" + want + "` at ",
		"builds from source are on\n`" + want + "`.",
	} {
		if !strings.Contains(readme, w) {
			t.Errorf("README lacks %q:\n%s", w, readme)
		}
	}
	if want != "main" && strings.Contains(readme, "`main`") {
		t.Errorf("README still names main:\n%s", readme)
	}
}

// A tree without a committed flake.lock must fail before the build and before
// any prerelease exists, so a first run leaves nothing to clean up.
func TestPublishUnstableMissingLockCreatesNothing(t *testing.T) {
	root := t.TempDir()
	env := gitTestEnv(root)

	origin := filepath.Join(root, "origin.git")
	work := filepath.Join(root, "clast")
	git(t, env, root, "init", "-q", "--bare", "-b", "main", origin)
	git(t, env, root, "init", "-q", "-b", "main", work)
	git(t, env, work, "remote", "add", "origin", origin)
	copyPublishUnstable(t, work)
	git(t, env, work, "add", "-A")
	git(t, env, work, "commit", "-q", "-m", "one")
	git(t, env, work, "push", "-q", "origin", "HEAD:refs/heads/main")

	ghLog := filepath.Join(root, "gh.log")
	fakeBin := filepath.Join(root, "fakebin")
	if err := os.Mkdir(fakeBin, 0o755); err != nil {
		t.Fatal(err)
	}
	writeExecutable(t, filepath.Join(fakeBin, "make"), "#!/bin/sh\necho "+gatePassed+"\nexit 3\n")
	writeExecutable(t, filepath.Join(fakeBin, "nix"), "#!/bin/sh\nexit 0\n")
	writeExecutable(t, filepath.Join(fakeBin, "curl"), "#!/bin/sh\nexit 9\n")
	writeExecutable(t, filepath.Join(fakeBin, "gh"), "#!/bin/sh\necho \"$*\" >> \"$GH_LOG\"\nexit 1\n")

	cmd := exec.Command("bash", filepath.Join(work, "contrib", "publish-unstable"))
	cmd.Dir = work
	cmd.Env = append(env,
		"PATH="+fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"GITHUB_ACTIONS=true", "GITHUB_REF=refs/heads/main", "CLAST_DEFAULT_BRANCH=main",
		"GITHUB_REPOSITORY=owner/clast", "GH_TOKEN=fake", "GH_LOG="+ghLog)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("publish-unstable succeeded without a flake.lock:\n%s", out)
	}
	if !strings.Contains(string(out), "could not read a nixpkgs rev from HEAD's flake.lock") {
		t.Errorf("output lacks the flake.lock error:\n%s", out)
	}
	if strings.Contains(string(out), gatePassed) {
		t.Errorf("the build started before the flake.lock check:\n%s", out)
	}
	if logBytes, _ := os.ReadFile(ghLog); strings.Contains(string(logBytes), "release create") {
		t.Errorf("a prerelease was created:\n%s", logBytes)
	}
}

// A bad keep count must fail before make runs and before any gh call, so it
// can never publish, and an empty one must not be mistaken for a bad one.
func TestPublishUnstableRejectsBadKeep(t *testing.T) {
	for _, keep := range []string{"0", "-1", "abc", "1.5", "10x"} {
		t.Run(keep, func(t *testing.T) {
			root := t.TempDir()
			env := gitTestEnv(root)

			origin := filepath.Join(root, "origin.git")
			work := filepath.Join(root, "clast")
			git(t, env, root, "init", "-q", "--bare", "-b", "main", origin)
			git(t, env, root, "init", "-q", "-b", "main", work)
			git(t, env, work, "remote", "add", "origin", origin)
			copyPublishUnstable(t, work)
			git(t, env, work, "add", "-A")
			git(t, env, work, "commit", "-q", "-m", "one")
			git(t, env, work, "push", "-q", "origin", "HEAD:refs/heads/main")

			ghLog := filepath.Join(root, "gh.log")
			fakeBin := filepath.Join(root, "fakebin")
			if err := os.Mkdir(fakeBin, 0o755); err != nil {
				t.Fatal(err)
			}
			writeExecutable(t, filepath.Join(fakeBin, "make"), "#!/bin/sh\necho "+gatePassed+"\nexit 3\n")
			writeExecutable(t, filepath.Join(fakeBin, "nix"), "#!/bin/sh\nexit 0\n")
			writeExecutable(t, filepath.Join(fakeBin, "curl"), "#!/bin/sh\nexit 9\n")
			writeExecutable(t, filepath.Join(fakeBin, "gh"), "#!/bin/sh\necho \"$*\" >> \"$GH_LOG\"\nexit 1\n")

			cmd := exec.Command("bash", filepath.Join(work, "contrib", "publish-unstable"))
			cmd.Dir = work
			cmd.Env = append(env,
				"PATH="+fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"),
				"GITHUB_ACTIONS=true", "GITHUB_REF=refs/heads/main", "CLAST_DEFAULT_BRANCH=main",
				"GITHUB_REPOSITORY=owner/clast", "GH_TOKEN=fake", "GH_LOG="+ghLog,
				"CLAST_UNSTABLE_KEEP="+keep)
			out, err := cmd.CombinedOutput()
			if err == nil {
				t.Fatalf("publish-unstable accepted CLAST_UNSTABLE_KEEP=%s:\n%s", keep, out)
			}
			if !strings.Contains(string(out), "CLAST_UNSTABLE_KEEP must be a positive number") {
				t.Errorf("output lacks the keep error:\n%s", out)
			}
			if strings.Contains(string(out), gatePassed) {
				t.Errorf("make ran before the keep check:\n%s", out)
			}
			if _, err := os.Stat(ghLog); err == nil {
				logBytes, _ := os.ReadFile(ghLog)
				t.Errorf("gh was called before the keep check:\n%s", logBytes)
			}
		})
	}
}
