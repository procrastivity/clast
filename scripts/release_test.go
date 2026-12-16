package scripts

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// contrib/release's tag arithmetic, run against a real git repository with a
// local bare repository for origin (no network). The gate tools are fakes
// that succeed, make is real and runs a three-target Makefile, and
// promote-stable is a stub that records its arguments, so a case shows only
// which tag the script computed and where it pushed it. Needs bash, git and
// make on PATH, and jq for the run-watch cases (the gh and glab shims apply
// the script's --jq filter to canned JSON with it). The nix build never runs
// this test (flake.nix builds only subPackages, so the checkPhase skips
// scripts/).
//
// gh and glab are PATH shims too (see cliShim), so no case reaches a
// real forge: by default they fail like a CLI that is not logged in.

type releaseRepo struct {
	t      *testing.T
	env    []string
	work   string
	origin string
	log    string // promote-stable's recorded arguments
	bin    string // the PATH shims
	state  string // the gh and glab shims' answers and call log
}

func newReleaseRepo(t *testing.T) *releaseRepo {
	t.Helper()
	for _, tool := range []string{"bash", "git", "make"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH", tool)
		}
	}
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	// Every precondition tool the script checks for, except git and make.
	for _, tool := range []string{"git-cliff", "go", "golangci-lint", "shellcheck", "pre-commit", "curl", "nix"} {
		writeExecutable(t, filepath.Join(bin, tool), "#!/bin/sh\nexit 0\n")
	}
	r := &releaseRepo{
		t:      t,
		work:   filepath.Join(root, "work"),
		origin: filepath.Join(root, "origin.git"),
		log:    filepath.Join(root, "promote.log"),
		bin:    bin,
		state:  filepath.Join(root, "shim"),
	}
	if err := os.MkdirAll(r.state, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, cli := range []string{"gh", "glab"} {
		writeExecutable(t, filepath.Join(bin, cli), cliShim)
	}
	r.env = append(gitTestEnv(root), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"SHIM_STATE="+r.state, "SHIM_ORIGIN="+r.origin, "RELEASE_LOOKUP_TRIES=3", "RELEASE_LOOKUP_DELAY=0", "RELEASE_WATCH_INTERVAL=0")
	git(t, r.env, root, "init", "-q", "--bare", "-b", "main", r.origin)
	git(t, r.env, root, "init", "-q", "-b", "main", r.work)
	git(t, r.env, r.work, "remote", "add", "origin", r.origin)

	script, err := os.ReadFile(filepath.Join("..", "contrib", "release"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(r.work, "contrib"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeExecutable(t, filepath.Join(r.work, "contrib", "release"), string(script))
	writeExecutable(t, filepath.Join(r.work, "contrib", "promote-stable"),
		"#!/bin/sh\necho \"$*\" >> '"+r.log+"'\n")
	// release-notes must write $(DIST)/RELEASE_NOTES.md for the tag message.
	makefile := "DIST ?= dist\n.PHONY: check race release-notes\ncheck race:\n\t@true\n" +
		"release-notes:\n\t@mkdir -p $(DIST) && echo '## [$(TAG)] notes' > $(DIST)/RELEASE_NOTES.md\n"
	if err := os.WriteFile(filepath.Join(r.work, "Makefile"), []byte(makefile), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.work, ".gitignore"), []byte("dist/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, r.env, r.work, "add", "-A")
	r.commit("chore: start")
	git(t, r.env, r.work, "push", "-q", "-u", "origin", "main")
	return r
}

func (r *releaseRepo) commit(msg string) {
	r.t.Helper()
	git(r.t, r.env, r.work, "commit", "-q", "--allow-empty", "-m", msg)
}

func (r *releaseRepo) release(args ...string) (string, int) {
	r.t.Helper()
	cmd := exec.Command("bash", append([]string{filepath.Join("contrib", "release")}, args...)...)
	cmd.Dir = r.work
	cmd.Env = r.env
	out, err := cmd.CombinedOutput()
	if ee, ok := err.(*exec.ExitError); ok {
		return string(out), ee.ExitCode()
	} else if err != nil {
		r.t.Fatal(err)
	}
	return string(out), 0
}

func (r *releaseRepo) localTags() []string {
	return strings.Fields(git(r.t, r.env, r.work, "tag", "--list"))
}

// sideBranch checks out a new branch that tracks origin/<name>, which does
// not exist yet (a side branch not pushed): the upstream is configured, the
// remote ref is absent.
func (r *releaseRepo) sideBranch(name string) {
	r.t.Helper()
	git(r.t, r.env, r.work, "checkout", "-q", "-b", name)
	git(r.t, r.env, r.work, "config", "branch."+name+".remote", "origin")
	git(r.t, r.env, r.work, "config", "branch."+name+".merge", "refs/heads/"+name)
}

// pushFromOtherClone makes a commit on the remote's branch from a second
// clone, so the work tree's branch is behind (or diverged from) it.
func (r *releaseRepo) pushFromOtherClone(branch, msg string) {
	r.t.Helper()
	other := filepath.Join(filepath.Dir(r.work), "other")
	if _, err := os.Stat(other); err != nil {
		git(r.t, r.env, filepath.Dir(r.work), "clone", "-q", "file://"+r.origin, other)
	}
	git(r.t, r.env, other, "checkout", "-q", branch)
	git(r.t, r.env, other, "commit", "-q", "--allow-empty", "-m", msg)
	git(r.t, r.env, other, "push", "-q", "origin", branch)
}

func (r *releaseRepo) originBranchTip(branch string) string {
	r.t.Helper()
	return strings.TrimSpace(git(r.t, r.env, r.work, "--git-dir", r.origin, "rev-parse", "refs/heads/"+branch))
}

func (r *releaseRepo) originTags() []string {
	return strings.Fields(git(r.t, r.env, r.work, "--git-dir", r.origin, "tag", "--list"))
}

// The first release is explicit: a bump with no release tag refuses, and
// names the explicit form. Tags outside the release namespace (a milestone,
// an rc, the stable branch's bin- tag) are not release tags.
func TestReleaseBumpRefusesWithoutReleaseTag(t *testing.T) {
	for _, flag := range []string{"--major", "--minor", "--patch"} {
		t.Run(flag, func(t *testing.T) {
			r := newReleaseRepo(t)
			for _, tag := range []string{"phase-1", "v1.0.0-rc1", "bin-v1.0.0"} {
				git(t, r.env, r.work, "tag", tag)
			}
			r.commit("feat: more")
			before := r.localTags()
			out, code := r.release(flag)
			if code != 1 {
				t.Fatalf("exit %d, want 1:\n%s", code, out)
			}
			if !strings.Contains(out, "no release tag exists yet") || !strings.Contains(out, "contrib/release v0.0.0") {
				t.Errorf("refusal does not name the explicit first release:\n%s", out)
			}
			if got := r.localTags(); strings.Join(got, " ") != strings.Join(before, " ") {
				t.Errorf("tags changed: %v -> %v", before, got)
			}
			if got := r.originTags(); len(got) != 0 {
				t.Errorf("origin got tags: %v", got)
			}
		})
	}
}

func TestReleaseUsageNamesExplicitFirstRelease(t *testing.T) {
	r := newReleaseRepo(t)
	out, code := r.release("--help")
	if code != 0 {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	if !strings.Contains(out, "contrib/release v0.0.0") {
		t.Errorf("usage does not name the explicit first release:\n%s", out)
	}
}

// The explicit form cuts the first release.
func TestReleaseExplicitFirstRelease(t *testing.T) {
	r := newReleaseRepo(t)
	out, code := r.release("v0.0.0")
	if code != 0 {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	if got := r.originTags(); strings.Join(got, " ") != "v0.0.0" {
		t.Errorf("origin tags = %v, want [v0.0.0]", got)
	}
}

// T33's flow: a baseline v0.0.0 that exists only locally counts as the
// latest release, so --patch cuts v0.0.1; only the new tag is pushed.
func TestReleaseBumpFromLocalBaseline(t *testing.T) {
	r := newReleaseRepo(t)
	git(t, r.env, r.work, "tag", "v0.0.0")
	r.commit("feat: first change")
	out, code := r.release("--patch")
	if code != 0 {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	if !strings.Contains(out, "Releasing v0.0.0 -> v0.0.1") {
		t.Errorf("did not bump from the baseline:\n%s", out)
	}
	if got := r.originTags(); strings.Join(got, " ") != "v0.0.1" {
		t.Errorf("origin tags = %v, want only [v0.0.1] (the baseline stays local)", got)
	}
	if logged, _ := os.ReadFile(r.log); !strings.Contains(string(logged), "v0.0.1") {
		t.Errorf("promote-stable was not run for v0.0.1: %q", logged)
	}
}

// rc and bin- tags are not release tags, so a bump counts from the newest
// plain vX.Y.Z even when an rc tag is newer.
func TestReleaseBumpIgnoresRcAndBinTags(t *testing.T) {
	r := newReleaseRepo(t)
	git(t, r.env, r.work, "tag", "v0.1.0")
	r.commit("feat: next")
	git(t, r.env, r.work, "tag", "v0.2.0-rc1")
	git(t, r.env, r.work, "tag", "bin-v0.3.0")
	out, code := r.release("--minor")
	if code != 0 {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	if !strings.Contains(out, "Releasing v0.1.0 -> v0.2.0") {
		t.Errorf("rc or bin- tag was taken for the latest release:\n%s", out)
	}
}

// Release tags that exist but are out of reach must not read as "no release
// yet": cutting v0.0.0 then would put a release below the existing ones.
func TestReleaseBumpWithUnreachableTags(t *testing.T) {
	wantReachable := func(t *testing.T, out string, code int) {
		t.Helper()
		if code != 1 {
			t.Fatalf("exit %d, want 1:\n%s", code, out)
		}
		if !strings.Contains(out, "no release tag is reachable from HEAD") {
			t.Errorf("refusal does not say the tags are unreachable:\n%s", out)
		}
		if strings.Contains(out, "cut the first one explicitly") {
			t.Errorf("refusal tells the user to cut v0.0.0:\n%s", out)
		}
	}
	t.Run("shallow clone", func(t *testing.T) {
		r := newReleaseRepo(t)
		git(t, r.env, r.work, "tag", "v0.1.0")
		r.commit("feat: next")
		git(t, r.env, r.work, "push", "-q", "origin", "main", "v0.1.0")
		clone := filepath.Join(filepath.Dir(r.work), "shallow")
		git(t, r.env, filepath.Dir(r.work), "clone", "-q", "--depth", "1", "file://"+r.origin, clone)
		r.work = clone
		out, code := r.release("--patch")
		wantReachable(t, out, code)
	})
	t.Run("tag on a side branch", func(t *testing.T) {
		r := newReleaseRepo(t)
		git(t, r.env, r.work, "checkout", "-q", "-b", "side")
		r.commit("feat: side")
		git(t, r.env, r.work, "tag", "v0.1.0")
		git(t, r.env, r.work, "checkout", "-q", "main")
		out, code := r.release("--patch")
		wantReachable(t, out, code)
	})
}

// The glob lets extra dot segments through, which a bump cannot increment.
func TestReleaseBumpRefusesMalformedLatestTag(t *testing.T) {
	r := newReleaseRepo(t)
	git(t, r.env, r.work, "tag", "v1.2.3.4")
	r.commit("feat: next")
	out, code := r.release("--patch")
	if code != 1 {
		t.Fatalf("exit %d, want 1:\n%s", code, out)
	}
	if !strings.Contains(out, "v1.2.3.4 is not vX.Y.Z") {
		t.Errorf("refusal does not name the tag:\n%s", out)
	}
	if strings.Contains(out, "syntax error") || strings.Contains(out, "value too great") {
		t.Errorf("arithmetic error leaked:\n%s", out)
	}
}

// An explicit tag must be plain vX.Y.Z (cliff's tag_pattern and the stamp
// agree on that namespace).
func TestReleaseExplicitTagMustBePlain(t *testing.T) {
	for _, tag := range []string{"v1.2.3-rc1", "v1.2"} {
		t.Run(tag, func(t *testing.T) {
			r := newReleaseRepo(t)
			out, code := r.release(tag)
			if code != 1 {
				t.Fatalf("exit %d, want 1:\n%s", code, out)
			}
			if !strings.Contains(out, "Usage: contrib/release") {
				t.Errorf("no usage text:\n%s", out)
			}
			if got := r.localTags(); len(got) != 0 {
				t.Errorf("tags created: %v", got)
			}
		})
	}
}

// --- Watching the CI run ---

// cliShim stands in for gh and glab. A call is keyed by its first two
// arguments (run-list, ci-get, ...) and its whole argv is appended to
// $SHIM_STATE/calls. The key's answers are the files $SHIM_STATE/KEY.1,
// KEY.2, ... holding what the real CLI would print: call N prints file N
// (the last file repeats), through jq -r when the call has a --jq argument,
// so the script's own filter runs against real-shaped JSON. It then exits
// with KEY.rc (default 0). A key with no files and no .rc exits 1, like a
// CLI that is not logged in. KEY.sleep makes the call wait first, so a test
// can interrupt it. Each call also records the tags origin has at that
// moment in $SHIM_STATE/origin-tags, to show what came before the push.
const cliShim = `#!/bin/sh
d="$SHIM_STATE"
key="$1-$2"
echo "$(basename "$0") $*" >> "$d/calls"
echo "$key $(git --git-dir="$SHIM_ORIGIN" tag --list | tr '\n' ' ')" >> "$d/origin-tags"
n=$(cat "$d/$key.count" 2>/dev/null || echo 0)
n=$((n + 1))
echo "$n" > "$d/$key.count"
m=$(ls "$d" | grep -c "^$key\\.[0-9][0-9]*$")
if [ "$m" -eq 0 ] && [ ! -f "$d/$key.rc" ]; then exit 1; fi
[ "$n" -le "$m" ] || n=$m
filter=""
prev=""
for a in "$@"; do
	[ "$prev" != "--jq" ] || filter="$a"
	prev="$a"
done
[ ! -f "$d/$key.sleep" ] || sleep "$(cat "$d/$key.sleep")"
if [ -f "$d/$key.$n" ]; then
	if [ -n "$filter" ]; then jq -r "$filter" < "$d/$key.$n" || exit 1; else cat "$d/$key.$n"; fi
fi
if [ -f "$d/$key.rc" ]; then exit "$(cat "$d/$key.rc")"; fi
exit 0
`

func needJQ(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not on PATH")
	}
}

// shim sets the answers of one shim call key (see cliShim).
func (r *releaseRepo) shim(key string, answers ...string) {
	r.t.Helper()
	for i, a := range answers {
		name := filepath.Join(r.state, key+"."+string(rune('1'+i)))
		if err := os.WriteFile(name, []byte(a), 0o644); err != nil {
			r.t.Fatal(err)
		}
	}
}

func (r *releaseRepo) shimFile(key, ext, content string) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.state, key+"."+ext), []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *releaseRepo) shimRC(key, rc string)      { r.t.Helper(); r.shimFile(key, "rc", rc) }
func (r *releaseRepo) shimSleep(key, secs string) { r.t.Helper(); r.shimFile(key, "sleep", secs) }

func (r *releaseRepo) calls() string {
	b, _ := os.ReadFile(filepath.Join(r.state, "calls"))
	return string(b)
}

// originTagsAtCalls returns, for each shim call of key, the tags origin had
// when it was made.
func (r *releaseRepo) originTagsAtCalls(key string) []string {
	b, _ := os.ReadFile(filepath.Join(r.state, "origin-tags"))
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if rest, ok := strings.CutPrefix(l, key+" "); ok {
			out = append(out, strings.TrimSpace(rest))
		}
	}
	return out
}

func (r *releaseRepo) promoteLog() string {
	b, _ := os.ReadFile(r.log)
	return strings.TrimSpace(string(b))
}

func (r *releaseRepo) sha(rev string) string {
	r.t.Helper()
	return strings.TrimSpace(git(r.t, r.env, r.work, "rev-parse", rev+"^{commit}"))
}

// forgeCase holds what differs between the two overlays: the CLI, the
// JSON its shim serves, and the words the script prints.
type forgeCase struct {
	cli         string
	dispatchKey string // the shim key of the start of the unstable run
	listKey     string
	watchKey    string
	runs        func(ids ...int) string // a run list, newest first, as the CLI prints it
	dispatchOut string                  // what starting the unstable run prints
	watchPass   func(r *releaseRepo)
	watchFail   func(r *releaseRepo)
	watchLost   func(r *releaseRepo)
	watchHang   func(r *releaseRepo)
	blockTitle  string                                    // the release run block's heading, up to the tag
	failedWords string                                    // the start of the error line for a failed release run
	unstFailed  string                                    // the error line for a failed unstable run
	listFlags   func(r *releaseRepo, tag string) []string // flags of the release run lookup
}

func jsonList(entry func(id int) string, ids []int) string {
	var parts []string
	for _, id := range ids {
		parts = append(parts, entry(id))
	}
	return "[" + strings.Join(parts, ",") + "]\n"
}

func currentForge(t *testing.T) forgeCase {
	t.Helper()
	script, err := os.ReadFile(filepath.Join("..", "contrib", "release"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(script), "CLI=glab\n") {
		status := func(s string) string {
			return `{"id":4242,"status":"` + s + `","web_url":"https://gitlab.example.com/grp/tool/-/pipelines/4242"}` + "\n"
		}
		return forgeCase{
			cli:         "glab",
			dispatchKey: "ci-run",
			listKey:     "ci-list",
			watchKey:    "ci-get",
			runs: func(ids ...int) string {
				// created_at carries the instance's offset, not UTC.
				return jsonList(func(id int) string {
					return fmt.Sprintf(`{"id":%d,"iid":1,"status":"running","ref":"v0.0.1","web_url":"https://gitlab.example.com/grp/tool/-/pipelines/%d","created_at":"2026-12-10T06:00:00.000-06:00"}`, id, id)
				}, ids)
			},
			dispatchOut: "Created pipeline (id: 777), status: created, ref: main, weburl: https://gitlab.example.com/grp/tool/-/pipelines/777\n",
			watchPass:   func(r *releaseRepo) { r.shim("ci-get", status("running"), status("success")) },
			watchFail:   func(r *releaseRepo) { r.shim("ci-get", status("running"), status("failed")) },
			watchLost:   func(r *releaseRepo) { r.shimRC("ci-get", "1") },
			watchHang: func(r *releaseRepo) {
				r.shim("ci-get", status("running"))
				r.shimSleep("ci-get", "30")
			},
			blockTitle:  "Release pipeline (tag pipeline on ",
			failedWords: "error: the release-tag pipeline failed for ",
			unstFailed:  "error: the unstable pipeline failed for origin/main",
			listFlags: func(r *releaseRepo, tag string) []string {
				return []string{"--sha " + r.sha(tag) + " --ref " + tag}
			},
		}
	}
	view := func(concl string) string { return `{"status":"completed","conclusion":"` + concl + `"}` + "\n" }
	return forgeCase{
		cli:         "gh",
		dispatchKey: "workflow-run",
		listKey:     "run-list",
		watchKey:    "run-watch",
		runs: func(ids ...int) string {
			return jsonList(func(id int) string {
				return fmt.Sprintf(`{"databaseId":%d,"url":"https://github.com/own/tool/actions/runs/%d","createdAt":"2026-12-10T12:00:00Z"}`, id, id)
			}, ids)
		},
		dispatchOut: "https://github.com/own/tool/actions/runs/777\n",
		watchPass:   func(r *releaseRepo) { r.shimRC("run-watch", "0") },
		watchFail: func(r *releaseRepo) {
			r.shimRC("run-watch", "1")
			r.shim("run-view", view("failure"))
		},
		watchLost: func(r *releaseRepo) {
			r.shimRC("run-watch", "1")
			r.shimRC("run-view", "1")
		},
		watchHang: func(r *releaseRepo) {
			r.shimRC("run-watch", "0")
			r.shimSleep("run-watch", "30")
		},
		blockTitle:  "Release run (release.yml on ",
		failedWords: "error: release.yml failed for ",
		unstFailed:  "error: unstable.yml failed for origin/main",
		listFlags: func(r *releaseRepo, tag string) []string {
			return []string{"--workflow release.yml", "--event push --branch " + tag, "--commit " + r.sha(tag)}
		},
	}
}

// stableRepo is a repository one commit past a pushed v0.0.0, ready for
// --patch (which cuts v0.0.1). The shim lists run 4100 before the push (the
// floor) and 4242 after it: the release run.
func stableRepo(t *testing.T, f forgeCase) *releaseRepo {
	t.Helper()
	needJQ(t)
	r := newReleaseRepo(t)
	git(t, r.env, r.work, "tag", "v0.0.0")
	r.commit("feat: first change")
	r.shim(f.listKey, f.runs(4100), f.runs(4242, 4100))
	return r
}

func wantContains(t *testing.T, out string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(out, w) {
			t.Errorf("output lacks %q:\n%s", w, out)
		}
	}
}

func wantAbsent(t *testing.T, out string, nots ...string) {
	t.Helper()
	for _, n := range nots {
		if strings.Contains(out, n) {
			t.Errorf("output has %q:\n%s", n, out)
		}
	}
}

// watchCalled reports whether the script called the CLI's watch.
func (r *releaseRepo) watchCalled(f forgeCase) bool {
	return strings.Contains(r.calls(), " "+f.watchKey[strings.Index(f.watchKey, "-")+1:]+" ")
}

// A release whose run passes prints the run block, watches, and then asks
// promote-stable for a short wait: only CDN lag is left. The lookup names
// the tag's commit and ref, and takes only a run newer than the one that
// existed before the push.
func TestReleaseWatchSuccess(t *testing.T) {
	f := currentForge(t)
	r := stableRepo(t, f)
	f.watchPass(r)
	out, code := r.release("--patch")
	if code != 0 {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	wantContains(t, out, f.blockTitle+"v0.0.1)", "4242", "https://", "Watching the release run. Ctrl-C stops the watch, not the run.")
	if f.cli == "glab" {
		wantContains(t, out, "running -> success (", "glab ci status --live -b v0.0.1")
	} else {
		wantContains(t, out, "gh run watch 4242")
	}
	if got := r.promoteLog(); got != "--wait 120 --remote origin --default-branch main v0.0.1" {
		t.Errorf("promote-stable ran as %q, want %q", got, "--wait 120 --remote origin --default-branch main v0.0.1")
	}
	calls := r.calls()
	wantContains(t, calls, f.listFlags(r, "v0.0.1")...)
	if f.cli == "gh" {
		wantContains(t, calls, "run watch 4242 --exit-status --compact --interval 15")
	}
	// The floor query comes first, before the tag exists on origin; the
	// lookup comes after the push.
	at := r.originTagsAtCalls(f.listKey)
	if len(at) < 2 {
		t.Fatalf("want a floor query and a lookup, got %d list calls:\n%s", len(at), calls)
	}
	if at[0] != "" {
		t.Errorf("the floor was taken after the tag push (origin had %q)", at[0])
	}
	if at[len(at)-1] != "v0.0.1" {
		t.Errorf("the lookup ran before the tag push (origin had %q)", at[len(at)-1])
	}
}

// With no earlier run (the first release of a new tool) the floor query
// prints nothing, the floor is 0, and the first run is found.
func TestReleaseWatchWithNoEarlierRun(t *testing.T) {
	f := currentForge(t)
	r := stableRepo(t, f)
	r.shim(f.listKey, "[]\n", f.runs(4242))
	f.watchPass(r)
	out, code := r.release("--patch")
	if code != 0 {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	wantContains(t, out, f.blockTitle+"v0.0.1)", "4242")
	if got := r.promoteLog(); got != "--wait 120 --remote origin --default-branch main v0.0.1" {
		t.Errorf("promote-stable ran as %q, want %q", got, "--wait 120 --remote origin --default-branch main v0.0.1")
	}
}

// A failed run stops the script at once: no promote-stable, an error with
// the run, the log command and the resume command; the tag stays pushed.
func TestReleaseWatchFailure(t *testing.T) {
	f := currentForge(t)
	r := stableRepo(t, f)
	f.watchFail(r)
	out, code := r.release("--patch")
	if code != 1 {
		t.Fatalf("exit %d, want 1:\n%s", code, out)
	}
	wantContains(t, out, f.failedWords+"v0.0.1; stable was not moved.", "web: https://", "4242",
		"The tag v0.0.1 is pushed.", "contrib/promote-stable --wait 1800 v0.0.1")
	if f.cli == "gh" {
		wantContains(t, out, "log: gh run view 4242 --log-failed")
	} else {
		wantContains(t, out, "jobs: glab ci get --pipeline-id 4242 --status failed --with-job-details")
	}
	if got := r.promoteLog(); got != "" {
		t.Errorf("promote-stable ran after a failed run: %q", got)
	}
	if got := r.originTags(); strings.Join(got, " ") != "v0.0.1" {
		t.Errorf("origin tags = %v, want [v0.0.1]", got)
	}
}

// The run lookup retries while the answer has no newer run, then finds it.
func TestReleaseWatchLookupRetries(t *testing.T) {
	f := currentForge(t)
	r := stableRepo(t, f)
	r.shim(f.listKey, f.runs(4100), f.runs(4100), f.runs(4242, 4100))
	f.watchPass(r)
	out, code := r.release("--patch")
	if code != 0 {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	wantContains(t, out, f.blockTitle+"v0.0.1)")
	if got := r.promoteLog(); got != "--wait 120 --remote origin --default-branch main v0.0.1" {
		t.Errorf("promote-stable ran as %q", got)
	}
}

// A tag deleted and cut again on the same commit has an older run on that
// commit. The lookup must not take it for the new run: it sees only runs
// newer than the floor, so with no new run it falls back to the asset poll.
func TestReleaseWatchIgnoresOlderRunOfTheSameCommit(t *testing.T) {
	f := currentForge(t)
	r := stableRepo(t, f)
	// The old run 4100 is the newest run before the push and is still the
	// only run the lookup sees.
	r.shim(f.listKey, f.runs(4100), f.runs(4100))
	f.watchFail(r) // would fail the release, if the old run were taken
	out, code := r.release("--patch")
	if code != 0 {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	wantContains(t, out, "could not find the release run")
	wantAbsent(t, out, f.blockTitle, "stable was not moved")
	if r.watchCalled(f) {
		t.Errorf("the old run was watched:\n%s", r.calls())
	}
	if got := r.promoteLog(); got != "--wait 1800 --remote origin --default-branch main v0.0.1" {
		t.Errorf("promote-stable ran as %q, want the long wait", got)
	}
}

// When the CLI cannot give the run, the asset poll decides alone, as before
// the script watched: the long wait, a note, and no watch.
func TestReleaseWatchFallsBackToAssetPoll(t *testing.T) {
	f := currentForge(t)
	cases := []struct {
		name  string
		setup func(t *testing.T, r *releaseRepo)
		note  string
	}{
		{"lookup miss", func(_ *testing.T, r *releaseRepo) { r.shim(f.listKey, f.runs(4100), "") }, "could not find the release run"},
		{"floor query error (not logged in)", func(_ *testing.T, r *releaseRepo) { r.shimRC(f.listKey, "1") }, "could not find the release run"},
		{"CLI missing", func(t *testing.T, r *releaseRepo) {
			// PATH with the real tools but neither gh nor glab.
			dir := t.TempDir()
			for _, tool := range []string{"bash", "sh", "git", "make", "sed", "grep", "date", "sleep", "cat", "dirname", "basename", "mkdir", "rm", "mktemp", "tr", "ls", "env", "uname", "true", "false"} {
				if p, err := exec.LookPath(tool); err == nil {
					_ = os.Symlink(p, filepath.Join(dir, tool))
				}
			}
			for _, tool := range []string{"git-cliff", "go", "golangci-lint", "shellcheck", "pre-commit", "curl", "nix"} {
				_ = os.Symlink(filepath.Join(r.bin, tool), filepath.Join(dir, tool))
			}
			r.env = append(r.env, "PATH="+dir)
		}, "'" + f.cli + "' not found on PATH"},
		{"watch cannot tell", func(_ *testing.T, r *releaseRepo) { f.watchLost(r) }, "could not tell how the run ended"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := stableRepo(t, f)
			c.setup(t, r)
			out, code := r.release("--patch")
			if code != 0 {
				t.Fatalf("exit %d, want 0:\n%s", code, out)
			}
			wantContains(t, out, c.note, "Once released:")
			if got := r.promoteLog(); got != "--wait 1800 --remote origin --default-branch main v0.0.1" {
				t.Errorf("promote-stable ran as %q, want the long wait", got)
			}
		})
	}
}

// --no-watch never calls the CLI and keeps the long asset poll.
func TestReleaseNoWatch(t *testing.T) {
	f := currentForge(t)
	r := stableRepo(t, f)
	f.watchFail(r)
	out, code := r.release("--no-watch", "--patch")
	if code != 0 {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	wantContains(t, out, "Watch the run:")
	wantAbsent(t, out, "Watching the release run")
	if c := r.calls(); c != "" {
		t.Errorf("--no-watch called the CLI:\n%s", c)
	}
	if got := r.promoteLog(); got != "--wait 1800 --remote origin --default-branch main v0.0.1" {
		t.Errorf("promote-stable ran as %q, want the long wait", got)
	}
}

// Only a release from main can resume with promote-stable, which refuses a
// tag that is not on main. A release from a side branch is still watched,
// but prints no resume command and never promotes.
func TestReleaseWatchFromSideBranch(t *testing.T) {
	f := currentForge(t)
	for _, outcome := range []string{"fails", "passes"} {
		t.Run(outcome, func(t *testing.T) {
			r := stableRepo(t, f)
			r.sideBranch("side")
			if outcome == "fails" {
				f.watchFail(r)
			} else {
				f.watchPass(r)
			}
			out, code := r.release("--allow-branch", "--patch")
			wantAbsent(t, out, "resume", "Resume", "contrib/promote-stable")
			wantContains(t, out, f.blockTitle+"v0.0.1)", "Watching the release run")
			if got := r.promoteLog(); got != "" {
				t.Errorf("promote-stable ran for a side-branch release: %q", got)
			}
			if outcome == "fails" {
				if code != 1 {
					t.Fatalf("exit %d, want 1:\n%s", code, out)
				}
				wantContains(t, out, "Stable does not move for a release from 'side' (origin/side).")
			} else {
				if code != 0 {
					t.Fatalf("exit %d, want 0:\n%s", code, out)
				}
				wantContains(t, out, "released from 'side' (origin/side), not the default branch main, so stable was not moved")
			}
		})
	}
}

// startInterruptible starts contrib/release in its own process group, waits
// until ready reports true, sends SIGINT to the group (as a terminal does)
// and returns the output and the exit code.
func (r *releaseRepo) interrupt(ready func(out string) bool, args ...string) (string, int) {
	r.t.Helper()
	outFile := filepath.Join(r.t.TempDir(), "out")
	of, err := os.Create(outFile)
	if err != nil {
		r.t.Fatal(err)
	}
	defer func() { _ = of.Close() }()
	cmd := exec.Command("bash", append([]string{filepath.Join("contrib", "release")}, args...)...)
	cmd.Dir = r.work
	cmd.Env = r.env
	cmd.Stdout, cmd.Stderr = of, of
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		r.t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	deadline := time.Now().Add(30 * time.Second)
	for {
		b, _ := os.ReadFile(outFile)
		if ready(string(b)) {
			break
		}
		if time.Now().After(deadline) {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			r.t.Fatalf("the script never got ready:\n%s", b)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGINT); err != nil {
		r.t.Fatal(err)
	}
	code := 0
	select {
	case err := <-done:
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else if err != nil {
			r.t.Fatal(err)
		}
	case <-time.After(30 * time.Second):
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		r.t.Fatal("the script ignored SIGINT")
	}
	b, _ := os.ReadFile(outFile)
	return string(b), code
}

// Ctrl-C during the watch stops the script, says the run keeps going, and
// prints the resume command. SIGINT goes to the whole process group, as a
// terminal sends it.
func TestReleaseWatchInterrupt(t *testing.T) {
	f := currentForge(t)
	r := stableRepo(t, f)
	f.watchHang(r)
	out, code := r.interrupt(func(out string) bool {
		return strings.Contains(out, "Watching the release run") && r.watchCalled(f)
	}, "--patch")
	if code != 130 {
		t.Errorf("exit = %d, want 130:\n%s", code, out)
	}
	wantContains(t, out, "Stopped watching. The run keeps going.", "contrib/promote-stable --wait 1800 v0.0.1")
	if got := r.promoteLog(); got != "" {
		t.Errorf("promote-stable ran after Ctrl-C: %q", got)
	}
}

// Ctrl-C during the run lookup, which can take a minute after the push,
// prints the same message.
func TestReleaseInterruptDuringLookup(t *testing.T) {
	f := currentForge(t)
	r := stableRepo(t, f)
	r.shim(f.listKey, f.runs(4100), f.runs(4100))
	r.env = append(r.env, "RELEASE_LOOKUP_TRIES=5", "RELEASE_LOOKUP_DELAY=30")
	out, code := r.interrupt(func(string) bool {
		return strings.Count(r.calls(), " list ") >= 2
	}, "--patch")
	if code != 130 {
		t.Errorf("exit = %d, want 130:\n%s", code, out)
	}
	wantContains(t, out, "Stopped watching. The run keeps going.", "contrib/promote-stable --wait 1800 v0.0.1")
	if got := r.promoteLog(); got != "" {
		t.Errorf("promote-stable ran after Ctrl-C: %q", got)
	}
}

// The unstable track: start the run, find it, watch it.
func TestReleaseUnstableWatch(t *testing.T) {
	f := currentForge(t)
	cases := []struct {
		name  string
		setup func(r *releaseRepo)
		args  []string
		code  int
		want  []string
		not   []string
		watch bool
	}{
		{
			"success", func(r *releaseRepo) { r.shim(f.dispatchKey, f.dispatchOut); f.watchPass(r) }, nil, 0,
			[]string{"Unstable ", "777", "The unstable ", "Published:", "newest unstable-"},
			nil, true,
		},
		{
			"failure", func(r *releaseRepo) { r.shim(f.dispatchKey, f.dispatchOut); f.watchFail(r) }, nil, 1,
			[]string{f.unstFailed, "nothing was published", "web: https://"},
			[]string{"Published:"},
			true,
		},
		{
			"watch cannot tell", func(r *releaseRepo) { r.shim(f.dispatchKey, f.dispatchOut); f.watchLost(r) }, nil, 0,
			[]string{"could not tell how", "keeps going. See https://"},
			[]string{"Published:"},
			true,
		},
		{"run found by lookup, newer than the floor", func(r *releaseRepo) {
			r.shim(f.dispatchKey, "")
			r.shim(f.listKey, f.runs(4100), f.runs(4242, 4100))
			f.watchPass(r)
		}, []string{"--force-unstable", "--keep", "3"}, 0, []string{"Unstable ", "4242", "Published:"}, nil, true},
		{"only an older run exists", func(r *releaseRepo) {
			r.shim(f.dispatchKey, "")
			r.shim(f.listKey, f.runs(4100), f.runs(4100))
			f.watchFail(r)
		}, nil, 0, []string{"could not find the", "Started the unstable ", "Watch it:"}, []string{"Published:", "4100"}, false},
		{"floor query fails", func(r *releaseRepo) {
			r.shim(f.dispatchKey, "")
			r.shimRC(f.listKey, "1")
		}, nil, 0, []string{"could not find the", "Started the unstable ", "Watch it:"}, []string{"Published:"}, false},
		{
			"--no-watch starts and exits", func(r *releaseRepo) { r.shim(f.dispatchKey, f.dispatchOut); f.watchFail(r) },
			[]string{"--no-watch"},
			0,
			[]string{"Started the unstable ", "Watch it:"},
			[]string{"Published:", "Watching"},
			false,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			needJQ(t)
			r := newReleaseRepo(t)
			c.setup(r)
			args := c.args
			if len(args) == 0 || args[0] == "--no-watch" {
				args = append(append([]string{}, args...), "--unstable")
			}
			out, code := r.release(args...)
			if code != c.code {
				t.Fatalf("exit %d, want %d:\n%s", code, c.code, out)
			}
			wantContains(t, out, c.want...)
			wantAbsent(t, out, c.not...)
			if watched := r.watchCalled(f); watched != c.watch {
				t.Errorf("watched = %v, want %v:\n%s", watched, c.watch, r.calls())
			}
			if got := r.originTags(); len(got) != 0 {
				t.Errorf("--unstable pushed tags: %v", got)
			}
		})
	}
}

// The unstable lookup asks only for dispatch runs on main of the unstable
// workflow, or pipelines on main.
func TestReleaseUnstableLookupFlags(t *testing.T) {
	f := currentForge(t)
	needJQ(t)
	r := newReleaseRepo(t)
	r.shim(f.dispatchKey, "")
	r.shim(f.listKey, f.runs(4100), f.runs(4242, 4100))
	f.watchPass(r)
	if out, code := r.release("--unstable"); code != 0 {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	if f.cli == "gh" {
		wantContains(t, r.calls(), "run list --workflow unstable.yml --limit 1", "run list --workflow unstable.yml --event workflow_dispatch --branch main")
	} else {
		wantContains(t, r.calls(), "ci list --per-page 1", "ci list --ref main")
	}
}

// Ctrl-C during the floor query, before the run is started, must not say a
// run keeps going: nothing has started.
func TestReleaseUnstableInterruptBeforeDispatch(t *testing.T) {
	f := currentForge(t)
	needJQ(t)
	r := newReleaseRepo(t)
	r.shim(f.dispatchKey, f.dispatchOut)
	r.shim(f.listKey, f.runs(4100))
	r.shimSleep(f.listKey, "30")
	out, _ := r.interrupt(func(string) bool {
		return strings.Contains(r.calls(), " list ")
	}, "--unstable")
	wantAbsent(t, out, "keeps going", "Stopped watching")
	if strings.Contains(r.calls(), f.cli+" "+strings.ReplaceAll(f.dispatchKey, "-", " ")) {
		t.Errorf("the run was started after Ctrl-C:\n%s", r.calls())
	}
}

// Ctrl-C on --unstable says the run keeps going and prints where it is.
func TestReleaseUnstableInterrupt(t *testing.T) {
	f := currentForge(t)
	needJQ(t)
	r := newReleaseRepo(t)
	r.shim(f.dispatchKey, f.dispatchOut)
	f.watchHang(r)
	out, code := r.interrupt(func(out string) bool {
		return strings.Contains(out, "Watching the unstable") && r.watchCalled(f)
	}, "--unstable")
	if code != 130 {
		t.Errorf("exit = %d, want 130:\n%s", code, out)
	}
	wantContains(t, out, "Stopped watching. The run keeps going.", "/777")
}

// GitLab only: a pipeline that stops without passing or failing, a glab that
// keeps failing, and a pipeline that outlasts the cap all end the watch
// with "could not tell", which falls back to the asset poll.
func TestReleaseGitLabWatchCannotTell(t *testing.T) {
	f := currentForge(t)
	if f.cli != "glab" {
		t.Skip("GitLab overlay only")
	}
	status := func(s string) string { return `{"id":4242,"status":"` + s + `"}` + "\n" }
	cases := []struct {
		name  string
		setup func(r *releaseRepo)
		env   []string
		code  int // exit code
		want  string
		wait  string // promote-stable arguments; empty when it must not run
	}{
		{"manual", func(r *releaseRepo) { r.shim("ci-get", status("manual")) }, nil, 0, "waits for a person", "--wait 1800 --remote origin --default-branch main v0.0.1"},
		{"canceled", func(r *releaseRepo) { r.shim("ci-get", status("running"), status("canceled")) }, nil, 1, "running -> canceled (", ""},
		{"skipped", func(r *releaseRepo) { r.shim("ci-get", status("skipped")) }, nil, 1, "status: skipped", ""},
		{"three glab failures in a row", func(r *releaseRepo) { r.shimRC("ci-get", "1") }, nil, 0, "failed three times in a row", "--wait 1800 --remote origin --default-branch main v0.0.1"},
		{"timeout", func(r *releaseRepo) {
			r.shim("ci-get", status("running"))
		}, []string{"RELEASE_WATCH_TIMEOUT=1", "RELEASE_WATCH_INTERVAL=1"}, 0, "still running after 1s", "--wait 1800 --remote origin --default-branch main v0.0.1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := stableRepo(t, f)
			c.setup(r)
			r.env = append(r.env, c.env...)
			out, code := r.release("--patch")
			if code != c.code {
				t.Fatalf("exit %d, want %d:\n%s", code, c.code, out)
			}
			wantContains(t, out, c.want)
			if got := r.promoteLog(); got != c.wait {
				t.Errorf("promote-stable ran as %q, want %q", got, c.wait)
			}
		})
	}
}

// --- The branch guard and the up-to-date check ---

// guardRepo is a repository one commit past a local v0.0.0, ready for
// --patch (which cuts v0.0.1). The commit is not pushed.
func guardRepo(t *testing.T) *releaseRepo {
	t.Helper()
	r := newReleaseRepo(t)
	git(t, r.env, r.work, "tag", "v0.0.0")
	r.commit("feat: first change")
	return r
}

// wantRefused checks a refusal that comes before any tag exists: exit 1, the
// words that tell the user what to do, no tag anywhere, no "Releasing" line
// (which comes before the gate), and no promote-stable run.
func (r *releaseRepo) wantRefused(out string, code int, wants ...string) {
	r.t.Helper()
	if code != 1 {
		r.t.Fatalf("exit %d, want 1:\n%s", code, out)
	}
	wantContains(r.t, out, wants...)
	wantAbsent(r.t, out, "Releasing ")
	if got := strings.Join(r.localTags(), " "); got != "v0.0.0" {
		r.t.Errorf("local tags = %q, want only the baseline v0.0.0", got)
	}
	if got := r.originTags(); len(got) != 0 {
		r.t.Errorf("origin got tags: %v", got)
	}
	if got := r.promoteLog(); got != "" {
		r.t.Errorf("promote-stable ran: %q", got)
	}
}

func TestReleaseSideBranchNeedsAllowBranch(t *testing.T) {
	r := guardRepo(t)
	r.sideBranch("side")
	out, code := r.release("--patch")
	r.wantRefused(out, code, "'side' tracks origin/side, not the default branch of origin (main)", "--allow-branch")
	if !strings.Contains(out, "error:") || strings.Contains(out, "warning:") {
		t.Errorf("want an error, not a warning:\n%s", out)
	}
}

func TestReleaseSideBranchWithAllowBranch(t *testing.T) {
	for _, pos := range []string{"before", "after"} {
		t.Run(pos, func(t *testing.T) {
			r := guardRepo(t)
			r.sideBranch("side")
			args := []string{"--allow-branch", "--patch"}
			if pos == "after" {
				args = []string{"--patch", "--allow-branch"}
			}
			out, code := r.release(args...)
			if code != 0 {
				t.Fatalf("exit %d, want 0:\n%s", code, out)
			}
			if got := r.originTags(); strings.Join(got, " ") != "v0.0.1" {
				t.Errorf("origin tags = %v, want [v0.0.1]", got)
			}
			if got, want := r.originBranchTip("side"), r.sha("HEAD"); got != want {
				t.Errorf("origin side = %s, want %s", got, want)
			}
			if got := r.promoteLog(); got != "" {
				t.Errorf("promote-stable ran for a side-branch release: %q", got)
			}
			wantContains(t, out, "released from 'side' (origin/side), not the default branch main, so stable was not moved")
		})
	}
}

func TestReleaseRefusesWithoutUpstream(t *testing.T) {
	r := guardRepo(t)
	git(t, r.env, r.work, "checkout", "-q", "-b", "local-only")
	out, code := r.release("--allow-branch", "--patch")
	r.wantRefused(out, code, "has no upstream", "git branch --set-upstream-to=<remote>/<branch>", "git push -u <remote> local-only")
	// The default branch with its upstream removed is refused too.
	git(t, r.env, r.work, "checkout", "-q", "main")
	git(t, r.env, r.work, "branch", "--unset-upstream")
	out, code = r.release("--patch")
	r.wantRefused(out, code, "git branch --set-upstream-to=<remote>/<branch>")
}

func TestReleaseRefusesDetachedHead(t *testing.T) {
	r := guardRepo(t)
	git(t, r.env, r.work, "checkout", "-q", "--detach")
	out, code := r.release("--allow-branch", "--patch")
	r.wantRefused(out, code, "HEAD is detached")
}

func TestReleaseRefusesWhenBehind(t *testing.T) {
	for _, fetched := range []bool{false, true} {
		name := "tip not fetched"
		if fetched {
			name = "tip fetched"
		}
		t.Run(name, func(t *testing.T) {
			r := guardRepo(t)
			git(t, r.env, r.work, "push", "-q", "origin", "main")
			r.pushFromOtherClone("main", "feat: elsewhere")
			if fetched {
				git(t, r.env, r.work, "fetch", "-q", "origin")
			}
			out, code := r.release("--patch")
			r.wantRefused(out, code, "behind or has diverged from origin/main", "git pull --ff-only")
		})
	}
}

func TestReleaseRefusesWhenDiverged(t *testing.T) {
	r := guardRepo(t) // the local commit is not pushed
	r.pushFromOtherClone("main", "feat: elsewhere")
	out, code := r.release("--patch")
	r.wantRefused(out, code, "behind or has diverged from origin/main", "git pull --ff-only")
}

// Ahead of the remote's tip passes: the script pushes the branch before the
// tag (T33). A fetch is never needed, so the remote-tracking ref stays put.
func TestReleasePassesWhenAhead(t *testing.T) {
	r := guardRepo(t)
	r.commit("feat: second local commit")
	out, code := r.release("--patch")
	if code != 0 {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	if got := r.originTags(); strings.Join(got, " ") != "v0.0.1" {
		t.Errorf("origin tags = %v, want [v0.0.1]", got)
	}
	if got, want := r.originBranchTip("main"), r.sha("HEAD"); got != want {
		t.Errorf("origin main = %s, want %s", got, want)
	}
	if got := r.promoteLog(); !strings.Contains(got, "v0.0.1") {
		t.Errorf("promote-stable did not run for v0.0.1: %q", got)
	}
}

func TestReleasePassesWhenEqual(t *testing.T) {
	r := guardRepo(t)
	git(t, r.env, r.work, "push", "-q", "origin", "main")
	out, code := r.release("--patch")
	if code != 0 {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	if got := r.originTags(); strings.Join(got, " ") != "v0.0.1" {
		t.Errorf("origin tags = %v, want [v0.0.1]", got)
	}
}

// The up-to-date check reads the remote and fetches nothing: a git shim on
// PATH fails the test when the script runs git fetch.
func TestReleaseNeverFetches(t *testing.T) {
	r := guardRepo(t)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not on PATH")
	}
	writeExecutable(t, filepath.Join(r.bin, "git"), "#!/bin/sh\n"+
		"for a in \"$@\"; do case \"$a\" in fetch|pull) echo \"git $*\" >> '"+filepath.Join(r.state, "fetches")+"';; esac; done\n"+
		"exec "+realGit+" \"$@\"\n")
	// Equal and ahead pass. The last case has a new local commit on top of a
	// commit pushed from elsewhere, so it is diverged, reaches the up-to-date
	// check (there are commits since the last tag) and refuses there.
	for _, setup := range []string{"equal", "ahead", "diverged"} {
		wantCode, wantOut := 0, ""
		switch setup {
		case "equal":
			git(t, r.env, r.work, "push", "-q", "origin", "main")
		case "ahead":
			r.commit("feat: more")
		case "diverged":
			r.pushFromOtherClone("main", "feat: elsewhere")
			r.commit("feat: local")
			wantCode, wantOut = 1, "git pull --ff-only"
		}
		out, code := r.release("--patch")
		if code != wantCode {
			t.Fatalf("%s: exit %d, want %d:\n%s", setup, code, wantCode, out)
		}
		wantContains(t, out, wantOut)
	}
	if b, _ := os.ReadFile(filepath.Join(r.state, "fetches")); len(b) != 0 {
		t.Errorf("the script fetched or pulled:\n%s", b)
	}
}

func TestReleaseRefusesWhenRemoteUnreachable(t *testing.T) {
	r := guardRepo(t)
	git(t, r.env, r.work, "remote", "set-url", "origin", filepath.Join(filepath.Dir(r.work), "gone.git"))
	out, code := r.release("--patch")
	r.wantRefused(out, code, "could not read the default branch of origin", "does not appear to be a git repository")
}

// A remote that answers for HEAD but fails for the branch (the second read)
// must refuse, not pass for "ref absent": the git shim makes the branch
// ls-remote exit 128.
func TestReleaseRefusesWhenBranchCheckFails(t *testing.T) {
	r := guardRepo(t)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not on PATH")
	}
	writeExecutable(t, filepath.Join(r.bin, "git"), "#!/bin/sh\n"+
		"case \"$*\" in *'ls-remote --exit-code'*) echo 'fatal: unable to access' >&2; exit 128;; esac\n"+
		"exec "+realGit+" \"$@\"\n")
	out, code := r.release("--patch")
	r.wantRefused(out, code, "could not reach origin to check main (git ls-remote exited 128)")
}

// The upstream remote, not a hard-coded origin, serves the checks and both
// pushes.
func TestReleaseUsesTheUpstreamRemote(t *testing.T) {
	r := guardRepo(t)
	git(t, r.env, r.work, "remote", "rename", "origin", "upstream")
	if got := strings.TrimSpace(git(t, r.env, r.work, "remote")); got != "upstream" {
		t.Fatalf("remotes = %q", got)
	}
	out, code := r.release("--patch")
	if code != 0 {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	if got := r.originTags(); strings.Join(got, " ") != "v0.0.1" {
		t.Errorf("remote tags = %v, want [v0.0.1]", got)
	}
	if got, want := r.originBranchTip("main"), r.sha("HEAD"); got != want {
		t.Errorf("remote main = %s, want %s", got, want)
	}
	// promote-stable gets the remote too: it does not assume origin.
	if got := r.promoteLog(); !strings.HasSuffix(got, " --remote upstream --default-branch main v0.0.1") {
		t.Errorf("promote-stable ran as %q, want --remote upstream --default-branch main", got)
	}
	// The same remote refuses a branch that is behind.
	r2 := guardRepo(t)
	git(t, r2.env, r2.work, "remote", "rename", "origin", "upstream")
	r2.pushFromOtherClone("main", "feat: elsewhere")
	out, code = r2.release("--patch")
	r2.wantRefused(out, code, "behind or has diverged from upstream/main")
}

// The default branch comes from the remote's HEAD, not from the name main.
func TestReleaseDefaultBranchNotMain(t *testing.T) {
	setup := func(t *testing.T) *releaseRepo {
		r := guardRepo(t)
		git(t, r.env, r.work, "branch", "-m", "main", "trunk")
		git(t, r.env, r.work, "push", "-q", "-u", "origin", "trunk")
		git(t, r.env, r.work, "--git-dir", r.origin, "symbolic-ref", "HEAD", "refs/heads/trunk")
		git(t, r.env, r.work, "push", "-q", "origin", ":main")
		return r
	}
	t.Run("promote-stable is called for a release from it (stubbed)", func(t *testing.T) {
		r := setup(t)
		out, code := r.release("--patch")
		if code != 0 {
			t.Fatalf("exit %d, want 0:\n%s", code, out)
		}
		if got := r.originTags(); strings.Join(got, " ") != "v0.0.1" {
			t.Errorf("origin tags = %v, want [v0.0.1]", got)
		}
		// promote-stable gets the default branch: it does not assume main.
		if got := r.promoteLog(); !strings.HasSuffix(got, " --remote origin --default-branch trunk v0.0.1") {
			t.Errorf("promote-stable ran as %q, want --remote origin --default-branch trunk", got)
		}
	})
	t.Run("a branch called main is a side branch", func(t *testing.T) {
		r := setup(t)
		r.sideBranch("main")
		out, code := r.release("--patch")
		r.wantRefused(out, code, "'main' tracks origin/main, not the default branch of origin (trunk)", "--allow-branch")
	})
}

func TestReleaseUsageNamesAllowBranch(t *testing.T) {
	r := newReleaseRepo(t)
	out, code := r.release("--help")
	if code != 0 {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	wantContains(t, out, "--allow-branch", "--set-upstream-to", "git push -u <remote> <branch>", "git pull --ff-only", "whose upstream is not")
}

// The branch the release updates is the upstream branch, so that is the name
// compared with the default branch, not the local name.
func TestReleaseGuardComparesTheUpstreamBranch(t *testing.T) {
	t.Run("local main tracking another branch is refused", func(t *testing.T) {
		r := guardRepo(t)
		git(t, r.env, r.work, "push", "-q", "origin", "HEAD:refs/heads/feat")
		git(t, r.env, r.work, "config", "branch.main.merge", "refs/heads/feat")
		out, code := r.release("--patch")
		r.wantRefused(out, code, "'main' tracks origin/feat, not the default branch of origin (main)", "--allow-branch")
		if got := r.promoteLog(); got != "" {
			t.Errorf("promote-stable ran: %q", got)
		}
	})
	t.Run("another local name tracking the default branch passes", func(t *testing.T) {
		r := guardRepo(t)
		git(t, r.env, r.work, "push", "-q", "origin", "main")
		git(t, r.env, r.work, "checkout", "-q", "-b", "release-wt", "origin/main")
		out, code := r.release("--patch")
		if code != 0 {
			t.Fatalf("exit %d, want 0:\n%s", code, out)
		}
		if got := r.originTags(); strings.Join(got, " ") != "v0.0.1" {
			t.Errorf("origin tags = %v, want [v0.0.1]", got)
		}
		if got := r.promoteLog(); !strings.Contains(got, "v0.0.1") {
			t.Errorf("promote-stable was not called: %q", got)
		}
		wantAbsent(t, out, "stable was not moved")
	})
}

// --allow-branch means nothing for --unstable, which releases nothing.
func TestReleaseUnstableRefusesAllowBranch(t *testing.T) {
	for _, flag := range []string{"--unstable", "--force-unstable"} {
		r := newReleaseRepo(t)
		out, code := r.release("--allow-branch", flag)
		if code != 1 {
			t.Fatalf("%s: exit %d, want 1:\n%s", flag, code, out)
		}
		wantContains(t, out, "--allow-branch has no meaning with "+flag, "Usage: contrib/release")
		if c := r.calls(); c != "" {
			t.Errorf("%s called the CLI:\n%s", flag, c)
		}
	}
}

// The resume text and the stable hint follow the upstream branch: a local
// branch that tracks the default branch gets the resume command, and a side
// branch gets "Stable does not move".
func TestReleaseResumeFollowsTheUpstreamBranch(t *testing.T) {
	f := currentForge(t)
	t.Run("local name tracking the default branch", func(t *testing.T) {
		r := stableRepo(t, f)
		git(t, r.env, r.work, "push", "-q", "origin", "main")
		git(t, r.env, r.work, "checkout", "-q", "-b", "release-wt", "origin/main")
		f.watchFail(r)
		out, code := r.release("--patch")
		if code != 1 {
			t.Fatalf("exit %d, want 1:\n%s", code, out)
		}
		wantContains(t, out, "contrib/promote-stable --wait 1800 v0.0.1")
		wantAbsent(t, out, "Stable does not move")
	})
	t.Run("side branch", func(t *testing.T) {
		r := stableRepo(t, f)
		r.sideBranch("side")
		f.watchFail(r)
		out, code := r.release("--allow-branch", "--patch")
		if code != 1 {
			t.Fatalf("exit %d, want 1:\n%s", code, out)
		}
		wantContains(t, out, "Stable does not move for a release from 'side' (origin/side).")
		wantAbsent(t, out, "contrib/promote-stable")
	})
}

// git push uses remote.<name>.pushurl, so the checks read that repository,
// not the fetch URL. Here the fetch URL is an empty repository whose default
// branch differs, and a read of it would refuse or pass wrongly.
func TestReleaseChecksReadThePushURL(t *testing.T) {
	r := guardRepo(t)
	git(t, r.env, r.work, "push", "-q", "origin", "main")
	other := filepath.Join(filepath.Dir(r.work), "fetchonly.git")
	git(t, r.env, filepath.Dir(r.work), "init", "-q", "--bare", "-b", "elsewhere", other)
	git(t, r.env, r.work, "remote", "set-url", "origin", other)
	git(t, r.env, r.work, "remote", "set-url", "--push", "origin", r.origin)
	out, code := r.release("--patch")
	if code != 0 {
		t.Fatalf("exit %d, want 0:\n%s", code, out)
	}
	if got := r.originTags(); strings.Join(got, " ") != "v0.0.1" {
		t.Errorf("push repository tags = %v, want [v0.0.1]", got)
	}
	// A push repository that is behind is refused through the same read.
	r2 := guardRepo(t)
	git(t, r2.env, r2.work, "push", "-q", "origin", "main")
	r2.pushFromOtherClone("main", "feat: elsewhere")
	other2 := filepath.Join(filepath.Dir(r2.work), "fetchonly.git")
	git(t, r2.env, filepath.Dir(r2.work), "init", "-q", "--bare", "-b", "main", other2)
	git(t, r2.env, r2.work, "remote", "set-url", "origin", other2)
	git(t, r2.env, r2.work, "remote", "set-url", "--push", "origin", r2.origin)
	out, code = r2.release("--patch")
	r2.wantRefused(out, code, "git pull --ff-only")
}

// --- clast: the arguments of the unstable start ---
//
// clast keeps these two cases from its trimmed port, because no forge case
// checks them: the exact gh workflow run arguments (--ref, force, keep), a
// failed start, and the --keep and extra-argument refusals. --no-watch keeps
// the call log to the start alone; the watch cases above cover the rest.

// The unstable start passes the remote's default branch and the inputs, and
// a start that fails exits non-zero. Nothing is tagged or pushed, and
// promote-stable never runs.
func TestReleaseUnstableStart(t *testing.T) {
	const runURL = "https://github.com/o/clast/actions/runs/777\n"
	cases := []struct {
		name     string
		args     []string
		dispatch bool // gh workflow run answers with the run's URL
		code     int
		call     string // the gh call the script must make
		want     []string
		not      []string
	}{
		{
			"unstable",
			[]string{"--no-watch", "--unstable"},
			true, 0,
			"gh workflow run unstable.yml --ref main\n",
			[]string{"actions/runs/777", "Started the unstable workflow for origin/main", "Watch it:"},
			[]string{"force=true", "keep="},
		},
		{
			"force with keep",
			[]string{"--no-watch", "--force-unstable", "--keep", "3"},
			true, 0,
			"gh workflow run unstable.yml --ref main -f force=true -f keep=3\n",
			[]string{"Started the unstable workflow for origin/main"},
			nil,
		},
		{
			"gh fails",
			[]string{"--no-watch", "--unstable"},
			false, 1,
			"gh workflow run unstable.yml --ref main\n",
			nil,
			[]string{"Started the unstable"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newReleaseRepo(t)
			if c.dispatch {
				r.shim("workflow-run", runURL)
			}
			out, code := r.release(c.args...)
			if code != c.code {
				t.Fatalf("exit %d, want %d:\n%s", code, c.code, out)
			}
			wantContains(t, out, c.want...)
			wantAbsent(t, out, c.not...)
			if got := r.calls(); got != c.call {
				t.Errorf("gh calls = %q, want %q", got, c.call)
			}
			if got := r.originTags(); len(got) != 0 {
				t.Errorf("%v pushed tags: %v", c.args, got)
			}
			if got := r.promoteLog(); got != "" {
				t.Errorf("%v ran promote-stable: %s", c.args, got)
			}
		})
	}
}

// A --keep that is not a positive integer, or an extra argument, refuses
// before gh runs (with or without the watch).
func TestReleaseUnstableRefusesBadArgs(t *testing.T) {
	for _, args := range [][]string{
		{"--unstable", "--keep", "0"},
		{"--unstable", "--keep", "x"},
		{"--force-unstable", "--keep"},
		{"--unstable", "extra"},
	} {
		r := newReleaseRepo(t)
		out, code := r.release(args...)
		if code != 1 {
			t.Fatalf("%v: exit %d, want 1:\n%s", args, code, out)
		}
		if c := r.calls(); c != "" {
			t.Errorf("%v called gh:\n%s", args, c)
		}
	}
}
