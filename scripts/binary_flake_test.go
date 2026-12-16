package scripts

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The download retry of contrib/lib/binary-flake.sh, run against a fake
// curl. GitHub's release URLs answer 404 to a GET for a short time after a
// release is published, so the library retries a failed download. Tests set
// BF_RETRY_DELAY=0 so the retries cost no time. Needs bash on PATH.
func TestBinaryFlakeDownloadRetry(t *testing.T) {
	const body = "binary\n"
	sum := fmt.Sprintf("%x", sha256.Sum256([]byte(body)))

	tests := []struct {
		name      string
		failures  int  // GETs of SHA256SUMS that answer 404 before one succeeds
		fileURLs  bool // use file:// URLs for a directory that lacks SHA256SUMS
		wantOK    bool
		env       []string // extra environment, e.g. a bad BF_RETRY_MAX
		wantCalls int      // curl calls for SHA256SUMS (always checked)
		want      string   // substring of stderr
	}{
		{name: "404 then success", failures: 3, wantOK: true, wantCalls: 4, want: "retrying SHA256SUMS download in 0s (try 3 of 12): HTTP error, e.g. 404 just after publish"},
		{name: "bad BF_RETRY_MAX falls back to 12", failures: 1000, env: []string{"BF_RETRY_MAX=lots"}, wantOK: false, wantCalls: 13, want: "giving up on SHA256SUMS download"},
		{name: "empty BF_RETRY_MAX falls back to 12", failures: 3, env: []string{"BF_RETRY_MAX="}, wantOK: true, wantCalls: 4, want: "(try 3 of 12)"},
		{name: "BF_RETRY_MAX=0 means no retry", failures: 1000, env: []string{"BF_RETRY_MAX=0"}, wantOK: false, wantCalls: 1, want: "giving up on SHA256SUMS download after 0 retries: curl exit 22"},
		{name: "bad BF_RETRY_DELAY falls back to 6", failures: 1, env: []string{"BF_RETRY_DELAY=-1"}, wantOK: true, wantCalls: 2, want: "retrying SHA256SUMS download in 6s (try 1 of 12)"},
		{name: "always 404 fails with the error", failures: 1000, wantOK: false, wantCalls: 13, want: "error: could not download https://example.test/rel/SHA256SUMS"},
		{name: "missing file:// asset fails at once", fileURLs: true, wantOK: false, wantCalls: 1, want: "error: could not download file://"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			bin := filepath.Join(root, "bin")
			work := filepath.Join(root, "work")
			for _, d := range []string{bin, work} {
				if err := os.Mkdir(d, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			lib, err := os.ReadFile(filepath.Join("..", "contrib", "lib", "binary-flake.sh"))
			if err != nil {
				t.Fatal(err)
			}
			libPath := filepath.Join(root, "binary-flake.sh")
			if err := os.WriteFile(libPath, lib, 0o644); err != nil {
				t.Fatal(err)
			}
			// Fake curl, called as `curl -fsL ... -o OUT URL`. SHA256SUMS
			// answers 22 (HTTP error) for the first FAILURES calls, with
			// curl's own error line on stderr as real curl -S would print
			// (the library must not use -S); file:// URLs never exist.
			writeExecutable(t, filepath.Join(bin, "curl"), `#!/bin/sh
for a; do
	case "$prev" in -o) out=$a ;; esac
	prev=$a
	url=$a
done
case "$*" in *" -fsL "*|"-fsL "*) ;; *) echo "curl: (2) unexpected flags: $*" >&2; exit 2 ;; esac
case "$*" in *-S*|*" -fsSL"*) echo "curl: (22) The requested URL returned error: 404" >&2 ;; esac
name=${url##*/}
if [ "$name" = SHA256SUMS ]; then
	n=$(cat "$COUNT" 2>/dev/null || echo 0)
	n=$((n + 1))
	echo "$n" > "$COUNT"
	[ "$n" -gt "$FAILURES" ] || exit 22
	case "$url" in file://*) exit 37 ;; esac
	for a in $ASSETS; do echo "$SUM  $a"; done > "$out"
	exit 0
fi
case "$url" in file://*) exit 37 ;; esac
printf 'binary\n' > "$out"
`)
			// Fake sleep: the retry delay must not cost real time.
			writeExecutable(t, filepath.Join(bin, "sleep"), "#!/bin/sh\nexit 0\n")
			writeExecutable(t, filepath.Join(bin, "nix"), "#!/bin/sh\nfor last; do :; done\necho \"sri:$last\"\n")

			urlBase := "https://example.test/rel"
			failures := tt.failures
			if tt.fileURLs {
				urlBase = "file://" + filepath.Join(root, "nowhere")
				failures = 0
			}
			count := filepath.Join(root, "count")
			// Run under the strict mode the real callers use.
			script := `set -Eeuo pipefail; . "$LIB"; bf_asset_hashes "$URL_BASE" "$WORK"`
			cmd := exec.Command("bash", "-c", script)
			cmd.Env = append(
				os.Environ(),
				"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
				"LIB="+libPath, "URL_BASE="+urlBase, "WORK="+work,
				"COUNT="+count, fmt.Sprintf("FAILURES=%d", failures),
				"SUM="+sum, "ASSETS="+strings.Join(bfAssets(t, lib), " "),
				"BF_RETRY_DELAY=0",
			)
			cmd.Env = append(cmd.Env, tt.env...)
			var stdout, stderr strings.Builder
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			err = cmd.Run()
			out := "stdout:\n" + stdout.String() + "stderr:\n" + stderr.String()
			if (err == nil) != tt.wantOK {
				t.Fatalf("err = %v, want ok = %v:\n%s", err, tt.wantOK, out)
			}
			if !strings.Contains(stderr.String(), tt.want) {
				t.Errorf("stderr lacks %q:\n%s", tt.want, out)
			}
			// stdout carries only HASH_ lines, and none on failure.
			for _, line := range strings.Split(strings.TrimSpace(stdout.String()), "\n") {
				if line != "" && !strings.HasPrefix(line, "HASH_") {
					t.Errorf("stdout has a non-HASH_ line %q:\n%s", line, out)
				}
			}
			if !tt.wantOK && stdout.Len() != 0 {
				t.Errorf("stdout is not empty on failure:\n%s", out)
			}
			// One line per retry: no curl error lines, no unknown flags.
			if strings.Contains(stderr.String(), "curl: (") {
				t.Errorf("stderr has a curl error line:\n%s", out)
			}
			if got, want := strings.Count(stderr.String(), "retrying SHA256SUMS download"), max(tt.wantCalls-1, 0); !tt.fileURLs && got != want {
				if tt.wantOK || tt.wantCalls > 1 {
					t.Errorf("retry lines = %d, want %d:\n%s", got, want, out)
				}
			}
			if tt.wantOK && !strings.Contains(stdout.String(), "sri:"+sum) {
				t.Errorf("no hash line for the assets:\n%s", out)
			}
			got, _ := os.ReadFile(count)
			if calls := strings.TrimSpace(string(got)); calls != fmt.Sprint(tt.wantCalls) {
				t.Errorf("SHA256SUMS curl calls = %q, want %d:\n%s", calls, tt.wantCalls, out)
			}
		})
	}
}

// bfAssets lists the asset file names the library publishes.
func bfAssets(t *testing.T, lib []byte) []string {
	t.Helper()
	var names []string
	in := false
	for _, line := range strings.Split(string(lib), "\n") {
		switch {
		case strings.HasPrefix(line, "declare -gA BF_ASSETS=("):
			in = true
		case in && line == ")":
			return names
		case in:
			if _, v, ok := strings.Cut(strings.TrimSpace(line), "]="); ok {
				names = append(names, v)
			}
		}
	}
	t.Fatal("BF_ASSETS not found in the library")
	return nil
}

// The remote URL parse and forge detection of contrib/promote-stable, run in
// isolation: the block from the `git remote get-url` line to the start of
// the URL table, with a fake git that prints the push URL. An https URL
// keeps its port and drops its userinfo; an ssh URL drops its port. When
// all three forge overrides are set, the URL is not parsed, so a local path
// passes. Needs bash on PATH.
func TestPromoteStableOriginParse(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "contrib", "promote-stable"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	start := strings.Index(text, "\tPUSH_URL=$(git remote get-url --push \"$REMOTE\")")
	end := strings.Index(text, "\t# GitHub serves release assets")
	if start < 0 || end < start {
		t.Fatal("cannot find the remote URL parse block in contrib/promote-stable")
	}
	block := text[start:end]

	tests := []struct {
		origin    string
		overrides string // FORGE|FORGE_HOST|FORGE_REPO_PATH; empty for none
		want      string // FORGE|HOST|REPO_PATH
	}{
		{"https://gitlab.example.com/g/p.git", "", "gitlab|gitlab.example.com|g/p"},
		{"https://gitlab.example.com:8443/g/s/p.git", "", "gitlab|gitlab.example.com:8443|g/s/p"},
		{"https://user@gitlab.example.com/g/p", "", "gitlab|gitlab.example.com|g/p"},
		{"https://oauth2:tok@gitlab.example.com:8443/g/p.git", "", "gitlab|gitlab.example.com:8443|g/p"},
		{"https://github.com/o/r.git", "", "github|github.com|o/r"},
		{"ssh://git@gitlab.example.com:2222/g/p.git", "", "gitlab|gitlab.example.com|g/p"},
		{"git@gitlab.example.com:g/p.git", "", "gitlab|gitlab.example.com|g/p"},
		{"/srv/git/p.git", "gitlab|Git.Example.com|/g/p", "gitlab|git.example.com|g/p"},
		{"github-personal:o/r", "github|github.com|o/r", "github|github.com|o/r"},
	}
	for _, tt := range tests {
		t.Run(tt.origin, func(t *testing.T) {
			forge, host, path := "", "", ""
			if tt.overrides != "" {
				parts := strings.Split(tt.overrides, "|")
				forge, host, path = parts[0], parts[1], parts[2]
			}
			script := "git() { printf '%s\\n' \"$ORIGIN\"; }\n" +
				"REMOTE=upstream FORGE=\"$O_FORGE\" FORGE_HOST=\"$O_HOST\" FORGE_REPO_PATH=\"$O_PATH\"\n" + block +
				"printf '%s|%s|%s\\n' \"$FORGE\" \"$HOST\" \"$REPO_PATH\"\n"
			cmd := exec.Command("bash", "-c", script)
			cmd.Env = append(os.Environ(), "ORIGIN="+tt.origin, "O_FORGE="+forge, "O_HOST="+host, "O_PATH="+path)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("parse failed: %v\n%s", err, out)
			}
			if got := strings.TrimSpace(string(out)); got != tt.want {
				t.Errorf("origin %s: got %q, want %q", tt.origin, got, tt.want)
			}
		})
	}
}

// promoteStableFixture is a clone whose only remote is `upstream`, a local
// bare repository whose default branch is `trunk`, with contrib/promote-stable
// and its library copied in (the script works in its own repository). The
// forge overrides are all set, so the script does not parse the local-path
// URL. curl, nix and nix-store are stubs that fail: every case stops before
// it downloads or builds anything.
type promoteStableFixture struct {
	t        *testing.T
	env      []string
	work     string
	upstream string
}

func newPromoteStableFixture(t *testing.T) *promoteStableFixture {
	t.Helper()
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	work := filepath.Join(root, "work")
	upstream := filepath.Join(root, "upstream.git")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"curl", "nix", "nix-store"} {
		writeExecutable(t, filepath.Join(bin, tool), "#!/bin/sh\necho \"stub $0 was called\" >&2\nexit 99\n")
	}
	src, err := os.ReadFile(filepath.Join("..", "contrib", "promote-stable"))
	if err != nil {
		t.Fatal(err)
	}
	// The override variables carry the tool's name (<TOOL>_FORGE, with the
	// skeleton's placeholder in the skeleton): read the prefix from the script.
	m := regexp.MustCompile(`(?m)^FORGE=\$\{([A-Z0-9_]+)_FORGE:-\}$`).FindStringSubmatch(string(src))
	if m == nil {
		t.Fatal("cannot find the FORGE override in contrib/promote-stable")
	}
	env := append(
		gitTestEnv(root),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		m[1]+"_FORGE=github", m[1]+"_FORGE_HOST=github.com", m[1]+"_REPO_PATH=o/r",
		// A case that reaches the download must not wait out the retries.
		"BF_RETRY_MAX=0", "BF_RETRY_DELAY=0",
	)
	git(t, env, root, "init", "-q", "--bare", "-b", "trunk", upstream)
	git(t, env, root, "init", "-q", "-b", "trunk", work)
	for _, rel := range []string{"promote-stable", "lib/binary-flake.sh"} {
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
	git(t, env, work, "add", "-A")
	git(t, env, work, "commit", "-q", "-m", "chore: init")
	git(t, env, work, "remote", "add", "upstream", upstream)
	git(t, env, work, "push", "-q", "-u", "upstream", "trunk")
	return &promoteStableFixture{t: t, env: env, work: work, upstream: upstream}
}

func (f *promoteStableFixture) git(args ...string) string {
	f.t.Helper()
	return git(f.t, f.env, f.work, args...)
}

// run runs promote-stable and returns its combined output and exit code.
func (f *promoteStableFixture) run(args ...string) (string, int) {
	f.t.Helper()
	cmd := exec.Command(filepath.Join(f.work, "contrib", "promote-stable"), args...)
	cmd.Dir = f.work
	cmd.Env = f.env
	out, err := cmd.CombinedOutput()
	code := 0
	if err != nil {
		exitErr, ok := err.(*exec.ExitError)
		if !ok {
			f.t.Fatalf("promote-stable: %v\n%s", err, out)
		}
		code = exitErr.ExitCode()
	}
	return string(out), code
}

// sideRelease tags a commit that is not on trunk as v0.0.1 and pushes the tag.
func (f *promoteStableFixture) sideRelease() {
	f.t.Helper()
	f.git("checkout", "-q", "-b", "side")
	f.git("commit", "-q", "--allow-empty", "-m", "feat: side")
	f.git("tag", "-a", "-m", "v0.0.1", "v0.0.1")
	f.git("push", "-q", "upstream", "refs/tags/v0.0.1")
	f.git("checkout", "-q", "trunk")
}

func (f *promoteStableFixture) wantRefused(out string, code int, want ...string) {
	f.t.Helper()
	if code != 1 {
		f.t.Fatalf("exit %d, want 1:\n%s", code, out)
	}
	for _, w := range want {
		if !strings.Contains(out, w) {
			f.t.Errorf("output lacks %q:\n%s", w, out)
		}
	}
	for _, bad := range []string{"origin", "stub "} {
		if strings.Contains(out, bad) {
			f.t.Errorf("output has %q:\n%s", bad, out)
		}
	}
}

// promote-stable reads the remote and its default branch instead of the names
// origin and main: the remote the current branch tracks, and that remote's
// HEAD, unless --remote and --default-branch name them. Its refusals name
// what it read.
func TestPromoteStableReadsTheRemoteAndDefaultBranch(t *testing.T) {
	t.Run("a tag not on the upstream remote", func(t *testing.T) {
		f := newPromoteStableFixture(t)
		f.git("tag", "-a", "-m", "v0.0.1", "v0.0.1")
		out, code := f.run("v0.0.1")
		f.wantRefused(out, code, "error: tag v0.0.1 is not on upstream; push the release first")
	})
	t.Run("a tag not on the remote's default branch", func(t *testing.T) {
		f := newPromoteStableFixture(t)
		f.sideRelease()
		out, code := f.run("v0.0.1")
		// The hint leaves out what the script read: a rerun reads it again.
		f.wantRefused(out, code, "error: v0.0.1 is not on upstream/trunk; only releases from trunk move stable",
			"run: contrib/promote-stable --tag-only v0.0.1\n")
		if got := f.git("rev-parse", "refs/remotes/upstream/trunk"); got != f.git("rev-parse", "trunk") {
			t.Errorf("refs/remotes/upstream/trunk = %s, want trunk's tip", got)
		}
	})
	t.Run("--remote and --default-branch from a detached HEAD", func(t *testing.T) {
		f := newPromoteStableFixture(t)
		f.sideRelease()
		f.git("checkout", "-q", "--detach")
		out, code := f.run("--remote", "upstream", "--default-branch", "trunk", "v0.0.1")
		// The hint repeats the options given: a rerun from here could not
		// read them.
		f.wantRefused(out, code, "error: v0.0.1 is not on upstream/trunk; only releases from trunk move stable",
			"run: contrib/promote-stable --remote upstream --default-branch trunk --tag-only v0.0.1\n")
	})
	t.Run("--remote alone reads that remote's default branch", func(t *testing.T) {
		f := newPromoteStableFixture(t)
		f.sideRelease()
		f.git("checkout", "-q", "--detach")
		out, code := f.run("--remote", "upstream", "v0.0.1")
		f.wantRefused(out, code, "error: v0.0.1 is not on upstream/trunk",
			"run: contrib/promote-stable --remote upstream --tag-only v0.0.1\n")
	})
	t.Run("--default-branch wins over the remote's HEAD", func(t *testing.T) {
		f := newPromoteStableFixture(t)
		f.sideRelease()
		f.git("push", "-q", "upstream", "side:refs/heads/other")
		out, code := f.run("--default-branch", "other", "v0.0.1")
		// The release is on upstream/other, so the checks pass, and the
		// script stops at the stub curl; its retry hint repeats the option.
		if code != 1 {
			t.Fatalf("exit %d, want 1:\n%s", code, out)
		}
		for _, want := range []string{
			"Creating stable at v0.0.1",
			"nothing was pushed",
			"run: contrib/promote-stable --default-branch other v0.0.1\n",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("output lacks %q:\n%s", want, out)
			}
		}
		if strings.Contains(out, "is not on upstream/") {
			t.Errorf("the script compared with the remote's HEAD, not --default-branch:\n%s", out)
		}
	})
	t.Run("a fetch URL that differs from the push URL", func(t *testing.T) {
		f := newPromoteStableFixture(t)
		f.git("tag", "-a", "-m", "v0.0.1", "v0.0.1")
		f.git("push", "-q", "upstream", "refs/tags/v0.0.1")
		// The fetch URL names a repository that has the tag but no trunk;
		// the push URL, which names the default branch, stays.
		fetchOnly := filepath.Join(filepath.Dir(f.work), "fetchonly.git")
		git(t, f.env, filepath.Dir(f.work), "init", "-q", "--bare", "-b", "elsewhere", fetchOnly)
		f.git("push", "-q", fetchOnly, "refs/tags/v0.0.1")
		f.git("remote", "set-url", "upstream", fetchOnly)
		f.git("remote", "set-url", "--push", "upstream", f.upstream)
		out, code := f.run("v0.0.1")
		f.wantRefused(out, code, "error: could not fetch upstream/trunk and the tag v0.0.1; nothing was pushed")
	})
	t.Run("no upstream falls back to origin", func(t *testing.T) {
		f := newPromoteStableFixture(t)
		f.git("checkout", "-q", "--detach")
		out, code := f.run("v0.0.1")
		if code != 1 || !strings.Contains(out, "error: could not find the push URL of remote origin") {
			t.Errorf("exit %d, want 1 and the origin fallback:\n%s", code, out)
		}
	})
	t.Run("an unreadable default branch is refused before any fetch", func(t *testing.T) {
		f := newPromoteStableFixture(t)
		f.git("tag", "-a", "-m", "v0.0.1", "v0.0.1")
		f.git("remote", "set-url", "upstream", filepath.Join(filepath.Dir(f.work), "missing.git"))
		f.git("update-ref", "-d", "refs/remotes/upstream/trunk")
		out, code := f.run("v0.0.1")
		f.wantRefused(out, code, "error: could not read the default branch of upstream", "--default-branch NAME")
		if got := f.git("for-each-ref", "refs/remotes/"); got != "" {
			t.Errorf("remote-tracking refs were written; the refusal must come before any fetch:\n%s", got)
		}
		// A given --default-branch is not read from the remote: the
		// script goes on to the tag query, which fails on the same remote.
		out, code = f.run("--default-branch", "trunk", "v0.0.1")
		f.wantRefused(out, code, "error: could not query upstream for tags v0.0.1 and bin-v0.0.1")
	})
	t.Run("--assets-dir reads no remote", func(t *testing.T) {
		f := newPromoteStableFixture(t)
		f.git("remote", "remove", "upstream")
		out, code := f.run("--dry-run", "--assets-dir", t.TempDir(), "v0.0.1")
		if code == 0 {
			t.Fatalf("exit 0 with no assets:\n%s", out)
		}
		if !strings.Contains(out, "skipping the remote, tag and stable checks") {
			t.Errorf("output lacks the local dry run line:\n%s", out)
		}
		for _, bad := range []string{"push URL", "default branch", "query"} {
			if strings.Contains(out, bad) {
				t.Errorf("output has %q; a local dry run must not read a remote:\n%s", bad, out)
			}
		}
	})
}
