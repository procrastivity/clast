package scripts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// contrib/release's unstable start, run against a real git repository with a
// local bare repository for origin (no network). The gate tools are fakes
// that succeed, make is real and runs a three-target Makefile, and
// promote-stable is a stub that records its arguments. Needs bash, git and
// make on PATH. The nix build never runs this test (flake.nix builds only
// subPackages, so the checkPhase skips scripts/).
//
// gh is a PATH shim too (see cliShim), so no case reaches a real forge: by
// default it fails like a CLI that is not logged in.
//
// clast keeps only the part of the toolsmith forge copy (bc28956) that covers
// what it has: the harness and the unstable start. The rest of that copy
// tests the CI-run watch and the branch guard, which clast's contrib/release
// does not have yet (Matter release-run-watch brings both, with the whole
// file).

type releaseRepo struct {
	t      *testing.T
	env    []string
	work   string
	origin string
	log    string // promote-stable's recorded arguments
	bin    string // the PATH shims
	state  string // the gh shim's answers and call log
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
	writeExecutable(t, filepath.Join(bin, "gh"), cliShim)
	r.env = append(gitTestEnv(root), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"SHIM_STATE="+r.state, "SHIM_ORIGIN="+r.origin)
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

func (r *releaseRepo) originTags() []string {
	return strings.Fields(git(r.t, r.env, r.work, "--git-dir", r.origin, "tag", "--list"))
}

// cliShim stands in for gh. Each call appends its arguments to
// $SHIM_STATE/calls. The call's key is its first two arguments joined with
// "-" (workflow-run). Answer N of a key is the file KEY.N (the last one
// repeats), and the exit status is KEY.rc (default 0). A key with no files
// and no .rc exits 1, like a CLI that is not logged in. (The forge copy also
// applies a --jq filter, sleeps on KEY.sleep and logs origin's tags; clast's
// cases need neither yet.)
const cliShim = `#!/bin/sh
d="$SHIM_STATE"
key="$1-$2"
echo "$(basename "$0") $*" >> "$d/calls"
n=$(cat "$d/$key.count" 2>/dev/null || echo 0)
n=$((n + 1))
echo "$n" > "$d/$key.count"
m=$(ls "$d" | grep -c "^$key\\.[0-9][0-9]*$")
if [ "$m" -eq 0 ] && [ ! -f "$d/$key.rc" ]; then exit 1; fi
[ "$n" -le "$m" ] || n=$m
if [ -f "$d/$key.$n" ]; then cat "$d/$key.$n"; fi
if [ -f "$d/$key.rc" ]; then exit "$(cat "$d/$key.rc")"; fi
exit 0
`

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

func (r *releaseRepo) calls() string {
	b, _ := os.ReadFile(filepath.Join(r.state, "calls"))
	return string(b)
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

// The unstable track: start the run for the remote's default branch, print
// where it is, and exit. Nothing is tagged or pushed, and promote-stable
// never runs.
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
			[]string{"--unstable"},
			true, 0,
			"gh workflow run unstable.yml --ref main\n",
			[]string{"actions/runs/777", "Started the unstable workflow for origin/main", "Watch it:"},
			[]string{"force=true", "keep="},
		},
		{
			"force with keep",
			[]string{"--force-unstable", "--keep", "3"},
			true, 0,
			"gh workflow run unstable.yml --ref main -f force=true -f keep=3\n",
			[]string{"Started the unstable workflow for origin/main"},
			nil,
		},
		{
			"gh fails",
			[]string{"--unstable"},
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
			if b, err := os.ReadFile(r.log); err == nil {
				t.Errorf("%v ran promote-stable: %s", c.args, b)
			}
		})
	}
}

// A --keep that is not a positive integer, or an extra argument, refuses
// before gh runs.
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
