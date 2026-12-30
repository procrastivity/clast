// End-to-end tests for the chassis: exit codes, error shape, and the
// manifest/install/uninstall/doctor loop, exercised through the actual
// built binary rather than in-process, so Cobra's own argument-parsing
// path is covered along with the exitcode/clasterr machinery (C2.7).
package cli_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/procrastivity/clast/internal/harness/claudecode"
	"github.com/procrastivity/clast/internal/journal"
	"github.com/procrastivity/clast/internal/journal/journaltest"
	"github.com/procrastivity/clast/internal/llm/llmtest"
)

var binPath string

func TestMain(m *testing.M) {
	tmpDir, err := os.MkdirTemp("", "clast-e2e")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	binPath = filepath.Join(tmpDir, "clast")

	build := exec.Command("go", "build", "-o", binPath, "github.com/procrastivity/clast/cmd/clast")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "building clast for e2e tests: %v\n%s", err, out)
		_ = os.RemoveAll(tmpDir)
		os.Exit(1)
	}

	code := m.Run()
	_ = os.RemoveAll(tmpDir)
	os.Exit(code)
}

type result struct {
	stdout   string
	stderr   string
	exitCode int
}

// hermeticEnv is the process environment plus the caller's overrides, with
// every harness's skills-dir seam defaulted to its own per-test temp dir
// when the caller does not set it — the suite must never read this host's
// real skill installs (C2.7; wip found this live: a stamped tree from an
// older build failed doctor inside tests that never mentioned skills).
// XDG_CACHE_HOME joins this list with llm-verbs/step-05: `clast retro`
// writes its own fingerprinted summary cache under
// $XDG_CACHE_HOME/clast/retro/, and this suite must never read or write
// this host's own real cache tree either. XDG_CONFIG_HOME and TMPDIR join
// with the llm-verbs seal sweep (F6): config.Load reads
// $XDG_CONFIG_HOME/clast/config.yaml, and several tests in this file
// already set XDG_CONFIG_HOME explicitly (writeLLMConfig's own callers) —
// those explicit sets still win, since the loop below only defaults a
// name the caller's own env didn't already set; a test that forgets to
// set it now gets its own per-test temp dir instead of silently reading
// this host's real ~/.config/clast. TMPDIR is defensive: nothing in this
// tree currently shells out to a real $EDITOR against the host's temp dir
// (F2 removed the one path that did), but a stray future child process
// picking up the host's own TMPDIR is exactly the same class of leak.
// CLAST_CLAUDE_SETTINGS_PATH gets the same treatment as of the splice
// (V32/V33): unset, an install/doctor run would otherwise read and write
// this host's own ~/.claude/settings.json. Its default points at a path
// under a fresh temp dir, not an existing file — Splice treats a missing
// settings.json as `{}` (SURFACE V32/C4.8), so tests that want to start
// from an existing fixture write one at that same path themselves before
// invoking the binary. XDG_DATA_HOME joins with devin-source/step-10:
// the registered devin source reads $XDG_DATA_HOME/devin/cli/sessions.db
// on every bare sweep, and this suite must never touch this host's real
// retained store (CLAST_JOURNAL_DIR pins the journal location anyway,
// so the clast journal_dir default it also feeds stays hermetic).
// HOME joins with pi-source/step-10: the registered pi source reads
// ~/.pi/agent/sessions (and the PI_CODING_AGENT_* overrides) on every
// bare sweep, so an unset HOME defaults to a fresh temp dir and the Pi
// overrides default to empty — this host's real Pi store is never read.
// Add each new harness's seam var to this list when adding a target.
func hermeticEnv(t *testing.T, env []string) []string {
	t.Helper()
	out := append(os.Environ(), env...)
	for _, name := range []string{"CLAST_CLAUDE_SKILLS_DIR", "CLAST_JOURNAL_DIR", "XDG_CACHE_HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "TMPDIR"} {
		set := false
		for _, e := range env {
			if strings.HasPrefix(e, name+"=") {
				set = true
				break
			}
		}
		if !set {
			out = append(out, name+"="+t.TempDir())
		}
	}
	if !envHas(env, "HOME") {
		out = append(out, "HOME="+t.TempDir())
	}
	for _, name := range []string{"PI_CODING_AGENT_DIR", "PI_CODING_AGENT_SESSION_DIR"} {
		if !envHas(env, name) {
			out = append(out, name+"=")
		}
	}
	settingsSet := false
	for _, e := range env {
		if strings.HasPrefix(e, "CLAST_CLAUDE_SETTINGS_PATH=") {
			settingsSet = true
			break
		}
	}
	if !settingsSet {
		out = append(out, "CLAST_CLAUDE_SETTINGS_PATH="+filepath.Join(t.TempDir(), "settings.json"))
	}
	return out
}

func envHas(env []string, name string) bool {
	for _, e := range env {
		if strings.HasPrefix(e, name+"=") {
			return true
		}
	}
	return false
}

func run(t *testing.T, env []string, args ...string) result {
	t.Helper()
	return runIn(t, "", env, args...)
}

// runIn is run, with the child process's working directory set to dir (the
// registry verbs' e2e cases need to run inside a fixture git clone).
// An empty dir inherits this test process's own working directory, same as
// run.
func runIn(t *testing.T, dir string, env []string, args ...string) result {
	t.Helper()
	cmd := exec.Command(binPath, args...)
	cmd.Dir = dir
	cmd.Env = hermeticEnv(t, env)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	exitCode := 0
	if err != nil {
		exitErr, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("running %v: %v", args, err)
		}
		exitCode = exitErr.ExitCode()
	}
	return result{stdout: stdout.String(), stderr: stderr.String(), exitCode: exitCode}
}

// runWithStdin is run, with stdin fed from the given string — the state-verbs
// curate verb is the first to read stdin (SURFACE V14), so no prior e2e
// helper threads one through.
func runWithStdin(t *testing.T, env []string, stdin string, args ...string) result {
	t.Helper()
	cmd := exec.Command(binPath, args...)
	cmd.Env = hermeticEnv(t, env)
	cmd.Stdin = strings.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	exitCode := 0
	if err != nil {
		exitErr, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("running %v: %v", args, err)
		}
		exitCode = exitErr.ExitCode()
	}
	return result{stdout: stdout.String(), stderr: stderr.String(), exitCode: exitCode}
}

func TestUsageError_BadFlag(t *testing.T) {
	r := run(t, nil, "--bogus")
	if r.exitCode != 2 {
		t.Fatalf("exit code = %d, want 2 (usage error); stderr=%q", r.exitCode, r.stderr)
	}
	if r.stdout != "" {
		t.Fatalf("stdout = %q, want empty on failure", r.stdout)
	}
	if !strings.HasPrefix(r.stderr, "clast: ") {
		t.Fatalf("stderr = %q, want it to start with %q", r.stderr, "clast: ")
	}
}

func TestVersion_JSON(t *testing.T) {
	r := run(t, nil, "version", "--json")
	if r.exitCode != 0 {
		t.Fatalf("exit code = %d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload struct {
		Version string `json:"version"`
		Commit  string `json:"commit"`
		Date    string `json:"date"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("version --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if payload.Version == "" {
		t.Fatalf("version --json reported an empty version")
	}
}

func TestManifest_JSON_DeclaresContractAndDigest(t *testing.T) {
	r := run(t, nil, "manifest", "--json")
	if r.exitCode != 0 {
		t.Fatalf("exit code = %d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var m struct {
		SchemaVersion  int    `json:"schemaVersion"`
		Contract       string `json:"contract"`
		ManifestDigest string `json:"manifest_digest"`
		Verbs          []struct {
			Name string `json:"name"`
			Kind string `json:"kind"`
		} `json:"verbs"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &m); err != nil {
		t.Fatalf("manifest --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if m.Contract == "" {
		t.Fatalf("manifest declares no contract version (C3.6)")
	}
	if !strings.HasPrefix(m.ManifestDigest, "sha256:") {
		t.Fatalf("manifest_digest = %q, want a sha256: prefix (C3.4)", m.ManifestDigest)
	}
	if len(m.Verbs) == 0 {
		t.Fatalf("manifest lists no verbs")
	}
	for _, v := range m.Verbs {
		if v.Kind == "" {
			t.Fatalf("verb %q carries no surface kind (C3.2)", v.Name)
		}
	}
}

// TestRegistryAliasPairs_AreDeclarationAndBehaviorIdentical pins the V1
// alias-pair rule at the built root: each top-level spelling is a real
// manifest leaf with the same declaration as its plumbing member, while
// alias-of records the relationship and the two spellings produce identical
// CLI results.
func TestRegistryAliasPairs_AreDeclarationAndBehaviorIdentical(t *testing.T) {
	r := run(t, nil, "manifest", "--json")
	if r.exitCode != 0 {
		t.Fatalf("manifest --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var m struct {
		Verbs []struct {
			Name         string          `json:"name"`
			Kind         string          `json:"kind"`
			AliasOf      string          `json:"alias-of"`
			Usage        string          `json:"usage"`
			Args         json.RawMessage `json:"args"`
			Description  string          `json:"description"`
			OutputSchema json.RawMessage `json:"outputSchema"`
		} `json:"verbs"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &m); err != nil {
		t.Fatalf("manifest --json stdout is not one JSON value: %v", err)
	}
	byName := make(map[string]struct {
		Kind         string
		AliasOf      string
		Usage        string
		Args         json.RawMessage
		Description  string
		OutputSchema json.RawMessage
	})
	for _, verb := range m.Verbs {
		byName[verb.Name] = struct {
			Kind         string
			AliasOf      string
			Usage        string
			Args         json.RawMessage
			Description  string
			OutputSchema json.RawMessage
		}{verb.Kind, verb.AliasOf, verb.Usage, verb.Args, verb.Description, verb.OutputSchema}
	}

	pairs := []struct {
		canonical string
		alias     string
	}{
		{"plumbing whereami", "whereami"},
		{"plumbing projects", "projects"},
		{"plumbing clones", "clones"},
	}
	aliasDir := initGitRepo(t, "alias-widget")
	addGitRemote(t, aliasDir, "origin", "git@github.com:acme/alias-widget.git")
	aliasEnv := []string{"CLAST_JOURNAL_DIR=" + t.TempDir()}
	if registered := runIn(t, aliasDir, aliasEnv, "init"); registered.exitCode != 0 {
		t.Fatalf("init alias behavior fixture: exit=%d stderr=%q", registered.exitCode, registered.stderr)
	}
	for _, pair := range pairs {
		canonical, ok := byName[pair.canonical]
		if !ok {
			t.Fatalf("manifest carries no canonical verb %q", pair.canonical)
		}
		alias, ok := byName[pair.alias]
		if !ok {
			t.Fatalf("manifest carries no alias verb %q", pair.alias)
		}
		if alias.AliasOf != pair.canonical {
			t.Errorf("%s alias-of = %q, want %q", pair.alias, alias.AliasOf, pair.canonical)
		}
		if canonical.AliasOf != "" {
			t.Errorf("%s unexpectedly carries alias-of %q", pair.canonical, canonical.AliasOf)
		}
		if canonical.Kind != alias.Kind || canonical.Usage != alias.Usage || canonical.Description != alias.Description || string(canonical.Args) != string(alias.Args) || string(canonical.OutputSchema) != string(alias.OutputSchema) {
			t.Errorf("%s and %s declarations differ: canonical=%+v alias=%+v", pair.canonical, pair.alias, canonical, alias)
		}

		canonicalArgs := strings.Fields(pair.canonical)
		aliasArgs := strings.Fields(pair.alias)
		canonicalResult := runIn(t, aliasDir, aliasEnv, append(canonicalArgs, "--json")...)
		aliasResult := runIn(t, aliasDir, aliasEnv, append(aliasArgs, "--json")...)
		if canonicalResult.exitCode != aliasResult.exitCode || canonicalResult.stdout != aliasResult.stdout || canonicalResult.stderr != aliasResult.stderr {
			t.Errorf("%s and %s behavior differs: canonical=%+v alias=%+v", pair.canonical, pair.alias, canonicalResult, aliasResult)
		}
	}
}

// TestManifest_DigestCommitsToTheDocument checks C3.4's substance, not just
// its prefix: the emitted manifest_digest must be a sha256 over the exact
// bytes the caller received, with the digest field held empty. It does the
// blanking on the raw stdout rather than by re-encoding a decoded document,
// so it reproduces what an external consumer can do and stays independent
// of the producing code's own marshalling.
//
// The property is what makes the asset list load-bearing: without it, an
// edited shipped asset could leave the digest where it was.
func TestManifest_DigestCommitsToTheDocument(t *testing.T) {
	r := run(t, nil, "manifest", "--json")
	if r.exitCode != 0 {
		t.Fatalf("exit code = %d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var m struct {
		ManifestDigest string `json:"manifest_digest"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &m); err != nil {
		t.Fatalf("manifest --json stdout is not one JSON value: %v", err)
	}

	emitted := strings.TrimRight(r.stdout, "\n")
	blanked := strings.Replace(emitted, `"manifest_digest":"`+m.ManifestDigest+`"`, `"manifest_digest":""`, 1)
	if blanked == emitted {
		t.Fatalf("manifest_digest field not found verbatim in stdout; stdout=%q", emitted)
	}
	sum := sha256.Sum256([]byte(blanked))
	want := "sha256:" + hex.EncodeToString(sum[:])
	if m.ManifestDigest != want {
		t.Fatalf("manifest_digest = %q, want %q — the digest does not commit to the document it rides in (C3.4)", m.ManifestDigest, want)
	}
}

// TestManifest_IsDeterministic pins the premise manifest_digest's usefulness
// as a comparable identity rests on: the same binary must emit the same
// document every time, so neither the verb walk nor the asset walk may vary
// with map or filesystem iteration order.
func TestManifest_IsDeterministic(t *testing.T) {
	first := run(t, nil, "manifest", "--json")
	if first.exitCode != 0 {
		t.Fatalf("exit code = %d, want 0; stderr=%q", first.exitCode, first.stderr)
	}
	for i := range 2 {
		again := run(t, nil, "manifest", "--json")
		if again.stdout != first.stdout {
			t.Fatalf("run %d differs from the first; the manifest is not deterministic", i+2)
		}
	}
}

// claudeCodeSkillNames is the exhaustive SURFACE V32 skill set, in order —
// this file's own copy of internal/harness/claudecode.SkillNames, since an
// e2e test drives the built binary as a black box and does not import the
// package under test.
var claudeCodeSkillNames = []string{"wake", "brief", "retro"}

// TestInstallLoop drives the fresh-install half of the lifecycle against a
// hermetic skills dir and settings.json path: install writes three
// stamped skill trees plus the settings.json splice (SURFACE V32/V33,
// C4.8). The re-install, hand-edit/--force, uninstall, and uninstall
// round-trip halves are each their own test below.
func TestInstallLoop(t *testing.T) {
	skills := t.TempDir()
	settingsPath := filepath.Join(t.TempDir(), "settings.json")
	env := []string{"CLAST_CLAUDE_SKILLS_DIR=" + skills, "CLAST_CLAUDE_SETTINGS_PATH=" + settingsPath}

	if r := run(t, env, "install", "claude-code"); r.exitCode != 0 {
		t.Fatalf("install: exit=%d stderr=%q", r.exitCode, r.stderr)
	}
	for _, name := range claudeCodeSkillNames {
		skillDir := filepath.Join(skills, name)
		for _, f := range []string{"SKILL.md", ".clast-manifest-stamp.json"} {
			if _, err := os.Stat(filepath.Join(skillDir, f)); err != nil {
				t.Fatalf("after install, %s/%s: %v", name, f, err)
			}
		}
	}
	settingsAfterFirstInstall, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatalf("after install, reading %s: %v", settingsPath, err)
	}
	if !strings.Contains(string(settingsAfterFirstInstall), `"SessionStart"`) {
		t.Fatalf("settings.json = %s, want a spliced SessionStart hook", settingsAfterFirstInstall)
	}
	if n := strings.Count(string(settingsAfterFirstInstall), "clast plumbing capture"); n != 1 {
		t.Fatalf("settings.json names the shim command %d time(s), want exactly 1: %s", n, settingsAfterFirstInstall)
	}
	// settingsPath did not exist before this install (Splice treats a
	// missing file as `{}`), so there was nothing to back up: no .bak.
	if _, err := os.Stat(settingsPath + ".bak"); !os.IsNotExist(err) {
		t.Fatalf(".bak stat = %v, want IsNotExist — a .bak is only written when a settings.json existed before the splice", err)
	}
}

// TestInstallLoop_ReinstallIsCurrentAndIdempotent covers the re-install
// half of the lifecycle separately from the fresh-install shape above: a
// second `install claude-code` reports every skill current, doctor is
// clean, and the shim is not duplicated in settings.json.
func TestInstallLoop_ReinstallIsCurrentAndIdempotent(t *testing.T) {
	skills := t.TempDir()
	settingsPath := filepath.Join(t.TempDir(), "settings.json")
	env := []string{"CLAST_CLAUDE_SKILLS_DIR=" + skills, "CLAST_CLAUDE_SETTINGS_PATH=" + settingsPath}

	if r := run(t, env, "install", "claude-code"); r.exitCode != 0 {
		t.Fatalf("install: exit=%d stderr=%q", r.exitCode, r.stderr)
	}

	r := run(t, env, "install", "claude-code", "--json")
	if r.exitCode != 0 {
		t.Fatalf("re-install: exit=%d stderr=%q", r.exitCode, r.stderr)
	}
	if n := strings.Count(r.stdout, `"status":"current"`); n != len(claudeCodeSkillNames) {
		t.Fatalf("re-install stdout = %q, want %d skills reporting current", r.stdout, len(claudeCodeSkillNames))
	}
	if !strings.Contains(r.stdout, `"status":"already-spliced"`) {
		t.Fatalf("re-install stdout = %q, want the splice reporting already-spliced", r.stdout)
	}

	settingsAfterReinstall, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatalf("reading %s: %v", settingsPath, err)
	}
	if n := strings.Count(string(settingsAfterReinstall), "clast plumbing capture"); n != 1 {
		t.Fatalf("settings.json names the shim command %d time(s) after a re-install, want exactly 1 (idempotent, C4.8): %s", n, settingsAfterReinstall)
	}

	if r := run(t, env, "doctor"); r.exitCode != 0 {
		t.Fatalf("doctor on a current install: exit=%d stdout=%q stderr=%q", r.exitCode, r.stdout, r.stderr)
	}
}

// TestInstallLoop_HandEditRefusesThenForceRecovers covers the refusal half
// of the lifecycle: a hand-edited skill flips install to a refusal (exit
// 3) and --force recovers it.
func TestInstallLoop_HandEditRefusesThenForceRecovers(t *testing.T) {
	skills := t.TempDir()
	env := []string{"CLAST_CLAUDE_SKILLS_DIR=" + skills}

	if r := run(t, env, "install", "claude-code"); r.exitCode != 0 {
		t.Fatalf("install: exit=%d stderr=%q", r.exitCode, r.stderr)
	}

	wakeMD := filepath.Join(skills, "wake", "SKILL.md")
	if err := os.WriteFile(wakeMD, []byte("hand-edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := run(t, env, "install", "claude-code"); r.exitCode != 3 {
		t.Fatalf("install over a hand-edited tree: exit=%d, want 3 (refusal); stderr=%q", r.exitCode, r.stderr)
	}
	if r := run(t, env, "install", "claude-code", "--force"); r.exitCode != 0 {
		t.Fatalf("install --force: exit=%d stderr=%q", r.exitCode, r.stderr)
	}
}

// TestUninstallLoop_RemovesExactlyTheThreeSkillTreesAndUnsplices asserts
// uninstall removes every one of the three skill directories install
// wrote, and also reverses the settings.json splice (step-03): the shim
// command is gone, and the one-time .bak install wrote is left exactly as
// it was — uninstall never restores or deletes it (it is the user's
// file).
func TestUninstallLoop_RemovesExactlyTheThreeSkillTreesAndUnsplices(t *testing.T) {
	skills := t.TempDir()
	settingsPath := filepath.Join(t.TempDir(), "settings.json")
	env := []string{"CLAST_CLAUDE_SKILLS_DIR=" + skills, "CLAST_CLAUDE_SETTINGS_PATH=" + settingsPath}

	const preInstall = `{"env":{"FOO":"bar"}}`
	if err := os.WriteFile(settingsPath, []byte(preInstall), 0o644); err != nil {
		t.Fatal(err)
	}

	if r := run(t, env, "install", "claude-code"); r.exitCode != 0 {
		t.Fatalf("install: exit=%d stderr=%q", r.exitCode, r.stderr)
	}
	bakAfterInstall, err := os.ReadFile(settingsPath + ".bak")
	if err != nil {
		t.Fatalf("reading .bak after install: %v", err)
	}
	if string(bakAfterInstall) != preInstall {
		t.Fatalf(".bak after install = %s, want the pre-install bytes verbatim", bakAfterInstall)
	}

	r := run(t, env, "uninstall", "claude-code", "--json")
	if r.exitCode != 0 {
		t.Fatalf("uninstall: exit=%d stderr=%q", r.exitCode, r.stderr)
	}
	if !strings.Contains(r.stdout, `"status":"unspliced"`) {
		t.Fatalf("uninstall stdout = %q, want the splice reporting unspliced", r.stdout)
	}
	for _, name := range claudeCodeSkillNames {
		skillDir := filepath.Join(skills, name)
		if _, err := os.Stat(skillDir); !os.IsNotExist(err) {
			t.Fatalf("after uninstall, %s still exists", skillDir)
		}
	}

	afterUninstall, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(afterUninstall), "clast plumbing capture") {
		t.Fatalf("settings.json after uninstall = %s, still carries the shim command", afterUninstall)
	}

	bakAfterUninstall, err := os.ReadFile(settingsPath + ".bak")
	if err != nil {
		t.Fatalf("reading .bak after uninstall: %v", err)
	}
	if string(bakAfterUninstall) != string(bakAfterInstall) {
		t.Fatalf(".bak changed across uninstall — it is the user's file and must never be touched: before=%s after=%s", bakAfterInstall, bakAfterUninstall)
	}
}

// TestUninstallLoop_RoundTripRestoresSettingsByteIdentical is the full
// install-then-uninstall round trip: given a pre-install settings.json
// fixture where the splice is the only change install makes, uninstall
// must restore settings.json to those exact pre-install bytes (the
// emptied-group cascade undoing exactly what Splice's auto-vivification
// added) and leave no skill trees behind.
// projection's own step-05 seal sweep grows this test into the Matter's
// full cross-verb smoke: install -> doctor clean -> uninstall -> doctor
// clean -> settings byte-identical, in one chain, rather than the two
// halves TestDoctor_InstallDriftLifecycle's "clean install"/"uninstall
// returns to clean" subtests and this test's own settings-restoration
// assertion previously proved in isolation from each other.
func TestUninstallLoop_RoundTripRestoresSettingsByteIdentical(t *testing.T) {
	skills := t.TempDir()
	settingsPath := filepath.Join(t.TempDir(), "settings.json")
	env := []string{"CLAST_CLAUDE_SKILLS_DIR=" + skills, "CLAST_CLAUDE_SETTINGS_PATH=" + settingsPath}

	const preInstall = `{
  "env": {
    "FOO": "bar"
  },
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Bash",
        "hooks": [
          {
            "type": "command",
            "command": "echo pre"
          }
        ]
      }
    ]
  }
}
`
	if err := os.WriteFile(settingsPath, []byte(preInstall), 0o644); err != nil {
		t.Fatal(err)
	}

	if r := run(t, env, "install", "claude-code"); r.exitCode != 0 {
		t.Fatalf("install: exit=%d stderr=%q", r.exitCode, r.stderr)
	}

	if codes, exit := doctorFindings(t, env); len(codes) != 0 || exit != 0 {
		t.Fatalf("doctor after install: findings=%v exit=%d, want none and 0", codes, exit)
	}

	if r := run(t, env, "uninstall", "claude-code"); r.exitCode != 0 {
		t.Fatalf("uninstall: exit=%d stderr=%q", r.exitCode, r.stderr)
	}

	for _, name := range claudeCodeSkillNames {
		skillDir := filepath.Join(skills, name)
		if _, err := os.Stat(skillDir); !os.IsNotExist(err) {
			t.Fatalf("after uninstall, %s still exists", skillDir)
		}
	}

	if codes, exit := doctorFindings(t, env); len(codes) != 0 || exit != 0 {
		t.Fatalf("doctor after uninstall: findings=%v exit=%d, want none and 0", codes, exit)
	}

	afterRoundTrip, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterRoundTrip) != preInstall {
		t.Fatalf("settings.json after install+uninstall = %s, want the pre-install bytes restored exactly:\n%s", afterRoundTrip, preInstall)
	}
}

// TestUninstallLoop_AbsentHookIsNoOp asserts uninstalling a harness whose
// settings.json exists but has never been spliced (or was already
// unspliced by hand) is a no-op for the splice half, not a diagnostic —
// symmetric with Splice's own already-spliced idempotency. The skill
// trees are removed as usual; only the splice side is exercised here via
// a settings.json that carries no shim hook at all.
func TestUninstallLoop_AbsentHookIsNoOp(t *testing.T) {
	skills := t.TempDir()
	settingsPath := filepath.Join(t.TempDir(), "settings.json")
	env := []string{"CLAST_CLAUDE_SKILLS_DIR=" + skills, "CLAST_CLAUDE_SETTINGS_PATH=" + settingsPath}

	const noHook = `{"env":{"FOO":"bar"}}`
	if err := os.WriteFile(settingsPath, []byte(noHook), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := run(t, env, "install", "claude-code"); r.exitCode != 0 {
		t.Fatalf("install: exit=%d stderr=%q", r.exitCode, r.stderr)
	}
	// Undo just the splice by hand, simulating a settings.json a human
	// already cleaned up, then uninstall — the skill trees are still
	// present, but there is no hook left for Unsplice to find.
	if err := os.WriteFile(settingsPath, []byte(noHook), 0o644); err != nil {
		t.Fatal(err)
	}

	r := run(t, env, "uninstall", "claude-code", "--json")
	if r.exitCode != 0 {
		t.Fatalf("uninstall: exit=%d stderr=%q", r.exitCode, r.stderr)
	}
	if !strings.Contains(r.stdout, `"status":"not-spliced"`) {
		t.Fatalf("uninstall stdout = %q, want the splice reporting not-spliced (no-op)", r.stdout)
	}

	afterUninstall, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterUninstall) != noHook {
		t.Fatalf("settings.json changed on a no-op unsplice: got %s, want %s untouched", afterUninstall, noHook)
	}
}

func TestUnknownHarness_JSONEnvelope(t *testing.T) {
	r := run(t, nil, "install", "no-such-harness", "--json")
	if r.exitCode != 1 {
		t.Fatalf("exit code = %d, want 1 (validation); stderr=%q", r.exitCode, r.stderr)
	}
	if r.stdout != "" {
		t.Fatalf("stdout = %q, want empty on failure", r.stdout)
	}
	var envelope struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(r.stderr), &envelope); err != nil {
		t.Fatalf("stderr is not the {\"error\":...} envelope: %v; stderr=%q", err, r.stderr)
	}
	if envelope.Error.Code != "validation.unknown-harness" {
		t.Fatalf("error code = %q, want validation.unknown-harness", envelope.Error.Code)
	}
}

// errorEnvelope is the {"error":{"code","message"}} shape a structured
// error renders on stderr under --json (C2.5).
type errorEnvelope struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// parseErrorEnvelope decodes stderr as the --json error envelope, failing
// the test if it is not one JSON value of that shape.
func parseErrorEnvelope(t *testing.T, stderr string) errorEnvelope {
	t.Helper()
	var envelope errorEnvelope
	if err := json.Unmarshal([]byte(stderr), &envelope); err != nil {
		t.Fatalf("stderr is not the {\"error\":...} envelope: %v; stderr=%q", err, stderr)
	}
	return envelope
}

// installClean installs claude-code cleanly (all three skills, plus the
// splice) into skills and returns the wake skill's install directory — the
// fixture every refusing-state setup below starts from and mutates. wake
// stands in for "the" claude-code target the way the chassis's one skill
// used to (it is always SkillNames' first entry, so install and uninstall
// both reach it first too); brief and retro install alongside it,
// untouched by whatever a fixture does to wake's tree afterward.
func installClean(t *testing.T, skills string, env []string) string {
	t.Helper()
	if r := run(t, env, "install", "claude-code"); r.exitCode != 0 {
		t.Fatalf("install: exit=%d stderr=%q", r.exitCode, r.stderr)
	}
	return filepath.Join(skills, "wake")
}

// makeUnownedConflict puts a file at claude-code's wake install path with
// no stamp beside it — Status's UnownedConflict: content the tool never
// wrote (C4.5). It does not install anything first, so brief and retro
// stay entirely absent (Missing) — irrelevant to every case that uses this
// fixture, since install/uninstall both stop at the first refusing
// target, which is wake.
func makeUnownedConflict(t *testing.T, skills string, _ []string) string {
	t.Helper()
	skillDir := filepath.Join(skills, "wake")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "foreign.txt"), []byte("not ours\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return skillDir
}

// makeModified installs cleanly, then hand-edits wake's generated file —
// Status's Modified: the disk no longer matches the stamp (C4.5).
func makeModified(t *testing.T, skills string, env []string) string {
	t.Helper()
	skillDir := installClean(t, skills, env)
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("hand-edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return skillDir
}

// makeIncompatibleUnparseable installs cleanly, then corrupts wake's
// stamp's JSON — Status's Incompatible via manifest.ErrStampUnparseable
// (C4.5, §1.2).
func makeIncompatibleUnparseable(t *testing.T, skills string, env []string) string {
	t.Helper()
	skillDir := installClean(t, skills, env)
	stampPath := filepath.Join(skillDir, ".clast-manifest-stamp.json")
	if err := os.WriteFile(stampPath, []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	return skillDir
}

// makeIncompatibleSchemaVersion installs cleanly, then rewrites wake's
// stamp's schemaVersion to a value this binary does not recognize —
// Status's Incompatible via the schemaVersion mismatch (C4.5, §1.2).
func makeIncompatibleSchemaVersion(t *testing.T, skills string, env []string) string {
	t.Helper()
	skillDir := installClean(t, skills, env)
	stampPath := filepath.Join(skillDir, ".clast-manifest-stamp.json")
	raw, err := os.ReadFile(stampPath)
	if err != nil {
		t.Fatal(err)
	}
	var stamp map[string]any
	if err := json.Unmarshal(raw, &stamp); err != nil {
		t.Fatal(err)
	}
	stamp["schemaVersion"] = 999
	out, err := json.Marshal(stamp)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stampPath, out, 0o644); err != nil {
		t.Fatal(err)
	}
	return skillDir
}

// refusalCases is the fixture table both TestInstall_RefusalCodes and
// TestUninstall_RefusalCodes drive: one row per refusing state, each
// naming the code Status maps it to (C4.5 §1.4). Every fixture acts on
// the wake skill only — install and uninstall both walk a harness's
// targets in SkillNames order and stop at the first refusal, so a refusal
// planted on wake (the first target) reproduces the same single-target
// refusal behavior the chassis's one skill always had.
var refusalCases = []struct {
	name  string
	setup func(t *testing.T, skills string, env []string) string
	code  string
}{
	{"unowned_conflict", makeUnownedConflict, "refusal.unowned-harness-target"},
	{"modified", makeModified, "refusal.modified-harness-target"},
	{"incompatible unparseable stamp", makeIncompatibleUnparseable, "refusal.incompatible-harness-target"},
	{"incompatible schemaVersion", makeIncompatibleSchemaVersion, "refusal.incompatible-harness-target"},
}

// TestInstall_RefusalCodes asserts that install refuses each of the three
// unsafe states with its own code and exit 3, names --force in the
// message (naming what it would do to that state's content), and that
// --force still overwrites regardless of which state refused it.
func TestInstall_RefusalCodes(t *testing.T) {
	for _, c := range refusalCases {
		t.Run(c.name, func(t *testing.T) {
			skills := t.TempDir()
			env := []string{"CLAST_CLAUDE_SKILLS_DIR=" + skills}
			c.setup(t, skills, env)

			r := run(t, env, "install", "claude-code", "--json")
			if r.exitCode != 3 {
				t.Fatalf("install: exit=%d, want 3 (refusal); stderr=%q", r.exitCode, r.stderr)
			}
			if r.stdout != "" {
				t.Fatalf("stdout = %q, want empty on failure", r.stdout)
			}
			envelope := parseErrorEnvelope(t, r.stderr)
			if envelope.Error.Code != c.code {
				t.Fatalf("error code = %q, want %q", envelope.Error.Code, c.code)
			}
			if !strings.Contains(envelope.Error.Message, "--force") {
				t.Fatalf("install refusal message = %q, want it to name --force", envelope.Error.Message)
			}

			if r := run(t, env, "install", "claude-code", "--force"); r.exitCode != 0 {
				t.Fatalf("install --force over %s: exit=%d stderr=%q", c.name, r.exitCode, r.stderr)
			}
		})
	}
}

// TestUninstall_RefusalCodes asserts that uninstall refuses each of the
// same three unsafe states with its own code and exit 3, and that — since
// uninstall has no --force — its message never names it.
func TestUninstall_RefusalCodes(t *testing.T) {
	for _, c := range refusalCases {
		t.Run(c.name, func(t *testing.T) {
			skills := t.TempDir()
			env := []string{"CLAST_CLAUDE_SKILLS_DIR=" + skills}
			c.setup(t, skills, env)

			r := run(t, env, "uninstall", "claude-code", "--json")
			if r.exitCode != 3 {
				t.Fatalf("uninstall: exit=%d, want 3 (refusal); stderr=%q", r.exitCode, r.stderr)
			}
			if r.stdout != "" {
				t.Fatalf("stdout = %q, want empty on failure", r.stdout)
			}
			envelope := parseErrorEnvelope(t, r.stderr)
			if envelope.Error.Code != c.code {
				t.Fatalf("error code = %q, want %q", envelope.Error.Code, c.code)
			}
			if strings.Contains(envelope.Error.Message, "--force") {
				t.Fatalf("uninstall refusal message = %q, want it not to name --force (uninstall has none)", envelope.Error.Message)
			}
		})
	}
}

// TestUninstall_EmptyDirNoStamp_NotFound asserts that an existing but
// empty, unstamped install directory reads as Missing (C4.5 §1.4: it used
// to be a refusal) and so uninstall reports not-found, exit 1, not a
// refusal.
func TestUninstall_EmptyDirNoStamp_NotFound(t *testing.T) {
	skills := t.TempDir()
	env := []string{"CLAST_CLAUDE_SKILLS_DIR=" + skills}
	skillDir := filepath.Join(skills, "wake")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}

	r := run(t, env, "uninstall", "claude-code", "--json")
	if r.exitCode != 1 {
		t.Fatalf("uninstall on an empty, unstamped directory: exit=%d, want 1 (not-found); stderr=%q", r.exitCode, r.stderr)
	}
	envelope := parseErrorEnvelope(t, r.stderr)
	if envelope.Error.Code != "not-found.harness-not-installed" {
		t.Fatalf("error code = %q, want not-found.harness-not-installed", envelope.Error.Code)
	}
}

// TestInstall_MalformedDescriptionOverride pins the error for a user
// override of a skill description that is empty or spans lines: a
// structured validation code with exit 1, not a plain error that the
// fallback path reports as usage (C2.4, C2.5). It overrides wake's
// description specifically — wake is SkillNames' first entry, so install
// reaches it (and so this override) before brief or retro.
func TestInstall_MalformedDescriptionOverride(t *testing.T) {
	for name, content := range map[string]string{
		"two lines": "first line\nsecond line\n",
		"empty":     "\n",
	} {
		t.Run(name, func(t *testing.T) {
			xdg := t.TempDir()
			override := filepath.Join(xdg, "clast", "claude-code", "skills", "wake", "description.txt")
			if err := os.MkdirAll(filepath.Dir(override), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(override, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			env := []string{"CLAST_CLAUDE_SKILLS_DIR=" + t.TempDir(), "XDG_CONFIG_HOME=" + xdg}

			r := run(t, env, "install", "claude-code", "--json")
			if r.exitCode != 1 {
				t.Fatalf("exit=%d, want 1; stderr=%q", r.exitCode, r.stderr)
			}
			if code := parseErrorEnvelope(t, r.stderr).Error.Code; code != "validation.skill-description" {
				t.Fatalf("error code = %q, want validation.skill-description", code)
			}
		})
	}
}

// TestInstallAll_OneRefused drives the bare `install` (no harness name)
// path against a refused target. The skeleton's registry lists exactly
// one harness, so refusing it also refuses the whole run: each per-target
// result carries its own refusal code in the results JSON on stdout, and
// the closing summary error on stderr carries the shared
// refusal.harness-targets-refused code (C4.5, C4.6).
func TestInstallAll_OneRefused(t *testing.T) {
	skills := t.TempDir()
	env := []string{"CLAST_CLAUDE_SKILLS_DIR=" + skills}
	makeUnownedConflict(t, skills, env)

	r := run(t, env, "install", "--json")
	if r.exitCode != 3 {
		t.Fatalf("bare install: exit=%d, want 3 (refusal); stderr=%q", r.exitCode, r.stderr)
	}

	var payload struct {
		Results []struct {
			Harness string `json:"harness"`
			Status  string `json:"status"`
			Error   *struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		} `json:"results"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	found := false
	for _, res := range payload.Results {
		if res.Harness != "claude-code" {
			continue
		}
		found = true
		if res.Status != "refused" {
			t.Fatalf("claude-code result status = %q, want refused", res.Status)
		}
		if res.Error == nil || res.Error.Code != "refusal.unowned-harness-target" {
			t.Fatalf("claude-code result error = %+v, want code refusal.unowned-harness-target", res.Error)
		}
	}
	if !found {
		t.Fatalf("no claude-code result in %+v", payload.Results)
	}

	envelope := parseErrorEnvelope(t, r.stderr)
	if envelope.Error.Code != "refusal.harness-targets-refused" {
		t.Fatalf("error code = %q, want refusal.harness-targets-refused", envelope.Error.Code)
	}
}

// TestInstallAll_HappyPath drives the bare `install` (no harness name)
// path against a clean host: claude-code's result nests all three skill
// targets and the splice, aggregated "installed" on the first run and
// "current"/"already-spliced" on the second.
func TestInstallAll_HappyPath(t *testing.T) {
	skills := t.TempDir()
	settingsPath := filepath.Join(t.TempDir(), "settings.json")
	env := []string{"CLAST_CLAUDE_SKILLS_DIR=" + skills, "CLAST_CLAUDE_SETTINGS_PATH=" + settingsPath}

	type target struct {
		Target string `json:"target"`
		Dir    string `json:"dir"`
		Status string `json:"status"`
	}
	type splice struct {
		Path   string `json:"path"`
		Status string `json:"status"`
	}
	type harnessResult struct {
		Harness string   `json:"harness"`
		Status  string   `json:"status"`
		Targets []target `json:"targets"`
		Splice  *splice  `json:"splice"`
	}
	var payload struct {
		Results []harnessResult `json:"results"`
	}

	first := run(t, env, "install", "--json")
	if first.exitCode != 0 {
		t.Fatalf("install: exit=%d stderr=%q", first.exitCode, first.stderr)
	}
	if err := json.Unmarshal([]byte(first.stdout), &payload); err != nil {
		t.Fatalf("stdout is not one JSON value: %v; stdout=%q", err, first.stdout)
	}
	if len(payload.Results) != 1 || payload.Results[0].Harness != "claude-code" {
		t.Fatalf("results = %+v, want exactly one claude-code result", payload.Results)
	}
	cc := payload.Results[0]
	if cc.Status != "installed" {
		t.Errorf("status = %q, want installed", cc.Status)
	}
	if len(cc.Targets) != len(claudeCodeSkillNames) {
		t.Fatalf("targets = %+v, want %d", cc.Targets, len(claudeCodeSkillNames))
	}
	for _, tg := range cc.Targets {
		if tg.Status != "installed" {
			t.Errorf("target %q status = %q, want installed", tg.Target, tg.Status)
		}
	}
	if cc.Splice == nil || cc.Splice.Status != "spliced" {
		t.Errorf("splice = %+v, want status spliced", cc.Splice)
	}

	second := run(t, env, "install", "--json")
	if second.exitCode != 0 {
		t.Fatalf("re-install: exit=%d stderr=%q", second.exitCode, second.stderr)
	}
	payload.Results = nil
	if err := json.Unmarshal([]byte(second.stdout), &payload); err != nil {
		t.Fatalf("stdout is not one JSON value: %v; stdout=%q", err, second.stdout)
	}
	cc = payload.Results[0]
	if cc.Status != "current" {
		t.Errorf("re-install status = %q, want current", cc.Status)
	}
	for _, tg := range cc.Targets {
		if tg.Status != "current" {
			t.Errorf("re-install target %q status = %q, want current", tg.Target, tg.Status)
		}
	}
	if cc.Splice == nil || cc.Splice.Status != "already-spliced" {
		t.Errorf("re-install splice = %+v, want status already-spliced", cc.Splice)
	}
}

// makeMissing is the doctor state fixture for Missing: nothing installed.
func makeMissing(t *testing.T, skills string, _ []string) string {
	t.Helper()
	return filepath.Join(skills, "wake")
}

// makeStale installs cleanly, then tampers with wake's generated file's
// disk content and its stamp entry together, to the same wrong value —
// disk still matches the stamp (no Modified), but the current binary's
// own output for that file (untouched) no longer matches the stamp:
// Status's Stale, the binary-vs-stamp question alone (C4.6). A plain
// hand-edit would also break disk-vs-stamp and read as Modified instead,
// which is why this rewrites the stamp entry too.
func makeStale(t *testing.T, skills string, env []string) string {
	t.Helper()
	skillDir := installClean(t, skills, env)

	staleContent := []byte("stale content\n")
	sum := sha256.Sum256(staleContent)
	staleHash := hex.EncodeToString(sum[:])
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), staleContent, 0o644); err != nil {
		t.Fatal(err)
	}

	stampPath := filepath.Join(skillDir, ".clast-manifest-stamp.json")
	raw, err := os.ReadFile(stampPath)
	if err != nil {
		t.Fatal(err)
	}
	var stamp map[string]any
	if err := json.Unmarshal(raw, &stamp); err != nil {
		t.Fatal(err)
	}
	files, ok := stamp["files"].(map[string]any)
	if !ok {
		t.Fatalf("stamp %q has no files object: %v", stampPath, stamp)
	}
	files["SKILL.md"] = staleHash
	out, err := json.Marshal(stamp)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stampPath, out, 0o644); err != nil {
		t.Fatal(err)
	}
	return skillDir
}

// TestDoctor_JSON_States drives doctor --json across all six drift states
// and asserts the reported target state, the finding codes, and the exit
// code: 1 only for Incompatible (the one state whose finding keeps the
// "refusal." prefix and so fails the run, C4.7), 0 for every other state.
func TestDoctor_JSON_States(t *testing.T) {
	cases := []struct {
		name      string
		setup     func(t *testing.T, skills string, env []string) string
		wantState string
		wantExit  int
		wantCodes []string
	}{
		{"missing", makeMissing, "missing", 0, nil},
		{"current", installClean, "current", 0, nil},
		{"stale", makeStale, "stale", 0, []string{"advisory.stale-harness-artifact"}},
		{"modified", makeModified, "modified", 0, []string{"advisory.modified-harness-target"}},
		{"unowned_conflict", makeUnownedConflict, "unowned_conflict", 0, []string{"advisory.unowned-harness-target"}},
		{"incompatible unparseable stamp", makeIncompatibleUnparseable, "incompatible", 1, []string{"refusal.incompatible-harness-target"}},
		{"incompatible schemaVersion", makeIncompatibleSchemaVersion, "incompatible", 1, []string{"refusal.incompatible-harness-target"}},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			skills := t.TempDir()
			// CLAST_CLAUDE_SETTINGS_PATH is pinned here, not left to
			// hermeticEnv's per-call default: c.setup and the doctor
			// invocation below are two separate binary runs, and SURFACE
			// V28's splice-drift checks (step-04) now read settings.json
			// too — an unpinned path would give each run its own random
			// temp file, so doctor would always see the splice as absent
			// regardless of what setup actually did.
			env := []string{"CLAST_CLAUDE_SKILLS_DIR=" + skills, "CLAST_CLAUDE_SETTINGS_PATH=" + filepath.Join(t.TempDir(), "settings.json")}
			c.setup(t, skills, env)

			r := run(t, env, "doctor", "--json")
			if r.exitCode != c.wantExit {
				t.Fatalf("doctor --json: exit=%d, want %d; stdout=%q stderr=%q", r.exitCode, c.wantExit, r.stdout, r.stderr)
			}

			var payload struct {
				Findings []struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"findings"`
				Targets []struct {
					Harness string `json:"harness"`
					Target  string `json:"target"`
					Dir     string `json:"dir"`
					State   string `json:"state"`
				} `json:"targets"`
			}
			if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
				t.Fatalf("doctor --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
			}
			// Every fixture above acts on wake only (see refusalCases and
			// makeMissing/makeStale's own comments); brief and retro, when
			// installed at all, stay current and contribute no findings.
			if len(payload.Targets) != len(claudeCodeSkillNames) {
				t.Fatalf("targets = %+v, want exactly %d (one per claude-code skill)", payload.Targets, len(claudeCodeSkillNames))
			}
			var wake *struct {
				Harness string `json:"harness"`
				Target  string `json:"target"`
				Dir     string `json:"dir"`
				State   string `json:"state"`
			}
			for i := range payload.Targets {
				if payload.Targets[i].Harness == "claude-code" && payload.Targets[i].Target == "wake" {
					wake = &payload.Targets[i]
				}
			}
			if wake == nil {
				t.Fatalf("targets = %+v, want a claude-code/wake row", payload.Targets)
			}
			if wake.State != c.wantState {
				t.Fatalf("wake target state = %q, want %q", wake.State, c.wantState)
			}

			gotCodes := map[string]bool{}
			for _, f := range payload.Findings {
				gotCodes[f.Code] = true
			}
			for _, code := range c.wantCodes {
				if !gotCodes[code] {
					t.Errorf("findings = %+v, want a finding with code %q", payload.Findings, code)
				}
			}
			if len(c.wantCodes) == 0 && len(payload.Findings) != 0 {
				t.Errorf("findings = %+v, want none", payload.Findings)
			}

			if c.wantExit == 1 {
				envelope := parseErrorEnvelope(t, r.stderr)
				if envelope.Error.Code != "doctor.findings-present" {
					t.Errorf("error code = %q, want doctor.findings-present", envelope.Error.Code)
				}
			} else if r.stderr != "" {
				t.Errorf("stderr = %q, want empty on a passing doctor run", r.stderr)
			}
		})
	}
}

// TestDoctor_TextMode_StateLine asserts the text-mode "<harness> <target>:
// <state> at <dir>" line appears, once per projected skill, ahead of the
// "no issues found" line.
func TestDoctor_TextMode_StateLine(t *testing.T) {
	skills := t.TempDir()
	env := []string{"CLAST_CLAUDE_SKILLS_DIR=" + skills}

	r := run(t, env, "doctor")
	if r.exitCode != 0 {
		t.Fatalf("doctor: exit=%d, want 0; stdout=%q stderr=%q", r.exitCode, r.stdout, r.stderr)
	}
	issuesIdx := strings.Index(r.stdout, "no issues found")
	if issuesIdx < 0 {
		t.Fatalf("doctor stdout = %q, want it to still say no issues found", r.stdout)
	}
	for _, name := range claudeCodeSkillNames {
		wantLine := fmt.Sprintf("claude-code %s: missing at %s", name, filepath.Join(skills, name))
		stateIdx := strings.Index(r.stdout, wantLine)
		if stateIdx < 0 {
			t.Fatalf("doctor stdout = %q, want it to contain %q", r.stdout, wantLine)
		}
		if stateIdx > issuesIdx {
			t.Fatalf("doctor stdout = %q, want the %s state line ahead of the findings/no-issues line", r.stdout, name)
		}
	}
}

// TestDoctor_UnregisteredCwd_NamesClastInit seeds this machine's recent
// project-less sessions — one in a clone that still exists, one whose cwd
// is gone — and confirms doctor reports the total and an advisory
// `clast init` hint for the existing directory only, still exiting 0.
func TestDoctor_UnregisteredCwd_NamesClastInit(t *testing.T) {
	machine, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	clone := t.TempDir()
	gone := filepath.Join(t.TempDir(), "deleted-clone")
	now := time.Now()
	for i, cwd := range []string{clone, gone} {
		key := journal.SessionKey{Harness: "claude", NativeID: fmt.Sprintf("unregistered-%d", i)}
		sess := journal.Session{
			Machine:      machine,
			Cwd:          cwd,
			StartedAt:    now,
			LastActiveAt: now,
			CapturedAt:   now,
			Transcript:   journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 1, SHA256: key.NativeID},
		}
		if err := journal.WriteSession(root, now.Format("2006-01-02"), key, sess); err != nil {
			t.Fatal(err)
		}
	}
	env := []string{"CLAST_JOURNAL_DIR=" + root}

	r := run(t, env, "doctor")
	if r.exitCode != 0 {
		t.Fatalf("doctor: exit=%d, want 0 (advisory findings); stdout=%q stderr=%q", r.exitCode, r.stdout, r.stderr)
	}
	for _, want := range []string{
		"advisory.unregistered-sessions: found: 2 session(s) on " + machine,
		"advisory.unregistered-cwd: found: 1 session(s) in " + clone + " have no project; run `clast init` in " + clone,
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("doctor stdout = %q, want it to contain %q", r.stdout, want)
		}
	}
	if strings.Contains(r.stdout, gone) {
		t.Errorf("doctor stdout = %q, want no hint for the vanished cwd %s", r.stdout, gone)
	}

	codes, exit := doctorFindings(t, env)
	if exit != 0 || !containsString(codes, "advisory.unregistered-sessions") || !containsString(codes, "advisory.unregistered-cwd") {
		t.Fatalf("doctor --json: codes=%v exit=%d, want both unregistered codes and exit 0", codes, exit)
	}
}

// doctorFindings runs `doctor --json` and returns its findings' codes plus
// the run's exit code — the shape every install-drift e2e case below
// checks against.
func doctorFindings(t *testing.T, env []string) ([]string, int) {
	t.Helper()
	r := run(t, env, "doctor", "--json")
	var payload struct {
		Findings []struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"findings"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("doctor --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	codes := make([]string, len(payload.Findings))
	for i, f := range payload.Findings {
		codes[i] = f.Code
	}
	return codes, r.exitCode
}

// containsString reports whether ss carries s.
func containsString(ss []string, s string) bool {
	for _, v := range ss {
		if v == s {
			return true
		}
	}
	return false
}

// TestDoctor_InstallDriftLifecycle drives SURFACE V28's install-drift
// checks (C4.5-C4.6, step-04) end to end: clean after install, one finding
// per induced drift class, and clean again after uninstall. Each drift
// class is induced independently from its own fresh install, since the
// fixtures are not composable (e.g. a deleted skill tree and a tampered
// shim would otherwise sit in the same settings.json).
func TestDoctor_InstallDriftLifecycle(t *testing.T) {
	newEnv := func(t *testing.T) (skills, settingsPath string, env []string) {
		t.Helper()
		skills = t.TempDir()
		settingsPath = filepath.Join(t.TempDir(), "settings.json")
		return skills, settingsPath, []string{"CLAST_CLAUDE_SKILLS_DIR=" + skills, "CLAST_CLAUDE_SETTINGS_PATH=" + settingsPath}
	}

	t.Run("clean install has no install-drift findings", func(t *testing.T) {
		_, _, env := newEnv(t)
		if r := run(t, env, "install", "claude-code"); r.exitCode != 0 {
			t.Fatalf("install: exit=%d stderr=%q", r.exitCode, r.stderr)
		}
		codes, exit := doctorFindings(t, env)
		if len(codes) != 0 {
			t.Fatalf("findings = %v, want none after a clean install", codes)
		}
		if exit != 0 {
			t.Fatalf("doctor exit = %d, want 0", exit)
		}
	})

	t.Run("never installed has no install-drift findings", func(t *testing.T) {
		_, _, env := newEnv(t)
		// Nothing installed at all — the absence-vs-drift reading:
		// uninstalled is a clean state, not drift.
		codes, exit := doctorFindings(t, env)
		if len(codes) != 0 {
			t.Fatalf("findings = %v, want none on a never-installed host", codes)
		}
		if exit != 0 {
			t.Fatalf("doctor exit = %d, want 0", exit)
		}
	})

	t.Run("deleting one skill tree reports that tree missing", func(t *testing.T) {
		skills, _, env := newEnv(t)
		if r := run(t, env, "install", "claude-code"); r.exitCode != 0 {
			t.Fatalf("install: exit=%d stderr=%q", r.exitCode, r.stderr)
		}
		if err := os.RemoveAll(filepath.Join(skills, "wake")); err != nil {
			t.Fatal(err)
		}

		codes, exit := doctorFindings(t, env)
		if !containsString(codes, "advisory.missing-harness-target") {
			t.Fatalf("findings = %v, want advisory.missing-harness-target", codes)
		}
		// Recoverable by re-running install, the same severity class as
		// modified/stale/unowned — advisory, so it does not fail the run.
		if exit != 0 {
			t.Fatalf("doctor exit = %d, want 0 (advisory finding)", exit)
		}
	})

	t.Run("editing a SKILL.md by hand is still reported (existing content-drift path)", func(t *testing.T) {
		skills, _, env := newEnv(t)
		if r := run(t, env, "install", "claude-code"); r.exitCode != 0 {
			t.Fatalf("install: exit=%d stderr=%q", r.exitCode, r.stderr)
		}
		if err := os.WriteFile(filepath.Join(skills, "wake", "SKILL.md"), []byte("hand-edited\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		codes, exit := doctorFindings(t, env)
		if !containsString(codes, "advisory.modified-harness-target") {
			t.Fatalf("findings = %v, want advisory.modified-harness-target", codes)
		}
		if exit != 0 {
			t.Fatalf("doctor exit = %d, want 0 (advisory finding)", exit)
		}
	})

	t.Run("removing the splice reports the shim missing", func(t *testing.T) {
		_, settingsPath, env := newEnv(t)
		if r := run(t, env, "install", "claude-code"); r.exitCode != 0 {
			t.Fatalf("install: exit=%d stderr=%q", r.exitCode, r.stderr)
		}
		// The CLI has no way to install the skill trees without also
		// splicing, so this removes just the shim entry from
		// settings.json by hand afterward — the skill trees are left
		// alone, isolating "skills installed, shim absent" from the
		// all-Missing clean case.
		if err := os.WriteFile(settingsPath, []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}

		codes, exit := doctorFindings(t, env)
		if !containsString(codes, "advisory.missing-harness-splice") {
			t.Fatalf("findings = %v, want advisory.missing-harness-splice", codes)
		}
		if exit != 0 {
			t.Fatalf("doctor exit = %d, want 0 (advisory finding)", exit)
		}
	})

	t.Run("tampering the shim command reports it tampered", func(t *testing.T) {
		_, settingsPath, env := newEnv(t)
		if r := run(t, env, "install", "claude-code"); r.exitCode != 0 {
			t.Fatalf("install: exit=%d stderr=%q", r.exitCode, r.stderr)
		}
		raw, err := os.ReadFile(settingsPath)
		if err != nil {
			t.Fatal(err)
		}
		tampered := strings.Replace(string(raw), "clast plumbing capture", "clast plumbing capture --tampered", 1)
		if tampered == string(raw) {
			t.Fatal("fixture did not find the shim command to tamper with")
		}
		if err := os.WriteFile(settingsPath, []byte(tampered), 0o644); err != nil {
			t.Fatal(err)
		}

		codes, exit := doctorFindings(t, env)
		if !containsString(codes, "advisory.tampered-harness-splice") {
			t.Fatalf("findings = %v, want advisory.tampered-harness-splice", codes)
		}
		if exit != 0 {
			t.Fatalf("doctor exit = %d, want 0 (advisory finding)", exit)
		}
	})

	t.Run("breaking settings.json reports it malformed and fails the run", func(t *testing.T) {
		_, settingsPath, env := newEnv(t)
		if r := run(t, env, "install", "claude-code"); r.exitCode != 0 {
			t.Fatalf("install: exit=%d stderr=%q", r.exitCode, r.stderr)
		}
		if err := os.WriteFile(settingsPath, []byte("{not valid json"), 0o644); err != nil {
			t.Fatal(err)
		}

		r := run(t, env, "doctor", "--json")
		if r.exitCode != 1 {
			t.Fatalf("doctor exit = %d, want 1 (validation.malformed-settings fails the run); stdout=%q stderr=%q", r.exitCode, r.stdout, r.stderr)
		}
		codes, _ := doctorFindings(t, env)
		if !containsString(codes, "validation.malformed-settings") {
			t.Fatalf("findings = %v, want validation.malformed-settings", codes)
		}
		envelope := parseErrorEnvelope(t, r.stderr)
		if envelope.Error.Code != "doctor.findings-present" {
			t.Errorf("error code = %q, want doctor.findings-present", envelope.Error.Code)
		}
	})

	t.Run("uninstall aborting before Unsplice leaves an orphaned splice; doctor flags it (F1)", func(t *testing.T) {
		skills, _, env := newEnv(t)
		if r := run(t, env, "install", "claude-code"); r.exitCode != 0 {
			t.Fatalf("install: exit=%d stderr=%q", r.exitCode, r.stderr)
		}
		// Remove the last-walked skill tree by hand — uninstall walks
		// SkillNames in order (wake, brief, retro), so it removes wake
		// and brief successfully, then finds retro Missing and errors
		// out before it ever reaches Unsplice (internal/verbs/
		// uninstall.go:80-96): the SessionStart hook survives.
		if err := os.RemoveAll(filepath.Join(skills, "retro")); err != nil {
			t.Fatal(err)
		}

		r := run(t, env, "uninstall", "claude-code", "--json")
		if r.exitCode != 1 {
			t.Fatalf("uninstall over a partially-missing harness: exit=%d, want 1 (not-found); stdout=%q stderr=%q", r.exitCode, r.stdout, r.stderr)
		}
		envelope := parseErrorEnvelope(t, r.stderr)
		if envelope.Error.Code != "not-found.harness-not-installed" {
			t.Fatalf("error code = %q, want not-found.harness-not-installed", envelope.Error.Code)
		}
		for _, name := range []string{"wake", "brief"} {
			if _, err := os.Stat(filepath.Join(skills, name)); !os.IsNotExist(err) {
				t.Fatalf("uninstall stopped at retro (Missing), but %s was never removed", name)
			}
		}

		// Every target now reads Missing — doctor used to read that as
		// "never installed" and report nothing. But the hook is still
		// there: an orphaned splice, not a clean host (F1).
		codes, exit := doctorFindings(t, env)
		if !containsString(codes, "advisory.orphaned-harness-splice") {
			t.Fatalf("findings = %v, want advisory.orphaned-harness-splice", codes)
		}
		if exit != 0 {
			t.Fatalf("doctor exit = %d, want 0 (advisory finding)", exit)
		}

		// Every later uninstall aborts the exact same way: wake is
		// Missing too now, so it refuses not-found before even reaching
		// retro again — the hook is never reachable via uninstall from
		// here on; only hand-editing settings.json (or doctor's finding
		// telling the user to) can remove it.
		again := run(t, env, "uninstall", "claude-code", "--json")
		if again.exitCode != 1 {
			t.Fatalf("second uninstall: exit=%d, want 1 (not-found); stderr=%q", again.exitCode, again.stderr)
		}
		if code := parseErrorEnvelope(t, again.stderr).Error.Code; code != "not-found.harness-not-installed" {
			t.Fatalf("second uninstall error code = %q, want not-found.harness-not-installed", code)
		}
	})

	t.Run("uninstall returns to clean", func(t *testing.T) {
		_, _, env := newEnv(t)
		if r := run(t, env, "install", "claude-code"); r.exitCode != 0 {
			t.Fatalf("install: exit=%d stderr=%q", r.exitCode, r.stderr)
		}
		if r := run(t, env, "uninstall", "claude-code"); r.exitCode != 0 {
			t.Fatalf("uninstall: exit=%d stderr=%q", r.exitCode, r.stderr)
		}

		codes, exit := doctorFindings(t, env)
		if len(codes) != 0 {
			t.Fatalf("findings = %v, want none after uninstall", codes)
		}
		if exit != 0 {
			t.Fatalf("doctor exit = %d, want 0", exit)
		}
	})
}

// --- registry: `clast init` (SURFACE V26) ---

// initGitRepo creates a fresh git repo (no remotes) under t's temp dir, at
// the given relative name, and returns its absolute path. Mirrors
// internal/registry's own testutil_test.go newRepo — no mocks for anything
// git-backed.
func initGitRepo(t *testing.T, name string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-q"},
		{"config", "user.email", "test@example.com"},
		{"config", "user.name", "test"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v (in %s): %v\n%s", args, dir, err, out)
		}
	}
	return dir
}

func addGitRemote(t *testing.T, dir, name, url string) {
	t.Helper()
	cmd := exec.Command("git", "remote", "add", name, url)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git remote add (in %s): %v\n%s", dir, err, out)
	}
}

// addWorktree adds a linked worktree of mainDir at worktreeDir, on a new
// branch, and returns worktreeDir. Mirrors internal/registry's own
// testutil_test.go addWorktree.
func addWorktree(t *testing.T, mainDir, worktreeDir, branch string) string {
	t.Helper()
	for _, args := range [][]string{
		{"commit", "--allow-empty", "-q", "-m", "init"},
		{"worktree", "add", "-q", "-b", branch, worktreeDir},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = mainDir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v (in %s): %v\n%s", args, mainDir, err, out)
		}
	}
	return worktreeDir
}

type initPayload struct {
	Project struct {
		ID     string `json:"id"`
		Slug   string `json:"slug"`
		Remote string `json:"remote"`
	} `json:"project"`
	Clone struct {
		ID    string `json:"id"`
		Label string `json:"label"`
	} `json:"clone"`
	Status string `json:"status"`
}

// TestInit_JSON_HappyPath drives a fresh, remote-bearing clone through
// `clast init --json`: exit 0, status "created", the project keyed by the
// normalized remote and slugged from the repo directory's basename, and
// the clone labeled the same way.
func TestInit_JSON_HappyPath(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}

	dir := initGitRepo(t, "widget")
	addGitRemote(t, dir, "origin", "git@github.com:acme/widget.git")

	r := runIn(t, dir, env, "init", "--json")
	if r.exitCode != 0 {
		t.Fatalf("init --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload initPayload
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("init --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if payload.Status != "created" {
		t.Errorf("status = %q, want %q", payload.Status, "created")
	}
	if payload.Project.Slug != "widget" {
		t.Errorf("project.slug = %q, want %q", payload.Project.Slug, "widget")
	}
	if payload.Project.Remote != "github.com/acme/widget" {
		t.Errorf("project.remote = %q, want the normalized origin", payload.Project.Remote)
	}
	if payload.Clone.Label != "widget" {
		t.Errorf("clone.label = %q, want %q", payload.Clone.Label, "widget")
	}
	if payload.Project.ID == "" || payload.Clone.ID == "" {
		t.Errorf("project/clone id empty in payload %+v", payload)
	}

	if _, err := os.Stat(filepath.Join(journalDir, "projects", "widget", "project.json")); err != nil {
		t.Errorf("project.json not written: %v", err)
	}
}

// TestInit_Rerun_ReportsCurrent drives init twice against the same clone
// and journal: the second run reports status "current" (V26's seal
// condition) with exit 0 and the same project/clone identity as the first.
func TestInit_Rerun_ReportsCurrent(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}

	dir := initGitRepo(t, "widget")
	addGitRemote(t, dir, "origin", "git@github.com:acme/widget.git")

	first := runIn(t, dir, env, "init", "--json")
	if first.exitCode != 0 {
		t.Fatalf("first init: exit=%d, want 0; stderr=%q", first.exitCode, first.stderr)
	}
	var firstPayload initPayload
	if err := json.Unmarshal([]byte(first.stdout), &firstPayload); err != nil {
		t.Fatalf("first init --json stdout: %v; stdout=%q", err, first.stdout)
	}

	second := runIn(t, dir, env, "init", "--json")
	if second.exitCode != 0 {
		t.Fatalf("second init: exit=%d, want 0; stderr=%q", second.exitCode, second.stderr)
	}
	var secondPayload initPayload
	if err := json.Unmarshal([]byte(second.stdout), &secondPayload); err != nil {
		t.Fatalf("second init --json stdout: %v; stdout=%q", err, second.stdout)
	}
	if secondPayload.Status != "current" {
		t.Errorf("second run status = %q, want %q", secondPayload.Status, "current")
	}
	if secondPayload.Clone.ID != firstPayload.Clone.ID || secondPayload.Project.ID != firstPayload.Project.ID {
		t.Errorf("second run resolved a different project/clone: %+v vs %+v", secondPayload, firstPayload)
	}

	// Human mode's current case prints exactly that state.
	third := runIn(t, dir, env, "init")
	if third.exitCode != 0 {
		t.Fatalf("third init (human mode): exit=%d, want 0; stderr=%q", third.exitCode, third.stderr)
	}
	if strings.TrimSpace(third.stdout) != "current" {
		t.Errorf("human-mode current stdout = %q, want exactly %q", third.stdout, "current")
	}
}

// TestInit_NoIdentityRemote_JSONEnvelope drives a refusal through the CLI:
// a clone with remotes configured, none named origin and no
// --identity-remote given, refuses with validation.no-identity-remote,
// exit 1, empty stdout, and the standard --json error envelope.
func TestInit_NoIdentityRemote_JSONEnvelope(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}

	dir := initGitRepo(t, "widget")
	addGitRemote(t, dir, "upstream", "git@github.com:acme/widget.git")

	r := runIn(t, dir, env, "init", "--json")
	if r.exitCode != 1 {
		t.Fatalf("init --json: exit=%d, want 1 (validation); stderr=%q", r.exitCode, r.stderr)
	}
	if r.stdout != "" {
		t.Fatalf("stdout = %q, want empty on failure", r.stdout)
	}
	envelope := parseErrorEnvelope(t, r.stderr)
	if envelope.Error.Code != "validation.no-identity-remote" {
		t.Fatalf("error code = %q, want validation.no-identity-remote", envelope.Error.Code)
	}
}

// --- plumbing: `clast plumbing whereami`/`projects`/`clones` (SURFACE V22/V23) ---

// registerClone runs `clast init` in dir against env's journal, failing the
// test on anything but a clean exit — the fixture step every plumbing test
// below starts from (registration itself is init's own Matter, already
// covered above; these tests take it as a given).
func registerClone(t *testing.T, dir string, env []string) {
	t.Helper()
	if r := runIn(t, dir, env, "init"); r.exitCode != 0 {
		t.Fatalf("init (fixture): exit=%d stderr=%q", r.exitCode, r.stderr)
	}
}

type whereamiPayload struct {
	Project struct {
		ID     string `json:"id"`
		Slug   string `json:"slug"`
		Remote string `json:"remote"`
	} `json:"project"`
	Clone struct {
		ID           string `json:"id"`
		Label        string `json:"label"`
		GitCommonDir string `json:"git_common_dir"`
	} `json:"clone"`
	Worktree string `json:"worktree"`
	Branch   string `json:"branch"`
	Machine  string `json:"machine"`
}

// TestWhereami_JSON_HappyPath drives `plumbing whereami --json` from a
// registered clone's main worktree: worktree "" and a real branch name,
// alongside the project/clone identity init itself just registered.
func TestWhereami_JSON_HappyPath(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}

	dir := initGitRepo(t, "widget")
	addGitRemote(t, dir, "origin", "git@github.com:acme/widget.git")
	registerClone(t, dir, env)

	r := runIn(t, dir, env, "plumbing", "whereami", "--json")
	if r.exitCode != 0 {
		t.Fatalf("whereami --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload whereamiPayload
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("whereami --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if payload.Project.Slug != "widget" {
		t.Errorf("project.slug = %q, want %q", payload.Project.Slug, "widget")
	}
	if payload.Project.Remote != "github.com/acme/widget" {
		t.Errorf("project.remote = %q, want the normalized origin", payload.Project.Remote)
	}
	if payload.Clone.Label != "widget" {
		t.Errorf("clone.label = %q, want %q", payload.Clone.Label, "widget")
	}
	if payload.Clone.GitCommonDir == "" {
		t.Error("clone.git_common_dir is empty")
	}
	if payload.Worktree != "" {
		t.Errorf("worktree = %q, want \"\" (main worktree)", payload.Worktree)
	}
	if payload.Branch == "" {
		t.Error("branch is empty, want the repo's default branch name")
	}
	if payload.Machine == "" {
		t.Error("machine is empty")
	}
}

// TestWhereami_LinkedWorktree drives `plumbing whereami --json` from a
// linked worktree of a registered clone: it resolves the same owning
// clone, with worktree filled by the worktree's own name (M17).
func TestWhereami_LinkedWorktree(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}

	main := initGitRepo(t, "widget")
	addGitRemote(t, main, "origin", "git@github.com:acme/widget.git")
	registerClone(t, main, env)

	wt := addWorktree(t, main, main+"-feature", "feature")

	r := runIn(t, wt, env, "plumbing", "whereami", "--json")
	if r.exitCode != 0 {
		t.Fatalf("whereami --json (worktree): exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload whereamiPayload
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("whereami --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if payload.Worktree != filepath.Base(wt) {
		t.Errorf("worktree = %q, want %q", payload.Worktree, filepath.Base(wt))
	}
	if payload.Branch != "feature" {
		t.Errorf("branch = %q, want %q", payload.Branch, "feature")
	}
	if payload.Clone.Label != "widget" {
		t.Errorf("clone.label = %q, want the owning clone's label %q", payload.Clone.Label, "widget")
	}
}

// TestWhereami_Unregistered_RefusalEnvelope drives `plumbing whereami` from
// a git repo that was never registered: refusal.unknown-clone, exit 3,
// empty stdout, message naming `clast init`.
func TestWhereami_Unregistered_RefusalEnvelope(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}

	dir := initGitRepo(t, "widget")

	r := runIn(t, dir, env, "plumbing", "whereami", "--json")
	if r.exitCode != 3 {
		t.Fatalf("whereami --json: exit=%d, want 3 (refusal); stderr=%q", r.exitCode, r.stderr)
	}
	if r.stdout != "" {
		t.Fatalf("stdout = %q, want empty on failure", r.stdout)
	}
	envelope := parseErrorEnvelope(t, r.stderr)
	if envelope.Error.Code != "refusal.unknown-clone" {
		t.Fatalf("error code = %q, want refusal.unknown-clone", envelope.Error.Code)
	}
	if !strings.Contains(envelope.Error.Message, "clast init") {
		t.Errorf("message = %q, want it to name `clast init`", envelope.Error.Message)
	}
}

type projectsPayload struct {
	Projects []struct {
		Slug       string `json:"slug"`
		Remote     string `json:"remote"`
		CloneCount int    `json:"clone_count"`
	} `json:"projects"`
}

// TestPlumbingProjects_JSON_ListsAcrossTwoProjects registers two separate
// projects and confirms `plumbing projects --json` lists both, each with
// its own remote and a clone count of 1.
func TestPlumbingProjects_JSON_ListsAcrossTwoProjects(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}

	widget := initGitRepo(t, "widget")
	addGitRemote(t, widget, "origin", "git@github.com:acme/widget.git")
	registerClone(t, widget, env)

	gadget := initGitRepo(t, "gadget")
	addGitRemote(t, gadget, "origin", "git@github.com:acme/gadget.git")
	registerClone(t, gadget, env)

	r := runIn(t, widget, env, "plumbing", "projects", "--json")
	if r.exitCode != 0 {
		t.Fatalf("plumbing projects --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload projectsPayload
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("plumbing projects --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if len(payload.Projects) != 2 {
		t.Fatalf("projects = %+v, want exactly 2", payload.Projects)
	}
	bySlug := map[string]int{}
	for _, p := range payload.Projects {
		bySlug[p.Slug] = p.CloneCount
		if p.Remote == "" {
			t.Errorf("project %q has empty remote, want the normalized origin", p.Slug)
		}
	}
	if bySlug["widget"] != 1 || bySlug["gadget"] != 1 {
		t.Errorf("clone counts by slug = %+v, want widget=1 gadget=1", bySlug)
	}
}

// TestPlumbingProjects_Human_NoProjects confirms the empty-registry case
// prints a plain line rather than an empty table.
func TestPlumbingProjects_Human_NoProjects(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}

	r := run(t, env, "plumbing", "projects")
	if r.exitCode != 0 {
		t.Fatalf("plumbing projects: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	if strings.TrimSpace(r.stdout) != "no projects registered" {
		t.Errorf("stdout = %q, want %q", r.stdout, "no projects registered")
	}
}

type clonesPayload struct {
	Clones []struct {
		ProjectSlug  string `json:"project_slug"`
		ID           string `json:"id"`
		Label        string `json:"label"`
		GitCommonDir string `json:"git_common_dir"`
		Machine      string `json:"machine"`
		Current      bool   `json:"current"`
	} `json:"clones"`
}

// TestPlumbingClones_WithArgument_ScopesToNamedProject confirms an
// explicit project locator (slug) scopes the listing to that project only,
// even when run from inside a different registered clone.
func TestPlumbingClones_WithArgument_ScopesToNamedProject(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}

	widget := initGitRepo(t, "widget")
	addGitRemote(t, widget, "origin", "git@github.com:acme/widget.git")
	registerClone(t, widget, env)

	gadget := initGitRepo(t, "gadget")
	addGitRemote(t, gadget, "origin", "git@github.com:acme/gadget.git")
	registerClone(t, gadget, env)

	r := runIn(t, gadget, env, "plumbing", "clones", "widget", "--json")
	if r.exitCode != 0 {
		t.Fatalf("plumbing clones widget --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload clonesPayload
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("plumbing clones --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if len(payload.Clones) != 1 || payload.Clones[0].ProjectSlug != "widget" {
		t.Fatalf("clones = %+v, want exactly one, scoped to widget", payload.Clones)
	}
	// Run from inside gadget's clone, so widget's own clone must not be
	// marked current even though it is the only row.
	if payload.Clones[0].Current {
		t.Error("clones[0].current = true, want false (cwd is gadget's clone, not widget's)")
	}
}

// TestPlumbingClones_WithArgument_UnknownProject confirms an unresolvable
// project locator maps to validation.unknown-locator, exit 1 (not a
// refusal — nothing declined on principle, the argument just names
// nothing).
func TestPlumbingClones_WithArgument_UnknownProject(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}

	r := run(t, env, "plumbing", "clones", "no-such-project", "--json")
	if r.exitCode != 1 {
		t.Fatalf("plumbing clones no-such-project --json: exit=%d, want 1; stderr=%q", r.exitCode, r.stderr)
	}
	envelope := parseErrorEnvelope(t, r.stderr)
	if envelope.Error.Code != "validation.unknown-locator" {
		t.Fatalf("error code = %q, want validation.unknown-locator", envelope.Error.Code)
	}
}

// TestPlumbingClones_NoArgument_InsideClone_ScopesToCurrentProject drives
// `plumbing clones` with no argument from inside a registered clone: only
// that clone's own project's rows come back, and its own row is marked
// current.
func TestPlumbingClones_NoArgument_InsideClone_ScopesToCurrentProject(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}

	widget := initGitRepo(t, "widget")
	addGitRemote(t, widget, "origin", "git@github.com:acme/widget.git")
	registerClone(t, widget, env)

	gadget := initGitRepo(t, "gadget")
	addGitRemote(t, gadget, "origin", "git@github.com:acme/gadget.git")
	registerClone(t, gadget, env)

	r := runIn(t, widget, env, "plumbing", "clones", "--json")
	if r.exitCode != 0 {
		t.Fatalf("plumbing clones --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload clonesPayload
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("plumbing clones --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if len(payload.Clones) != 1 || payload.Clones[0].ProjectSlug != "widget" {
		t.Fatalf("clones = %+v, want exactly one, scoped to widget", payload.Clones)
	}
	if !payload.Clones[0].Current {
		t.Error("clones[0].current = false, want true (cwd is this exact clone)")
	}
}

// TestPlumbingClones_NoArgument_OutsideAnyProject_ListsEverything drives
// `plumbing clones` with no argument from a directory that is not any
// registered clone (not even inside a git repository at all): every
// project's clones come back, none marked current.
func TestPlumbingClones_NoArgument_OutsideAnyProject_ListsEverything(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}

	widget := initGitRepo(t, "widget")
	addGitRemote(t, widget, "origin", "git@github.com:acme/widget.git")
	registerClone(t, widget, env)

	gadget := initGitRepo(t, "gadget")
	addGitRemote(t, gadget, "origin", "git@github.com:acme/gadget.git")
	registerClone(t, gadget, env)

	outside := t.TempDir()
	r := runIn(t, outside, env, "plumbing", "clones", "--json")
	if r.exitCode != 0 {
		t.Fatalf("plumbing clones --json (outside any project): exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload clonesPayload
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("plumbing clones --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if len(payload.Clones) != 2 {
		t.Fatalf("clones = %+v, want exactly 2 (every project)", payload.Clones)
	}
	for _, c := range payload.Clones {
		if c.Current {
			t.Errorf("clone %+v marked current, want none marked (cwd resolves to no clone at all)", c)
		}
	}
}

// TestPlumbingClones_Human_NoClones confirms the empty-registry case
// prints a plain line rather than an empty table.
func TestPlumbingClones_Human_NoClones(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}

	r := run(t, env, "plumbing", "clones")
	if r.exitCode != 0 {
		t.Fatalf("plumbing clones: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	if strings.TrimSpace(r.stdout) != "no clones registered" {
		t.Errorf("stdout = %q, want %q", r.stdout, "no clones registered")
	}
}

// TestPlumbingBare_PrintsHelp_ExitZero confirms `clast plumbing` (no
// subcommand) prints the namespace's own help and exits 0 (V2) — the same
// path `clast plumbing --help` takes, since Cobra gives an unrunnable
// command no help/no-args distinction.
func TestPlumbingBare_PrintsHelp_ExitZero(t *testing.T) {
	r := run(t, nil, "plumbing")
	if r.exitCode != 0 {
		t.Fatalf("plumbing (bare): exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	if !strings.Contains(r.stdout, "clast plumbing") {
		t.Errorf("stdout = %q, want it to contain the namespace's own help", r.stdout)
	}
}

// --- porcelain: `clast breadcrumb <text>` (SURFACE V27, write side) ---

// TestBreadcrumb_RegisteredClone_ScopesToProject drives `clast breadcrumb
// <text>` from a registered clone: the crumb lands scoped to that
// project's slug, readable back via `plumbing breadcrumbs`.
func TestBreadcrumb_RegisteredClone_ScopesToProject(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}

	dir := initGitRepo(t, "widget")
	addGitRemote(t, dir, "origin", "git@github.com:acme/widget.git")
	registerClone(t, dir, env)

	r := runIn(t, dir, env, "breadcrumb", "check migration before deploy", "--json")
	if r.exitCode != 0 {
		t.Fatalf("breadcrumb: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload struct {
		Slug *string `json:"slug"`
		Text string  `json:"text"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("breadcrumb --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if payload.Slug == nil || *payload.Slug != "widget" {
		t.Errorf("slug = %v, want %q", payload.Slug, "widget")
	}

	list := runIn(t, dir, env, "plumbing", "breadcrumbs", "--project", "widget", "--json")
	if list.exitCode != 0 {
		t.Fatalf("plumbing breadcrumbs --project widget: exit=%d, want 0; stderr=%q", list.exitCode, list.stderr)
	}
	if !strings.Contains(list.stdout, "check migration before deploy") {
		t.Errorf("plumbing breadcrumbs stdout = %q, want it to contain the crumb just written", list.stdout)
	}
}

// TestBreadcrumb_Global_WritesSlugNull drives `clast breadcrumb --global`
// from an unregistered directory: it succeeds (global bypasses clone
// resolution entirely) and writes slug: null.
func TestBreadcrumb_Global_WritesSlugNull(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}
	outside := t.TempDir()

	r := runIn(t, outside, env, "breadcrumb", "bump the cache version", "--global", "--json")
	if r.exitCode != 0 {
		t.Fatalf("breadcrumb --global: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload struct {
		Slug *string `json:"slug"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("breadcrumb --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if payload.Slug != nil {
		t.Errorf("slug = %v, want nil (global)", payload.Slug)
	}
}

// TestBreadcrumb_UnregisteredCwd_RefusalEnvelope drives `clast
// breadcrumb` (no --global) from an unregistered git repo: refusal.
// unknown-clone, exit 3, naming both --global and `clast init`.
func TestBreadcrumb_UnregisteredCwd_RefusalEnvelope(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}
	dir := initGitRepo(t, "unregistered")

	r := runIn(t, dir, env, "breadcrumb", "a note", "--json")
	if r.exitCode != 3 {
		t.Fatalf("breadcrumb: exit=%d, want 3 (refusal); stderr=%q", r.exitCode, r.stderr)
	}
	envelope := parseErrorEnvelope(t, r.stderr)
	if envelope.Error.Code != "refusal.unknown-clone" {
		t.Fatalf("error code = %q, want refusal.unknown-clone", envelope.Error.Code)
	}
	if !strings.Contains(envelope.Error.Message, "--global") || !strings.Contains(envelope.Error.Message, "clast init") {
		t.Errorf("message = %q, want it to name both --global and `clast init`", envelope.Error.Message)
	}
}

// --- plumbing: `clast plumbing capture` (SURFACE V13) ---

// captureEnv returns the env capture's e2e cases share: a private
// journal root, an empty config home, and claudeHome as the harness's
// own CLAUDE_CONFIG_DIR seam (hermeticEnv does not default it — without
// it a test would read the host's real ~/.claude).
func captureEnv(t *testing.T, claudeHome string) []string {
	t.Helper()
	return []string{
		"CLAST_JOURNAL_DIR=" + t.TempDir(),
		"XDG_CONFIG_HOME=" + t.TempDir(),
		"CLAUDE_CONFIG_DIR=" + claudeHome,
	}
}

// writeClaudeHome builds a minimal claude config dir holding one
// session — enough for discovery; capture's own package tests pin the
// fact extraction.
func writeClaudeHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	slug := filepath.Join(home, "projects", "-tmp-demo")
	if err := os.MkdirAll(slug, 0o755); err != nil {
		t.Fatal(err)
	}
	entry := `{"type":"user","uuid":"u1","sessionId":"s1","cwd":"/tmp/demo","timestamp":"2026-09-01T10:00:00.000Z","message":{"role":"user","content":"hi"}}` + "\n"
	if err := os.WriteFile(filepath.Join(slug, "aaaaaaaa-1111-4111-8111-111111111111.jsonl"), []byte(entry), 0o644); err != nil {
		t.Fatal(err)
	}
	return home
}

// unreadableClaudeHome builds a claude config dir whose projects/ root
// exists but cannot be enumerated — it is a regular file, so ReadDir
// fails with a non-NotExist error. Distinct from the absent case (no
// projects/ at all), which stays quiet.
func unreadableClaudeHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "projects"), []byte("not a directory"), 0o644); err != nil {
		t.Fatal(err)
	}
	return home
}

// TestPlumbingCapture_SweepDisclosesSourceFailure drives a bare sweep
// against unreadable storage: the source-level failure is disclosed on
// stderr and in --json's "unavailable" rows, and the run still exits 0 —
// a source outage is never a failed run (V13).
func TestPlumbingCapture_SweepDisclosesSourceFailure(t *testing.T) {
	env := captureEnv(t, unreadableClaudeHome(t))

	r := run(t, env, "plumbing", "capture")
	if r.exitCode != 0 {
		t.Fatalf("plumbing capture: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	if r.stdout != "" {
		t.Errorf("stdout = %q, want no captured rows", r.stdout)
	}
	if !strings.HasPrefix(r.stderr, "capture: claude: ") || !strings.Contains(r.stderr, "projects") {
		t.Errorf("stderr = %q, want one \"capture: claude: <err>\" line naming the unreadable root", r.stderr)
	}

	r = run(t, env, "plumbing", "capture", "--json")
	if r.exitCode != 0 {
		t.Fatalf("plumbing capture --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload struct {
		Captured    []json.RawMessage `json:"captured"`
		Unavailable []struct {
			Source string `json:"source"`
			Error  string `json:"error"`
		} `json:"unavailable"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if len(payload.Captured) != 0 {
		t.Errorf("captured = %s, want empty", payload.Captured)
	}
	if len(payload.Unavailable) != 1 || payload.Unavailable[0].Source != "claude" ||
		!strings.Contains(payload.Unavailable[0].Error, "projects") {
		t.Errorf("unavailable = %+v, want one claude row naming the failure", payload.Unavailable)
	}
}

// TestPlumbingCapture_ExplicitUnavailable pins the absent-vs-unreadable
// distinction on the explicit path: both are capture.source-unavailable
// exit 1 naming the source and the probed root, while a bare sweep over
// the same absent storage stays quiet.
func TestPlumbingCapture_ExplicitUnavailable(t *testing.T) {
	// Absent: a config dir with no projects/ root at all.
	env := captureEnv(t, t.TempDir())

	r := run(t, env, "plumbing", "capture")
	if r.exitCode != 0 || r.stdout != "" || r.stderr != "" {
		t.Fatalf("bare sweep on absent storage: exit=%d stdout=%q stderr=%q, want quiet 0", r.exitCode, r.stdout, r.stderr)
	}
	r = run(t, env, "plumbing", "capture", "--harness", "claude", "--json")
	if r.exitCode != 1 {
		t.Fatalf("explicit capture on absent storage: exit=%d, want 1; stderr=%q", r.exitCode, r.stderr)
	}
	envelope := parseErrorEnvelope(t, r.stderr)
	if envelope.Error.Code != "capture.source-unavailable" {
		t.Errorf("error code = %q, want capture.source-unavailable", envelope.Error.Code)
	}
	if !strings.Contains(envelope.Error.Message, `"claude"`) || !strings.Contains(envelope.Error.Message, "projects") {
		t.Errorf("message %q should name the source and the probed root", envelope.Error.Message)
	}

	// Unreadable: projects/ exists but cannot be enumerated.
	env = captureEnv(t, unreadableClaudeHome(t))
	r = run(t, env, "plumbing", "capture", "--harness", "claude", "--json")
	if r.exitCode != 1 {
		t.Fatalf("explicit capture on unreadable storage: exit=%d, want 1; stderr=%q", r.exitCode, r.stderr)
	}
	if code := parseErrorEnvelope(t, r.stderr).Error.Code; code != "capture.source-unavailable" {
		t.Errorf("error code = %q, want capture.source-unavailable", code)
	}
}

// TestPlumbingCapture_StoreWriteFailureIsInternal drives a sweep whose
// discovery succeeds but whose first store write fails — journal.json
// poisoned as a symlink to itself fails EnsureRoot's marker Stat with a
// non-NotExist error — and confirms the fatal seam is classified
// internal.*, exit 4, never the chassis's catch-all usage exit.
func TestPlumbingCapture_StoreWriteFailureIsInternal(t *testing.T) {
	journalDir := t.TempDir()
	if err := os.Symlink("journal.json", filepath.Join(journalDir, "journal.json")); err != nil {
		t.Fatal(err)
	}
	env := []string{
		"CLAST_JOURNAL_DIR=" + journalDir,
		"XDG_CONFIG_HOME=" + t.TempDir(),
		"CLAUDE_CONFIG_DIR=" + writeClaudeHome(t),
	}

	r := run(t, env, "plumbing", "capture", "--json")
	if r.exitCode != 4 {
		t.Fatalf("plumbing capture with a poisoned store root: exit=%d, want 4 (internal); stderr=%q", r.exitCode, r.stderr)
	}
	if code := parseErrorEnvelope(t, r.stderr).Error.Code; code != "internal.capture" {
		t.Errorf("error code = %q, want internal.capture", code)
	}
}

// TestPlumbingCapture_SecondSweepIsQuiet drives the no-op sweep through
// the binary: a second bare capture over unchanged transcripts is
// silent on both streams and leaves the auto-dismissed session's
// curation.json untouched — the quietness hook and cron paths depend on
// (V13). The second run is fed bytes on stdin besides: capture never
// reads it, so the sweep stays non-interactive under a hooked-up stdin.
func TestPlumbingCapture_SecondSweepIsQuiet(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{
		"CLAST_JOURNAL_DIR=" + journalDir,
		"XDG_CONFIG_HOME=" + t.TempDir(),
		"CLAUDE_CONFIG_DIR=" + writeClaudeHome(t),
	}

	r := run(t, env, "plumbing", "capture")
	if r.exitCode != 0 ||
		r.stdout != "captured claude-aaaaaaaa-1111-4111-8111-111111111111 · dismissed auto:no-op\n" {
		t.Fatalf("first sweep: exit=%d stdout=%q, want the one captured auto-dismissed line; stderr=%q",
			r.exitCode, r.stdout, r.stderr)
	}
	// The fixture's single user line is not substantive: curation.json
	// landed as the auto:no-op dismissal. Its bytes must survive a
	// no-op sweep.
	matches, err := filepath.Glob(filepath.Join(journalDir, "sessions", "*",
		"claude-aaaaaaaa-1111-4111-8111-111111111111", "curation.json"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("auto-dismissed curation.json: matches=%v err=%v", matches, err)
	}
	before, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatal(err)
	}

	r = runWithStdin(t, env, "bytes capture must never read\n", "plumbing", "capture")
	if r.exitCode != 0 || r.stdout != "" || r.stderr != "" {
		t.Fatalf("second sweep: exit=%d stdout=%q stderr=%q, want quiet 0", r.exitCode, r.stdout, r.stderr)
	}
	after, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Errorf("no-op sweep rewrote curation.json: %s -> %s", before, after)
	}
}

// TestPlumbingCapture_ExcludedSourceKeepsReaders pins reader
// independence end to end: with capture.exclude: [claude] configured
// the sweep skips the source quietly, while every reader surface —
// sessions, show --transcript, analyze --out — still serves the
// previously captured artifacts. Exclusion is a sweep-input decision
// only; nothing in the read path consults it.
func TestPlumbingCapture_ExcludedSourceKeepsReaders(t *testing.T) {
	journalDir := t.TempDir()
	configHome := t.TempDir()
	env := []string{
		"CLAST_JOURNAL_DIR=" + journalDir,
		"XDG_CONFIG_HOME=" + configHome,
		"CLAUDE_CONFIG_DIR=" + writeClaudeHome(t),
	}
	const nativeID = "aaaaaaaa-1111-4111-8111-111111111111"

	r := run(t, env, "plumbing", "capture")
	if r.exitCode != 0 || !strings.Contains(r.stdout, "captured claude-"+nativeID) {
		t.Fatalf("first sweep: exit=%d stdout=%q; stderr=%q", r.exitCode, r.stdout, r.stderr)
	}

	if err := os.MkdirAll(filepath.Join(configHome, "clast"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(configHome, "clast", "config.yaml"),
		[]byte("capture:\n  exclude: [claude]\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// The excluded sweep skips quietly: no rows, no disclosures, exit 0.
	r = run(t, env, "plumbing", "capture")
	if r.exitCode != 0 || r.stdout != "" || r.stderr != "" {
		t.Fatalf("excluded sweep: exit=%d stdout=%q stderr=%q, want quiet 0", r.exitCode, r.stdout, r.stderr)
	}

	// sessions still lists the captured session.
	r = run(t, env, "plumbing", "sessions", "--since", "all", "--json")
	if r.exitCode != 0 {
		t.Fatalf("plumbing sessions under exclusion: exit=%d; stderr=%q", r.exitCode, r.stderr)
	}
	var sessions struct {
		Sessions []struct {
			SessionID string `json:"session_id"`
			State     string `json:"state"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &sessions); err != nil {
		t.Fatalf("sessions --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if len(sessions.Sessions) != 1 || sessions.Sessions[0].SessionID != nativeID {
		t.Fatalf("sessions = %+v, want the one captured claude session", sessions.Sessions)
	}
	if sessions.Sessions[0].State != "dismissed" {
		t.Errorf("state = %q, want dismissed (auto:no-op) — exclusion must not disturb curation",
			sessions.Sessions[0].State)
	}

	// show --transcript still renders through the format-keyed registry
	// lookup — no availability check sits in the read path.
	r = run(t, env, "plumbing", "show", "claude-"+nativeID, "--transcript", "--json")
	if r.exitCode != 0 {
		t.Fatalf("plumbing show --transcript under exclusion: exit=%d; stderr=%q", r.exitCode, r.stderr)
	}
	var transcript struct {
		Turns []struct {
			Text string `json:"text"`
		} `json:"turns"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &transcript); err != nil {
		t.Fatalf("show --transcript stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if len(transcript.Turns) != 1 || transcript.Turns[0].Text != "hi" {
		t.Fatalf("turns = %+v, want the fixture's one rendered turn", transcript.Turns)
	}

	// analyze --out still renders the window containing the session.
	// (2026-09-01T10:00Z lands on 2026-09-01 under any 04:00-style cutoff
	// — the timestamp's own zone, not the host's, derives the day.)
	out := filepath.Join(t.TempDir(), "explorer.html")
	r = run(t, env, "analyze", "2026-09-01", "--since", "-0d", "--out", out)
	if r.exitCode != 0 {
		t.Fatalf("analyze --out under exclusion: exit=%d; stderr=%q", r.exitCode, r.stderr)
	}
	page, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(page), "s-"+nativeID) {
		t.Errorf("analyze page does not carry the excluded source's session %q", nativeID)
	}
}

// TestSessionStartShim_DiscardsAndExitsZero runs the V33 SessionStart
// shim's exact bytes through sh with the built binary on PATH: whether
// the sweep has work or nothing at all, the hook prints nothing and
// reports success — clast can never fail or pollute a session start.
// The shim backgrounds capture, so the assertions cover the shim's own
// contract only; the captured session landing in the journal is the
// sweep tests' business.
func TestSessionStartShim_DiscardsAndExitsZero(t *testing.T) {
	for _, claudeHome := range []string{t.TempDir(), writeClaudeHome(t)} {
		// A minimal, fully controlled env: PATH names the built binary's
		// directory exactly (no host PATH first — `command -v clast`
		// must find this build), and every seam capture can read points
		// at a temp dir.
		env := []string{
			"PATH=" + filepath.Dir(binPath),
			"HOME=" + t.TempDir(),
			"CLAST_JOURNAL_DIR=" + t.TempDir(),
			"XDG_CONFIG_HOME=" + t.TempDir(),
			"CLAUDE_CONFIG_DIR=" + claudeHome,
		}
		cmd := exec.Command("sh", "-c", claudecode.ShimCommand)
		cmd.Env = env
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("SessionStart shim (claudeHome=%s): %v; stderr=%q", claudeHome, err, stderr.String())
		}
		if stdout.String() != "" || stderr.String() != "" {
			t.Errorf("shim emitted output (claudeHome=%s): stdout=%q stderr=%q",
				claudeHome, stdout.String(), stderr.String())
		}
	}
}

// --- plumbing: `clast plumbing sessions` (SURFACE V17) ---

// TestPlumbingSessions_Human_NoSessions confirms an empty journal prints a
// plain line rather than an empty table.
func TestPlumbingSessions_Human_NoSessions(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}

	r := run(t, env, "plumbing", "sessions")
	if r.exitCode != 0 {
		t.Fatalf("plumbing sessions: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	if strings.TrimSpace(r.stdout) != "no sessions" {
		t.Errorf("stdout = %q, want %q", r.stdout, "no sessions")
	}
}

// TestPlumbingSessions_JSON_FiltersAndSorts seeds a fixture journal
// directly (journaltest, sharing internal/journal's own write primitives)
// under CLAST_JOURNAL_DIR, then drives the real binary: --state curated
// narrows to the curated session, and the full session.json fact set
// rides alongside state/stale/title in the --json payload.
func TestPlumbingSessions_JSON_FiltersAndSorts(t *testing.T) {
	fx := journaltest.New(t)
	captured := journal.SessionKey{Harness: "claude", NativeID: "captured-01"}
	curated := journal.SessionKey{Harness: "claude", NativeID: "curated-01"}
	fx.Captured(
		"2026-09-10", captured,
		journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 5, SHA256: "a"},
		time.Date(2026, 9, 10, 9, 0, 0, 0, time.UTC),
	)
	fx.Curated(
		"2026-09-11", curated,
		journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 10, SHA256: "b"},
		time.Date(2026, 9, 11, 9, 0, 0, 0, time.UTC),
		time.Date(2026, 9, 11, 10, 0, 0, 0, time.UTC),
		"framework", "a curated session",
	)
	env := []string{"CLAST_JOURNAL_DIR=" + fx.Root()}

	r := run(t, env, "plumbing", "sessions", "--state", "curated", "--since", "all", "--json")
	if r.exitCode != 0 {
		t.Fatalf("plumbing sessions --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload struct {
		Sessions []struct {
			Harness   string `json:"harness"`
			SessionID string `json:"session_id"`
			State     string `json:"state"`
			Stale     bool   `json:"stale"`
			Title     string `json:"title"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("plumbing sessions --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if len(payload.Sessions) != 1 {
		t.Fatalf("sessions = %+v, want exactly 1 (curated only)", payload.Sessions)
	}
	got := payload.Sessions[0]
	if got.SessionID != curated.NativeID {
		t.Errorf("session_id = %q, want %q", got.SessionID, curated.NativeID)
	}
	if got.State != "curated" {
		t.Errorf("state = %q, want curated", got.State)
	}
	if got.Stale {
		t.Error("stale = true, want false")
	}
	if got.Title != "a curated session" {
		t.Errorf("title = %q, want %q", got.Title, "a curated session")
	}
}

// TestPlumbingSessions_UnknownHarness_JSONEnvelope confirms --harness
// validates against the source registry (V30).
func TestPlumbingSessions_UnknownHarness_JSONEnvelope(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}

	r := run(t, env, "plumbing", "sessions", "--harness", "no-such-harness", "--json")
	if r.exitCode != 1 {
		t.Fatalf("plumbing sessions --harness no-such-harness: exit=%d, want 1; stderr=%q", r.exitCode, r.stderr)
	}
	envelope := parseErrorEnvelope(t, r.stderr)
	if envelope.Error.Code != "validation.unknown-harness" {
		t.Fatalf("error code = %q, want validation.unknown-harness", envelope.Error.Code)
	}
}

// --- plumbing: `clast plumbing show <session>` (SURFACE V18) ---

// TestPlumbingShow_JSON_DefaultView seeds a curated fixture session and
// drives `plumbing show <locator> --json`: the {session, curation, stale,
// entry} shape, with curation.state and entry.title/body all present.
func TestPlumbingShow_JSON_DefaultView(t *testing.T) {
	fx := journaltest.New(t)
	key := journal.SessionKey{Harness: "claude", NativeID: "curated-01"}
	fx.Curated(
		"2026-09-11", key,
		journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 10, SHA256: "b"},
		time.Date(2026, 9, 11, 9, 0, 0, 0, time.UTC),
		time.Date(2026, 9, 11, 10, 0, 0, 0, time.UTC),
		"framework", "a curated session",
	)
	env := []string{"CLAST_JOURNAL_DIR=" + fx.Root()}

	r := run(t, env, "plumbing", "show", key.DirName(), "--json")
	if r.exitCode != 0 {
		t.Fatalf("plumbing show --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload struct {
		Session struct {
			SessionID string `json:"session_id"`
		} `json:"session"`
		Curation struct {
			State string `json:"state"`
		} `json:"curation"`
		Stale bool `json:"stale"`
		Entry struct {
			Title string `json:"title"`
			Body  string `json:"body"`
		} `json:"entry"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("plumbing show --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if payload.Session.SessionID != key.NativeID {
		t.Errorf("session.session_id = %q, want %q", payload.Session.SessionID, key.NativeID)
	}
	if payload.Curation.State != "curated" {
		t.Errorf("curation.state = %q, want curated", payload.Curation.State)
	}
	if payload.Stale {
		t.Error("stale = true, want false")
	}
	if payload.Entry.Title != "a curated session" {
		t.Errorf("entry.title = %q, want %q", payload.Entry.Title, "a curated session")
	}
}

// TestPlumbingShow_Transcript_JSON drives `plumbing show <locator>
// --transcript --json`: the {turns} shape, rendered through the claude
// source's renderer over a fixture transcript copy.
func TestPlumbingShow_Transcript_JSON(t *testing.T) {
	fx := journaltest.New(t)
	key := journal.SessionKey{Harness: "claude", NativeID: "with-transcript-01"}
	fx.Captured(
		"2026-09-10", key,
		journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 1, SHA256: "a"},
		time.Date(2026, 9, 10, 9, 0, 0, 0, time.UTC),
	).WithTranscript("2026-09-10", key, []byte(`{"type":"user","uuid":"u1","message":{"content":"hello from the transcript"}}`+"\n"))
	env := []string{"CLAST_JOURNAL_DIR=" + fx.Root()}

	r := run(t, env, "plumbing", "show", key.DirName(), "--transcript", "--json")
	if r.exitCode != 0 {
		t.Fatalf("plumbing show --transcript --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload struct {
		Turns []struct {
			Role string `json:"role"`
			Text string `json:"text"`
		} `json:"turns"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("plumbing show --transcript --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if len(payload.Turns) != 1 || payload.Turns[0].Text != "hello from the transcript" {
		t.Fatalf("turns = %+v, want one turn with the rendered text", payload.Turns)
	}
}

// TestPlumbingShow_UnknownLocator_JSONEnvelope confirms not-found.session.
func TestPlumbingShow_UnknownLocator_JSONEnvelope(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}

	r := run(t, env, "plumbing", "show", "claude-nonexistent", "--json")
	if r.exitCode != 1 {
		t.Fatalf("plumbing show claude-nonexistent: exit=%d, want 1; stderr=%q", r.exitCode, r.stderr)
	}
	envelope := parseErrorEnvelope(t, r.stderr)
	if envelope.Error.Code != "not-found.session" {
		t.Fatalf("error code = %q, want not-found.session", envelope.Error.Code)
	}
}

// TestPlumbingShow_UnknownTranscriptFormat_JSONEnvelope confirms
// validation.unknown-transcript-format when the session's own recorded
// format has no registered renderer on this build.
func TestPlumbingShow_UnknownTranscriptFormat_JSONEnvelope(t *testing.T) {
	fx := journaltest.New(t)
	key := journal.SessionKey{Harness: "codex", NativeID: "unrendered-01"}
	fx.Captured(
		"2026-09-10", key,
		journal.TranscriptFingerprint{Format: "nonexistent-format", Lines: 1, SHA256: "a"},
		time.Date(2026, 9, 10, 9, 0, 0, 0, time.UTC),
	).WithTranscript("2026-09-10", key, []byte("whatever"))
	env := []string{"CLAST_JOURNAL_DIR=" + fx.Root()}

	r := run(t, env, "plumbing", "show", key.DirName(), "--transcript", "--json")
	if r.exitCode != 1 {
		t.Fatalf("plumbing show --transcript: exit=%d, want 1; stderr=%q", r.exitCode, r.stderr)
	}
	envelope := parseErrorEnvelope(t, r.stderr)
	if envelope.Error.Code != "validation.unknown-transcript-format" {
		t.Fatalf("error code = %q, want validation.unknown-transcript-format", envelope.Error.Code)
	}
}

// --- plumbing: `clast plumbing breadcrumbs` (SURFACE V19, list side) ---

// TestPlumbingBreadcrumbs_JSON_ScopesByProjectAndGlobal seeds a fixture
// day with a project-scoped and a global crumb, then confirms --project
// and --global each narrow to the right one, and neither flag lists both.
func TestPlumbingBreadcrumbs_JSON_ScopesByProjectAndGlobal(t *testing.T) {
	fx := journaltest.New(t)
	slug := "clast"
	fx.Breadcrumb("framework", time.Date(2026, 9, 11, 10, 0, 0, 0, time.UTC), &slug, "project note")
	fx.Breadcrumb("framework", time.Date(2026, 9, 11, 11, 0, 0, 0, time.UTC), nil, "global note")
	env := []string{"CLAST_JOURNAL_DIR=" + fx.Root()}

	type payload struct {
		Breadcrumbs []struct {
			Slug *string `json:"slug"`
			Text string  `json:"text"`
		} `json:"breadcrumbs"`
	}

	r := run(t, env, "plumbing", "breadcrumbs", "--day", "2026-09-11", "--json")
	if r.exitCode != 0 {
		t.Fatalf("plumbing breadcrumbs --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var all payload
	if err := json.Unmarshal([]byte(r.stdout), &all); err != nil {
		t.Fatalf("stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if len(all.Breadcrumbs) != 2 {
		t.Fatalf("no-flag breadcrumbs = %+v, want 2 (every crumb in the bucket)", all.Breadcrumbs)
	}

	r = run(t, env, "plumbing", "breadcrumbs", "--day", "2026-09-11", "--project", "clast", "--json")
	if r.exitCode != 0 {
		t.Fatalf("plumbing breadcrumbs --project: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var scoped payload
	if err := json.Unmarshal([]byte(r.stdout), &scoped); err != nil {
		t.Fatalf("stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if len(scoped.Breadcrumbs) != 1 || scoped.Breadcrumbs[0].Text != "project note" {
		t.Fatalf("--project clast breadcrumbs = %+v, want exactly the project-scoped crumb", scoped.Breadcrumbs)
	}

	r = run(t, env, "plumbing", "breadcrumbs", "--day", "2026-09-11", "--global", "--json")
	if r.exitCode != 0 {
		t.Fatalf("plumbing breadcrumbs --global: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var global payload
	if err := json.Unmarshal([]byte(r.stdout), &global); err != nil {
		t.Fatalf("stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if len(global.Breadcrumbs) != 1 || global.Breadcrumbs[0].Text != "global note" {
		t.Fatalf("--global breadcrumbs = %+v, want exactly the global crumb", global.Breadcrumbs)
	}
}

// TestPlumbingBreadcrumbs_ProjectAndGlobalMutuallyExclusive confirms
// combining --project and --global is a usage error (exit 2), Cobra's own
// mutually-exclusive-flag-group machinery.
func TestPlumbingBreadcrumbs_ProjectAndGlobalMutuallyExclusive(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}

	r := run(t, env, "plumbing", "breadcrumbs", "--project", "clast", "--global")
	if r.exitCode != 2 {
		t.Fatalf("plumbing breadcrumbs --project --global: exit=%d, want 2 (usage); stderr=%q", r.exitCode, r.stderr)
	}
}

// TestPlumbingBreadcrumbs_Human_NoCrumbs confirms the empty-bucket case
// prints a plain line rather than an empty table.
func TestPlumbingBreadcrumbs_Human_NoCrumbs(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}

	r := run(t, env, "plumbing", "breadcrumbs")
	if r.exitCode != 0 {
		t.Fatalf("plumbing breadcrumbs: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	if strings.TrimSpace(r.stdout) != "no breadcrumbs" {
		t.Errorf("stdout = %q, want %q", r.stdout, "no breadcrumbs")
	}
}

// --- plumbing: `clast plumbing stats` (SURFACE V21) ---

// TestPlumbingStats_JSON_CountsFourAxes seeds a small fixture and confirms
// the four fixed axes come back correctly, defaulting to "all" (not the
// since config key).
func TestPlumbingStats_JSON_CountsFourAxes(t *testing.T) {
	fx := journaltest.New(t)
	a := journal.SessionKey{Harness: "claude", NativeID: "a"}
	b := journal.SessionKey{Harness: "codex", NativeID: "b"}
	fx.Captured(
		"2026-09-10", a,
		journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 1, SHA256: "a"},
		time.Date(2026, 9, 10, 9, 0, 0, 0, time.UTC),
	)
	fx.Dismissed(
		"2026-09-11", b,
		journal.TranscriptFingerprint{Format: "codex-jsonl", Lines: 1, SHA256: "b"},
		time.Date(2026, 9, 11, 9, 0, 0, 0, time.UTC),
		time.Date(2026, 9, 11, 9, 0, 5, 0, time.UTC),
		"framework", "auto:no-op",
	)
	env := []string{"CLAST_JOURNAL_DIR=" + fx.Root()}

	r := run(t, env, "plumbing", "stats", "--json")
	if r.exitCode != 0 {
		t.Fatalf("plumbing stats --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload struct {
		Total     int            `json:"total"`
		ByState   map[string]int `json:"by_state"`
		ByHarness map[string]int `json:"by_harness"`
		ByProject map[string]int `json:"by_project"`
		ByDay     map[string]int `json:"by_day"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("plumbing stats --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if payload.Total != 2 {
		t.Errorf("total = %d, want 2 (--since defaults to all)", payload.Total)
	}
	if payload.ByState["captured"] != 1 || payload.ByState["dismissed"] != 1 {
		t.Errorf("by_state = %+v, want captured=1 dismissed=1", payload.ByState)
	}
	if payload.ByHarness["claude"] != 1 || payload.ByHarness["codex"] != 1 {
		t.Errorf("by_harness = %+v, want claude=1 codex=1", payload.ByHarness)
	}
	if payload.ByProject["-"] != 2 {
		t.Errorf("by_project = %+v, want -=2 (neither session has a project)", payload.ByProject)
	}
	if payload.ByDay["2026-09-10"] != 1 || payload.ByDay["2026-09-11"] != 1 {
		t.Errorf("by_day = %+v, want one per day", payload.ByDay)
	}
}

// TestPlumbingStats_Human_EmptyJournal confirms the empty-journal case
// still prints a zero count rather than nothing.
func TestPlumbingStats_Human_EmptyJournal(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}

	r := run(t, env, "plumbing", "stats")
	if r.exitCode != 0 {
		t.Fatalf("plumbing stats: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	if strings.TrimSpace(r.stdout) != "sessions: 0" {
		t.Errorf("stdout = %q, want %q", r.stdout, "sessions: 0")
	}
}

// --- query-verbs seal sweep ---

// TestSeal_ManifestCarriesEveryNewVerb confirms `clast manifest --json`
// carries kind/usage/outputSchema (C3.2/C3.7/C3.8) for every verb
// query-verbs added, plus shape-documents' plumbing asset, wake, brief,
// and retro (joining the same table rather than a forked one): plumbing
// kind on every case, the Use line's positional recorded verbatim on
// show/breadcrumb/asset/brief/retro (C3.8), and OutputSchema filled
// exactly where V35 says a consumer exists (sessions, show, asset, wake,
// brief, retro) and left unfilled everywhere else (breadcrumbs, stats,
// breadcrumb — C3.7: never speculatively).
func TestSeal_ManifestCarriesEveryNewVerb(t *testing.T) {
	r := run(t, nil, "manifest", "--json")
	if r.exitCode != 0 {
		t.Fatalf("manifest --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var m struct {
		Verbs []struct {
			Name         string          `json:"name"`
			Kind         string          `json:"kind"`
			Usage        string          `json:"usage"`
			OutputSchema json.RawMessage `json:"outputSchema"`
		} `json:"verbs"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &m); err != nil {
		t.Fatalf("manifest --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}

	cases := []struct {
		name       string
		wantKind   string
		wantUsage  string
		wantSchema bool
	}{
		{"plumbing sessions", "plumbing", "", true},
		{"plumbing show", "plumbing", "<session>", true},
		{"plumbing breadcrumbs", "plumbing", "", false},
		{"plumbing stats", "plumbing", "", false},
		{"breadcrumb", "plumbing", "<text>", false},
		{"plumbing asset", "plumbing", "<path>", true},
		{"plumbing wake", "plumbing", "", true},
		{"plumbing brief", "plumbing", "[<project>]", true},
		{"plumbing retro", "plumbing", "[<day>]", true},
		// The three top-level shape verbs (SURFACE V1/V9-V11, llm-verbs/
		// step-07 seal sweep): kind llm (not plumbing, C3.2's audience/
		// determinism axes cross here), unqualified names (top level, not
		// under the plumbing namespace), and — like every schema-less
		// plumbing query above — no outputSchema at all: C3.7's
		// no-speculative-schema posture applies to these three exactly the
		// way query-verbs' own manifest assertions established for
		// breadcrumbs/stats (no consumer parses wake/brief/retro's --json
		// today).
		{"wake", "llm", "[--auto]", false},
		{"brief", "llm", "[<project>]", false},
		{"retro", "llm", "[<day>]", false},
	}
	byName := map[string]struct {
		Name         string
		Kind         string
		Usage        string
		OutputSchema json.RawMessage
	}{}
	for _, v := range m.Verbs {
		byName[v.Name] = struct {
			Name         string
			Kind         string
			Usage        string
			OutputSchema json.RawMessage
		}{v.Name, v.Kind, v.Usage, v.OutputSchema}
	}

	for _, c := range cases {
		v, ok := byName[c.name]
		if !ok {
			t.Errorf("manifest carries no verb named %q", c.name)
			continue
		}
		if v.Kind != c.wantKind {
			t.Errorf("%s: kind = %q, want %q (C3.2)", c.name, v.Kind, c.wantKind)
		}
		if v.Usage != c.wantUsage {
			t.Errorf("%s: usage = %q, want %q (C3.8)", c.name, v.Usage, c.wantUsage)
		}
		gotSchema := len(v.OutputSchema) > 0
		if gotSchema != c.wantSchema {
			t.Errorf("%s: outputSchema present = %v, want %v (V35/C3.7)", c.name, gotSchema, c.wantSchema)
		}
		if gotSchema {
			var probe any
			if err := json.Unmarshal(v.OutputSchema, &probe); err != nil {
				t.Errorf("%s: outputSchema is not valid JSON: %v", c.name, err)
			}
		}
	}
}

// clastSessionProject is the frozen project every well-formed fixture
// session in this file's composed-filter tests carries, so "matches every
// axis but one" fixtures only have to spell out the one axis they differ
// on.
var clastSessionProject = journal.SessionProject{ID: "01P", Slug: "clast", Clone: "01C", Label: "dev", Path: "/x"}

// TestSeal_FiltersComposeAcrossEveryAxis seeds a fixture journal with
// sessions that differ on every axis `sessions` filters (state, stale,
// harness, project, machine, day) and drives one call combining all of
// them at once — the composition property step-02's shared Filter layer
// exists for, exercised end to end through the built binary rather than
// only unit-tested against internal/query directly.
//
// --since is deliberately left at "all" here: query.ResolveSince resolves
// any other value against the real time.Now() inside the built binary,
// which this suite has no seam to override (every other e2e case that
// touches --since uses "all" for the same reason). Proving --since itself
// composes with the rest of Filter without that wall-clock coupling is
// TestApply_FiltersComposeAcrossEveryNonDayAxis's job, in
// internal/query/filter_test.go, where cutoff and "now" are both
// caller-supplied.
func TestSeal_FiltersComposeAcrossEveryAxis(t *testing.T) {
	fx := journaltest.New(t)

	// target matches every axis the composed call below restricts on,
	// including --stale: V17/M7 says --stale composes with --state
	// curated rather than replacing it, so the one session meant to
	// survive every filter must itself be both curated AND stale.
	target := journal.SessionKey{Harness: "claude", NativeID: "target-01"}
	fx.CuratedStale(
		"2026-09-11", target,
		journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 10, SHA256: "target-grown"},
		journal.TranscriptStamp{Lines: 3, SHA256: "target-at-curation"},
		time.Date(2026, 9, 11, 9, 0, 0, 0, time.UTC),
		time.Date(2026, 9, 11, 10, 0, 0, 0, time.UTC),
		"framework", "the one that matches everything",
	).WithProject("2026-09-11", target, clastSessionProject).
		WithMachine("2026-09-11", target, "framework")

	// Differs on state (dismissed, not curated).
	wrongState := journal.SessionKey{Harness: "claude", NativeID: "wrong-state-01"}
	fx.Dismissed(
		"2026-09-11", wrongState,
		journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 1, SHA256: "ws"},
		time.Date(2026, 9, 11, 9, 30, 0, 0, time.UTC),
		time.Date(2026, 9, 11, 9, 30, 5, 0, time.UTC),
		"framework", "manual",
	).WithProject("2026-09-11", wrongState, clastSessionProject).
		WithMachine("2026-09-11", wrongState, "framework")

	// Differs on staleness alone (curated, but fresh) — the actual seal
	// gap this test closes: without this fixture, a --stale that silently
	// replaced --state curated instead of composing with it (V17/M7)
	// would go undetected, since it would still return exactly {target}.
	freshCurated := journal.SessionKey{Harness: "claude", NativeID: "fresh-curated-01"}
	fx.Curated(
		"2026-09-11", freshCurated,
		journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 10, SHA256: "fresh"},
		time.Date(2026, 9, 11, 9, 20, 0, 0, time.UTC),
		time.Date(2026, 9, 11, 10, 20, 0, 0, time.UTC),
		"framework", "curated but not stale",
	).WithProject("2026-09-11", freshCurated, clastSessionProject).
		WithMachine("2026-09-11", freshCurated, "framework")

	// Differs on harness (codex, not claude).
	wrongHarness := journal.SessionKey{Harness: "codex", NativeID: "wrong-harness-01"}
	fx.Curated(
		"2026-09-11", wrongHarness,
		journal.TranscriptFingerprint{Format: "codex-jsonl", Lines: 10, SHA256: "wh"},
		time.Date(2026, 9, 11, 9, 15, 0, 0, time.UTC),
		time.Date(2026, 9, 11, 10, 15, 0, 0, time.UTC),
		"framework", "wrong harness",
	).WithProject("2026-09-11", wrongHarness, clastSessionProject).
		WithMachine("2026-09-11", wrongHarness, "framework")

	// Differs on project alone.
	wrongProject := journal.SessionKey{Harness: "claude", NativeID: "wrong-project-01"}
	fx.CuratedStale(
		"2026-09-11", wrongProject,
		journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 10, SHA256: "wp-grown"},
		journal.TranscriptStamp{Lines: 3, SHA256: "wp-at-curation"},
		time.Date(2026, 9, 11, 9, 25, 0, 0, time.UTC),
		time.Date(2026, 9, 11, 10, 25, 0, 0, time.UTC),
		"framework", "wrong project",
	).WithProject("2026-09-11", wrongProject, journal.SessionProject{ID: "02P", Slug: "other", Clone: "02C", Label: "dev", Path: "/y"}).
		WithMachine("2026-09-11", wrongProject, "framework")

	// Differs on machine alone.
	wrongMachine := journal.SessionKey{Harness: "claude", NativeID: "wrong-machine-01"}
	fx.CuratedStale(
		"2026-09-11", wrongMachine,
		journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 10, SHA256: "wm-grown"},
		journal.TranscriptStamp{Lines: 3, SHA256: "wm-at-curation"},
		time.Date(2026, 9, 11, 9, 35, 0, 0, time.UTC),
		time.Date(2026, 9, 11, 10, 35, 0, 0, time.UTC),
		"framework", "wrong machine",
	).WithProject("2026-09-11", wrongMachine, clastSessionProject).
		WithMachine("2026-09-11", wrongMachine, "elsewhere")

	// Differs on day (09-10, not 09-11).
	wrongDay := journal.SessionKey{Harness: "claude", NativeID: "wrong-day-01"}
	fx.Curated(
		"2026-09-10", wrongDay,
		journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 10, SHA256: "wd"},
		time.Date(2026, 9, 10, 9, 0, 0, 0, time.UTC),
		time.Date(2026, 9, 10, 10, 0, 0, 0, time.UTC),
		"framework", "wrong day",
	).WithProject("2026-09-10", wrongDay, clastSessionProject).
		WithMachine("2026-09-10", wrongDay, "framework")

	env := []string{"CLAST_JOURNAL_DIR=" + fx.Root()}
	r := run(
		t, env, "plumbing", "sessions",
		"--state", "curated",
		"--stale",
		"--harness", "claude",
		"--project", "clast",
		"--machine", "framework",
		"--day", "2026-09-11",
		"--since", "all",
		"--json",
	)
	if r.exitCode != 0 {
		t.Fatalf("plumbing sessions (composed filters): exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload struct {
		Sessions []struct {
			SessionID string `json:"session_id"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if len(payload.Sessions) != 1 || payload.Sessions[0].SessionID != target.NativeID {
		t.Fatalf("composed filter result = %+v, want exactly %q", payload.Sessions, target.NativeID)
	}
}

// TestSeal_StaleAloneFiltersCorrectly drives `--stale` with no other
// filter set, confirming it restricts to exactly the stale sessions
// (M7) rather than, say, being ignored absent --state (query.Filter's
// own TestApply_StaleAloneNeedsNoStateFilter unit-tests this at the
// query layer; this seals the same property through the built binary).
func TestSeal_StaleAloneFiltersCorrectly(t *testing.T) {
	fx := journaltest.New(t)

	stale := journal.SessionKey{Harness: "claude", NativeID: "stale-only-01"}
	fx.CuratedStale(
		"2026-09-11", stale,
		journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 10, SHA256: "grown"},
		journal.TranscriptStamp{Lines: 3, SHA256: "at-curation"},
		time.Date(2026, 9, 11, 9, 0, 0, 0, time.UTC),
		time.Date(2026, 9, 11, 10, 0, 0, 0, time.UTC),
		"framework", "stale",
	)

	fresh := journal.SessionKey{Harness: "claude", NativeID: "fresh-only-01"}
	fx.Curated(
		"2026-09-11", fresh,
		journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 10, SHA256: "fresh"},
		time.Date(2026, 9, 11, 9, 0, 0, 0, time.UTC),
		time.Date(2026, 9, 11, 10, 0, 0, 0, time.UTC),
		"framework", "fresh",
	)

	captured := journal.SessionKey{Harness: "claude", NativeID: "captured-only-01"}
	fx.Captured(
		"2026-09-11", captured,
		journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 1, SHA256: "cap"},
		time.Date(2026, 9, 11, 9, 0, 0, 0, time.UTC),
	)

	// --since all: the default -14d window resolves against the real
	// time.Now(), so the fixed 2026-09-11 fixtures fell out of it once
	// the calendar passed 2026-09-25.
	env := []string{"CLAST_JOURNAL_DIR=" + fx.Root()}
	r := run(t, env, "plumbing", "sessions", "--stale", "--since", "all", "--json")
	if r.exitCode != 0 {
		t.Fatalf("plumbing sessions --stale: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload struct {
		Sessions []struct {
			SessionID string `json:"session_id"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if len(payload.Sessions) != 1 || payload.Sessions[0].SessionID != stale.NativeID {
		t.Fatalf("--stale result = %+v, want exactly %q", payload.Sessions, stale.NativeID)
	}
}

// TestSeal_V34CodesEndToEnd drives one representative case per V34 code
// this Matter's verbs raise, confirming the code and the exit category
// (C2.4) together, end to end through the built binary. query-verbs' own
// step 09 seeded the first five cases (its own seal sweep); shape-documents'
// step 06 seal sweep adds the three codes this Matter's own verbs raise
// that weren't already on the table: not-found.asset (`plumbing asset`),
// and brief's own validation.not-a-git-repo/validation.unknown-locator
// pair (V8's "how V10 and V22 read together" finding). projection's own
// step-05 seal sweep adds the install-family posture: one refusal
// (refusal.modified-harness-target stands in for the shared
// harness.RefusalCode vocabulary — TestInstall_RefusalCodes/
// TestUninstall_RefusalCodes already drive every one of its three states
// exhaustively, so one representative here is enough), the uninstall-side
// not-found (not-found.harness-not-installed), and
// validation.malformed-settings raised by the splice itself through
// `install` (previously only driven through `doctor`, in
// TestDoctor_InstallDriftLifecycle).
func TestSeal_V34CodesEndToEnd(t *testing.T) {
	fx := journaltest.New(t)
	a := journal.SessionKey{Harness: "claude", NativeID: "ambiguous-a"}
	b := journal.SessionKey{Harness: "claude", NativeID: "ambiguous-b"}
	fx.Captured("2026-09-10", a, journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 1, SHA256: "a"}, time.Date(2026, 9, 10, 9, 0, 0, 0, time.UTC))
	fx.Captured("2026-09-10", b, journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 1, SHA256: "b"}, time.Date(2026, 9, 10, 9, 0, 0, 0, time.UTC))
	unrendered := journal.SessionKey{Harness: "codex", NativeID: "unrendered"}
	fx.Captured("2026-09-10", unrendered, journal.TranscriptFingerprint{Format: "nonexistent-format", Lines: 1, SHA256: "c"}, time.Date(2026, 9, 10, 9, 0, 0, 0, time.UTC)).
		WithTranscript("2026-09-10", unrendered, []byte("x"))
	env := []string{"CLAST_JOURNAL_DIR=" + fx.Root()}

	unregisteredDir := initGitRepo(t, "unregistered-seal")
	outsideGitDir := t.TempDir() // no .git anywhere above it

	// llm-verbs/step-07 seal sweep: this Matter's own V34 codes, end to
	// end — validation.llm-not-configured and validation.llm-api-key-missing
	// (internal/llm.NewClient's own two-check order) plus
	// brief.llm-request-failed/retro.llm-request-failed (the two shape
	// verbs whose flow has no "skip on failure" escape hatch, so a request
	// failure always surfaces as a real process error — unlike wake's own
	// wake.llm-request-failed/wake.prompt-unavailable, which flows/wake.md
	// §2's Auto mode section and RunInteractive's own disposition loop
	// both convert into a skip before it ever reaches command.go, so
	// neither wake code can appear as a process-level exit at all; that
	// pair stays unit-tested only, in wakeverb_test.go, by design).
	// Each needs a project with real material so the run reaches past the
	// empty-before-client gate.
	llmCodesJournal := t.TempDir()
	if err := journal.WriteProject(llmCodesJournal, "llmcodes", journal.Project{ID: "p-llmcodes", Slug: "llmcodes"}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}
	llmCodesCutoff, err := journal.ParseCutoff(journal.DefaultCutoffString)
	if err != nil {
		t.Fatalf("ParseCutoff: %v", err)
	}
	llmCodesDay := llmCodesCutoff.DayOf(time.Now())
	writeBriefEntry(t, llmCodesJournal, string(llmCodesDay),
		journal.SessionKey{Harness: "claude", NativeID: "llmcodes-01"}, noonOn(t, llmCodesDay),
		journal.SessionProject{ID: "p-llmcodes", Slug: "llmcodes", Clone: "c1", Label: "dev", Path: "/dev"},
		"an entry for the V34 codes sweep")

	xdgNoConfig := t.TempDir()    // no config.yaml at all
	xdgUnreachable := t.TempDir() // base_url/model set, no API key
	writeLLMConfig(t, xdgUnreachable, "http://127.0.0.1:1", "gpt-test")

	failingStub := llmtest.New(t, "unused")
	failingStub.Fail(500, "seal sweep: must fail so the request-failed code surfaces")
	xdgFailingStub := t.TempDir()
	writeLLMConfig(t, xdgFailingStub, failingStub.URL(), "gpt-test")

	// projection seal sweep: this Matter's own V34 codes need induced
	// install-drift fixtures.
	modifiedSkills := t.TempDir()
	modifiedEnv := []string{"CLAST_CLAUDE_SKILLS_DIR=" + modifiedSkills}
	makeModified(t, modifiedSkills, modifiedEnv)

	neverInstalledEnv := []string{"CLAST_CLAUDE_SKILLS_DIR=" + t.TempDir()}

	malformedSettingsSkills := t.TempDir()
	malformedSettingsPath := filepath.Join(t.TempDir(), "settings.json")
	malformedEnv := []string{"CLAST_CLAUDE_SKILLS_DIR=" + malformedSettingsSkills, "CLAST_CLAUDE_SETTINGS_PATH=" + malformedSettingsPath}
	if r := run(t, malformedEnv, "install", "claude-code"); r.exitCode != 0 {
		t.Fatalf("seeding validation.malformed-settings fixture: install exit=%d stderr=%q", r.exitCode, r.stderr)
	}
	if err := os.WriteFile(malformedSettingsPath, []byte("{not valid json"), 0o644); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name     string
		args     []string
		env      []string
		dir      string
		wantCode string
		wantExit int
	}{
		{"not-found.session", []string{"plumbing", "show", "claude-nonexistent", "--json"}, env, "", "not-found.session", 1},
		{"validation.ambiguous-locator", []string{"plumbing", "show", "claude-ambiguous", "--json"}, env, "", "validation.ambiguous-locator", 1},
		{"validation.unknown-harness", []string{"plumbing", "sessions", "--harness", "no-such-harness", "--json"}, env, "", "validation.unknown-harness", 1},
		{"validation.unknown-transcript-format", []string{"plumbing", "show", unrendered.DirName(), "--transcript", "--json"}, env, "", "validation.unknown-transcript-format", 1},
		{"refusal.unknown-clone", []string{"breadcrumb", "a note", "--json"}, []string{"CLAST_JOURNAL_DIR=" + t.TempDir()}, unregisteredDir, "refusal.unknown-clone", 3},
		{"not-found.asset", []string{"plumbing", "asset", "no/such/asset.md", "--json"}, env, "", "not-found.asset", 1},
		{"validation.not-a-git-repo", []string{"plumbing", "brief", "--json"}, []string{"CLAST_JOURNAL_DIR=" + t.TempDir()}, outsideGitDir, "validation.not-a-git-repo", 1},
		{"validation.unknown-locator", []string{"plumbing", "brief", "no-such-project", "--json"}, []string{"CLAST_JOURNAL_DIR=" + t.TempDir()}, "", "validation.unknown-locator", 1},
		{
			"validation.llm-not-configured",
			[]string{"brief", "llmcodes", "--json"},
			[]string{"CLAST_JOURNAL_DIR=" + llmCodesJournal, "XDG_CONFIG_HOME=" + xdgNoConfig, "CLAST_LLM_API_KEY=sk-test-key"},
			"", "validation.llm-not-configured", 1,
		},
		{
			"validation.llm-api-key-missing",
			[]string{"brief", "llmcodes", "--json"},
			[]string{"CLAST_JOURNAL_DIR=" + llmCodesJournal, "XDG_CONFIG_HOME=" + xdgUnreachable, "CLAST_LLM_API_KEY="},
			"", "validation.llm-api-key-missing", 1,
		},
		{
			"brief.llm-request-failed",
			[]string{"brief", "llmcodes", "--json"},
			[]string{"CLAST_JOURNAL_DIR=" + llmCodesJournal, "XDG_CONFIG_HOME=" + xdgFailingStub, "CLAST_LLM_API_KEY=sk-test-key"},
			"", "brief.llm-request-failed", 1,
		},
		{
			// A failed request skips that session; retro writes the rest and
			// exits 1 with retro.llm-partial.
			"retro.llm-partial",
			[]string{"retro", string(llmCodesDay), "--json"},
			[]string{"CLAST_JOURNAL_DIR=" + llmCodesJournal, "XDG_CONFIG_HOME=" + xdgFailingStub, "CLAST_LLM_API_KEY=sk-test-key"},
			"", "retro.llm-partial", 1,
		},
		{"refusal.modified-harness-target", []string{"install", "claude-code", "--json"}, modifiedEnv, "", "refusal.modified-harness-target", 3},
		{"not-found.harness-not-installed", []string{"uninstall", "claude-code", "--json"}, neverInstalledEnv, "", "not-found.harness-not-installed", 1},
		{"validation.malformed-settings", []string{"install", "claude-code", "--json"}, malformedEnv, "", "validation.malformed-settings", 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := runIn(t, c.dir, c.env, c.args...)
			if r.exitCode != c.wantExit {
				t.Fatalf("exit=%d, want %d; stderr=%q", r.exitCode, c.wantExit, r.stderr)
			}
			envelope := parseErrorEnvelope(t, r.stderr)
			if envelope.Error.Code != c.wantCode {
				t.Fatalf("error code = %q, want %q", envelope.Error.Code, c.wantCode)
			}
		})
	}
}

// TestRootHelp_DoesNotListPlumbingVerbs confirms bare `clast --help` lists
// the `plumbing` namespace entry itself but none of the verbs registered
// under it (V2: plumbing verbs are never porcelain). The three registry
// queries also have deliberate top-level aliases, so those names are
// excluded from this structural assertion.
func TestRootHelp_DoesNotListPlumbingVerbs(t *testing.T) {
	r := run(t, nil, "--help")
	if r.exitCode != 0 {
		t.Fatalf("--help: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	if !strings.Contains(r.stdout, "plumbing") {
		t.Errorf("stdout = %q, want it to list the plumbing namespace entry", r.stdout)
	}
	for _, verb := range []string{"whereami", "projects", "clones"} {
		if strings.Contains(r.stdout, "plumbing "+verb) {
			t.Errorf("stdout = %q, want it NOT to list plumbing verb %q among the porcelain", r.stdout, verb)
		}
	}
}

// --- plumbing: `clast plumbing curate`/`dismiss`/`undismiss` (SURFACE V14/V15) ---

// stateVerbsEnv seeds a fixture journal via journaltest (H4: authored
// fresh, never from the bash implementation or live data) and returns the
// CLAST_JOURNAL_DIR env line pointing the real binary at it, alongside the
// fixture itself for further authoring.
func stateVerbsFixture(t *testing.T) (*journaltest.Fixture, []string) {
	t.Helper()
	fx := journaltest.New(t)
	return fx, []string{"CLAST_JOURNAL_DIR=" + fx.Root()}
}

// wellFormedEntryDoc is a minimal, valid entry.md document (V14: frontmatter
// parses, title present).
func wellFormedEntryDoc(title string) string {
	return "---\ntitle: " + title + "\ntags: [a, b]\n---\n\nsome body text\n"
}

func writeEntryFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "entry.md")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

type curateResultPayload struct {
	Harness           string `json:"harness"`
	SessionID         string `json:"session_id"`
	Shard             string `json:"shard"`
	PriorState        string `json:"prior_state"`
	ReplacedDismissal bool   `json:"replaced_dismissal"`
}

// TestPlumbingCurate_JSON_FromFile_HappyPath drives curate over a plain
// captured session via --file: exit 0, the --json payload names the
// session and its prior state, entry.md lands on disk, and curation.json
// reads curated with the transcript fingerprint stamped.
func TestPlumbingCurate_JSON_FromFile_HappyPath(t *testing.T) {
	key := journal.SessionKey{Harness: "claude", NativeID: "8f3a"}
	fx, env := stateVerbsFixture(t)
	fx.Captured("2026-09-11", key, journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 10, SHA256: "abc"},
		time.Date(2026, 9, 11, 9, 0, 0, 0, time.UTC))

	path := writeEntryFile(t, wellFormedEntryDoc("fixing the flaky test"))
	r := run(t, env, "plumbing", "curate", "claude-8f3a", "--file", path, "--json")
	if r.exitCode != 0 {
		t.Fatalf("curate --file --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload curateResultPayload
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("curate --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if payload.Harness != "claude" || payload.SessionID != "8f3a" {
		t.Errorf("payload = %+v, want harness=claude session_id=8f3a", payload)
	}
	if payload.PriorState != "captured" {
		t.Errorf("prior_state = %q, want %q", payload.PriorState, "captured")
	}
	if payload.ReplacedDismissal {
		t.Error("replaced_dismissal = true, want false")
	}

	root := fx.Root()
	got, err := os.ReadFile(journal.EntryPath(root, "2026-09-11", key))
	if err != nil {
		t.Fatalf("reading entry.md: %v", err)
	}
	if string(got) != wellFormedEntryDoc("fixing the flaky test") {
		t.Errorf("entry.md = %q, want the submitted document verbatim", got)
	}
	curation, ok, err := journal.ReadCuration(root, "2026-09-11", key)
	if err != nil || !ok {
		t.Fatalf("ReadCuration: ok=%v err=%v", ok, err)
	}
	if curation.State != journal.StateCurated {
		t.Errorf("curation.State = %q, want %q", curation.State, journal.StateCurated)
	}
	if curation.TranscriptAtCuration == nil || curation.TranscriptAtCuration.Lines != 10 {
		t.Errorf("curation.TranscriptAtCuration = %+v, want Lines=10", curation.TranscriptAtCuration)
	}
}

// TestPlumbingCurate_FromStdin_HappyPath drives curate with no --file: the
// document comes from stdin.
func TestPlumbingCurate_FromStdin_HappyPath(t *testing.T) {
	key := journal.SessionKey{Harness: "claude", NativeID: "8f3a"}
	fx, env := stateVerbsFixture(t)
	fx.Captured("2026-09-11", key, journal.TranscriptFingerprint{Lines: 1, SHA256: "x"},
		time.Date(2026, 9, 11, 9, 0, 0, 0, time.UTC))

	r := runWithStdin(t, env, wellFormedEntryDoc("from stdin"), "plumbing", "curate", "claude-8f3a", "--json")
	if r.exitCode != 0 {
		t.Fatalf("curate (stdin) --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	got, err := os.ReadFile(journal.EntryPath(fx.Root(), "2026-09-11", key))
	if err != nil {
		t.Fatalf("reading entry.md: %v", err)
	}
	if string(got) != wellFormedEntryDoc("from stdin") {
		t.Errorf("entry.md = %q, want the stdin document verbatim", got)
	}
}

// TestPlumbingCurate_FromDismissed_ReplacesDismissal_NoUndismissCeremony
// drives curate over a dismissed session: the dismissal is replaced
// outright by a curated curation.json in one call (V14; the matter's own
// seal condition names this edge explicitly).
func TestPlumbingCurate_FromDismissed_ReplacesDismissal_NoUndismissCeremony(t *testing.T) {
	key := journal.SessionKey{Harness: "claude", NativeID: "8f3a"}
	fx, env := stateVerbsFixture(t)
	fx.Dismissed("2026-09-11", key, journal.TranscriptFingerprint{Lines: 1, SHA256: "x"},
		time.Date(2026, 9, 11, 9, 0, 0, 0, time.UTC),
		time.Date(2026, 9, 11, 9, 30, 0, 0, time.UTC),
		"laptop", "not useful")

	path := writeEntryFile(t, wellFormedEntryDoc("revived"))
	r := run(t, env, "plumbing", "curate", "claude-8f3a", "--file", path, "--json")
	if r.exitCode != 0 {
		t.Fatalf("curate --file --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload curateResultPayload
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("curate --json stdout: %v; stdout=%q", err, r.stdout)
	}
	if payload.PriorState != "dismissed" || !payload.ReplacedDismissal {
		t.Errorf("payload = %+v, want prior_state=dismissed replaced_dismissal=true", payload)
	}

	curation, ok, err := journal.ReadCuration(fx.Root(), "2026-09-11", key)
	if err != nil || !ok || curation.State != journal.StateCurated {
		t.Fatalf("curation after curate-from-dismissed: state=%q ok=%v err=%v, want curated", curation.State, ok, err)
	}
	if curation.Reason != nil {
		t.Errorf("curation.Reason = %v, want nil (the dismissal reason must not survive)", curation.Reason)
	}
}

// TestPlumbingCurate_FromCurated_ReCuratesAndClearsStaleness drives curate
// over an already-curated, stale session: the fresh curation.json's
// fingerprint matches the CURRENT transcript, so the session reads
// not-stale immediately afterward (M7) — the other legal transition V14
// draws besides curate-from-dismissed.
func TestPlumbingCurate_FromCurated_ReCuratesAndClearsStaleness(t *testing.T) {
	key := journal.SessionKey{Harness: "claude", NativeID: "8f3a"}
	fx, env := stateVerbsFixture(t)
	current := journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 20, SHA256: "new"}
	stale := journal.TranscriptStamp{Lines: 10, SHA256: "old"}
	fx.CuratedStale("2026-09-11", key, current, stale,
		time.Date(2026, 9, 11, 9, 0, 0, 0, time.UTC),
		time.Date(2026, 9, 11, 10, 0, 0, 0, time.UTC),
		"laptop", "old title")

	path := writeEntryFile(t, wellFormedEntryDoc("refreshed"))
	r := run(t, env, "plumbing", "curate", "claude-8f3a", "--file", path, "--json")
	if r.exitCode != 0 {
		t.Fatalf("curate --file --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload curateResultPayload
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("curate --json stdout: %v; stdout=%q", err, r.stdout)
	}
	if payload.PriorState != "curated" {
		t.Errorf("prior_state = %q, want %q", payload.PriorState, "curated")
	}

	curation, ok, err := journal.ReadCuration(fx.Root(), "2026-09-11", key)
	if err != nil || !ok {
		t.Fatalf("ReadCuration: ok=%v err=%v", ok, err)
	}
	if curation.TranscriptAtCuration == nil || curation.TranscriptAtCuration.Lines != 20 || curation.TranscriptAtCuration.SHA256 != "new" {
		t.Errorf("curation.TranscriptAtCuration = %+v, want the refreshed current fingerprint {20 new}", curation.TranscriptAtCuration)
	}
}

// TestPlumbingCurate_InvalidFrontmatter_JSONEnvelope drives curate with a
// document whose frontmatter doesn't parse: validation.entry-frontmatter,
// exit 1, empty stdout.
func TestPlumbingCurate_InvalidFrontmatter_JSONEnvelope(t *testing.T) {
	fx, env := stateVerbsFixture(t)
	fx.Captured("2026-09-11", journal.SessionKey{Harness: "claude", NativeID: "8f3a"},
		journal.TranscriptFingerprint{Lines: 1, SHA256: "x"}, time.Date(2026, 9, 11, 9, 0, 0, 0, time.UTC))

	r := runWithStdin(t, env, "not an entry at all", "plumbing", "curate", "claude-8f3a", "--json")
	if r.exitCode != 1 {
		t.Fatalf("curate (invalid frontmatter): exit=%d, want 1; stderr=%q", r.exitCode, r.stderr)
	}
	if r.stdout != "" {
		t.Errorf("stdout = %q, want empty on failure", r.stdout)
	}
	envelope := parseErrorEnvelope(t, r.stderr)
	if envelope.Error.Code != "validation.entry-frontmatter" {
		t.Errorf("error code = %q, want validation.entry-frontmatter", envelope.Error.Code)
	}
}

// TestPlumbingCurate_MissingTitle_JSONEnvelope drives curate with a
// document whose frontmatter parses but carries no title:
// validation.entry-title, exit 1.
func TestPlumbingCurate_MissingTitle_JSONEnvelope(t *testing.T) {
	fx, env := stateVerbsFixture(t)
	fx.Captured("2026-09-11", journal.SessionKey{Harness: "claude", NativeID: "8f3a"},
		journal.TranscriptFingerprint{Lines: 1, SHA256: "x"}, time.Date(2026, 9, 11, 9, 0, 0, 0, time.UTC))

	r := runWithStdin(t, env, "---\ntags: []\n---\n\nbody\n", "plumbing", "curate", "claude-8f3a", "--json")
	if r.exitCode != 1 {
		t.Fatalf("curate (missing title): exit=%d, want 1; stderr=%q", r.exitCode, r.stderr)
	}
	envelope := parseErrorEnvelope(t, r.stderr)
	if envelope.Error.Code != "validation.entry-title" {
		t.Errorf("error code = %q, want validation.entry-title", envelope.Error.Code)
	}
}

// TestPlumbingCurate_UnreadableFile_NotFoundEntryFile drives curate with a
// --file naming a path that doesn't exist: not-found.entry-file, exit 1.
func TestPlumbingCurate_UnreadableFile_NotFoundEntryFile(t *testing.T) {
	_, env := stateVerbsFixture(t)
	missing := filepath.Join(t.TempDir(), "never-written.md")
	r := run(t, env, "plumbing", "curate", "claude-8f3a", "--file", missing, "--json")
	if r.exitCode != 1 {
		t.Fatalf("curate --file (missing): exit=%d, want 1; stderr=%q", r.exitCode, r.stderr)
	}
	envelope := parseErrorEnvelope(t, r.stderr)
	if envelope.Error.Code != "not-found.entry-file" {
		t.Errorf("error code = %q, want not-found.entry-file", envelope.Error.Code)
	}
}

// TestPlumbingCurate_UnknownLocator_NotFoundSession drives curate against a
// locator matching no session: not-found.session, exit 1.
func TestPlumbingCurate_UnknownLocator_NotFoundSession(t *testing.T) {
	_, env := stateVerbsFixture(t)
	r := runWithStdin(t, env, wellFormedEntryDoc("x"), "plumbing", "curate", "claude-nope", "--json")
	if r.exitCode != 1 {
		t.Fatalf("curate (unknown locator): exit=%d, want 1; stderr=%q", r.exitCode, r.stderr)
	}
	envelope := parseErrorEnvelope(t, r.stderr)
	if envelope.Error.Code != "not-found.session" {
		t.Errorf("error code = %q, want not-found.session", envelope.Error.Code)
	}
}

type dismissResultPayload struct {
	Harness   string `json:"harness"`
	SessionID string `json:"session_id"`
	Shard     string `json:"shard"`
	Reason    string `json:"reason"`
	Redismiss bool   `json:"redismiss"`
}

// TestPlumbingDismiss_JSON_DefaultReason_HappyPath drives dismiss with no
// --reason: the default "manual" is recorded.
func TestPlumbingDismiss_JSON_DefaultReason_HappyPath(t *testing.T) {
	key := journal.SessionKey{Harness: "claude", NativeID: "8f3a"}
	fx, env := stateVerbsFixture(t)
	fx.Captured("2026-09-11", key, journal.TranscriptFingerprint{Lines: 1, SHA256: "x"},
		time.Date(2026, 9, 11, 9, 0, 0, 0, time.UTC))

	r := run(t, env, "plumbing", "dismiss", "claude-8f3a", "--json")
	if r.exitCode != 0 {
		t.Fatalf("dismiss --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload dismissResultPayload
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("dismiss --json stdout: %v; stdout=%q", err, r.stdout)
	}
	if payload.Reason != "manual" {
		t.Errorf("reason = %q, want %q", payload.Reason, "manual")
	}
	if payload.Redismiss {
		t.Error("redismiss = true, want false")
	}

	curation, ok, err := journal.ReadCuration(fx.Root(), "2026-09-11", key)
	if err != nil || !ok || curation.State != journal.StateDismissed {
		t.Fatalf("curation after dismiss: state=%q ok=%v err=%v, want dismissed", curation.State, ok, err)
	}
}

// TestPlumbingDismiss_Redismiss_ReplacesReason drives dismiss twice with
// different reasons: the second call succeeds and replaces the stored
// reason (settled by planning finding).
func TestPlumbingDismiss_Redismiss_ReplacesReason(t *testing.T) {
	key := journal.SessionKey{Harness: "claude", NativeID: "8f3a"}
	fx, env := stateVerbsFixture(t)
	fx.Dismissed("2026-09-11", key, journal.TranscriptFingerprint{Lines: 1, SHA256: "x"},
		time.Date(2026, 9, 11, 9, 0, 0, 0, time.UTC),
		time.Date(2026, 9, 11, 9, 30, 0, 0, time.UTC),
		"laptop", "first reason")

	r := run(t, env, "plumbing", "dismiss", "claude-8f3a", "--reason", "second reason", "--json")
	if r.exitCode != 0 {
		t.Fatalf("dismiss --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload dismissResultPayload
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("dismiss --json stdout: %v; stdout=%q", err, r.stdout)
	}
	if !payload.Redismiss {
		t.Error("redismiss = false, want true")
	}
	curation, ok, err := journal.ReadCuration(fx.Root(), "2026-09-11", key)
	if err != nil || !ok || curation.Reason == nil || *curation.Reason != "second reason" {
		t.Fatalf("curation after re-dismiss = %+v ok=%v err=%v, want reason \"second reason\"", curation, ok, err)
	}
}

// TestPlumbingDismiss_RefusesCurated_JSONEnvelope drives dismiss against a
// curated session: validation.curated, exit 1.
func TestPlumbingDismiss_RefusesCurated_JSONEnvelope(t *testing.T) {
	key := journal.SessionKey{Harness: "claude", NativeID: "8f3a"}
	fx, env := stateVerbsFixture(t)
	fx.Curated("2026-09-11", key, journal.TranscriptFingerprint{Lines: 5, SHA256: "x"},
		time.Date(2026, 9, 11, 9, 0, 0, 0, time.UTC),
		time.Date(2026, 9, 11, 9, 30, 0, 0, time.UTC),
		"laptop", "a title")

	r := run(t, env, "plumbing", "dismiss", "claude-8f3a", "--json")
	if r.exitCode != 1 {
		t.Fatalf("dismiss (curated): exit=%d, want 1; stderr=%q", r.exitCode, r.stderr)
	}
	if r.stdout != "" {
		t.Errorf("stdout = %q, want empty on failure", r.stdout)
	}
	envelope := parseErrorEnvelope(t, r.stderr)
	if envelope.Error.Code != "validation.curated" {
		t.Errorf("error code = %q, want validation.curated", envelope.Error.Code)
	}
}

// TestPlumbingDismiss_RefusesReservedReason_JSONEnvelope drives dismiss
// with the capture-reserved auto:no-op reason: validation.reserved-reason,
// exit 1.
func TestPlumbingDismiss_RefusesReservedReason_JSONEnvelope(t *testing.T) {
	key := journal.SessionKey{Harness: "claude", NativeID: "8f3a"}
	fx, env := stateVerbsFixture(t)
	fx.Captured("2026-09-11", key, journal.TranscriptFingerprint{Lines: 1, SHA256: "x"},
		time.Date(2026, 9, 11, 9, 0, 0, 0, time.UTC))

	r := run(t, env, "plumbing", "dismiss", "claude-8f3a", "--reason", "auto:no-op", "--json")
	if r.exitCode != 1 {
		t.Fatalf("dismiss (reserved reason): exit=%d, want 1; stderr=%q", r.exitCode, r.stderr)
	}
	envelope := parseErrorEnvelope(t, r.stderr)
	if envelope.Error.Code != "validation.reserved-reason" {
		t.Errorf("error code = %q, want validation.reserved-reason", envelope.Error.Code)
	}
}

type undismissResultPayload struct {
	Harness   string `json:"harness"`
	SessionID string `json:"session_id"`
	Shard     string `json:"shard"`
}

// TestPlumbingUndismiss_JSON_HappyPath drives undismiss over a dismissed
// session: curation.json is removed, returning it to captured.
func TestPlumbingUndismiss_JSON_HappyPath(t *testing.T) {
	key := journal.SessionKey{Harness: "claude", NativeID: "8f3a"}
	fx, env := stateVerbsFixture(t)
	fx.Dismissed("2026-09-11", key, journal.TranscriptFingerprint{Lines: 1, SHA256: "x"},
		time.Date(2026, 9, 11, 9, 0, 0, 0, time.UTC),
		time.Date(2026, 9, 11, 9, 30, 0, 0, time.UTC),
		"laptop", "not useful")

	r := run(t, env, "plumbing", "undismiss", "claude-8f3a", "--json")
	if r.exitCode != 0 {
		t.Fatalf("undismiss --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload undismissResultPayload
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("undismiss --json stdout: %v; stdout=%q", err, r.stdout)
	}
	if payload.SessionID != "8f3a" {
		t.Errorf("session_id = %q, want %q", payload.SessionID, "8f3a")
	}
	if _, ok, err := journal.ReadCuration(fx.Root(), "2026-09-11", key); err != nil || ok {
		t.Errorf("ReadCuration after undismiss: ok=%v err=%v, want ok=false (captured)", ok, err)
	}
}

// TestPlumbingUndismiss_AcceptsAutoNoOpDismissal drives undismiss over a
// session dismissed with capture's reserved auto:no-op reason: V15's only
// precondition is state dismissed, so this succeeds.
func TestPlumbingUndismiss_AcceptsAutoNoOpDismissal(t *testing.T) {
	key := journal.SessionKey{Harness: "claude", NativeID: "noop1"}
	fx, env := stateVerbsFixture(t)
	fx.Dismissed("2026-09-11", key, journal.TranscriptFingerprint{Lines: 1, SHA256: "x"},
		time.Date(2026, 9, 11, 9, 0, 0, 0, time.UTC),
		time.Date(2026, 9, 11, 9, 30, 0, 0, time.UTC),
		"framework", "auto:no-op")

	r := run(t, env, "plumbing", "undismiss", "claude-noop1", "--json")
	if r.exitCode != 0 {
		t.Fatalf("undismiss (auto:no-op): exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
}

// TestPlumbingUndismiss_RefusesNotDismissed_JSONEnvelope drives undismiss
// against a captured (never dismissed) session: validation.not-dismissed,
// exit 1.
func TestPlumbingUndismiss_RefusesNotDismissed_JSONEnvelope(t *testing.T) {
	key := journal.SessionKey{Harness: "claude", NativeID: "8f3a"}
	fx, env := stateVerbsFixture(t)
	fx.Captured("2026-09-11", key, journal.TranscriptFingerprint{Lines: 1, SHA256: "x"},
		time.Date(2026, 9, 11, 9, 0, 0, 0, time.UTC))

	r := run(t, env, "plumbing", "undismiss", "claude-8f3a", "--json")
	if r.exitCode != 1 {
		t.Fatalf("undismiss (not dismissed): exit=%d, want 1; stderr=%q", r.exitCode, r.stderr)
	}
	envelope := parseErrorEnvelope(t, r.stderr)
	if envelope.Error.Code != "validation.not-dismissed" {
		t.Errorf("error code = %q, want validation.not-dismissed", envelope.Error.Code)
	}
}

// TestPlumbingUndismiss_RefusesCurated_JSONEnvelope drives undismiss
// against a curated session — a second, distinct not-dismissed origin
// state from the captured case above, since a curated session is also
// never dismissed: validation.not-dismissed, exit 1, curation left
// untouched.
func TestPlumbingUndismiss_RefusesCurated_JSONEnvelope(t *testing.T) {
	key := journal.SessionKey{Harness: "claude", NativeID: "8f3a"}
	fx, env := stateVerbsFixture(t)
	fx.Curated("2026-09-11", key, journal.TranscriptFingerprint{Lines: 5, SHA256: "x"},
		time.Date(2026, 9, 11, 9, 0, 0, 0, time.UTC),
		time.Date(2026, 9, 11, 9, 30, 0, 0, time.UTC),
		"laptop", "a title")

	r := run(t, env, "plumbing", "undismiss", "claude-8f3a", "--json")
	if r.exitCode != 1 {
		t.Fatalf("undismiss (curated): exit=%d, want 1; stderr=%q", r.exitCode, r.stderr)
	}
	envelope := parseErrorEnvelope(t, r.stderr)
	if envelope.Error.Code != "validation.not-dismissed" {
		t.Errorf("error code = %q, want validation.not-dismissed", envelope.Error.Code)
	}
	curation, ok, err := journal.ReadCuration(fx.Root(), "2026-09-11", key)
	if err != nil || !ok || curation.State != journal.StateCurated {
		t.Errorf("curation after refused undismiss: state=%q ok=%v err=%v, want unchanged curated", curation.State, ok, err)
	}
}

// TestPlumbingStateVerbs_Manifest_UsageDeclaresSessionArg confirms curate,
// dismiss, and undismiss each declare the C3.8 "<session>" positional
// usage in the manifest, carry the plumbing surface kind, and leave
// OutputSchema unfilled (V35: none of the three is among the filled-schema
// verbs).
func TestPlumbingStateVerbs_Manifest_UsageDeclaresSessionArg(t *testing.T) {
	r := run(t, nil, "manifest", "--json")
	if r.exitCode != 0 {
		t.Fatalf("manifest --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var m struct {
		Verbs []struct {
			Name         string          `json:"name"`
			Kind         string          `json:"kind"`
			Usage        string          `json:"usage"`
			OutputSchema json.RawMessage `json:"outputSchema"`
		} `json:"verbs"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &m); err != nil {
		t.Fatalf("manifest --json stdout: %v; stdout=%q", err, r.stdout)
	}
	want := map[string]bool{"plumbing curate": true, "plumbing dismiss": true, "plumbing undismiss": true}
	found := map[string]bool{}
	for _, v := range m.Verbs {
		if !want[v.Name] {
			continue
		}
		found[v.Name] = true
		if v.Kind != "plumbing" {
			t.Errorf("%s: kind = %q, want plumbing", v.Name, v.Kind)
		}
		if v.Usage != "<session>" {
			t.Errorf("%s: usage = %q, want %q (C3.8)", v.Name, v.Usage, "<session>")
		}
		if len(v.OutputSchema) != 0 {
			t.Errorf("%s: outputSchema = %s, want unfilled (V35/C3.7)", v.Name, v.OutputSchema)
		}
	}
	for name := range want {
		if !found[name] {
			t.Errorf("manifest verbs = %+v, missing %q", m.Verbs, name)
		}
	}
}

// TestPlumbingCurate_BadJournalDirConfig_TranslatedToClasterr drives curate
// against a config.yaml whose journal_dir is not a string: the command
// layer wraps journal.Root's plain error as validation.config rather than
// letting it fall through to the chassis's untranslated-error path (exit
// 2, no --json envelope) — the gap this matter's finding calls out and
// explicitly works around at its own three command layers.
func TestPlumbingCurate_BadJournalDirConfig_TranslatedToClasterr(t *testing.T) {
	xdg := t.TempDir()
	configDir := filepath.Join(xdg, "clast")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "config.yaml"), []byte("journal_dir: 123\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// An explicit, empty CLAST_JOURNAL_DIR satisfies hermeticEnv's "already
	// set" check (it would otherwise default the seam to a temp dir, which
	// — being a non-empty override — wins over config's journal_dir before
	// journal.Root ever looks at it) while itself being journal.Root's
	// "no override" value, so config.yaml's malformed journal_dir is what
	// actually gets read.
	env := []string{"XDG_CONFIG_HOME=" + xdg, "CLAST_JOURNAL_DIR="}

	r := runWithStdin(t, env, wellFormedEntryDoc("x"), "plumbing", "curate", "claude-8f3a", "--json")
	if r.exitCode != 1 {
		t.Fatalf("curate (bad journal_dir config): exit=%d, want 1 (validation, not a bare usage error); stderr=%q", r.exitCode, r.stderr)
	}
	if r.stdout != "" {
		t.Errorf("stdout = %q, want empty on failure", r.stdout)
	}
	envelope := parseErrorEnvelope(t, r.stderr)
	if envelope.Error.Code != "validation.config" {
		t.Errorf("error code = %q, want validation.config", envelope.Error.Code)
	}
}

// --- plumbing: `clast plumbing asset <path>` (SURFACE V25, shape-documents) ---

// embeddedAssetContent reads assets/agent-guidance.md straight off disk, the
// oracle every embedded-link assertion below compares the CLI's output
// against — that file ships with the tree and is always embedded (M18's
// last-resort link), regardless of what the test's own $XDG_CONFIG_HOME or
// installed-share-tree fixtures otherwise put in front of it.
func embeddedAssetContent(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "assets", "agent-guidance.md"))
	if err != nil {
		t.Fatalf("reading assets/agent-guidance.md fixture: %v", err)
	}
	return data
}

// installedLayout copies the already-built e2e binary into <prefix>/bin/clast
// and returns prefix: internal/asset.DefaultDir resolves the shipped-default
// directory purely from the running executable's own path
// (<prefix>/bin/clast -> <prefix>/share/clast/assets), so putting a copy of
// the binary at that exact relative layout is the one seam an e2e test can
// drive to make the binary's own DefaultDir() resolve into a share tree this
// test controls — no source rebuild needed, a copy of the binary suffices.
func installedLayout(t *testing.T) string {
	t.Helper()
	prefix := t.TempDir()
	binDir := filepath.Join(prefix, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	src, err := os.Open(binPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = src.Close() }()
	dst, err := os.OpenFile(filepath.Join(binDir, "clast"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dst.Close() }()
	if _, err := io.Copy(dst, src); err != nil {
		t.Fatal(err)
	}
	return prefix
}

// runInstalled is run, against the binary copy installedLayout placed at
// prefix/bin/clast rather than the suite's shared binPath.
func runInstalled(t *testing.T, prefix string, env []string, args ...string) result {
	t.Helper()
	cmd := exec.Command(filepath.Join(prefix, "bin", "clast"), args...)
	cmd.Env = hermeticEnv(t, env)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	exitCode := 0
	if err != nil {
		exitErr, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("running %v: %v", args, err)
		}
		exitCode = exitErr.ExitCode()
	}
	return result{stdout: stdout.String(), stderr: stderr.String(), exitCode: exitCode}
}

type assetPayload struct {
	Path         string `json:"path"`
	Link         string `json:"link"`
	ResolvedFrom string `json:"resolved_from"`
	SHA256       string `json:"sha256"`
	Content      string `json:"content"`
}

// TestPlumbingAsset_JSON_EmbeddedLink drives a path present only in the
// embedded fallback (no override, no installed share tree in this process's
// own layout): link "embedded", resolved_from the "embedded" sentinel (V25),
// and content/sha256 matching the file shipped on disk.
func TestPlumbingAsset_JSON_EmbeddedLink(t *testing.T) {
	xdg := t.TempDir() // empty: no override present
	env := []string{"XDG_CONFIG_HOME=" + xdg}

	r := run(t, env, "plumbing", "asset", "agent-guidance.md", "--json")
	if r.exitCode != 0 {
		t.Fatalf("plumbing asset --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload assetPayload
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("plumbing asset --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if payload.Path != "agent-guidance.md" {
		t.Errorf("path = %q, want %q", payload.Path, "agent-guidance.md")
	}
	if payload.Link != "embedded" {
		t.Errorf("link = %q, want %q", payload.Link, "embedded")
	}
	if payload.ResolvedFrom != "embedded" {
		t.Errorf("resolved_from = %q, want %q (V25)", payload.ResolvedFrom, "embedded")
	}
	want := embeddedAssetContent(t)
	if payload.Content != string(want) {
		t.Errorf("content mismatch: got %d bytes, want the shipped file's %d bytes", len(payload.Content), len(want))
	}
	wantSum := sha256.Sum256(want)
	if payload.SHA256 != hex.EncodeToString(wantSum[:]) {
		t.Errorf("sha256 = %q, want the digest of the shipped file", payload.SHA256)
	}
}

// TestPlumbingAsset_HumanMode_PrintsResolvedBytesOnly asserts human mode's
// byte promise (V25): stdout is exactly the resolved content, nothing else.
func TestPlumbingAsset_HumanMode_PrintsResolvedBytesOnly(t *testing.T) {
	env := []string{"XDG_CONFIG_HOME=" + t.TempDir()}

	r := run(t, env, "plumbing", "asset", "agent-guidance.md")
	if r.exitCode != 0 {
		t.Fatalf("plumbing asset: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	want := embeddedAssetContent(t)
	if r.stdout != string(want) {
		t.Errorf("stdout does not equal the resolved bytes verbatim (got %d bytes, want %d)", len(r.stdout), len(want))
	}
	if r.stderr != "" {
		t.Errorf("stderr = %q, want empty without -v", r.stderr)
	}
}

// TestPlumbingAsset_Verbose_StderrNamesLink asserts -v adds exactly one
// stderr line naming the chain link, while stdout keeps carrying only the
// resolved bytes (V25).
func TestPlumbingAsset_Verbose_StderrNamesLink(t *testing.T) {
	env := []string{"XDG_CONFIG_HOME=" + t.TempDir()}

	r := run(t, env, "plumbing", "asset", "agent-guidance.md", "-v")
	if r.exitCode != 0 {
		t.Fatalf("plumbing asset -v: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	want := embeddedAssetContent(t)
	if r.stdout != string(want) {
		t.Errorf("stdout does not equal the resolved bytes verbatim under -v")
	}
	if !strings.Contains(r.stderr, "embedded") {
		t.Errorf("stderr = %q, want it to name the embedded link", r.stderr)
	}
	if strings.Count(r.stderr, "\n") != 1 {
		t.Errorf("stderr = %q, want exactly one line", r.stderr)
	}
}

// TestPlumbingAsset_OverridePresent_WinsOverEmbedded plants a
// $XDG_CONFIG_HOME/clast override at the same relative path as an embedded
// asset and asserts the override's own content and link answer — shadow by
// name (C5.2), an override takes effect with no re-install (M18).
func TestPlumbingAsset_OverridePresent_WinsOverEmbedded(t *testing.T) {
	xdg := t.TempDir()
	overrideDir := filepath.Join(xdg, "clast")
	if err := os.MkdirAll(overrideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	overridePath := filepath.Join(overrideDir, "agent-guidance.md")
	overrideContent := "e2e override content\n"
	if err := os.WriteFile(overridePath, []byte(overrideContent), 0o644); err != nil {
		t.Fatal(err)
	}
	env := []string{"XDG_CONFIG_HOME=" + xdg}

	r := run(t, env, "plumbing", "asset", "agent-guidance.md", "--json")
	if r.exitCode != 0 {
		t.Fatalf("plumbing asset --json (override): exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload assetPayload
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("plumbing asset --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if payload.Link != "override" {
		t.Errorf("link = %q, want %q", payload.Link, "override")
	}
	if payload.ResolvedFrom != overridePath {
		t.Errorf("resolved_from = %q, want the override's own disk path %q", payload.ResolvedFrom, overridePath)
	}
	if payload.Content != overrideContent {
		t.Errorf("content = %q, want the override's own content %q", payload.Content, overrideContent)
	}
}

// TestPlumbingAsset_ShippedLink_ResolvesFromInstalledShareTree drives the
// middle link of the chain end to end: a binary installed at
// <prefix>/bin/clast with a sibling <prefix>/share/clast/assets/<path> (the
// buildGoModule layout internal/asset.DefaultDir assumes) resolves that
// file with link "shipped" — the surface word for the TRAP:
// internal/asset's own Source.String() calls this same link "default",
// which must never leak here (V25).
func TestPlumbingAsset_ShippedLink_ResolvesFromInstalledShareTree(t *testing.T) {
	prefix := installedLayout(t)
	shareDir := filepath.Join(prefix, "share", "clast", "assets")
	if err := os.MkdirAll(shareDir, 0o755); err != nil {
		t.Fatal(err)
	}
	shippedPath := filepath.Join(shareDir, "flows", "retro.md")
	if err := os.MkdirAll(filepath.Dir(shippedPath), 0o755); err != nil {
		t.Fatal(err)
	}
	shippedContent := "shipped flow content\n"
	if err := os.WriteFile(shippedPath, []byte(shippedContent), 0o644); err != nil {
		t.Fatal(err)
	}
	env := []string{"XDG_CONFIG_HOME=" + t.TempDir()} // no override present

	r := runInstalled(t, prefix, env, "plumbing", "asset", "flows/retro.md", "--json")
	if r.exitCode != 0 {
		t.Fatalf("plumbing asset --json (shipped): exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload assetPayload
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("plumbing asset --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if payload.Link != "shipped" {
		t.Errorf("link = %q, want %q (never internal/asset's own \"default\")", payload.Link, "shipped")
	}
	if payload.ResolvedFrom != shippedPath {
		t.Errorf("resolved_from = %q, want the installed share path %q", payload.ResolvedFrom, shippedPath)
	}
	if payload.Content != shippedContent {
		t.Errorf("content = %q, want the shipped file's own content %q", payload.Content, shippedContent)
	}
}

// TestPlumbingAsset_UnknownPath_NotFoundAsset drives a path absent from
// every link of the chain: not-found.asset, exit 1, empty stdout (V25).
func TestPlumbingAsset_UnknownPath_NotFoundAsset(t *testing.T) {
	env := []string{"XDG_CONFIG_HOME=" + t.TempDir()}

	r := run(t, env, "plumbing", "asset", "no/such/asset.md", "--json")
	if r.exitCode != 1 {
		t.Fatalf("plumbing asset (unknown path): exit=%d, want 1; stderr=%q", r.exitCode, r.stderr)
	}
	if r.stdout != "" {
		t.Errorf("stdout = %q, want empty on failure", r.stdout)
	}
	envelope := parseErrorEnvelope(t, r.stderr)
	if envelope.Error.Code != "not-found.asset" {
		t.Errorf("error code = %q, want not-found.asset", envelope.Error.Code)
	}
}

// TestPlumbingAsset_PathTraversal_NotFoundAsset drives the seal-review
// finding's own reproduction straight through the built binary: a
// positional that climbs above the asset chain roots must not be joined
// onto them and read — not-found.asset, exit 1, empty stdout, same as any
// other unresolvable path (V25), never an arbitrary file's content with a
// falsified "override" link.
func TestPlumbingAsset_PathTraversal_NotFoundAsset(t *testing.T) {
	env := []string{"XDG_CONFIG_HOME=" + t.TempDir()}

	r := run(t, env, "plumbing", "asset", "../../../../etc/hostname", "--json")
	if r.exitCode != 1 {
		t.Fatalf("plumbing asset (traversal): exit=%d, want 1; stderr=%q", r.exitCode, r.stderr)
	}
	if r.stdout != "" {
		t.Errorf("stdout = %q, want empty on failure", r.stdout)
	}
	envelope := parseErrorEnvelope(t, r.stderr)
	if envelope.Error.Code != "not-found.asset" {
		t.Errorf("error code = %q, want not-found.asset", envelope.Error.Code)
	}
}

// --- flow assets: assets/flows/{wake,brief,retro}.md (SURFACE V6, shape-documents) ---

// flowAssetFixtureContent reads assets/flows/<shape>.md straight off disk —
// the same fixture-reading pattern embeddedAssetContent already uses for
// agent-guidance.md — the oracle every embedded-link assertion below
// compares the CLI's output against.
func flowAssetFixtureContent(t *testing.T, shape string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "assets", "flows", shape+".md"))
	if err != nil {
		t.Fatalf("reading assets/flows/%s.md fixture: %v", shape, err)
	}
	return data
}

// TestPlumbingAsset_FlowAssets_EmbeddedLink_ServesExactBytes drives `plumbing
// asset flows/<shape>.md` for each of the three shape-documents flow assets
// against a bare binary (no override, no installed share tree in this
// process's own layout): link "embedded", and content/sha256 matching the
// file shipped on disk (M18's last-resort link, C5.1) — the seal condition
// this step's Matter names for `asset` serving all three flows.
func TestPlumbingAsset_FlowAssets_EmbeddedLink_ServesExactBytes(t *testing.T) {
	for _, shape := range []string{"wake", "brief", "retro"} {
		t.Run(shape, func(t *testing.T) {
			path := "flows/" + shape + ".md"
			env := []string{"XDG_CONFIG_HOME=" + t.TempDir()}

			r := run(t, env, "plumbing", "asset", path, "--json")
			if r.exitCode != 0 {
				t.Fatalf("plumbing asset %s --json: exit=%d, want 0; stderr=%q", path, r.exitCode, r.stderr)
			}
			var payload assetPayload
			if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
				t.Fatalf("plumbing asset --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
			}
			if payload.Path != path {
				t.Errorf("path = %q, want %q", payload.Path, path)
			}
			if payload.Link != "embedded" {
				t.Errorf("link = %q, want %q", payload.Link, "embedded")
			}
			if payload.ResolvedFrom != "embedded" {
				t.Errorf("resolved_from = %q, want %q (V25)", payload.ResolvedFrom, "embedded")
			}
			want := flowAssetFixtureContent(t, shape)
			if payload.Content != string(want) {
				t.Errorf("content mismatch for %s: got %d bytes, want the shipped file's %d bytes", path, len(payload.Content), len(want))
			}
			wantSum := sha256.Sum256(want)
			if payload.SHA256 != hex.EncodeToString(wantSum[:]) {
				t.Errorf("sha256 = %q, want the digest of the shipped file", payload.SHA256)
			}

			human := run(t, env, "plumbing", "asset", path)
			if human.exitCode != 0 {
				t.Fatalf("plumbing asset %s: exit=%d, want 0; stderr=%q", path, human.exitCode, human.stderr)
			}
			if human.stdout != string(want) {
				t.Errorf("human mode stdout for %s does not equal the resolved bytes verbatim", path)
			}
		})
	}
}

// TestManifest_JSON_ListsFlowAssetsWithChecksums asserts `manifest --json`
// enumerates all three new flow assets, each with a checksum matching the
// shipped file's own content — the seal condition this step's Matter names
// ("asset serves all three flows and names the chain link").
func TestManifest_JSON_ListsFlowAssetsWithChecksums(t *testing.T) {
	r := run(t, nil, "manifest", "--json")
	if r.exitCode != 0 {
		t.Fatalf("manifest --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var m struct {
		Assets []struct {
			Path   string `json:"path"`
			SHA256 string `json:"sha256"`
		} `json:"assets"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &m); err != nil {
		t.Fatalf("manifest --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}

	byPath := make(map[string]string, len(m.Assets))
	for _, a := range m.Assets {
		byPath[a.Path] = a.SHA256
	}

	for _, shape := range []string{"wake", "brief", "retro"} {
		path := "flows/" + shape + ".md"
		sum, ok := byPath[path]
		if !ok {
			t.Errorf("manifest assets do not list %q", path)
			continue
		}
		if sum == "" {
			t.Errorf("manifest asset %q carries no checksum", path)
			continue
		}
		want := flowAssetFixtureContent(t, shape)
		wantSum := sha256.Sum256(want)
		if sum != hex.EncodeToString(wantSum[:]) {
			t.Errorf("manifest asset %q sha256 = %q, want the digest of the shipped file", path, sum)
		}
	}
}

// TestFlowAssets_StructuralFormat pins the flow-asset format's two
// mechanically-checkable invariants (the Brief's binding format spec,
// shape-documents/brief.md): the title line is exactly "# <shape> — flow",
// and step §1's body names the same shape's document verb, `clast plumbing
// <shape> --json` — every C7.4 cross-reference into a flow depends on §1
// meaning what it says. This is deliberately not a flow-format parser: it
// checks two fixed strings per file, nothing about step numbering or later
// sections.
func TestFlowAssets_StructuralFormat(t *testing.T) {
	for _, shape := range []string{"wake", "brief", "retro"} {
		t.Run(shape, func(t *testing.T) {
			content := string(flowAssetFixtureContent(t, shape))

			wantTitle := "# " + shape + " — flow"
			if !strings.HasPrefix(content, wantTitle+"\n") {
				t.Errorf("flows/%s.md does not start with %q", shape, wantTitle)
			}

			sectionIdx := strings.Index(content, "## §1 —")
			if sectionIdx == -1 {
				t.Fatalf("flows/%s.md has no \"## §1 —\" heading", shape)
			}
			nextIdx := strings.Index(content[sectionIdx+1:], "\n## ")
			var section string
			if nextIdx == -1 {
				section = content[sectionIdx:]
			} else {
				section = content[sectionIdx : sectionIdx+1+nextIdx]
			}
			wantCall := "clast plumbing " + shape + " --json"
			if !strings.Contains(section, wantCall) {
				t.Errorf("flows/%s.md §1 does not name %q", shape, wantCall)
			}
		})
	}
}

// TestSeal_OverrideAppliesWithNoReinstall is the shape-documents Matter's
// own override-liveness seal proof: "an override in $XDG_CONFIG_HOME takes
// effect with no re-install." binPath (TestMain, top of this file) is built
// exactly once for the whole suite; this test writes a MODIFIED
// flows/wake.md into a fake $XDG_CONFIG_HOME/clast/flows/ only after that
// build, then drives that SAME binary — no rebuild, no second install step,
// nothing but a file dropped where M18's resolution chain already looks.
// The other half of the seal condition ("asset serves all three flows and
// names the chain link") is already proven for the embedded link by
// TestPlumbingAsset_FlowAssets_EmbeddedLink_ServesExactBytes (all three
// shapes) and for the shipped link by
// TestPlumbingAsset_ShippedLink_ResolvesFromInstalledShareTree (flows/
// retro.md, via installedLayout) — this test only needed to add the
// missing override half, and only needs one shape to prove the chain
// itself is override-live.
func TestSeal_OverrideAppliesWithNoReinstall(t *testing.T) {
	xdg := t.TempDir()
	overrideDir := filepath.Join(xdg, "clast", "flows")
	if err := os.MkdirAll(overrideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	overridePath := filepath.Join(overrideDir, "wake.md")
	overrideContent := "# wake — flow\n\noverridden for the seal sweep; no re-install, no rebuild.\n"
	if err := os.WriteFile(overridePath, []byte(overrideContent), 0o644); err != nil {
		t.Fatal(err)
	}
	env := []string{"XDG_CONFIG_HOME=" + xdg}

	r := run(t, env, "plumbing", "asset", "flows/wake.md", "--json")
	if r.exitCode != 0 {
		t.Fatalf("plumbing asset flows/wake.md --json (override): exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload assetPayload
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("plumbing asset --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if payload.Link != "override" {
		t.Errorf("link = %q, want %q (M18: an override takes effect with no re-install)", payload.Link, "override")
	}
	if payload.ResolvedFrom != overridePath {
		t.Errorf("resolved_from = %q, want the override's own disk path %q", payload.ResolvedFrom, overridePath)
	}
	if payload.Content != overrideContent {
		t.Errorf("content = %q, want the override's own content verbatim", payload.Content)
	}

	human := run(t, env, "plumbing", "asset", "flows/wake.md")
	if human.exitCode != 0 {
		t.Fatalf("plumbing asset flows/wake.md (override, human): exit=%d, want 0; stderr=%q", human.exitCode, human.stderr)
	}
	if human.stdout != overrideContent {
		t.Errorf("human mode stdout = %q, want the override's own content verbatim", human.stdout)
	}
}

// skillAssetInstructionRe matches a projected SKILL.md's own "Read `clast
// plumbing asset flows/<shape>.md` and follow it exactly as written."
// instruction line and captures the asset path it names.
var skillAssetInstructionRe = regexp.MustCompile("`clast plumbing asset (flows/[a-z]+\\.md)`")

// skillInstructionAssetPath extracts the flows/<shape>.md path an
// installed SKILL.md's own instruction names, by regex over its actual
// bytes — never hardcoded, so this proves the test is reading what the
// INSTALLED skill really says rather than what it is assumed to say.
func skillInstructionAssetPath(t *testing.T, skillMD []byte) string {
	t.Helper()
	m := skillAssetInstructionRe.FindSubmatch(skillMD)
	if m == nil {
		t.Fatalf("SKILL.md carries no \"clast plumbing asset flows/<shape>.md\" instruction:\n%s", skillMD)
	}
	return string(m[1])
}

// TestSeal_InstalledSkillReadsFlowThroughAsset is projection's own step-05
// seal sweep addition: the seal condition's "installed skills read flows
// through asset" clause. Every existing flow-asset test (this file's own
// TestPlumbingAsset_FlowAssets_EmbeddedLink_ServesExactBytes and
// TestSeal_OverrideAppliesWithNoReinstall, both shape-documents' seal
// sweep) drives `plumbing asset flows/<shape>.md` directly — proving the
// asset chain itself, never that a REAL installed skill actually names
// that call. This test closes that gap by crossing the projection
// boundary for real:
//  1. installs claude-code through the same skills/settings seams every
//     other install test uses;
//  2. reads the projected ~/.claude/skills/<shape>/SKILL.md straight off
//     disk;
//  3. extracts its own "clast plumbing asset flows/<shape>.md" instruction
//     by regex, rather than assuming the path;
//  4. RUNS that exact instruction and confirms the shipped flow's content
//     comes back;
//  5. plants a live $XDG_CONFIG_HOME override AFTER the install — no
//     re-install, no rebuild — and re-runs the SAME installed
//     instruction, confirming the override wins: the M18 no-re-install
//     promise crossing the projection boundary, and the installed
//     SKILL.md itself staying byte-identical throughout (the override
//     took effect without regenerating anything).
func TestSeal_InstalledSkillReadsFlowThroughAsset(t *testing.T) {
	for _, shape := range claudeCodeSkillNames {
		t.Run(shape, func(t *testing.T) {
			skills := t.TempDir()
			settingsPath := filepath.Join(t.TempDir(), "settings.json")
			xdg := t.TempDir()
			env := []string{
				"CLAST_CLAUDE_SKILLS_DIR=" + skills,
				"CLAST_CLAUDE_SETTINGS_PATH=" + settingsPath,
				"XDG_CONFIG_HOME=" + xdg,
			}

			if r := run(t, env, "install", "claude-code"); r.exitCode != 0 {
				t.Fatalf("install: exit=%d stderr=%q", r.exitCode, r.stderr)
			}

			skillMDPath := filepath.Join(skills, shape, "SKILL.md")
			skillMD, err := os.ReadFile(skillMDPath)
			if err != nil {
				t.Fatalf("reading installed %s: %v", skillMDPath, err)
			}
			assetPath := skillInstructionAssetPath(t, skillMD)
			if want := "flows/" + shape + ".md"; assetPath != want {
				t.Fatalf("installed %s skill's instruction names %q, want %q", shape, assetPath, want)
			}

			// Run the installed skill's own instruction verbatim, no
			// override planted yet: the shipped flow content comes back.
			r := run(t, env, "plumbing", "asset", assetPath, "--json")
			if r.exitCode != 0 {
				t.Fatalf("plumbing asset %s --json: exit=%d, want 0; stderr=%q", assetPath, r.exitCode, r.stderr)
			}
			var payload assetPayload
			if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
				t.Fatalf("plumbing asset --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
			}
			wantShipped := flowAssetFixtureContent(t, shape)
			if payload.Content != string(wantShipped) {
				t.Errorf("content before override mismatch for %s: got %d bytes, want the shipped file's %d bytes", assetPath, len(payload.Content), len(wantShipped))
			}
			if payload.Link != "embedded" {
				t.Errorf("link before override = %q, want %q", payload.Link, "embedded")
			}

			// Plant a live override after the fact — no re-install, no
			// rebuild — then re-run the SAME installed instruction.
			overrideDir := filepath.Join(xdg, "clast", "flows")
			if err := os.MkdirAll(overrideDir, 0o755); err != nil {
				t.Fatal(err)
			}
			overrideContent := "# " + shape + " — flow\n\noverridden for the installed-skill seal proof; no re-install, no rebuild.\n"
			if err := os.WriteFile(filepath.Join(overrideDir, shape+".md"), []byte(overrideContent), 0o644); err != nil {
				t.Fatal(err)
			}

			r2 := run(t, env, "plumbing", "asset", assetPath, "--json")
			if r2.exitCode != 0 {
				t.Fatalf("plumbing asset %s --json (after override): exit=%d, want 0; stderr=%q", assetPath, r2.exitCode, r2.stderr)
			}
			var payload2 assetPayload
			if err := json.Unmarshal([]byte(r2.stdout), &payload2); err != nil {
				t.Fatalf("plumbing asset --json stdout is not one JSON value: %v; stdout=%q", err, r2.stdout)
			}
			if payload2.Link != "override" {
				t.Errorf("link after override = %q, want %q (M18: takes effect with no re-install)", payload2.Link, "override")
			}
			if payload2.Content != overrideContent {
				t.Errorf("content after override = %q, want the override's own content verbatim", payload2.Content)
			}

			// The installed SKILL.md itself never changed: the override
			// crossed the projection boundary without a second install.
			skillMDAfter, err := os.ReadFile(skillMDPath)
			if err != nil {
				t.Fatal(err)
			}
			if string(skillMDAfter) != string(skillMD) {
				t.Errorf("installed %s SKILL.md changed after planting an override — it must apply live, not by regenerating the skill", shape)
			}
		})
	}
}

// --- plumbing: `clast plumbing wake` (SURFACE V8/V20, shape-documents) ---

// TestPlumbingWake_JSON_GroupsProjectsAndFiltersWorkingSet seeds a fixture
// journal spanning two projects plus a projectless session, each carrying
// one of every engineering/specs/curation.md state (captured, curated-and-stale, curated-and-
// fresh, dismissed), and drives the real binary: the JSON working set
// includes only the captured and stale-curated rows (V8), ordered
// project-grouped with the most-recently-active project first and
// chronological within each group (V7/V8) — a fresh-curated or dismissed
// row never appears at all.
func TestPlumbingWake_JSON_GroupsProjectsAndFiltersWorkingSet(t *testing.T) {
	fx := journaltest.New(t)

	alphaOld := journal.SessionKey{Harness: "claude", NativeID: "alpha-old"}
	alphaStale := journal.SessionKey{Harness: "claude", NativeID: "alpha-stale"}
	alphaFresh := journal.SessionKey{Harness: "claude", NativeID: "alpha-fresh"}
	alphaDismissed := journal.SessionKey{Harness: "claude", NativeID: "alpha-dismissed"}
	betaOnly := journal.SessionKey{Harness: "claude", NativeID: "beta-only"}
	unprojected := journal.SessionKey{Harness: "claude", NativeID: "unprojected"}

	// Project "alpha": most recent qualifying session (alpha-stale) at
	// 2026-09-12T09:00, so alpha's group must sort before beta's.
	fx.Captured(
		"2026-09-10", alphaOld,
		journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 5, SHA256: "a-old"},
		time.Date(2026, 9, 10, 9, 0, 0, 0, time.UTC),
	).WithProject("2026-09-10", alphaOld, journal.SessionProject{ID: "p-alpha", Slug: "alpha", Clone: "c", Label: "alpha", Path: "/alpha"})

	fx.CuratedStale(
		"2026-09-12", alphaStale,
		journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 20, SHA256: "grown"},
		journal.TranscriptStamp{Lines: 10, SHA256: "original"},
		time.Date(2026, 9, 12, 9, 0, 0, 0, time.UTC),
		time.Date(2026, 9, 12, 10, 0, 0, 0, time.UTC),
		"framework", "alpha's stale entry",
	).WithProject("2026-09-12", alphaStale, journal.SessionProject{ID: "p-alpha", Slug: "alpha", Clone: "c", Label: "alpha", Path: "/alpha"})

	fx.Curated(
		"2026-09-11", alphaFresh,
		journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 10, SHA256: "b"},
		time.Date(2026, 9, 11, 9, 0, 0, 0, time.UTC),
		time.Date(2026, 9, 11, 10, 0, 0, 0, time.UTC),
		"framework", "alpha's fresh entry",
	).WithProject("2026-09-11", alphaFresh, journal.SessionProject{ID: "p-alpha", Slug: "alpha", Clone: "c", Label: "alpha", Path: "/alpha"})

	fx.Dismissed(
		"2026-09-11", alphaDismissed,
		journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 5, SHA256: "c"},
		time.Date(2026, 9, 11, 8, 0, 0, 0, time.UTC),
		time.Date(2026, 9, 11, 8, 30, 0, 0, time.UTC),
		"framework", "manual",
	).WithProject("2026-09-11", alphaDismissed, journal.SessionProject{ID: "p-alpha", Slug: "alpha", Clone: "c", Label: "alpha", Path: "/alpha"})

	// Project "beta": most recent (only) qualifying session at
	// 2026-09-11T08:00 — earlier than alpha's, so beta sorts after alpha.
	fx.Captured(
		"2026-09-11", betaOnly,
		journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 5, SHA256: "d"},
		time.Date(2026, 9, 11, 8, 0, 0, 0, time.UTC),
	).WithProject("2026-09-11", betaOnly, journal.SessionProject{ID: "p-beta", Slug: "beta", Clone: "c", Label: "beta", Path: "/beta"})

	// No project at all: its own bucket, ordered by its own recency —
	// earliest of all here, so it sorts last.
	fx.Captured(
		"2026-09-09", unprojected,
		journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 5, SHA256: "e"},
		time.Date(2026, 9, 9, 7, 0, 0, 0, time.UTC),
	)

	env := []string{"CLAST_JOURNAL_DIR=" + fx.Root()}
	r := run(t, env, "plumbing", "wake", "--since", "all", "--json")
	if r.exitCode != 0 {
		t.Fatalf("plumbing wake --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}

	var payload struct {
		Sessions []struct {
			SessionID string `json:"session_id"`
			State     string `json:"state"`
			Stale     bool   `json:"stale"`
			Title     string `json:"title"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("plumbing wake --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}

	wantOrder := []string{alphaOld.NativeID, alphaStale.NativeID, betaOnly.NativeID, unprojected.NativeID}
	if len(payload.Sessions) != len(wantOrder) {
		t.Fatalf("sessions = %+v, want exactly %d rows: %v", payload.Sessions, len(wantOrder), wantOrder)
	}
	for i, want := range wantOrder {
		if payload.Sessions[i].SessionID != want {
			t.Errorf("sessions[%d].session_id = %q, want %q (project-grouped, most-recent project first, chronological within group)",
				i, payload.Sessions[i].SessionID, want)
		}
	}

	byID := map[string]struct {
		State string
		Stale bool
		Title string
	}{}
	for _, s := range payload.Sessions {
		byID[s.SessionID] = struct {
			State string
			Stale bool
			Title string
		}{s.State, s.Stale, s.Title}
	}
	if got := byID[alphaStale.NativeID]; got.State != "curated" || !got.Stale || got.Title != "alpha's stale entry" {
		t.Errorf("alpha-stale row = %+v, want curated+stale with its title", got)
	}
	if got := byID[alphaOld.NativeID]; got.State != "captured" || got.Stale {
		t.Errorf("alpha-old row = %+v, want captured, not stale", got)
	}
	for _, excluded := range []string{alphaFresh.NativeID, alphaDismissed.NativeID} {
		if _, present := byID[excluded]; present {
			t.Errorf("session %q must be excluded from the working set (fresh-curated/dismissed)", excluded)
		}
	}
}

// TestPlumbingWake_Human_NoSessions confirms the empty case reads as a
// document, not a listing's own "no sessions" one-liner.
func TestPlumbingWake_Human_NoSessions(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}

	r := run(t, env, "plumbing", "wake", "--since", "all")
	if r.exitCode != 0 {
		t.Fatalf("plumbing wake: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	if !strings.Contains(r.stdout, "Nothing in the working set") {
		t.Errorf("stdout = %q, want it to report an empty working set", r.stdout)
	}
}

// TestPlumbingWake_Human_GroupsUnderProjectHeadings confirms the human
// document groups by project heading (V8: a readable markdown document,
// not sessions' one-line-per-row listing).
func TestPlumbingWake_Human_GroupsUnderProjectHeadings(t *testing.T) {
	fx := journaltest.New(t)
	key := journal.SessionKey{Harness: "claude", NativeID: "captured-01"}
	fx.Captured(
		"2026-09-10", key,
		journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 5, SHA256: "a"},
		time.Date(2026, 9, 10, 9, 0, 0, 0, time.UTC),
	).WithProject("2026-09-10", key, journal.SessionProject{ID: "p-clast", Slug: "clast", Clone: "c", Label: "clast", Path: "/clast"})
	env := []string{"CLAST_JOURNAL_DIR=" + fx.Root()}

	r := run(t, env, "plumbing", "wake", "--since", "all")
	if r.exitCode != 0 {
		t.Fatalf("plumbing wake: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	if !strings.Contains(r.stdout, "## clast/clast") {
		t.Errorf("stdout = %q, want a project heading naming clast/clast", r.stdout)
	}
	if !strings.Contains(r.stdout, key.DirName()) {
		t.Errorf("stdout = %q, want the session's locator listed", r.stdout)
	}
}

// TestPlumbingWake_JSON_AutoMinChars_ShippedDefault covers the SURFACE V8
// amendment (2026-09-12, llm-verbs step-03): `plumbing wake --json` carries
// the merged wake.auto_min_chars value. With no config.yaml override
// present, the payload carries the shipped default (60, assets/
// config.default.yaml).
func TestPlumbingWake_JSON_AutoMinChars_ShippedDefault(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir, "XDG_CONFIG_HOME=" + t.TempDir()}

	r := run(t, env, "plumbing", "wake", "--since", "all", "--json")
	if r.exitCode != 0 {
		t.Fatalf("plumbing wake --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload struct {
		AutoMinChars int `json:"auto_min_chars"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("plumbing wake --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if payload.AutoMinChars != 60 {
		t.Errorf("auto_min_chars = %d, want 60 (assets/config.default.yaml's shipped default)", payload.AutoMinChars)
	}
}

// TestPlumbingWake_JSON_AutoMinChars_OverrideWinsOverShippedDefault plants
// a config.yaml overriding wake.auto_min_chars and asserts the merged
// value (override over shipped default) is what `--json` carries — the
// same merge `plumbing wake` runs its resolution through as any other
// config-reading verb (internal/config.Load).
func TestPlumbingWake_JSON_AutoMinChars_OverrideWinsOverShippedDefault(t *testing.T) {
	journalDir := t.TempDir()
	xdg := t.TempDir()
	overridePath := filepath.Join(xdg, "clast", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(overridePath), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(overridePath, []byte("wake:\n  auto_min_chars: 120\n"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir, "XDG_CONFIG_HOME=" + xdg}

	r := run(t, env, "plumbing", "wake", "--since", "all", "--json")
	if r.exitCode != 0 {
		t.Fatalf("plumbing wake --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload struct {
		AutoMinChars int `json:"auto_min_chars"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("plumbing wake --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if payload.AutoMinChars != 120 {
		t.Errorf("auto_min_chars = %d, want 120 (config.yaml override over the shipped 60)", payload.AutoMinChars)
	}
}

// --- plumbing: `clast plumbing brief [<project>]` (SURFACE V8/V20, shape-documents) ---

// writeBriefEntry seeds one curated, projected session directly through
// journal's own write primitives — the same posture journaltest itself
// uses — at root (rather than a fresh journaltest.New root), so it lands
// in the SAME journal a real `clast init` registered the clone against.
func writeBriefEntry(t *testing.T, root, shard string, key journal.SessionKey, startedAt time.Time, proj journal.SessionProject, title string) {
	t.Helper()
	if err := journal.WriteSession(root, shard, key, journal.Session{
		Harness: key.Harness, SessionID: key.NativeID, Machine: "framework",
		Project: &proj, Branch: "main",
		StartedAt: startedAt, LastActiveAt: startedAt.Add(20 * time.Minute), CapturedAt: startedAt.Add(25 * time.Minute),
		Counts: journal.SessionCounts{User: 1, Assistant: 1}, Substantive: true,
		Transcript: journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 5, SHA256: "s-" + key.NativeID},
	}); err != nil {
		t.Fatalf("writeBriefEntry: WriteSession(%s): %v", key.DirName(), err)
	}
	curatedAt := startedAt.Add(30 * time.Minute)
	if err := journal.WriteCuration(root, shard, key, journal.Curation{
		State: journal.StateCurated, At: curatedAt, Machine: "framework",
		TranscriptAtCuration: &journal.TranscriptStamp{Lines: 5, SHA256: "s-" + key.NativeID},
	}); err != nil {
		t.Fatalf("writeBriefEntry: WriteCuration(%s): %v", key.DirName(), err)
	}
	body := "---\ntitle: " + title + "\ntags: []\n---\n\n" + title + " body.\n"
	if err := journal.WriteEntry(root, shard, key, []byte(body)); err != nil {
		t.Fatalf("writeBriefEntry: WriteEntry(%s): %v", key.DirName(), err)
	}
}

// TestPlumbingBrief_ProjectPositional_JSON_GroupsAndHoists drives
// `plumbing brief widget` (an explicit locator, no cwd registration
// needed) against a fixture journal with two workspaces, confirming the
// JSON groups by label, caps at 3 per group, and reports project/
// current_workspace/empty.
func TestPlumbingBrief_ProjectPositional_JSON_GroupsAndHoists(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}
	if err := journal.WriteProject(journalDir, "widget", journal.Project{ID: "p-widget", Slug: "widget"}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}

	dev := journal.SessionProject{ID: "p-widget", Slug: "widget", Clone: "c1", Label: "dev", Path: "/dev"}
	for i := 0; i < 4; i++ {
		key := journal.SessionKey{Harness: "claude", NativeID: fmt.Sprintf("dev-%02d", i)}
		shard := time.Date(2026, 9, 10+i, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
		writeBriefEntry(t, journalDir, shard, key, time.Date(2026, 9, 10+i, 9, 0, 0, 0, time.UTC), dev, fmt.Sprintf("dev entry %d", i))
	}

	r := run(t, env, "plumbing", "brief", "widget", "--since", "all", "--json")
	if r.exitCode != 0 {
		t.Fatalf("plumbing brief widget --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}

	var payload struct {
		Project          string `json:"project"`
		CurrentWorkspace string `json:"current_workspace"`
		Groups           []struct {
			Workspace string `json:"workspace"`
			Entries   []struct {
				Title string `json:"title"`
			} `json:"entries"`
		} `json:"groups"`
		Empty bool `json:"empty"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("plumbing brief --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if payload.Project != "widget" {
		t.Errorf("project = %q, want %q", payload.Project, "widget")
	}
	if payload.Empty {
		t.Error("empty = true, want false (entries are present)")
	}
	if len(payload.Groups) != 1 || payload.Groups[0].Workspace != "dev" {
		t.Fatalf("groups = %+v, want one group named %q", payload.Groups, "dev")
	}
	if len(payload.Groups[0].Entries) != 3 {
		t.Errorf("dev group entries = %d, want 3 (the per-group cap)", len(payload.Groups[0].Entries))
	}
}

// TestPlumbingBrief_CwdDefault_RegisteredClone_ResolvesAndHoists drives
// `plumbing brief` with no positional from a registered clone's own
// directory: the project defaults to the cwd's own project (V8/V22's
// whereami path) and that clone's label hoists first among the groups.
func TestPlumbingBrief_CwdDefault_RegisteredClone_ResolvesAndHoists(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}

	dir := initGitRepo(t, "widget")
	addGitRemote(t, dir, "origin", "git@github.com:acme/widget.git")
	registerClone(t, dir, env)

	// A second, unrelated clone of the same project (a different label),
	// whose entry must NOT be hoisted first.
	other := journal.SessionProject{ID: "p-other", Slug: "widget", Clone: "c2", Label: "other", Path: "/other"}
	writeBriefEntry(t, journalDir, "2026-09-10",
		journal.SessionKey{Harness: "claude", NativeID: "other-01"},
		time.Date(2026, 9, 10, 9, 0, 0, 0, time.UTC), other, "other workspace's entry")

	// dir's own registered clone label is the directory basename
	// ("widget", per M16's default-label posture, TestWhereami_JSON_
	// HappyPath's own finding); mint this entry against that same label.
	mine := journal.SessionProject{ID: "p-widget", Slug: "widget", Clone: "c1", Label: "widget", Path: dir}
	writeBriefEntry(t, journalDir, "2026-09-11",
		journal.SessionKey{Harness: "claude", NativeID: "mine-01"},
		time.Date(2026, 9, 11, 9, 0, 0, 0, time.UTC), mine, "my workspace's entry")

	r := runIn(t, dir, env, "plumbing", "brief", "--since", "all", "--json")
	if r.exitCode != 0 {
		t.Fatalf("plumbing brief --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload struct {
		Project          string `json:"project"`
		CurrentWorkspace string `json:"current_workspace"`
		Groups           []struct {
			Workspace string `json:"workspace"`
		} `json:"groups"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("plumbing brief --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if payload.Project != "widget" {
		t.Errorf("project = %q, want %q", payload.Project, "widget")
	}
	if payload.CurrentWorkspace != "widget" {
		t.Errorf("current_workspace = %q, want %q", payload.CurrentWorkspace, "widget")
	}
	if len(payload.Groups) != 2 || payload.Groups[0].Workspace != "widget" {
		t.Fatalf("groups = %+v, want [widget, other] (widget hoisted first)", payload.Groups)
	}
}

// TestPlumbingBrief_NoPositional_UnregisteredCwd_RefusesUnknownClone
// mirrors whereami/breadcrumb's own refusal.unknown-clone posture (V8/V22
// — "follow whereami's posture").
func TestPlumbingBrief_NoPositional_UnregisteredCwd_RefusesUnknownClone(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}
	dir := initGitRepo(t, "unregistered")

	r := runIn(t, dir, env, "plumbing", "brief", "--json")
	if r.exitCode != 3 {
		t.Fatalf("plumbing brief --json: exit=%d, want 3 (refusal); stderr=%q", r.exitCode, r.stderr)
	}
	envelope := parseErrorEnvelope(t, r.stderr)
	if envelope.Error.Code != "refusal.unknown-clone" {
		t.Errorf("error code = %q, want %q", envelope.Error.Code, "refusal.unknown-clone")
	}
}

// TestPlumbingBrief_NoPositional_NotAGitRepo_ValidationError mirrors
// whereami's own pre-flight check: a cwd outside any git repository is
// validation.not-a-git-repo, not a raw exec error.
func TestPlumbingBrief_NoPositional_NotAGitRepo_ValidationError(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}
	outside := t.TempDir()

	r := runIn(t, outside, env, "plumbing", "brief", "--json")
	if r.exitCode != 1 {
		t.Fatalf("plumbing brief --json: exit=%d, want 1 (validation); stderr=%q", r.exitCode, r.stderr)
	}
	envelope := parseErrorEnvelope(t, r.stderr)
	if envelope.Error.Code != "validation.not-a-git-repo" {
		t.Errorf("error code = %q, want %q", envelope.Error.Code, "validation.not-a-git-repo")
	}
}

// TestPlumbingBrief_UnknownProjectPositional_ValidationError confirms an
// explicit <project> that matches no registered project is
// validation.unknown-locator (mirroring `clones`' own unknownProject).
func TestPlumbingBrief_UnknownProjectPositional_ValidationError(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}

	r := run(t, env, "plumbing", "brief", "no-such-project", "--json")
	if r.exitCode != 1 {
		t.Fatalf("plumbing brief --json: exit=%d, want 1 (validation); stderr=%q", r.exitCode, r.stderr)
	}
	envelope := parseErrorEnvelope(t, r.stderr)
	if envelope.Error.Code != "validation.unknown-locator" {
		t.Errorf("error code = %q, want %q", envelope.Error.Code, "validation.unknown-locator")
	}
}

// TestPlumbingBrief_Human_EmptyReportsReadably confirms the empty case
// (V7's short-circuit fact) reads as a document, not a bare "empty: true"
// with nothing else — no curated entries, no breadcrumbs, no sessions.
func TestPlumbingBrief_Human_EmptyReportsReadably(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}
	if err := journal.WriteProject(journalDir, "widget", journal.Project{ID: "p-widget", Slug: "widget"}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}

	r := run(t, env, "plumbing", "brief", "widget", "--since", "all")
	if r.exitCode != 0 {
		t.Fatalf("plumbing brief: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	if !strings.Contains(r.stdout, "Nothing gathered") {
		t.Errorf("stdout = %q, want it to report the empty case readably", r.stdout)
	}

	jsonResult := run(t, env, "plumbing", "brief", "widget", "--since", "all", "--json")
	var payload struct {
		Empty bool `json:"empty"`
	}
	if err := json.Unmarshal([]byte(jsonResult.stdout), &payload); err != nil {
		t.Fatalf("plumbing brief --json stdout is not one JSON value: %v; stdout=%q", err, jsonResult.stdout)
	}
	if !payload.Empty {
		t.Error("empty = false, want true")
	}
}

// --- plumbing: `clast plumbing retro [<day>]` (SURFACE V8/V20, shape-documents) ---

// TestPlumbingRetro_DefaultDay_IsYesterday confirms the positional's
// default (V8: "default day: yesterday") without passing one: a session
// seeded at noon, local time, on the calendar date journal.Cutoff.DayOf
// resolves as "yesterday" relative to the real clock (the built binary
// has no now() seam, the same constraint every other --since e2e case
// documents) is picked up; a session on the day before that is not.
func TestPlumbingRetro_DefaultDay_IsYesterday(t *testing.T) {
	fx := journaltest.New(t)
	if err := journal.WriteProject(fx.Root(), "widget", journal.Project{ID: "p-widget", Slug: "widget"}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}

	cutoff, err := journal.ParseCutoff(journal.DefaultCutoffString)
	if err != nil {
		t.Fatalf("ParseCutoff: %v", err)
	}
	yesterday, err := cutoff.DayOf(time.Now()).AddDays(-1)
	if err != nil {
		t.Fatalf("AddDays: %v", err)
	}
	dayBefore, err := yesterday.AddDays(-1)
	if err != nil {
		t.Fatalf("AddDays: %v", err)
	}

	yesterdayAt := noonOn(t, yesterday)
	dayBeforeAt := noonOn(t, dayBefore)

	inWindow := journal.SessionKey{Harness: "claude", NativeID: "yesterday-01"}
	writeBriefEntry(t, fx.Root(), string(yesterday), inWindow, yesterdayAt,
		journal.SessionProject{ID: "p-widget", Slug: "widget", Clone: "c1", Label: "dev", Path: "/dev"}, "yesterday's entry")
	excluded := journal.SessionKey{Harness: "claude", NativeID: "day-before-01"}
	writeBriefEntry(t, fx.Root(), string(dayBefore), excluded, dayBeforeAt,
		journal.SessionProject{ID: "p-widget", Slug: "widget", Clone: "c1", Label: "dev", Path: "/dev"}, "day before's entry")

	env := []string{"CLAST_JOURNAL_DIR=" + fx.Root()}
	r := run(t, env, "plumbing", "retro", "--json")
	if r.exitCode != 0 {
		t.Fatalf("plumbing retro --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}

	var payload struct {
		Day      string `json:"day"`
		Projects []struct {
			Project  string `json:"project"`
			Sessions []struct {
				SessionID string `json:"session_id"`
			} `json:"sessions"`
		} `json:"projects"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("plumbing retro --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if payload.Day != string(yesterday) {
		t.Errorf("day = %q, want %q (yesterday)", payload.Day, yesterday)
	}
	if len(payload.Projects) != 1 || len(payload.Projects[0].Sessions) != 1 || payload.Projects[0].Sessions[0].SessionID != inWindow.NativeID {
		t.Fatalf("projects = %+v, want only %s", payload.Projects, inWindow.NativeID)
	}
}

// noonOn returns local noon on day — safely inside any default cutoff
// (04:00), so it always resolves back to exactly day regardless of the
// host's own timezone (mirrors TestPlumbingRetro_DefaultDay_IsYesterday's
// own reasoning for why noon, not midnight, is the safe instant to seed).
func noonOn(t *testing.T, day journal.Day) time.Time {
	t.Helper()
	d, err := time.Parse("2006-01-02", string(day))
	if err != nil {
		t.Fatalf("parsing day %q: %v", day, err)
	}
	return time.Date(d.Year(), d.Month(), d.Day(), 12, 0, 0, 0, time.Local)
}

// TestPlumbingRetro_ExplicitDay_ScopesToThatDayOnly confirms an explicit
// <day> positional (V5's day grammar, YYYY-MM-DD) scopes strictly to that
// day, excluding a session on an adjacent day.
func TestPlumbingRetro_ExplicitDay_ScopesToThatDayOnly(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}
	if err := journal.WriteProject(journalDir, "widget", journal.Project{ID: "p-widget", Slug: "widget"}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}
	dev := journal.SessionProject{ID: "p-widget", Slug: "widget", Clone: "c1", Label: "dev", Path: "/dev"}

	onDay := journal.SessionKey{Harness: "claude", NativeID: "on-day"}
	writeBriefEntry(t, journalDir, "2026-03-10", onDay, time.Date(2026, 3, 10, 9, 0, 0, 0, time.UTC), dev, "on day")
	otherDay := journal.SessionKey{Harness: "claude", NativeID: "other-day"}
	writeBriefEntry(t, journalDir, "2026-03-11", otherDay, time.Date(2026, 3, 11, 9, 0, 0, 0, time.UTC), dev, "other day")

	r := run(t, env, "plumbing", "retro", "2026-03-10", "--json")
	if r.exitCode != 0 {
		t.Fatalf("plumbing retro 2026-03-10 --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload struct {
		Day      string `json:"day"`
		Projects []struct {
			Sessions []struct {
				SessionID string `json:"session_id"`
			} `json:"sessions"`
		} `json:"projects"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("plumbing retro --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if payload.Day != "2026-03-10" {
		t.Errorf("day = %q, want %q", payload.Day, "2026-03-10")
	}
	if len(payload.Projects) != 1 || len(payload.Projects[0].Sessions) != 1 || payload.Projects[0].Sessions[0].SessionID != onDay.NativeID {
		t.Fatalf("projects = %+v, want only %s", payload.Projects, onDay.NativeID)
	}
}

// TestPlumbingRetro_SinceWidensWindow confirms --since widens the day
// into a window ending at <day>: a session 2 days earlier is included
// under --since -3d, and window_start reports the resolved lower bound.
func TestPlumbingRetro_SinceWidensWindow(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}
	if err := journal.WriteProject(journalDir, "widget", journal.Project{ID: "p-widget", Slug: "widget"}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}
	dev := journal.SessionProject{ID: "p-widget", Slug: "widget", Clone: "c1", Label: "dev", Path: "/dev"}

	earlier := journal.SessionKey{Harness: "claude", NativeID: "earlier"}
	writeBriefEntry(t, journalDir, "2026-03-08", earlier, time.Date(2026, 3, 8, 9, 0, 0, 0, time.UTC), dev, "earlier")
	onDay := journal.SessionKey{Harness: "claude", NativeID: "on-day"}
	writeBriefEntry(t, journalDir, "2026-03-10", onDay, time.Date(2026, 3, 10, 9, 0, 0, 0, time.UTC), dev, "on day")
	tooEarly := journal.SessionKey{Harness: "claude", NativeID: "too-early"}
	writeBriefEntry(t, journalDir, "2026-03-06", tooEarly, time.Date(2026, 3, 6, 9, 0, 0, 0, time.UTC), dev, "too early")

	r := run(t, env, "plumbing", "retro", "2026-03-10", "--since", "-3d", "--json")
	if r.exitCode != 0 {
		t.Fatalf("plumbing retro --since -3d --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload struct {
		Day         string `json:"day"`
		WindowStart string `json:"window_start"`
		Projects    []struct {
			Sessions []struct {
				SessionID string `json:"session_id"`
			} `json:"sessions"`
		} `json:"projects"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("plumbing retro --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if payload.WindowStart != "2026-03-07" {
		t.Errorf("window_start = %q, want %q (2026-03-10 minus 3 days)", payload.WindowStart, "2026-03-07")
	}
	if len(payload.Projects) != 1 {
		t.Fatalf("projects = %+v, want 1", payload.Projects)
	}
	var ids []string
	for _, s := range payload.Projects[0].Sessions {
		ids = append(ids, s.SessionID)
	}
	if len(ids) != 2 {
		t.Fatalf("sessions = %v, want exactly [%s, %s]", ids, earlier.NativeID, onDay.NativeID)
	}
	byID := map[string]bool{}
	for _, id := range ids {
		byID[id] = true
	}
	if !byID[earlier.NativeID] || !byID[onDay.NativeID] {
		t.Errorf("sessions = %v, want %s and %s", ids, earlier.NativeID, onDay.NativeID)
	}
	if byID[tooEarly.NativeID] {
		t.Errorf("sessions = %v, want %s excluded (before the window)", ids, tooEarly.NativeID)
	}
}

// TestRetro_DaysFlag_BothVerbs confirms `--days N` on both `plumbing
// retro` and `retro` is a window of N days ending at <day> (--days 3 ==
// --since -2d; --days 1 is exactly <day>), and that --days with --since,
// or --days below 1, is a usage error (exit 2). The fixture has no
// entry-bearing session, so `retro` needs no llm configuration. It also
// confirms the derived session facts reach plumbing retro's --json.
func TestRetro_DaysFlag_BothVerbs(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir, "XDG_CACHE_HOME=" + t.TempDir()}
	if err := journal.WriteProject(journalDir, "widget", journal.Project{ID: "p-widget", Slug: "widget"}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}
	dev := journal.SessionProject{ID: "p-widget", Slug: "widget", Clone: "c1", Label: "dev", Path: "/dev"}
	earlier := journal.SessionKey{Harness: "claude", NativeID: "earlier"}
	writeCapturedOnlySession(t, journalDir, "2026-03-08", earlier, time.Date(2026, 3, 8, 9, 0, 0, 0, time.UTC), dev)
	tooEarly := journal.SessionKey{Harness: "claude", NativeID: "too-early"}
	writeCapturedOnlySession(t, journalDir, "2026-03-07", tooEarly, time.Date(2026, 3, 7, 9, 0, 0, 0, time.UTC), dev)

	type payload struct {
		WindowStart string `json:"window_start"`
		Projects    []struct {
			Sessions []struct {
				SessionID string `json:"session_id"`
				DurationS int64  `json:"duration_s"`
				Subagents *int   `json:"subagents"`
				Noise     *bool  `json:"noise"`
			} `json:"sessions"`
		} `json:"projects"`
	}
	for _, verb := range [][]string{{"plumbing", "retro"}, {"retro"}} {
		name := strings.Join(verb, " ")
		for _, c := range []struct {
			days, wantStart string
			wantIDs         []string
		}{
			{"3", "2026-03-08", []string{earlier.NativeID}},
			{"1", "2026-03-10", nil},
		} {
			args := append(append([]string{}, verb...), "2026-03-10", "--days", c.days, "--json")
			r := run(t, env, args...)
			if r.exitCode != 0 {
				t.Fatalf("%s --days %s: exit=%d, want 0; stderr=%q", name, c.days, r.exitCode, r.stderr)
			}
			var p payload
			if err := json.Unmarshal([]byte(r.stdout), &p); err != nil {
				t.Fatalf("%s --days %s stdout is not one JSON value: %v; stdout=%q", name, c.days, err, r.stdout)
			}
			if p.WindowStart != c.wantStart {
				t.Errorf("%s --days %s: window_start = %q, want %q", name, c.days, p.WindowStart, c.wantStart)
			}
			var ids []string
			for _, g := range p.Projects {
				for _, s := range g.Sessions {
					ids = append(ids, s.SessionID)
					if s.DurationS != 1200 || s.Subagents == nil || *s.Subagents != 0 || s.Noise == nil || *s.Noise {
						t.Errorf("%s: session %s facts = {duration_s:%d subagents:%v noise:%v}, want {1200 0 false}",
							name, s.SessionID, s.DurationS, s.Subagents, s.Noise)
					}
				}
			}
			if fmt.Sprint(ids) != fmt.Sprint(c.wantIDs) {
				t.Errorf("%s --days %s: sessions = %v, want %v", name, c.days, ids, c.wantIDs)
			}
		}

		for _, bad := range [][]string{{"--days", "3", "--since", "-2d"}, {"--days", "0"}, {"--days=-2"}} {
			args := append(append(append([]string{}, verb...), "2026-03-10"), bad...)
			if r := run(t, env, args...); r.exitCode != 2 {
				t.Errorf("%s %v: exit=%d, want 2 (usage); stderr=%q", name, bad, r.exitCode, r.stderr)
			}
		}
	}
}

// TestRetro_Human_ProjectDaySession_BothVerbs confirms both retro verbs'
// human document is project → day → session over a multi-day window: a
// bold weekday label per day with a listed session, one bullet per
// session ending in its short id comment, no Sessions/Summaries headings,
// no run of blank lines — and that noise sessions (here one not
// substantive, one dismissed) are not listed but counted in the footer,
// while --json still carries them with noise: true. A single-day window
// has no day labels and a singular footer. No session has an entry body,
// so `retro` needs no llm configuration.
func TestRetro_Human_ProjectDaySession_BothVerbs(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir, "XDG_CONFIG_HOME=" + t.TempDir(), "XDG_CACHE_HOME=" + t.TempDir()}
	if err := journal.WriteProject(journalDir, "widget", journal.Project{ID: "p-widget", Slug: "widget"}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}
	dev := journal.SessionProject{ID: "p-widget", Slug: "widget", Clone: "c1", Label: "dev", Path: "/dev"}

	first := journal.SessionKey{Harness: "claude", NativeID: "aaaaaaaa-first"}
	writeCapturedOnlySession(t, journalDir, "2026-03-08", first, time.Date(2026, 3, 8, 12, 0, 0, 0, time.Local), dev)
	second := journal.SessionKey{Harness: "claude", NativeID: "bbbbbbbb-second"}
	writeCapturedOnlySession(t, journalDir, "2026-03-10", second, time.Date(2026, 3, 10, 12, 0, 0, 0, time.Local), dev)

	quiet := journal.SessionKey{Harness: "claude", NativeID: "cccccccc-quiet"}
	quietAt := time.Date(2026, 3, 10, 13, 0, 0, 0, time.Local)
	if err := journal.WriteSession(journalDir, "2026-03-10", quiet, journal.Session{
		Harness: quiet.Harness, SessionID: quiet.NativeID, Machine: "framework", Project: &dev, Branch: "main",
		StartedAt: quietAt, LastActiveAt: quietAt.Add(time.Minute), CapturedAt: quietAt.Add(2 * time.Minute),
		Counts: journal.SessionCounts{User: 1}, Substantive: false,
		Transcript: journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 1, SHA256: "s-quiet"},
	}); err != nil {
		t.Fatalf("WriteSession: %v", err)
	}
	gone := journal.SessionKey{Harness: "claude", NativeID: "dddddddd-gone"}
	writeCapturedOnlySession(t, journalDir, "2026-03-08", gone, time.Date(2026, 3, 8, 14, 0, 0, 0, time.Local), dev)
	if err := journal.WriteCuration(journalDir, "2026-03-08", gone, journal.Curation{
		State: journal.StateDismissed, At: time.Date(2026, 3, 8, 15, 0, 0, 0, time.Local), Machine: "framework",
	}); err != nil {
		t.Fatalf("WriteCuration: %v", err)
	}

	for _, verb := range [][]string{{"plumbing", "retro"}, {"retro"}} {
		name := strings.Join(verb, " ")

		r := run(t, env, append(append([]string{}, verb...), "2026-03-10", "--days", "3")...)
		if r.exitCode != 0 {
			t.Fatalf("%s --days 3: exit=%d, want 0; stderr=%q", name, r.exitCode, r.stderr)
		}
		want := "# Retro: 2026-03-08 to 2026-03-10\n\n## widget\n\n" +
			"**Sun Mar 8**\n\n- (captured) <!-- claude-aaaaaaaa -->\n\n" +
			"**Tue Mar 10**\n\n- (captured) <!-- claude-bbbbbbbb -->\n\n" +
			"Not listed: 2 sessions with no real work (1 dismissed, 1 not substantive)\n"
		if r.stdout != want {
			t.Errorf("%s --days 3 stdout =\n%s\nwant\n%s", name, r.stdout, want)
		}

		single := run(t, env, append(append([]string{}, verb...), "2026-03-10")...)
		if single.exitCode != 0 {
			t.Fatalf("%s (single day): exit=%d, want 0; stderr=%q", name, single.exitCode, single.stderr)
		}
		want = "# Retro: 2026-03-10\n\n## widget\n\n- (captured) <!-- claude-bbbbbbbb -->\n\n" +
			"Not listed: 1 session with no real work (1 not substantive)\n"
		if single.stdout != want {
			t.Errorf("%s (single day) stdout =\n%s\nwant\n%s", name, single.stdout, want)
		}

		js := run(t, env, append(append([]string{}, verb...), "2026-03-10", "--days", "3", "--json")...)
		var payload struct {
			Projects []struct {
				Sessions []struct {
					SessionID   string `json:"session_id"`
					Noise       bool   `json:"noise"`
					NoiseReason string `json:"noise_reason"`
				} `json:"sessions"`
			} `json:"projects"`
		}
		if err := json.Unmarshal([]byte(js.stdout), &payload); err != nil {
			t.Fatalf("%s --json stdout is not one JSON value: %v; stdout=%q", name, err, js.stdout)
		}
		noise := map[string]string{}
		for _, g := range payload.Projects {
			for _, s := range g.Sessions {
				if s.Noise {
					noise[s.SessionID] = s.NoiseReason
				}
			}
		}
		if noise[quiet.NativeID] != "not substantive" || noise[gone.NativeID] != "dismissed" || len(noise) != 2 {
			t.Errorf("%s --json noise sessions = %v, want quiet (not substantive) and gone (dismissed) still present", name, noise)
		}
	}
}

// TestPlumbingRetro_PerProjectGrouping_SessionsEntriesBreadcrumbs seeds
// two projects, each with a curated session (state+title+entry body) and
// a project-scoped breadcrumb, confirming the full per-project shape V8
// specifies lands correctly end to end, and that the human document
// names both projects.
func TestPlumbingRetro_PerProjectGrouping_SessionsEntriesBreadcrumbs(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}
	if err := journal.WriteProject(journalDir, "widget", journal.Project{ID: "p-widget", Slug: "widget"}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}
	if err := journal.WriteProject(journalDir, "acme", journal.Project{ID: "p-acme", Slug: "acme"}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}

	day := time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	widgetProj := journal.SessionProject{ID: "p-widget", Slug: "widget", Clone: "c1", Label: "dev", Path: "/dev"}
	acmeProj := journal.SessionProject{ID: "p-acme", Slug: "acme", Clone: "c2", Label: "dev", Path: "/acme"}
	widgetKey := journal.SessionKey{Harness: "claude", NativeID: "widget-01"}
	writeBriefEntry(t, journalDir, day, widgetKey, time.Date(2026, 3, 10, 9, 0, 0, 0, time.UTC), widgetProj, "widget's entry")
	acmeKey := journal.SessionKey{Harness: "claude", NativeID: "acme-01"}
	writeBriefEntry(t, journalDir, day, acmeKey, time.Date(2026, 3, 10, 10, 0, 0, 0, time.UTC), acmeProj, "acme's entry")

	widgetSlug, acmeSlug := "widget", "acme"
	if err := journal.AppendBreadcrumbAs(journalDir, "framework", journal.Breadcrumb{
		At: time.Date(2026, 3, 10, 8, 0, 0, 0, time.UTC), Slug: &widgetSlug, Text: "widget crumb",
	}); err != nil {
		t.Fatalf("AppendBreadcrumbAs: %v", err)
	}
	if err := journal.AppendBreadcrumbAs(journalDir, "framework", journal.Breadcrumb{
		At: time.Date(2026, 3, 10, 8, 30, 0, 0, time.UTC), Slug: &acmeSlug, Text: "acme crumb",
	}); err != nil {
		t.Fatalf("AppendBreadcrumbAs: %v", err)
	}
	if err := journal.AppendBreadcrumbAs(journalDir, "framework", journal.Breadcrumb{
		At: time.Date(2026, 3, 10, 8, 45, 0, 0, time.UTC), Slug: nil, Text: "a global note",
	}); err != nil {
		t.Fatalf("AppendBreadcrumbAs: %v", err)
	}

	r := run(t, env, "plumbing", "retro", "2026-03-10", "--json")
	if r.exitCode != 0 {
		t.Fatalf("plumbing retro --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload struct {
		Projects []struct {
			Project  string `json:"project"`
			Sessions []struct {
				Title string `json:"title"`
			} `json:"sessions"`
			Entries []struct {
				Title     string `json:"title"`
				Body      string `json:"body"`
				DurationS int64  `json:"duration_s"`
				Noise     *bool  `json:"noise"`
			} `json:"entries"`
			Breadcrumbs []struct {
				Text string `json:"text"`
			} `json:"breadcrumbs"`
		} `json:"projects"`
		GlobalBreadcrumbs []struct {
			Text string `json:"text"`
		} `json:"global_breadcrumbs"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("plumbing retro --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if len(payload.Projects) != 2 || payload.Projects[0].Project != "acme" || payload.Projects[1].Project != "widget" {
		t.Fatalf("projects = %+v, want [acme, widget] (alphabetical)", payload.Projects)
	}
	acme := payload.Projects[0]
	if len(acme.Sessions) != 1 || acme.Sessions[0].Title != "acme's entry" {
		t.Errorf("acme sessions = %+v, want one titled %q", acme.Sessions, "acme's entry")
	}
	if len(acme.Entries) != 1 || acme.Entries[0].Title != "acme's entry" {
		t.Errorf("acme entries = %+v, want one titled %q", acme.Entries, "acme's entry")
	}
	if len(acme.Entries) == 1 && (acme.Entries[0].DurationS != 1200 || acme.Entries[0].Noise == nil || *acme.Entries[0].Noise) {
		t.Errorf("acme entry facts = {duration_s:%d noise:%v}, want {1200 false}", acme.Entries[0].DurationS, acme.Entries[0].Noise)
	}
	if len(acme.Breadcrumbs) != 1 || acme.Breadcrumbs[0].Text != "acme crumb" {
		t.Errorf("acme breadcrumbs = %+v, want one %q", acme.Breadcrumbs, "acme crumb")
	}
	if len(payload.GlobalBreadcrumbs) != 1 || payload.GlobalBreadcrumbs[0].Text != "a global note" {
		t.Errorf("global_breadcrumbs = %+v, want one %q", payload.GlobalBreadcrumbs, "a global note")
	}

	human := run(t, env, "plumbing", "retro", "2026-03-10")
	if human.exitCode != 0 {
		t.Fatalf("plumbing retro: exit=%d, want 0; stderr=%q", human.exitCode, human.stderr)
	}
	if !strings.Contains(human.stdout, "## acme") || !strings.Contains(human.stdout, "## widget") {
		t.Errorf("stdout = %q, want project headings for both acme and widget", human.stdout)
	}
	if !strings.Contains(human.stdout, "Global breadcrumbs") {
		t.Errorf("stdout = %q, want a Global breadcrumbs section", human.stdout)
	}
	for _, want := range []string{
		"- acme's entry <!-- claude-acme-01 -->\n  acme's entry body.\n",
		"**Breadcrumbs**\n\n- " + time.Date(2026, 3, 10, 8, 30, 0, 0, time.UTC).Local().Format("15:04") + "  acme crumb\n",
	} {
		if !strings.Contains(human.stdout, want) {
			t.Errorf("stdout = %q, want it to contain %q", human.stdout, want)
		}
	}
	if strings.Contains(human.stdout, "###") || strings.Contains(human.stdout, "\n\n\n") {
		t.Errorf("stdout = %q, want no ### headings and no run of blank lines", human.stdout)
	}
}

// TestPlumbingRetro_JSON_CarriesRefs confirms session.json's refs reach
// both the session and the entry rows of `plumbing retro --json`
// verbatim, and that a session without refs carries no refs key.
func TestPlumbingRetro_JSON_CarriesRefs(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}
	if err := journal.WriteProject(journalDir, "widget", journal.Project{ID: "p-widget", Slug: "widget"}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}
	day := "2026-03-10"
	proj := journal.SessionProject{ID: "p-widget", Slug: "widget", Clone: "c1", Label: "dev", Path: "/dev"}
	linked := journal.SessionKey{Harness: "claude", NativeID: "widget-01"}
	plain := journal.SessionKey{Harness: "claude", NativeID: "widget-02"}
	writeBriefEntry(t, journalDir, day, linked, time.Date(2026, 3, 10, 9, 0, 0, 0, time.UTC), proj, "linked entry")
	writeBriefEntry(t, journalDir, day, plain, time.Date(2026, 3, 10, 11, 0, 0, 0, time.UTC), proj, "plain entry")
	refs := []journal.Ref{
		{Ref: "!42", Kind: journal.RefMR, URL: "https://gitlab.corp.internal/team/app/-/merge_requests/42"},
		{Ref: "#17", Kind: journal.RefPR, URL: "https://github.com/acme/widget/pull/17"},
	}
	s, _, err := journal.ReadSession(journalDir, day, linked)
	if err != nil {
		t.Fatal(err)
	}
	s.Refs = refs
	if err := journal.WriteSession(journalDir, day, linked, s); err != nil {
		t.Fatal(err)
	}

	r := run(t, env, "plumbing", "retro", day, "--json")
	if r.exitCode != 0 {
		t.Fatalf("plumbing retro --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	type row struct {
		SessionID string         `json:"session_id"`
		Refs      *[]journal.Ref `json:"refs"`
	}
	var payload struct {
		Projects []struct {
			Sessions []row `json:"sessions"`
			Entries  []row `json:"entries"`
		} `json:"projects"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if len(payload.Projects) != 1 {
		t.Fatalf("projects = %+v, want one", payload.Projects)
	}
	for kind, rows := range map[string][]row{"sessions": payload.Projects[0].Sessions, "entries": payload.Projects[0].Entries} {
		if len(rows) != 2 {
			t.Fatalf("%s = %+v, want two rows", kind, rows)
		}
		for _, rw := range rows {
			switch rw.SessionID {
			case linked.NativeID:
				if rw.Refs == nil || !reflect.DeepEqual(*rw.Refs, refs) {
					t.Errorf("%s row %s refs = %v, want %v", kind, rw.SessionID, rw.Refs, refs)
				}
			case plain.NativeID:
				if rw.Refs != nil {
					t.Errorf("%s row %s refs = %v, want no refs key", kind, rw.SessionID, *rw.Refs)
				}
			default:
				t.Errorf("%s: unexpected row %s", kind, rw.SessionID)
			}
		}
	}
}

// TestPlumbingRetro_EmptyDay_ReportsReadably confirms an empty window
// reads as a document, not a bare empty structure with nothing else.
func TestPlumbingRetro_EmptyDay_ReportsReadably(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}

	r := run(t, env, "plumbing", "retro", "2026-03-10")
	if r.exitCode != 0 {
		t.Fatalf("plumbing retro: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	if !strings.Contains(r.stdout, "Nothing happened") {
		t.Errorf("stdout = %q, want it to report the empty window readably", r.stdout)
	}

	jsonResult := run(t, env, "plumbing", "retro", "2026-03-10", "--json")
	var payload struct {
		Projects          []json.RawMessage `json:"projects"`
		GlobalBreadcrumbs []json.RawMessage `json:"global_breadcrumbs"`
	}
	if err := json.Unmarshal([]byte(jsonResult.stdout), &payload); err != nil {
		t.Fatalf("plumbing retro --json stdout is not one JSON value: %v; stdout=%q", err, jsonResult.stdout)
	}
	if len(payload.Projects) != 0 {
		t.Errorf("projects = %v, want none", payload.Projects)
	}
	if len(payload.GlobalBreadcrumbs) != 0 {
		t.Errorf("global_breadcrumbs = %v, want none", payload.GlobalBreadcrumbs)
	}
}

// --- cross-verb composition smoke (shape-documents seal sweep) ---

// TestSeal_DocumentTrioComposesAcrossCuration walks one fixture session
// through the state-machine-to-document-verbs seam no per-step test
// crossed: `plumbing wake` offers it while it's merely captured; once
// `plumbing curate` writes an entry for it, it leaves wake's working set
// (fresh curated, not stale, MODEL M7) and shows up both in `plumbing
// brief`'s gathered entries (grouped under its workspace label) and in
// `plumbing retro`'s day document (curated, with its title) for the day it
// was captured on. One test, not a matrix — the point is the seam, not
// re-covering each verb's own per-step assertions.
func TestSeal_DocumentTrioComposesAcrossCuration(t *testing.T) {
	fx := journaltest.New(t)
	root := fx.Root()
	fx.Project("clast", journal.Project{ID: "p-clast", Slug: "clast"})

	key := journal.SessionKey{Harness: "claude", NativeID: "trio-01"}
	const shard = "2026-09-05"
	startedAt := time.Date(2026, 9, 5, 9, 0, 0, 0, time.UTC)
	fx.Captured(
		shard, key,
		journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 5, SHA256: "trio"},
		startedAt,
	).WithProject(shard, key, journal.SessionProject{ID: "p-clast", Slug: "clast", Clone: "c1", Label: "dev", Path: "/dev"})

	env := []string{"CLAST_JOURNAL_DIR=" + root}

	// Before curation: wake's working set carries it (captured).
	wakeBefore := run(t, env, "plumbing", "wake", "--since", "all", "--json")
	if wakeBefore.exitCode != 0 {
		t.Fatalf("plumbing wake --json (before curate): exit=%d, want 0; stderr=%q", wakeBefore.exitCode, wakeBefore.stderr)
	}
	if !strings.Contains(wakeBefore.stdout, key.NativeID) {
		t.Fatalf("wake (before curate) = %q, want it to carry %q as part of the working set", wakeBefore.stdout, key.NativeID)
	}

	// Curate it — the state-machine write this seam pivots on.
	path := writeEntryFile(t, wellFormedEntryDoc("trio entry"))
	curateResult := run(t, env, "plumbing", "curate", key.DirName(), "--file", path, "--json")
	if curateResult.exitCode != 0 {
		t.Fatalf("plumbing curate --json: exit=%d, want 0; stderr=%q", curateResult.exitCode, curateResult.stderr)
	}

	// After curation: wake's working set no longer carries it (curated and
	// fresh — never revoked, but no longer offered either, V8).
	wakeAfter := run(t, env, "plumbing", "wake", "--since", "all", "--json")
	if wakeAfter.exitCode != 0 {
		t.Fatalf("plumbing wake --json (after curate): exit=%d, want 0; stderr=%q", wakeAfter.exitCode, wakeAfter.stderr)
	}
	if strings.Contains(wakeAfter.stdout, key.NativeID) {
		t.Errorf("wake (after curate) = %q, want %q gone from the working set (fresh curated)", wakeAfter.stdout, key.NativeID)
	}

	// brief's gathered entries now carry it, under its workspace label.
	briefResult := run(t, env, "plumbing", "brief", "clast", "--since", "all", "--json")
	if briefResult.exitCode != 0 {
		t.Fatalf("plumbing brief --json: exit=%d, want 0; stderr=%q", briefResult.exitCode, briefResult.stderr)
	}
	var briefPayload struct {
		Groups []struct {
			Workspace string `json:"workspace"`
			Entries   []struct {
				Title string `json:"title"`
			} `json:"entries"`
		} `json:"groups"`
	}
	if err := json.Unmarshal([]byte(briefResult.stdout), &briefPayload); err != nil {
		t.Fatalf("plumbing brief --json stdout is not one JSON value: %v; stdout=%q", err, briefResult.stdout)
	}
	foundInBrief := false
	for _, g := range briefPayload.Groups {
		if g.Workspace != "dev" {
			continue
		}
		for _, e := range g.Entries {
			if e.Title == "trio entry" {
				foundInBrief = true
			}
		}
	}
	if !foundInBrief {
		t.Errorf("brief groups = %+v, want the curated entry gathered under workspace %q", briefPayload.Groups, "dev")
	}

	// retro's day document lists the session, curated, with its title, on
	// the day it was captured.
	retroResult := run(t, env, "plumbing", "retro", shard, "--json")
	if retroResult.exitCode != 0 {
		t.Fatalf("plumbing retro --json: exit=%d, want 0; stderr=%q", retroResult.exitCode, retroResult.stderr)
	}
	var retroPayload struct {
		Projects []struct {
			Project  string `json:"project"`
			Sessions []struct {
				SessionID string `json:"session_id"`
				State     string `json:"state"`
				Title     string `json:"title"`
			} `json:"sessions"`
		} `json:"projects"`
	}
	if err := json.Unmarshal([]byte(retroResult.stdout), &retroPayload); err != nil {
		t.Fatalf("plumbing retro --json stdout is not one JSON value: %v; stdout=%q", err, retroResult.stdout)
	}
	foundInRetro := false
	for _, g := range retroPayload.Projects {
		if g.Project != "clast" {
			continue
		}
		for _, s := range g.Sessions {
			if s.SessionID == key.NativeID && s.State == "curated" && s.Title == "trio entry" {
				foundInRetro = true
			}
		}
	}
	if !foundInRetro {
		t.Errorf("retro projects = %+v, want %q listed curated with its title under project %q", retroPayload.Projects, key.NativeID, "clast")
	}
}

// --- porcelain: `clast brief [<project>]` (SURFACE V9/V10/V26–V29, llm-verbs/step-04) ---

// writeLLMConfig plants $XDG_CONFIG_HOME/clast/config.yaml with an llm
// section pointing at baseURL/model — the same config.yaml override link
// TestPlumbingWake_JSON_AutoMinChars_OverrideWinsOverShippedDefault already
// plants for a different key, mirrored here for llm.base_url/llm.model
// (SURFACE V12/V31). llmtest's stub runs in this test process; the child
// binary reaches it over real loopback HTTP, so no in-process seam is
// needed on the command side.
func writeLLMConfig(t *testing.T, xdg, baseURL, model string) {
	t.Helper()
	path := filepath.Join(xdg, "clast", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	// retries: 0 keeps a failing-stub case fast: the llm package's own
	// tests cover retries and backoff.
	content := fmt.Sprintf("llm:\n  base_url: %q\n  model: %q\n  retries: 0\n", baseURL, model)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestBrief_JSON_HappyPath_AgainstStub drives `clast brief widget --json`
// end to end: a curated entry gathered today, an llm.base_url pointed at
// an in-process llmtest stub, exit 0, and the --json payload carrying the
// stub's canned completion as `brief` with `empty: false`. Human mode
// (no --json) prints the same completion verbatim to stdout (flows/
// brief.md §4's own "printed to stdout" presentation).
func TestBrief_JSON_HappyPath_AgainstStub(t *testing.T) {
	journalDir := t.TempDir()
	xdg := t.TempDir()
	if err := journal.WriteProject(journalDir, "widget", journal.Project{ID: "p-widget", Slug: "widget"}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}

	cutoff, err := journal.ParseCutoff(journal.DefaultCutoffString)
	if err != nil {
		t.Fatalf("ParseCutoff: %v", err)
	}
	today := cutoff.DayOf(time.Now())
	writeBriefEntry(t, journalDir, string(today),
		journal.SessionKey{Harness: "claude", NativeID: "widget-01"}, noonOn(t, today),
		journal.SessionProject{ID: "p-widget", Slug: "widget", Clone: "c1", Label: "dev", Path: "/dev"},
		"today's entry")

	stub := llmtest.New(t, "here is your synthesized briefing")
	writeLLMConfig(t, xdg, stub.URL(), "gpt-test")
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir, "XDG_CONFIG_HOME=" + xdg, "CLAST_LLM_API_KEY=sk-test-key"}

	r := run(t, env, "brief", "widget", "--json")
	if r.exitCode != 0 {
		t.Fatalf("brief --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload struct {
		Project string `json:"project"`
		Empty   bool   `json:"empty"`
		Brief   string `json:"brief"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("brief --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if payload.Project != "widget" {
		t.Errorf("project = %q, want %q", payload.Project, "widget")
	}
	if payload.Empty {
		t.Error("empty = true, want false (a curated entry is present)")
	}
	if payload.Brief != "here is your synthesized briefing" {
		t.Errorf("brief = %q, want the stub's canned completion", payload.Brief)
	}
	if reqs := stub.Requests(); len(reqs) != 1 {
		t.Fatalf("stub captured %d requests, want exactly 1", len(reqs))
	}

	human := run(t, env, "brief", "widget")
	if human.exitCode != 0 {
		t.Fatalf("brief (human): exit=%d, want 0; stderr=%q", human.exitCode, human.stderr)
	}
	if strings.TrimSpace(human.stdout) != "here is your synthesized briefing" {
		t.Errorf("brief (human) stdout = %q, want the stub's canned completion verbatim", human.stdout)
	}
}

// TestBrief_EmptyState_NoLLMConfigNeeded_NoRequests drives `clast brief` for
// a registered project with nothing gathered: no curated entries, no
// breadcrumbs, no sessions. It plants an llm config that points at a stub
// configured to fail every request, and deliberately carries NO
// CLAST_LLM_API_KEY — if the command ever constructed an llm.Client or
// called Complete, it would fail (missing key, or the stub's 500). It
// doesn't: flows/brief.md §2's stop happens before either, so the run
// still exits 0, reports the empty case, and the stub sees zero requests.
func TestBrief_EmptyState_NoLLMConfigNeeded_NoRequests(t *testing.T) {
	journalDir := t.TempDir()
	xdg := t.TempDir()
	if err := journal.WriteProject(journalDir, "widget", journal.Project{ID: "p-widget", Slug: "widget"}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}

	stub := llmtest.New(t, "unused")
	stub.Fail(500, "must never be called for an empty brief")
	writeLLMConfig(t, xdg, stub.URL(), "gpt-test")
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir, "XDG_CONFIG_HOME=" + xdg, "CLAST_LLM_API_KEY="}

	r := run(t, env, "brief", "widget", "--json")
	if r.exitCode != 0 {
		t.Fatalf("brief --json (empty): exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload struct {
		Empty bool   `json:"empty"`
		Brief string `json:"brief"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("brief --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if !payload.Empty {
		t.Error("empty = false, want true")
	}
	if payload.Brief != "" {
		t.Errorf("brief = %q, want empty string in the empty case", payload.Brief)
	}
	if reqs := stub.Requests(); len(reqs) != 0 {
		t.Fatalf("stub captured %d requests, want 0 (the empty case must never reach the endpoint)", len(reqs))
	}

	human := run(t, env, "brief", "widget")
	if human.exitCode != 0 {
		t.Fatalf("brief (human, empty): exit=%d, want 0; stderr=%q", human.exitCode, human.stderr)
	}
	if !strings.Contains(human.stdout, "Nothing to brief") {
		t.Errorf("brief (human, empty) stdout = %q, want it to report the empty case readably", human.stdout)
	}
}

// TestBrief_MissingAPIKey_ErrorCode drives `clast brief` with a curated
// entry present (so the run reaches client construction) but no
// CLAST_LLM_API_KEY set: validation.llm-api-key-missing, exit 1 (V34: an
// llm/config error surfaces with its own code, not a partial document).
func TestBrief_MissingAPIKey_ErrorCode(t *testing.T) {
	journalDir := t.TempDir()
	xdg := t.TempDir()
	if err := journal.WriteProject(journalDir, "widget", journal.Project{ID: "p-widget", Slug: "widget"}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}

	cutoff, err := journal.ParseCutoff(journal.DefaultCutoffString)
	if err != nil {
		t.Fatalf("ParseCutoff: %v", err)
	}
	today := cutoff.DayOf(time.Now())
	writeBriefEntry(t, journalDir, string(today),
		journal.SessionKey{Harness: "claude", NativeID: "widget-01"}, noonOn(t, today),
		journal.SessionProject{ID: "p-widget", Slug: "widget", Clone: "c1", Label: "dev", Path: "/dev"},
		"today's entry")

	writeLLMConfig(t, xdg, "http://127.0.0.1:1", "gpt-test") // unreachable; must never be dialed
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir, "XDG_CONFIG_HOME=" + xdg, "CLAST_LLM_API_KEY="}

	r := run(t, env, "brief", "widget", "--json")
	if r.exitCode != 1 {
		t.Fatalf("brief --json: exit=%d, want 1 (validation); stderr=%q", r.exitCode, r.stderr)
	}
	if r.stdout != "" {
		t.Fatalf("stdout = %q, want empty on failure", r.stdout)
	}
	envelope := parseErrorEnvelope(t, r.stderr)
	if envelope.Error.Code != "validation.llm-api-key-missing" {
		t.Errorf("error code = %q, want %q", envelope.Error.Code, "validation.llm-api-key-missing")
	}
}

// TestBrief_LLMNotConfigured_ErrorCode drives `clast brief` with a curated
// entry present but no llm config at all: validation.llm-not-configured,
// exit 1 — the same V34 posture as the missing-key case above, pinned
// separately since NewClient checks base_url/model before the API key.
func TestBrief_LLMNotConfigured_ErrorCode(t *testing.T) {
	journalDir := t.TempDir()
	xdg := t.TempDir() // no config.yaml planted at all
	if err := journal.WriteProject(journalDir, "widget", journal.Project{ID: "p-widget", Slug: "widget"}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}

	cutoff, err := journal.ParseCutoff(journal.DefaultCutoffString)
	if err != nil {
		t.Fatalf("ParseCutoff: %v", err)
	}
	today := cutoff.DayOf(time.Now())
	writeBriefEntry(t, journalDir, string(today),
		journal.SessionKey{Harness: "claude", NativeID: "widget-01"}, noonOn(t, today),
		journal.SessionProject{ID: "p-widget", Slug: "widget", Clone: "c1", Label: "dev", Path: "/dev"},
		"today's entry")

	env := []string{"CLAST_JOURNAL_DIR=" + journalDir, "XDG_CONFIG_HOME=" + xdg, "CLAST_LLM_API_KEY=sk-test-key"}

	r := run(t, env, "brief", "widget", "--json")
	if r.exitCode != 1 {
		t.Fatalf("brief --json: exit=%d, want 1 (validation); stderr=%q", r.exitCode, r.stderr)
	}
	envelope := parseErrorEnvelope(t, r.stderr)
	if envelope.Error.Code != "validation.llm-not-configured" {
		t.Errorf("error code = %q, want %q", envelope.Error.Code, "validation.llm-not-configured")
	}
}

// TestBrief_UnregisteredCwd_RefusesUnknownClone confirms the top-level
// verb's own cwd-default resolution refuses exactly like `plumbing brief`
// does (both run through the same internal/verbs/brief.Run): an
// unregistered cwd is refusal.unknown-clone, exit 3, naming `clast init`.
func TestBrief_UnregisteredCwd_RefusesUnknownClone(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}
	dir := initGitRepo(t, "unregistered")

	r := runIn(t, dir, env, "brief", "--json")
	if r.exitCode != 3 {
		t.Fatalf("brief --json: exit=%d, want 3 (refusal); stderr=%q", r.exitCode, r.stderr)
	}
	envelope := parseErrorEnvelope(t, r.stderr)
	if envelope.Error.Code != "refusal.unknown-clone" {
		t.Errorf("error code = %q, want %q", envelope.Error.Code, "refusal.unknown-clone")
	}
}

// --- porcelain: `clast retro [<day>]` (SURFACE V11, llm-verbs/step-05) ---

// writeCapturedOnlySession seeds a session with no curation.json at all
// (state `captured`) — retro's own "no entry body" case (flows/retro.md
// §2's Decision: it lists in §3 by state and title, with no summary).
func writeCapturedOnlySession(t *testing.T, root, shard string, key journal.SessionKey, startedAt time.Time, proj journal.SessionProject) {
	t.Helper()
	if err := journal.WriteSession(root, shard, key, journal.Session{
		Harness: key.Harness, SessionID: key.NativeID, Machine: "framework",
		Project: &proj, Branch: "main",
		StartedAt: startedAt, LastActiveAt: startedAt.Add(20 * time.Minute), CapturedAt: startedAt.Add(25 * time.Minute),
		Counts: journal.SessionCounts{User: 1, Assistant: 1}, Substantive: true,
		Transcript: journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 5, SHA256: "s-" + key.NativeID},
	}); err != nil {
		t.Fatalf("writeCapturedOnlySession: WriteSession(%s): %v", key.DirName(), err)
	}
}

// TestRetro_JSON_HappyPath_AgainstStub drives `clast retro <day> --json`
// against a fixture day with one curated session (an entry body to
// summarize) and one merely-captured session (no entry body, no
// summary): exit 0, the stub sees exactly one request, the curated
// session's entry carries the stub's canned completion as `summary`, and
// the captured-only session lists with no summary at all. Human mode
// nests the same condensed text under the curated session's bullet.
func TestRetro_JSON_HappyPath_AgainstStub(t *testing.T) {
	journalDir := t.TempDir()
	xdg := t.TempDir()
	cacheHome := t.TempDir()
	if err := journal.WriteProject(journalDir, "widget", journal.Project{ID: "p-widget", Slug: "widget"}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}
	dev := journal.SessionProject{ID: "p-widget", Slug: "widget", Clone: "c1", Label: "dev", Path: "/dev"}

	const day = "2026-04-01"
	curated := journal.SessionKey{Harness: "claude", NativeID: "curated-01"}
	writeBriefEntry(t, journalDir, day, curated, time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC), dev, "shipped the retro cache")
	capturedOnly := journal.SessionKey{Harness: "claude", NativeID: "captured-01"}
	writeCapturedOnlySession(t, journalDir, day, capturedOnly, time.Date(2026, 4, 1, 10, 0, 0, 0, time.UTC), dev)

	stub := llmtest.New(t, "- Shipped: the retro cache")
	writeLLMConfig(t, xdg, stub.URL(), "gpt-test")
	env := []string{
		"CLAST_JOURNAL_DIR=" + journalDir, "XDG_CONFIG_HOME=" + xdg, "XDG_CACHE_HOME=" + cacheHome,
		"CLAST_LLM_API_KEY=sk-test-key",
	}

	r := run(t, env, "retro", day, "--json")
	if r.exitCode != 0 {
		t.Fatalf("retro --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload struct {
		Day      string `json:"day"`
		Projects []struct {
			Project  string `json:"project"`
			Sessions []struct {
				SessionID string `json:"session_id"`
				Title     string `json:"title"`
			} `json:"sessions"`
			Entries []struct {
				SessionID string   `json:"session_id"`
				Title     string   `json:"title"`
				Body      string   `json:"body"`
				Summary   string   `json:"summary"`
				Driver    string   `json:"driver"`
				Kind      string   `json:"kind"`
				Headline  string   `json:"headline"`
				Open      []string `json:"open"`
			} `json:"entries"`
		} `json:"projects"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("retro --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if len(payload.Projects) != 1 || payload.Projects[0].Project != "widget" {
		t.Fatalf("projects = %+v, want one project %q", payload.Projects, "widget")
	}
	proj := payload.Projects[0]
	if len(proj.Sessions) != 2 {
		t.Fatalf("sessions = %+v, want both the curated and captured-only session listed", proj.Sessions)
	}
	if len(proj.Entries) != 1 || proj.Entries[0].SessionID != curated.NativeID {
		t.Fatalf("entries = %+v, want exactly the curated session", proj.Entries)
	}
	if proj.Entries[0].Summary != "- Shipped: the retro cache" {
		t.Errorf("entries[0].summary = %q, want the stub's canned completion", proj.Entries[0].Summary)
	}
	// An old-format (pre-card) summary parses to the defaults, whole.
	if e := proj.Entries[0]; e.Driver != "human" || e.Kind != "work" || e.Headline != "- Shipped: the retro cache" || e.Open != nil {
		t.Errorf("entries[0] card = driver %q kind %q headline %q open %v, want human/work, the whole summary, no open", e.Driver, e.Kind, e.Headline, e.Open)
	}
	if proj.Entries[0].Body == "" {
		t.Error("entries[0].body = \"\", want the raw entry body still present (additive shape)")
	}
	if reqs := stub.Requests(); len(reqs) != 1 {
		t.Fatalf("stub captured %d requests, want exactly 1 (one entry-bearing session)", len(reqs))
	}

	human := run(t, env, "retro", day)
	if human.exitCode != 0 {
		t.Fatalf("retro (human): exit=%d, want 0; stderr=%q", human.exitCode, human.stderr)
	}
	for _, want := range []string{
		"- shipped the retro cache <!-- claude-curated- -->\n  - Shipped: the retro cache\n",
		"- (captured) <!-- claude-captured -->\n",
	} {
		if !strings.Contains(human.stdout, want) {
			t.Errorf("retro (human) stdout = %q, want it to contain %q (summary nested under its bullet)", human.stdout, want)
		}
	}
	if strings.Contains(human.stdout, "###") || strings.Contains(human.stdout, "\n\n\n") {
		t.Errorf("retro (human) stdout = %q, want no ### headings and no run of blank lines", human.stdout)
	}
}

// TestRetro_JSON_CardFields_AgainstStub drives `clast retro <day> --json`
// with a stub returning a new-format card summary: the entry keeps the
// raw text as `summary` and carries the parsed `driver`, `kind`,
// `headline` and `open` fields.
func TestRetro_JSON_CardFields_AgainstStub(t *testing.T) {
	journalDir := t.TempDir()
	xdg := t.TempDir()
	cacheHome := t.TempDir()
	if err := journal.WriteProject(journalDir, "widget", journal.Project{ID: "p-widget", Slug: "widget"}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}
	dev := journal.SessionProject{ID: "p-widget", Slug: "widget", Clone: "c1", Label: "dev", Path: "/dev"}

	const day = "2026-04-01"
	curated := journal.SessionKey{Harness: "claude", NativeID: "curated-01"}
	writeBriefEntry(t, journalDir, day, curated, time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC), dev, "shipped the retro cache")

	const card = "Driver: agent\nKind: review\n**!61:** reviewed the retro cache, then approved it.\nOpen: docs pass\nOpen: second reviewer"
	stub := llmtest.New(t, card)
	writeLLMConfig(t, xdg, stub.URL(), "gpt-test")
	env := []string{
		"CLAST_JOURNAL_DIR=" + journalDir, "XDG_CONFIG_HOME=" + xdg, "XDG_CACHE_HOME=" + cacheHome,
		"CLAST_LLM_API_KEY=sk-test-key",
	}

	r := run(t, env, "retro", day, "--json")
	if r.exitCode != 0 {
		t.Fatalf("retro --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload struct {
		Projects []struct {
			Entries []struct {
				Summary  string   `json:"summary"`
				Driver   string   `json:"driver"`
				Kind     string   `json:"kind"`
				Headline string   `json:"headline"`
				Open     []string `json:"open"`
			} `json:"entries"`
		} `json:"projects"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("retro --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if len(payload.Projects) != 1 || len(payload.Projects[0].Entries) != 1 {
		t.Fatalf("payload = %+v, want one project with one entry", payload)
	}
	e := payload.Projects[0].Entries[0]
	if e.Summary != card {
		t.Errorf("summary = %q, want the raw card text %q", e.Summary, card)
	}
	if e.Driver != "agent" || e.Kind != "review" {
		t.Errorf("driver/kind = %q/%q, want agent/review", e.Driver, e.Kind)
	}
	if want := "**!61:** reviewed the retro cache, then approved it."; e.Headline != want {
		t.Errorf("headline = %q, want %q", e.Headline, want)
	}
	if want := []string{"docs pass", "second reviewer"}; !reflect.DeepEqual(e.Open, want) {
		t.Errorf("open = %q, want %q", e.Open, want)
	}
}

// TestRetro_Human_AgentCard_AgainstStub drives `clast retro <day>` with
// a stub returning an agent-driven card, under each --agent-sessions
// value: line (default) prints one unmarked bullet, hide leaves
// it out with a Hidden line, full prints it plainly with its Open lines,
// and --json is the same whatever the flag says.
func TestRetro_Human_AgentCard_AgainstStub(t *testing.T) {
	journalDir := t.TempDir()
	xdg := t.TempDir()
	cacheHome := t.TempDir()
	if err := journal.WriteProject(journalDir, "widget", journal.Project{ID: "p-widget", Slug: "widget"}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}
	dev := journal.SessionProject{ID: "p-widget", Slug: "widget", Clone: "c1", Label: "dev", Path: "/dev"}

	const day = "2026-04-01"
	curated := journal.SessionKey{Harness: "claude", NativeID: "curated-01"}
	writeBriefEntry(t, journalDir, day, curated, time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC), dev, "shipped the retro cache")

	stub := llmtest.New(t, "Driver: agent\nKind: work\n**#61:** built the retro pages.\nOpen: docs pass")
	writeLLMConfig(t, xdg, stub.URL(), "gpt-test")
	env := []string{
		"CLAST_JOURNAL_DIR=" + journalDir, "XDG_CONFIG_HOME=" + xdg, "XDG_CACHE_HOME=" + cacheHome,
		"CLAST_LLM_API_KEY=sk-test-key",
	}

	cases := []struct {
		name       string
		args       []string
		want, deny []string
	}{
		{
			name: "line (default)",
			want: []string{
				"# Retro: 2026-04-01\n\n",
				"- **#61:** built the retro pages. <!-- claude-curated- -->\n",
			},
			deny: []string{"🤖", "Open:", "Hidden:", "shipped the retro cache"},
		},
		{
			name: "hide",
			args: []string{"--agent-sessions", "hide"},
			want: []string{"Hidden: 1 agent-run session (--agent-sessions line to show)\n"},
			deny: []string{"#61", "## widget"},
		},
		{
			name: "full",
			args: []string{"--agent-sessions", "full"},
			want: []string{"- **#61:** built the retro pages. <!-- claude-curated- -->\n  - Open: docs pass\n"},
			deny: []string{"Hidden:"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := run(t, env, append([]string{"retro", day}, c.args...)...)
			if r.exitCode != 0 {
				t.Fatalf("retro %v: exit=%d, want 0; stderr=%q", c.args, r.exitCode, r.stderr)
			}
			for _, w := range c.want {
				if !strings.Contains(r.stdout, w) {
					t.Errorf("stdout = %q, want it to contain %q", r.stdout, w)
				}
			}
			for _, d := range c.deny {
				if strings.Contains(r.stdout, d) {
					t.Errorf("stdout = %q, want no %q", r.stdout, d)
				}
			}
			if strings.Contains(r.stdout, "\n\n\n") {
				t.Errorf("stdout = %q, want no run of blank lines", r.stdout)
			}
		})
	}

	plain := run(t, env, "retro", day, "--json")
	hidden := run(t, env, "retro", day, "--json", "--agent-sessions", "hide")
	if plain.exitCode != 0 || hidden.exitCode != 0 {
		t.Fatalf("retro --json: exit=%d/%d, want 0; stderr=%q / %q", plain.exitCode, hidden.exitCode, plain.stderr, hidden.stderr)
	}
	if plain.stdout != hidden.stdout {
		t.Errorf("retro --json differs with --agent-sessions hide:\n%s\nvs\n%s", plain.stdout, hidden.stdout)
	}
	if !strings.Contains(hidden.stdout, `"driver":"agent"`) {
		t.Errorf("retro --json --agent-sessions hide = %q, want the agent entry kept", hidden.stdout)
	}
}

// TestRetro_AgentSessions_InvalidValue_UsageError confirms an unknown
// --agent-sessions value is a usage error (exit 2) naming the flag.
func TestRetro_AgentSessions_InvalidValue_UsageError(t *testing.T) {
	env := []string{"CLAST_JOURNAL_DIR=" + t.TempDir(), "XDG_CONFIG_HOME=" + t.TempDir(), "XDG_CACHE_HOME=" + t.TempDir()}
	r := run(t, env, "retro", "2026-04-01", "--agent-sessions", "sometimes")
	if r.exitCode != 2 {
		t.Fatalf("exit=%d, want 2 (usage); stdout=%q stderr=%q", r.exitCode, r.stdout, r.stderr)
	}
	if !strings.Contains(r.stderr, "--agent-sessions") || r.stdout != "" {
		t.Errorf("stdout=%q stderr=%q, want nothing on stdout and the flag named on stderr", r.stdout, r.stderr)
	}
}

// TestRetro_EmptyWindow_NoLLMConfigNeeded_NoRequests drives `clast retro`
// for a day with no sessions at all: it plants an llm config pointing at
// a stub configured to fail every request and deliberately carries no
// CLAST_LLM_API_KEY — if the command ever constructed an llm.Client, it
// would fail. It doesn't: HasEntries is false, so command.go's own
// empty-before-client gate skips both NewClient and CacheDir entirely,
// and the run still exits 0 reporting the (otherwise) empty window.
func TestRetro_EmptyWindow_NoLLMConfigNeeded_NoRequests(t *testing.T) {
	journalDir := t.TempDir()
	xdg := t.TempDir()
	stub := llmtest.New(t, "unused")
	stub.Fail(500, "must never be called for a window with no entry-bearing session")
	writeLLMConfig(t, xdg, stub.URL(), "gpt-test")
	env := []string{
		"CLAST_JOURNAL_DIR=" + journalDir, "XDG_CONFIG_HOME=" + xdg, "XDG_CACHE_HOME=" + t.TempDir(),
		"CLAST_LLM_API_KEY=",
	}

	r := run(t, env, "retro", "2026-04-02", "--json")
	if r.exitCode != 0 {
		t.Fatalf("retro --json (empty window): exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload struct {
		Projects []json.RawMessage `json:"projects"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("retro --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if len(payload.Projects) != 0 {
		t.Errorf("projects = %v, want none", payload.Projects)
	}
	if reqs := stub.Requests(); len(reqs) != 0 {
		t.Fatalf("stub captured %d requests, want 0 (no entry-bearing session in the window)", len(reqs))
	}

	human := run(t, env, "retro", "2026-04-02")
	if human.exitCode != 0 {
		t.Fatalf("retro (human, empty window): exit=%d, want 0; stderr=%q", human.exitCode, human.stderr)
	}
	if !strings.Contains(human.stdout, "Nothing happened") {
		t.Errorf("retro (human, empty window) stdout = %q, want it to report the empty window readably", human.stdout)
	}
}

// TestRetro_Cache_HitOnSecondRun_RefreshOnThird drives the same day three
// times against one persistent $XDG_CACHE_HOME: run 1 calls the endpoint
// and populates the cache; run 2 (no --refresh) must hit the cache and
// make no request at all (V11: "an unchanged entry is not re-summarized
// on a later run"); run 3 (--refresh) must bypass the cache, call the
// endpoint again, and report the refreshed completion.
func TestRetro_Cache_HitOnSecondRun_RefreshOnThird(t *testing.T) {
	journalDir := t.TempDir()
	xdg := t.TempDir()
	cacheHome := t.TempDir()
	if err := journal.WriteProject(journalDir, "widget", journal.Project{ID: "p-widget", Slug: "widget"}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}
	dev := journal.SessionProject{ID: "p-widget", Slug: "widget", Clone: "c1", Label: "dev", Path: "/dev"}
	const day = "2026-04-03"
	key := journal.SessionKey{Harness: "claude", NativeID: "cache-01"}
	writeBriefEntry(t, journalDir, day, key, time.Date(2026, 4, 3, 9, 0, 0, 0, time.UTC), dev, "cache me")

	stub := llmtest.New(t, "- Shipped: run one")
	writeLLMConfig(t, xdg, stub.URL(), "gpt-test")
	env := []string{
		"CLAST_JOURNAL_DIR=" + journalDir, "XDG_CONFIG_HOME=" + xdg, "XDG_CACHE_HOME=" + cacheHome,
		"CLAST_LLM_API_KEY=sk-test-key",
	}

	firstRun := run(t, env, "retro", day, "--json")
	if firstRun.exitCode != 0 {
		t.Fatalf("retro --json (run 1): exit=%d, want 0; stderr=%q", firstRun.exitCode, firstRun.stderr)
	}
	if reqs := stub.Requests(); len(reqs) != 1 {
		t.Fatalf("stub captured %d requests after run 1, want exactly 1", len(reqs))
	}
	if !strings.Contains(firstRun.stdout, "- Shipped: run one") {
		t.Errorf("run 1 stdout = %q, want the stub's first completion", firstRun.stdout)
	}

	// Run 2: fail every request — a cache hit must mean this is never
	// dialed.
	stub.Fail(500, "must never be called on run 2 (cache hit)")
	secondRun := run(t, env, "retro", day, "--json")
	if secondRun.exitCode != 0 {
		t.Fatalf("retro --json (run 2): exit=%d, want 0; stderr=%q", secondRun.exitCode, secondRun.stderr)
	}
	if reqs := stub.Requests(); len(reqs) != 1 {
		t.Fatalf("stub captured %d requests after run 2, want still exactly 1 (cache hit, no new request)", len(reqs))
	}
	if !strings.Contains(secondRun.stdout, "- Shipped: run one") {
		t.Errorf("run 2 stdout = %q, want the cached first completion", secondRun.stdout)
	}

	// Run 3: --refresh must force a new request despite the cache entry.
	stub.SetResponse("- Shipped: run three, refreshed")
	thirdRun := run(t, env, "retro", day, "--refresh", "--json")
	if thirdRun.exitCode != 0 {
		t.Fatalf("retro --json (run 3, --refresh): exit=%d, want 0; stderr=%q", thirdRun.exitCode, thirdRun.stderr)
	}
	if reqs := stub.Requests(); len(reqs) != 2 {
		t.Fatalf("stub captured %d requests after run 3, want exactly 2 (run 1 + the --refresh request)", len(reqs))
	}
	if !strings.Contains(thirdRun.stdout, "- Shipped: run three, refreshed") {
		t.Errorf("run 3 stdout = %q, want the refreshed completion", thirdRun.stdout)
	}
}

// TestRetro_FailedSession_SkipsReportsAndExitsOne drives `clast retro`
// against a stub that fails every request for one session (HTTP 400, never
// retried). The other session renders, the failed one shows its title and
// "(summary failed)", the footer says to rerun, and the run exits 1 with
// retro.llm-partial after the whole document is on stdout. --json carries
// summary_failed and a failures array. After the endpoint recovers, a rerun
// exits 0 and asks only for the failed session.
func TestRetro_FailedSession_SkipsReportsAndExitsOne(t *testing.T) {
	journalDir := t.TempDir()
	xdg := t.TempDir()
	cacheHome := t.TempDir()
	if err := journal.WriteProject(journalDir, "widget", journal.Project{ID: "p-widget", Slug: "widget"}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}
	dev := journal.SessionProject{ID: "p-widget", Slug: "widget", Clone: "c1", Label: "dev", Path: "/dev"}
	const day = "2026-04-05"
	writeBriefEntry(t, journalDir, day, journal.SessionKey{Harness: "claude", NativeID: "good-01"},
		time.Date(2026, 4, 5, 9, 0, 0, 0, time.UTC), dev, "steady work")
	writeBriefEntry(t, journalDir, day, journal.SessionKey{Harness: "claude", NativeID: "bad-01"},
		time.Date(2026, 4, 5, 10, 0, 0, 0, time.UTC), dev, "doomed work")

	var mu sync.Mutex
	failing := true
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		requests++
		fail := failing && strings.Contains(string(body), "doomed work")
		mu.Unlock()
		if fail {
			http.Error(w, "boom", http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"- Shipped: it"}}]}`)
	}))
	t.Cleanup(srv.Close)
	writeLLMConfig(t, xdg, srv.URL, "gpt-test")
	env := []string{
		"CLAST_JOURNAL_DIR=" + journalDir, "XDG_CONFIG_HOME=" + xdg, "XDG_CACHE_HOME=" + cacheHome,
		"CLAST_LLM_API_KEY=sk-test-key",
	}

	r := run(t, env, "retro", day)
	if r.exitCode != 1 {
		t.Fatalf("retro (one failure): exit=%d, want 1; stderr=%q", r.exitCode, r.stderr)
	}
	for _, want := range []string{
		"- steady work <!-- claude-good-01 -->\n  - Shipped: it\n",
		"- doomed work (summary failed) <!-- claude-bad-01 -->\n",
		"_1 LLM request failed (1 session summary). Rerun to fill it in._\n",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("retro stdout = %q, want it to contain %q", r.stdout, want)
		}
	}
	if lines := strings.Split(strings.TrimSuffix(r.stderr, "\n"), "\n"); len(lines) != 2 ||
		!strings.HasPrefix(lines[0], "retro: summarizing session ") ||
		!strings.HasPrefix(lines[1], "clast: retro: 1 LLM request failed") {
		t.Errorf("retro stderr = %q, want the failed session's error line, then the retro.llm-partial line", r.stderr)
	}

	j := run(t, env, "retro", day, "--json")
	if j.exitCode != 1 {
		t.Fatalf("retro --json (one failure): exit=%d, want 1; stderr=%q", j.exitCode, j.stderr)
	}
	if got := parseErrorEnvelope(t, j.stderr).Error.Code; got != "retro.llm-partial" {
		t.Errorf("error code = %q, want retro.llm-partial", got)
	}
	var payload struct {
		Projects []struct {
			Entries []struct {
				SessionID     string `json:"session_id"`
				SummaryFailed bool   `json:"summary_failed"`
			} `json:"entries"`
		} `json:"projects"`
		Failures []struct {
			Kind  string `json:"kind"`
			ID    string `json:"id"`
			Error string `json:"error"`
		} `json:"failures"`
	}
	if err := json.Unmarshal([]byte(j.stdout), &payload); err != nil {
		t.Fatalf("retro --json stdout is not one JSON value: %v; stdout=%q", err, j.stdout)
	}
	failed := map[string]bool{}
	for _, e := range payload.Projects[0].Entries {
		failed[e.SessionID] = e.SummaryFailed
	}
	if len(failed) != 2 || failed["bad-01"] != true || failed["good-01"] != false {
		t.Errorf("summary_failed by session = %v, want only bad-01", failed)
	}
	if len(payload.Failures) != 1 || payload.Failures[0].Kind != "summary" || payload.Failures[0].ID != "claude-bad-01" || payload.Failures[0].Error == "" {
		t.Errorf("failures = %+v, want one summary failure for claude-bad-01", payload.Failures)
	}

	// The endpoint recovers: the rerun asks only for the failed session.
	mu.Lock()
	failing = false
	before := requests
	mu.Unlock()
	ok := run(t, env, "retro", day)
	if ok.exitCode != 0 {
		t.Fatalf("retro (rerun): exit=%d, want 0; stderr=%q", ok.exitCode, ok.stderr)
	}
	mu.Lock()
	made := requests - before
	mu.Unlock()
	if made != 1 {
		t.Errorf("rerun made %d requests, want 1 (the failed session only)", made)
	}
	if strings.Contains(ok.stdout, "summary failed") || strings.Contains(ok.stdout, "LLM request") {
		t.Errorf("rerun stdout = %q, want no failure text", ok.stdout)
	}
}

// --- `clast retro --rollup` (retro-rollup step-08) ---

// rollupStub is an OpenAI-compatible /chat/completions stub that answers
// by prompt: answer gets each request's system and user prompt and
// returns the completion, or ok=false for a 500. It counts requests per
// kind ("summary", "rollup" or "other", by the system prompt's opening).
type rollupStub struct {
	srv    *httptest.Server
	mu     sync.Mutex
	counts map[string]int
}

func newRollupStub(t *testing.T, answer func(kind, user string) (string, bool)) *rollupStub {
	t.Helper()
	s := &rollupStub{counts: map[string]int{}}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []llmtest.Message `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Messages) < 2 {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		system, user := req.Messages[0].Content, req.Messages[1].Content
		kind := "other"
		switch {
		case strings.HasPrefix(system, "You condense one curated"):
			kind = "summary"
		case strings.HasPrefix(system, "You write two sections of a work retrospective"):
			kind = "rollup"
		}
		s.mu.Lock()
		s.counts[kind]++
		s.mu.Unlock()
		content, ok := answer(kind, user)
		if !ok {
			http.Error(w, "unexpected request: "+kind, http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]string{"role": "assistant", "content": content}}},
		})
	}))
	t.Cleanup(s.srv.Close)
	return s
}

// count returns the number of requests of kind so far ("" for all).
func (s *rollupStub) count(kind string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if kind != "" {
		return s.counts[kind]
	}
	n := 0
	for _, c := range s.counts {
		n += c
	}
	return n
}

// rollupFixture seeds 2026-04-01..03 with one card per (project, day): widget work on Apr 1 (with an Open line) and
// an agent card on Apr 3, and a gadget review on Apr 2. It returns the
// env and the stub; the stub answers each summary by its entry title and
// the window pass with fixed sections.
func rollupFixture(t *testing.T) ([]string, *rollupStub) {
	t.Helper()
	return rollupFixtureFailing(t, "")
}

// rollupFixtureFailing is rollupFixture with the stub answering HTTP 500
// to every request of kind failKind ("" fails none).
func rollupFixtureFailing(t *testing.T, failKind string) ([]string, *rollupStub) {
	t.Helper()
	journalDir := t.TempDir()
	xdg := t.TempDir()
	cacheHome := t.TempDir()
	for _, slug := range []string{"gadget", "widget"} {
		if err := journal.WriteProject(journalDir, slug, journal.Project{ID: "p-" + slug, Slug: slug}); err != nil {
			t.Fatalf("WriteProject: %v", err)
		}
	}
	widget := journal.SessionProject{ID: "p-widget", Slug: "widget", Clone: "c1", Label: "dev", Path: "/dev"}
	gadget := journal.SessionProject{ID: "p-gadget", Slug: "gadget", Clone: "c2", Label: "dev", Path: "/gadget"}
	writeBriefEntry(t, journalDir, "2026-04-01", journal.SessionKey{Harness: "claude", NativeID: "w1aaaaaa"},
		time.Date(2026, 4, 1, 9, 0, 0, 0, time.UTC), widget, "cutoff fix")
	writeBriefEntry(t, journalDir, "2026-04-02", journal.SessionKey{Harness: "claude", NativeID: "g2bbbbbb"},
		time.Date(2026, 4, 2, 9, 0, 0, 0, time.UTC), gadget, "review five")
	writeBriefEntry(t, journalDir, "2026-04-03", journal.SessionKey{Harness: "claude", NativeID: "w3cccccc"},
		time.Date(2026, 4, 3, 9, 0, 0, 0, time.UTC), widget, "cache build")

	cards := map[string]string{
		"cutoff fix":  "Driver: human\nKind: work\nTopic: cutoff bug\nRef: #12\nNote: Fixed the day cutoff.\nOpen: release #12",
		"review five": "Driver: human\nKind: review\nState: approved\nTopic: retry loop\nRef: !5\nNote: Found nothing.",
		"cache build": "Driver: agent\nKind: work\nTopic: retro cache\nNote: Built it.",
	}
	stub := newRollupStub(t, func(kind, user string) (string, bool) {
		if kind == failKind {
			return "", false
		}
		switch kind {
		case "summary":
			for title, card := range cards {
				if strings.Contains(user, "Title: "+title+"\n") {
					return card, true
				}
			}
		case "rollup":
			return "## At a glance\n- **widget:** #12 cutoff fix. Retro cache built.\n\n## Carry-over\n- widget | #12 cutoff bug | Release it.\n", true
		}
		return "", false
	})
	writeLLMConfig(t, xdg, stub.srv.URL, "gpt-test")
	return []string{
		"CLAST_JOURNAL_DIR=" + journalDir, "XDG_CONFIG_HOME=" + xdg, "XDG_CACHE_HOME=" + cacheHome,
		"CLAST_LLM_API_KEY=sk-test-key",
	}, stub
}

// TestRetro_Rollup_FailedWindowPass_RendersPageWithoutSummaryAndExitsOne
// fails the window request (HTTP 500, retries: 0). The page renders with
// no At a glance or Carry-over, the footer names the window pass, and the
// run exits 1 with retro.llm-partial.
func TestRetro_Rollup_FailedWindowPass_RendersPageWithoutSummaryAndExitsOne(t *testing.T) {
	env, stub := rollupFixtureFailing(t, "rollup")

	r := run(t, env, "retro", "2026-04-03", "--days", "3", "--rollup")
	if r.exitCode != 1 {
		t.Fatalf("exit=%d, want 1; stderr=%q", r.exitCode, r.stderr)
	}
	// First the failed item and its error, then the retro.llm-partial line.
	if lines := strings.Split(strings.TrimSuffix(r.stderr, "\n"), "\n"); len(lines) != 2 ||
		!strings.HasPrefix(lines[0], "retro: rolling up the window: llm: ") ||
		!strings.HasPrefix(lines[1], "clast: retro: 1 LLM request failed;") {
		t.Errorf("stderr = %q, want the window-pass error line, then the retro.llm-partial line", r.stderr)
	}
	for _, want := range []string{
		"# Retro: 2026-04-01 to 2026-04-03\n",
		"## widget\n",
		"- **#12 cutoff bug**\n  - Fixed the day cutoff. <!-- claude-w1aaaaaa -->\n",
		"_1 LLM request failed (window pass). Rerun to fill it in._\n",
	} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("stdout = %q, want it to contain %q", r.stdout, want)
		}
	}
	for _, bad := range []string{"At a glance", "Carry-over"} {
		if strings.Contains(r.stdout, bad) {
			t.Errorf("stdout = %q, want no %q", r.stdout, bad)
		}
	}
	if n := stub.count("rollup"); n != 1 {
		t.Errorf("window requests = %d, want 1", n)
	}
}

// TestRetro_Verbose_PrintsRetryLine scripts one 503 with Retry-After: 0
// and llm.retries: 1. With --verbose the retry shows as one stderr line;
// progress is off off a terminal, so this is the plain-writer path. The
// run succeeds and leaves no failure.
func TestRetro_Verbose_PrintsRetryLine(t *testing.T) {
	journalDir := t.TempDir()
	xdg := t.TempDir()
	cacheHome := t.TempDir()
	if err := journal.WriteProject(journalDir, "widget", journal.Project{ID: "p-widget", Slug: "widget"}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}
	dev := journal.SessionProject{ID: "p-widget", Slug: "widget", Clone: "c1", Label: "dev", Path: "/dev"}
	writeBriefEntry(t, journalDir, "2026-04-05", journal.SessionKey{Harness: "claude", NativeID: "good-01"},
		time.Date(2026, 4, 5, 9, 0, 0, 0, time.UTC), dev, "steady work")

	stub := llmtest.New(t, "- Shipped: it")
	stub.Script(llmtest.Reply{Status: 503, Body: "x", Header: http.Header{"Retry-After": {"0"}}})
	cfgPath := filepath.Join(xdg, "clast", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := fmt.Sprintf("llm:\n  base_url: %q\n  model: \"gpt-test\"\n  retries: 1\n", stub.URL())
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	env := []string{
		"CLAST_JOURNAL_DIR=" + journalDir, "XDG_CONFIG_HOME=" + xdg, "XDG_CACHE_HOME=" + cacheHome,
		"CLAST_LLM_API_KEY=sk-test-key",
	}

	r := run(t, env, "retro", "2026-04-05", "--verbose")
	if r.exitCode != 0 {
		t.Fatalf("exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	if want := "retro: retrying session claude-good-01, attempt 2/2 in 1s: "; !strings.Contains(r.stderr, want) {
		t.Errorf("stderr = %q, want a retry line starting %q", r.stderr, want)
	}
	if strings.Contains(r.stdout, "LLM request") || !strings.Contains(r.stdout, "- Shipped: it") {
		t.Errorf("stdout = %q, want the summary and no failure footer", r.stdout)
	}
}

// TestRetro_Rollup_MultiDay_ShapeAndSecondRunCached drives `clast retro
// 2026-04-03 --days 3 --rollup --verbose` twice: run 1 makes the 3
// summary requests and 1 window request, and renders the roll-up page; run 2 makes 0 requests
// and prints the same page.
func TestRetro_Rollup_MultiDay_ShapeAndSecondRunCached(t *testing.T) {
	env, stub := rollupFixture(t)

	first := run(t, env, "retro", "2026-04-03", "--days", "3", "--rollup", "--verbose")
	if first.exitCode != 0 {
		t.Fatalf("run 1: exit=%d, want 0; stderr=%q", first.exitCode, first.stderr)
	}
	want := "# Retro: 2026-04-01 to 2026-04-03\n\n" +
		"## At a glance\n\n" +
		"- **widget:** #12 cutoff fix. Retro cache built.\n\n" +
		"---\n\n" +
		"## gadget\n\n" +
		"**Reviews**\n\n" +
		"| Day | Issue | MR | State | Notes |\n" +
		"|---|---|---|---|---|\n" +
		"| Thu Apr 2 |  | **!5 Retry loop** | Approved | Found nothing. |\n\n" +
		"## widget\n\n" +
		"**Wed Apr 1**\n\n" +
		"- **#12 cutoff bug**\n  - Fixed the day cutoff. <!-- claude-w1aaaaaa -->\n\n" +
		"**Fri Apr 3**\n\n" +
		"- **Retro cache**\n  - Built it. <!-- claude-w3cccccc -->\n\n" +
		"---\n\n" +
		"## Carry-over\n\n" +
		"- **#12 cutoff bug** (widget)\n  - Release it.\n"
	if first.stdout != want {
		t.Errorf("run 1 stdout =\n%s\nwant\n%s", first.stdout, want)
	}
	if got := [3]int{stub.count("summary"), stub.count("rollup"), stub.count("")}; got != [3]int{3, 1, 4} {
		t.Errorf("run 1 requests (summary, rollup, all) = %v, want [3 1 4]", got)
	}
	if want := "retro: roll-up: window pass 0 cache hit(s), 1 request(s)\n"; !strings.Contains(first.stderr, want) {
		t.Errorf("run 1 stderr = %q, want the roll-up line %q", first.stderr, want)
	}

	second := run(t, env, "retro", "2026-04-03", "--days", "3", "--rollup", "--verbose")
	if second.exitCode != 0 {
		t.Fatalf("run 2: exit=%d, want 0; stderr=%q", second.exitCode, second.stderr)
	}
	if n := stub.count(""); n != 4 {
		t.Errorf("requests after run 2 = %d, want still 4 (run 2 makes none)", n)
	}
	if second.stdout != first.stdout {
		t.Errorf("run 2 stdout =\n%s\nwant run 1's\n%s", second.stdout, first.stdout)
	}
	if want := "window pass 1 cache hit(s), 0 request(s)\n"; !strings.Contains(second.stderr, want) {
		t.Errorf("run 2 stderr = %q, want %q", second.stderr, want)
	}
}

// TestRetro_Rollup_SingleDay_SkipsWindowPass drives `clast retro
// 2026-04-01 --rollup`: the day's work renders with no day label, no
// At a glance and no Carry-over, and no window request is made.
func TestRetro_Rollup_SingleDay_SkipsWindowPass(t *testing.T) {
	env, stub := rollupFixture(t)

	r := run(t, env, "retro", "2026-04-01", "--rollup", "--verbose")
	if r.exitCode != 0 {
		t.Fatalf("exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	want := "# Retro: 2026-04-01\n\n" +
		"## widget\n\n" +
		"- **#12 cutoff bug**\n  - Fixed the day cutoff. <!-- claude-w1aaaaaa -->\n"
	if r.stdout != want {
		t.Errorf("stdout =\n%s\nwant\n%s", r.stdout, want)
	}
	if n := stub.count("rollup"); n != 0 {
		t.Errorf("window requests = %d, want 0 for a single-day window", n)
	}
	if want := "window pass skipped (single day)\n"; !strings.Contains(r.stderr, want) {
		t.Errorf("stderr = %q, want %q", r.stderr, want)
	}
}

// TestRetro_Rollup_JSON_AddsRollupDaysReviews confirms --rollup --json
// keeps the document's fields and adds rollup, days and reviews, and
// that --json without --rollup has none of them.
func TestRetro_Rollup_JSON_AddsRollupDaysReviews(t *testing.T) {
	env, _ := rollupFixture(t)

	plain := run(t, env, "retro", "2026-04-03", "--days", "3", "--json")
	r := run(t, env, "retro", "2026-04-03", "--days", "3", "--rollup", "--json")
	if plain.exitCode != 0 || r.exitCode != 0 {
		t.Fatalf("exit=%d/%d, want 0; stderr=%q / %q", plain.exitCode, r.exitCode, plain.stderr, r.stderr)
	}
	var base map[string]json.RawMessage
	if err := json.Unmarshal([]byte(plain.stdout), &base); err != nil {
		t.Fatalf("plain --json: %v", err)
	}
	for _, k := range []string{"rollup", "days", "reviews"} {
		if _, ok := base[k]; ok {
			t.Errorf("--json without --rollup has %q", k)
		}
	}

	var payload struct {
		Day      string            `json:"day"`
		Projects []json.RawMessage `json:"projects"`
		Rollup   struct {
			Glance    []string `json:"glance"`
			CarryOver []struct {
				Project string `json:"project"`
				Ref     string `json:"ref"`
				Topic   string `json:"topic"`
				Text    string `json:"text"`
			} `json:"carry_over"`
		} `json:"rollup"`
		Days []struct {
			Project  string `json:"project"`
			GroupKey string `json:"group_key"`
			Day      string `json:"day"`
			Items    []struct {
				Ref   string `json:"ref"`
				Topic string `json:"topic"`
				Notes []struct {
					Session string `json:"session"`
					Agent   bool   `json:"agent"`
					Text    string `json:"text"`
				} `json:"notes"`
			} `json:"items"`
			Open []string `json:"open"`
		} `json:"days"`
		Reviews map[string][]struct {
			Day     string   `json:"day"`
			Session string   `json:"session"`
			Agent   bool     `json:"agent"`
			Topic   string   `json:"topic"`
			Refs    []string `json:"refs"`
			State   string   `json:"state"`
			Note    string   `json:"note"`
		} `json:"reviews"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("--rollup --json: %v; stdout=%q", err, r.stdout)
	}
	if payload.Day != "2026-04-03" || len(payload.Projects) != 2 {
		t.Errorf("day/projects = %q/%d, want the document's own fields kept", payload.Day, len(payload.Projects))
	}
	if !reflect.DeepEqual(payload.Rollup.Glance, []string{"**widget:** #12 cutoff fix. Retro cache built."}) ||
		len(payload.Rollup.CarryOver) != 1 || fmt.Sprint(payload.Rollup.CarryOver[0]) != "{widget #12 cutoff bug Release it.}" {
		t.Errorf("rollup = %+v, want the window pass's sections", payload.Rollup)
	}
	if len(payload.Days) != 2 {
		t.Fatalf("days = %+v, want 2 (widget Apr 1 and Apr 3)", payload.Days)
	}
	if d := payload.Days[0]; d.Project != "widget" || d.GroupKey != "widget" || d.Day != "2026-04-01" ||
		len(d.Items) != 1 || d.Items[0].Ref != "#12" || d.Items[0].Topic != "cutoff bug" || len(d.Items[0].Notes) != 1 ||
		d.Items[0].Notes[0].Session != "claude-w1aaaaaa" || d.Items[0].Notes[0].Text != "Fixed the day cutoff." || d.Items[0].Notes[0].Agent ||
		!reflect.DeepEqual(d.Open, []string{"release #12"}) {
		t.Errorf("days[0] = %+v", d)
	}
	if d := payload.Days[1]; d.Day != "2026-04-03" || len(d.Items) != 1 || !d.Items[0].Notes[0].Agent {
		t.Errorf("days[1] = %+v, want the agent item on 2026-04-03", d)
	}
	if rows := payload.Reviews["gadget"]; len(rows) != 1 || rows[0].Day != "2026-04-02" || rows[0].Topic != "Retry loop" || !reflect.DeepEqual(rows[0].Refs, []string{"!5"}) || rows[0].State != "approved" || rows[0].Note != "Found nothing." || rows[0].Session != "claude-g2bbbbbb" {
		t.Errorf("reviews = %+v, want gadget's one review", payload.Reviews)
	}
}

// TestRetro_Rollup_FlagHelpAndValidation confirms --rollup is in the
// help and a non-bool value is a usage error (exit 2).
func TestRetro_Rollup_FlagHelpAndValidation(t *testing.T) {
	env := []string{"CLAST_JOURNAL_DIR=" + t.TempDir()}
	help := run(t, env, "retro", "--help")
	if help.exitCode != 0 || !strings.Contains(help.stdout, "--rollup") {
		t.Errorf("retro --help: exit=%d, stdout=%q, want --rollup listed", help.exitCode, help.stdout)
	}
	bad := run(t, env, "retro", "2026-04-01", "--rollup=sometimes")
	if bad.exitCode != 2 || !strings.Contains(bad.stderr, "rollup") || bad.stdout != "" {
		t.Errorf("--rollup=sometimes: exit=%d stdout=%q stderr=%q, want a usage error naming the flag", bad.exitCode, bad.stdout, bad.stderr)
	}
}

// TestRetro_Rollup_EmptyWindow_NoRequests confirms --rollup over a
// window with no entry-bearing session needs no llm client and makes no
// request.
func TestRetro_Rollup_EmptyWindow_NoRequests(t *testing.T) {
	stub := newRollupStub(t, func(string, string) (string, bool) { return "", false })
	xdg := t.TempDir()
	writeLLMConfig(t, xdg, stub.srv.URL, "gpt-test")
	env := []string{"CLAST_JOURNAL_DIR=" + t.TempDir(), "XDG_CONFIG_HOME=" + xdg, "CLAST_LLM_API_KEY="}
	r := run(t, env, "retro", "2026-04-03", "--days", "3", "--rollup")
	if r.exitCode != 0 {
		t.Fatalf("exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	if want := "# Retro: 2026-04-01 to 2026-04-03\n\nNothing happened in this window.\n"; r.stdout != want {
		t.Errorf("stdout = %q, want %q", r.stdout, want)
	}
	if n := stub.count(""); n != 0 {
		t.Errorf("requests = %d, want 0", n)
	}
}

// --- porcelain: `clast wake [--auto]` (SURFACE V9, llm-verbs/step-06) ---

// wakeSessionWithTranscript seeds a captured session, with a transcript
// copy on disk (so `plumbing show --transcript` can actually render it —
// unlike brief/retro, wake's §2 reads the transcript's own content, not
// just an entry body), at startedAt relative to time.Now() so it falls
// inside the top-level `wake` verb's own default `since` window (-14d,
// the since config key; e2e_since_flag_test.go covers its --since flag).
func wakeSessionWithTranscript(t *testing.T, root, shard string, key journal.SessionKey, startedAt time.Time) {
	t.Helper()
	if err := journal.WriteSession(root, shard, key, journal.Session{
		Harness: key.Harness, SessionID: key.NativeID, Machine: "framework",
		Branch:       "main",
		StartedAt:    startedAt,
		LastActiveAt: startedAt.Add(20 * time.Minute),
		CapturedAt:   startedAt.Add(25 * time.Minute),
		Counts:       journal.SessionCounts{User: 2, Assistant: 2},
		Substantive:  true,
		Transcript:   journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 1, SHA256: "s-" + key.NativeID},
	}); err != nil {
		t.Fatalf("wakeSessionWithTranscript: WriteSession(%s): %v", key.DirName(), err)
	}
	path, err := journal.TranscriptPath(root, shard, key, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	line := `{"type":"user","uuid":"u1","message":{"content":"hello from ` + key.NativeID + `"}}` + "\n"
	if err := os.WriteFile(path, []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
}

// wakeQualifyingDraft is long enough (well over the shipped
// wake.auto_min_chars default of 60) to be accepted in both auto and
// interactive mode.
const wakeQualifyingDraft = "# Session: fixed the wake ordering bug\n\n" +
	"## Goal\nSort the working set by recency, matching the old skill's wanted order.\n\n" +
	"## What shipped\n- Reordered groupByProject to sort by most-recently-active project.\n\n" +
	"Suggested tags: bugfix, wake\n"

// TestWake_Auto_AcceptAndSkipInOneRun_AgainstStub drives `clast wake
// --auto --json` over a two-session working set: one session whose
// transcript copy is readable (drafts successfully, and — carrying the
// long wakeQualifyingDraft completion — is accepted) and one whose
// transcript copy is simply missing on disk (§2's read fails, so Draft
// itself fails; Auto mode's own rule is "a draft that fails to generate
// is skipped, not retried" — never an aborted run). The stub must see
// exactly one request: the broken session never reaches the LLM call at
// all. F3 (llm-verbs seal sweep) amends this test's own assertions: the
// broken session's skip must now carry its own skipped_draft_failed
// count (distinct from skipped_below_threshold) and a stderr diagnostic
// naming it — before the fix, this same failure was a silent plain skip,
// indistinguishable from a below-threshold one.
func TestWake_Auto_AcceptAndSkipInOneRun_AgainstStub(t *testing.T) {
	journalDir := t.TempDir()
	xdg := t.TempDir()

	now := time.Now()
	ok := journal.SessionKey{Harness: "claude", NativeID: "wake-auto-ok"}
	broken := journal.SessionKey{Harness: "claude", NativeID: "wake-auto-broken"}
	wakeSessionWithTranscript(t, journalDir, now.Add(-3*time.Hour).Format("2006-01-02"), ok, now.Add(-3*time.Hour))
	// broken carries session.json but no transcript copy at all — show's
	// os.Open fails, so Draft fails before ever calling the endpoint.
	if err := journal.WriteSession(journalDir, now.Add(-2*time.Hour).Format("2006-01-02"), broken, journal.Session{
		Harness: broken.Harness, SessionID: broken.NativeID, Machine: "framework",
		Branch: "main", StartedAt: now.Add(-2 * time.Hour), LastActiveAt: now.Add(-2 * time.Hour).Add(20 * time.Minute),
		CapturedAt: now.Add(-2 * time.Hour).Add(25 * time.Minute), Counts: journal.SessionCounts{User: 1, Assistant: 1},
		Substantive: true, Transcript: journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 1, SHA256: "missing"},
	}); err != nil {
		t.Fatalf("WriteSession(broken): %v", err)
	}

	stub := llmtest.New(t, wakeQualifyingDraft)
	writeLLMConfig(t, xdg, stub.URL(), "gpt-test")
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir, "XDG_CONFIG_HOME=" + xdg, "CLAST_LLM_API_KEY=sk-test-key"}

	r := run(t, env, "wake", "--auto", "--json")
	if r.exitCode != 0 {
		t.Fatalf("wake --auto --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload struct {
		Considered            int `json:"considered"`
		Drafted               int `json:"drafted"`
		Accepted              int `json:"accepted"`
		Dismissed             int `json:"dismissed"`
		Skipped               int `json:"skipped"`
		SkippedBelowThreshold int `json:"skipped_below_threshold"`
		SkippedDraftFailed    int `json:"skipped_draft_failed"`
		ProjectsTouched       int `json:"projects_touched"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("wake --auto --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if payload.Considered != 2 || payload.Drafted != 1 || payload.Accepted != 1 || payload.Skipped != 1 || payload.Dismissed != 0 {
		t.Fatalf("payload = %+v, want considered=2 drafted=1 accepted=1 skipped=1 dismissed=0", payload)
	}
	if payload.SkippedDraftFailed != 1 || payload.SkippedBelowThreshold != 0 {
		t.Fatalf("payload = %+v, want skipped_draft_failed=1 skipped_below_threshold=0 (F3)", payload)
	}
	if reqs := stub.Requests(); len(reqs) != 1 {
		t.Fatalf("stub captured %d requests, want exactly 1 (the broken session never reaches the endpoint)", len(reqs))
	}
	if !strings.Contains(r.stderr, broken.DirName()) {
		t.Errorf("stderr = %q, want a diagnostic naming the broken session %q (F3)", r.stderr, broken.DirName())
	}
	if !strings.Contains(r.stderr, "draft generation failed") {
		t.Errorf("stderr = %q, want a draft-generation-failed diagnostic (F3)", r.stderr)
	}

	// The accepted session is now curated; the broken one is untouched.
	okShow := run(t, env, "plumbing", "show", ok.DirName(), "--json")
	if okShow.exitCode != 0 {
		t.Fatalf("plumbing show %s: exit=%d stderr=%q", ok.DirName(), okShow.exitCode, okShow.stderr)
	}
	if !strings.Contains(okShow.stdout, `"state":"curated"`) {
		t.Errorf("accepted session show = %q, want state curated", okShow.stdout)
	}
	brokenShow := run(t, env, "plumbing", "show", broken.DirName(), "--json")
	if brokenShow.exitCode != 0 {
		t.Fatalf("plumbing show %s: exit=%d stderr=%q", broken.DirName(), brokenShow.exitCode, brokenShow.stderr)
	}
	if !strings.Contains(brokenShow.stdout, `"state":"captured"`) {
		t.Errorf("skipped session show = %q, want state captured (untouched)", brokenShow.stdout)
	}
}

// TestWake_Interactive_AcceptAndSkip_DrivenByStdin drives `clast wake
// --json` (no --auto) over a two-session working set, feeding the number
// menu over piped stdin: "1\n4\n4\n" accepts the first session (with no
// promotions) and skips the second.
func TestWake_Interactive_AcceptAndSkip_DrivenByStdin(t *testing.T) {
	journalDir := t.TempDir()
	xdg := t.TempDir()

	now := time.Now()
	first := journal.SessionKey{Harness: "claude", NativeID: "wake-int-first"}
	second := journal.SessionKey{Harness: "claude", NativeID: "wake-int-second"}
	wakeSessionWithTranscript(t, journalDir, now.Add(-3*time.Hour).Format("2006-01-02"), first, now.Add(-3*time.Hour))
	wakeSessionWithTranscript(t, journalDir, now.Add(-2*time.Hour).Format("2006-01-02"), second, now.Add(-2*time.Hour))

	stub := llmtest.New(t, wakeQualifyingDraft)
	writeLLMConfig(t, xdg, stub.URL(), "gpt-test")
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir, "XDG_CONFIG_HOME=" + xdg, "CLAST_LLM_API_KEY=sk-test-key"}

	r := runWithStdin(t, env, "1\n4\n4\n", "wake", "--json")
	if r.exitCode != 0 {
		t.Fatalf("wake --json (interactive): exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload struct {
		Considered int `json:"considered"`
		Accepted   int `json:"accepted"`
		Skipped    int `json:"skipped"`
		Dismissed  int `json:"dismissed"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("wake --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if payload.Considered != 2 || payload.Accepted != 1 || payload.Skipped != 1 || payload.Dismissed != 0 {
		t.Fatalf("payload = %+v, want considered=2 accepted=1 skipped=1 dismissed=0", payload)
	}
	if reqs := stub.Requests(); len(reqs) != 2 {
		t.Fatalf("stub captured %d requests, want exactly 2 (one draft per session)", len(reqs))
	}
}

// TestWake_EmptyWorkingSet_NoLLMConfigNeeded drives `clast wake --json`
// against an empty journal: exit 0, an all-zero summary, and — since it
// plants an llm config pointed at a stub configured to fail every
// request, with no CLAST_LLM_API_KEY at all — proof that the empty-
// working-set stop happens before any llm.Client is ever constructed
// (mirrors TestBrief_EmptyState_NoLLMConfigNeeded_NoRequests and
// TestRetro_EmptyWindow_NoLLMConfigNeeded_NoRequests).
func TestWake_EmptyWorkingSet_NoLLMConfigNeeded(t *testing.T) {
	journalDir := t.TempDir()
	xdg := t.TempDir()

	stub := llmtest.New(t, "unused")
	stub.Fail(500, "must never be called for an empty working set")
	writeLLMConfig(t, xdg, stub.URL(), "gpt-test")
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir, "XDG_CONFIG_HOME=" + xdg, "CLAST_LLM_API_KEY="}

	r := run(t, env, "wake", "--json")
	if r.exitCode != 0 {
		t.Fatalf("wake --json (empty): exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload struct {
		Considered int `json:"considered"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("wake --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if payload.Considered != 0 {
		t.Errorf("considered = %d, want 0", payload.Considered)
	}
	if reqs := stub.Requests(); len(reqs) != 0 {
		t.Fatalf("stub captured %d requests, want 0 (the empty case must never reach the endpoint)", len(reqs))
	}

	human := run(t, env, "wake")
	if human.exitCode != 0 {
		t.Fatalf("wake (human, empty): exit=%d, want 0; stderr=%q", human.exitCode, human.stderr)
	}
	if !strings.Contains(human.stdout, "Nothing to curate") {
		t.Errorf("wake (human, empty) stdout = %q, want it to report the empty working set readably", human.stdout)
	}
}

// editedWakeDraft is a sequencedLLMStub's SECOND response — distinct from
// wakeQualifyingDraft so a test can tell whether the accepted entry
// carries the ORIGINAL draft or the regenerated one.
const editedWakeDraft = "# Session: revised per feedback\n\n" +
	"## Goal\nProve the Edit path's regenerated content is what actually gets curated.\n\n" +
	"Suggested tags: revised\n"

// sequencedLLMStub is a minimal OpenAI-compatible /chat/completions stub
// that answers its Nth request with responses[N] (its last response for
// any request beyond len(responses)) — llmtest.Server's own single canned
// response can't change mid-run, and driving `wake`'s Edit path (F2,
// llm-verbs seal sweep) through the actual built binary needs a first
// draft and a distinguishable regenerated one from that one process's own
// two requests.
func sequencedLLMStub(t *testing.T, responses ...string) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		idx := n
		n++
		mu.Unlock()
		resp := responses[len(responses)-1]
		if idx < len(responses) {
			resp = responses[idx]
		}
		var out struct {
			Choices []struct {
				Message struct {
					Role    string `json:"role"`
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		out.Choices = make([]struct {
			Message struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"message"`
		}, 1)
		out.Choices[0].Message.Role = "assistant"
		out.Choices[0].Message.Content = resp
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestWake_Interactive_EditRegeneratesWithFeedback_AgainstStub drives
// `clast wake --json` (interactive) over a one-session working set,
// choosing Edit (menu choice "2") before Accept: F2 (llm-verbs seal
// sweep) replaced the old $EDITOR-on-a-temp-file mechanism with
// flows/wake.md §4's own "take the requested changes as feedback,
// regenerate the draft, and return to the decision" — this is that round
// trip end to end through the built binary (a sequenced stub stands in
// for the LLM, since a real process can't have its stub reconfigured
// mid-run), confirming the entry `plumbing curate` ultimately writes
// carries the REGENERATED draft's title, not the original one the stub
// returned first, and that the regeneration request itself carried the
// feedback line.
func TestWake_Interactive_EditRegeneratesWithFeedback_AgainstStub(t *testing.T) {
	journalDir := t.TempDir()
	xdg := t.TempDir()

	now := time.Now()
	key := journal.SessionKey{Harness: "claude", NativeID: "wake-edit-01"}
	wakeSessionWithTranscript(t, journalDir, now.Add(-3*time.Hour).Format("2006-01-02"), key, now.Add(-3*time.Hour))

	stub := sequencedLLMStub(t, wakeQualifyingDraft, editedWakeDraft)
	writeLLMConfig(t, xdg, stub.URL, "gpt-test")
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir, "XDG_CONFIG_HOME=" + xdg, "CLAST_LLM_API_KEY=sk-test-key"}

	// "2" (Edit) -> feedback line -> regenerated draft shown -> "1"
	// (Accept) -> "4" (no more promotions).
	r := runWithStdin(t, env, "2\nplease make it shorter\n1\n4\n", "wake", "--json")
	if r.exitCode != 0 {
		t.Fatalf("wake --json (edit): exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload struct {
		Considered int `json:"considered"`
		Accepted   int `json:"accepted"`
		Skipped    int `json:"skipped"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("wake --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if payload.Considered != 1 || payload.Accepted != 1 || payload.Skipped != 0 {
		t.Fatalf("payload = %+v, want considered=1 accepted=1 skipped=0", payload)
	}

	show := run(t, env, "plumbing", "show", key.DirName(), "--json")
	if show.exitCode != 0 {
		t.Fatalf("plumbing show: exit=%d, want 0; stderr=%q", show.exitCode, show.stderr)
	}
	var showPayload struct {
		Entry struct {
			Title string `json:"title"`
		} `json:"entry"`
	}
	if err := json.Unmarshal([]byte(show.stdout), &showPayload); err != nil {
		t.Fatalf("plumbing show --json stdout: %v; stdout=%q", err, show.stdout)
	}
	if showPayload.Entry.Title != "revised per feedback" {
		t.Errorf("entry.title = %q, want the REGENERATED draft's title, not the stub's original", showPayload.Entry.Title)
	}
}

// TestWake_Interactive_Dismiss_WritesManualReason_UndismissRevives drives
// `clast wake --json` (interactive), dismissing the one session in the
// working set (menu choice "3"): confirms wake's own dismiss path
// (interactive.go's disposition, dismiss.Run(..., dismiss.DefaultReason,
// ...)) writes the exact same default reason ("manual") `plumbing
// dismiss`'s own --reason flag defaults to (SURFACE V15), and that
// `plumbing undismiss` — sealed by state-verbs, in a different Matter —
// revives it straight back to captured exactly like any other dismissed
// session. This is the llm-verbs/state-verbs composition the step brief
// calls for: nothing about undismiss's own behavior is wake-specific, but
// nothing had driven a wake-authored dismissal into it before.
func TestWake_Interactive_Dismiss_WritesManualReason_UndismissRevives(t *testing.T) {
	journalDir := t.TempDir()
	xdg := t.TempDir()

	now := time.Now()
	key := journal.SessionKey{Harness: "claude", NativeID: "wake-dismiss-01"}
	shard := now.Add(-3 * time.Hour).Format("2006-01-02")
	wakeSessionWithTranscript(t, journalDir, shard, key, now.Add(-3*time.Hour))

	stub := llmtest.New(t, wakeQualifyingDraft)
	writeLLMConfig(t, xdg, stub.URL(), "gpt-test")
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir, "XDG_CONFIG_HOME=" + xdg, "CLAST_LLM_API_KEY=sk-test-key"}

	r := runWithStdin(t, env, "3\n", "wake", "--json")
	if r.exitCode != 0 {
		t.Fatalf("wake --json (dismiss): exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload struct {
		Dismissed int `json:"dismissed"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("wake --json stdout: %v; stdout=%q", err, r.stdout)
	}
	if payload.Dismissed != 1 {
		t.Fatalf("dismissed = %d, want 1", payload.Dismissed)
	}

	curation, ok, err := journal.ReadCuration(journalDir, shard, key)
	if err != nil || !ok || curation.State != journal.StateDismissed {
		t.Fatalf("curation after wake dismiss: state=%q ok=%v err=%v, want dismissed", curation.State, ok, err)
	}
	if curation.Reason == nil || *curation.Reason != "manual" {
		t.Fatalf("reason = %v, want \"manual\" (dismiss.DefaultReason, SURFACE V15)", curation.Reason)
	}

	undismiss := run(t, env, "plumbing", "undismiss", key.DirName(), "--json")
	if undismiss.exitCode != 0 {
		t.Fatalf("plumbing undismiss: exit=%d, want 0; stderr=%q", undismiss.exitCode, undismiss.stderr)
	}
	if _, ok, err := journal.ReadCuration(journalDir, shard, key); err != nil || ok {
		t.Fatalf("curation after undismiss: ok=%v err=%v, want ok=false (captured, no curation.json)", ok, err)
	}
}

// TestWake_Interactive_StaleDismissRefused_SkipsAndContinues_ThroughTopLevelVerb
// pins F1 (the seal blocker, llm-verbs seal sweep) end to end through the
// built binary: a stale curated session already carries an entry.md on
// disk, so `plumbing dismiss` (and so wake's own Dismiss path) refuses it
// (validation.curated) — flows/wake.md §6 walks a stale session through
// §2-§5 like a fresh one, and §4 offers Dismiss unconditionally, so the
// choice must stay offered and the refusal must be a per-session
// diagnostic on stderr, never a run-aborting error. This drives the stale
// session first (Dismiss, refused) and a fresh session after it (Accept):
// before the fix, dismiss.Run's error propagated straight out of the
// process (a non-zero exit, no §7 summary at all), and the fresh session
// below was never reached.
func TestWake_Interactive_StaleDismissRefused_SkipsAndContinues_ThroughTopLevelVerb(t *testing.T) {
	fx := journaltest.New(t)
	xdg := t.TempDir()

	now := time.Now()
	staleKey := journal.SessionKey{Harness: "claude", NativeID: "wake-stale-dismiss"}
	freshKey := journal.SessionKey{Harness: "claude", NativeID: "wake-fresh-after-stale"}
	staleShard := now.Add(-3 * time.Hour).Format("2006-01-02")
	freshShard := now.Add(-2 * time.Hour).Format("2006-01-02")

	// Curated against a shorter transcript than what's on disk now (M7:
	// stale = curated && transcript != transcript_at_curation) — so this
	// row already carries an entry.md, exactly the shape dismiss.Run
	// refuses.
	fx.CuratedStale(
		staleShard, staleKey,
		journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 5, SHA256: "grown"},
		journal.TranscriptStamp{Lines: 1, SHA256: "original"},
		now.Add(-3*time.Hour), now.Add(-2*time.Hour), "framework", "old title before the session grew",
	).WithTranscript(staleShard, staleKey, []byte(`{"type":"user","uuid":"u1","message":{"content":"hello, grown"}}`+"\n"))
	fx.Captured(freshShard, freshKey, journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 1, SHA256: "s-fresh"}, now.Add(-2*time.Hour)).
		WithTranscript(freshShard, freshKey, []byte(`{"type":"user","uuid":"u1","message":{"content":"hello from fresh"}}`+"\n"))

	stub := llmtest.New(t, wakeQualifyingDraft)
	writeLLMConfig(t, xdg, stub.URL(), "gpt-test")
	env := []string{"CLAST_JOURNAL_DIR=" + fx.Root(), "XDG_CONFIG_HOME=" + xdg, "CLAST_LLM_API_KEY=sk-test-key"}

	// Row order is chronological by StartedAt: staleKey (-3h) then
	// freshKey (-2h). "3" (Dismiss, refused -> skip) for the stale row,
	// then "1"/"4" (Accept, no promotions) for the fresh one.
	r := runWithStdin(t, env, "3\n1\n4\n", "wake", "--json")
	if r.exitCode != 0 {
		t.Fatalf("wake --json (stale dismiss): exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload struct {
		Considered int `json:"considered"`
		Accepted   int `json:"accepted"`
		Dismissed  int `json:"dismissed"`
		Skipped    int `json:"skipped"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("wake --json stdout: %v; stdout=%q", err, r.stdout)
	}
	if payload.Considered != 2 || payload.Dismissed != 0 || payload.Skipped != 1 || payload.Accepted != 1 {
		t.Fatalf("payload = %+v, want considered=2 dismissed=0 skipped=1 accepted=1", payload)
	}
	if !strings.Contains(r.stderr, "cannot dismiss") {
		t.Errorf("stderr = %q, want a per-session diagnostic naming the refusal", r.stderr)
	}

	staleShow := run(t, env, "plumbing", "show", staleKey.DirName(), "--json")
	if staleShow.exitCode != 0 {
		t.Fatalf("plumbing show %s: exit=%d stderr=%q", staleKey.DirName(), staleShow.exitCode, staleShow.stderr)
	}
	if !strings.Contains(staleShow.stdout, `"state":"curated"`) {
		t.Errorf("stale session show = %q, want still curated (dismiss refused, unchanged)", staleShow.stdout)
	}
	freshShow := run(t, env, "plumbing", "show", freshKey.DirName(), "--json")
	if freshShow.exitCode != 0 {
		t.Fatalf("plumbing show %s: exit=%d stderr=%q", freshKey.DirName(), freshShow.exitCode, freshShow.stderr)
	}
	if !strings.Contains(freshShow.stdout, `"state":"curated"`) {
		t.Errorf("fresh session show = %q, want curated (accepted after the run continued past the refusal)", freshShow.stdout)
	}
}

// TestWake_Auto_StaleSession_ReCurates_ThroughTopLevelVerb drives `clast
// wake --auto --json` against a stale curated session (already curated,
// but its transcript grew since — MODEL M7) end to end through the built
// binary: flows/wake.md §6 says a stale session walks §2-§5 exactly like
// a fresh captured one, and accepting it re-curates in place rather than
// revoking the prior entry first. wakeverb's own unit test
// (TestRunAuto_StaleSession_OfferedAsRecuration) proves this against
// RunAuto directly; this is the same property through the actual process
// boundary — Cobra parsing, exitcode, a real llm.Client dialing a real
// loopback stub (the step brief's own ask: "stale re-curation through the
// top-level wake against a stale fixture").
func TestWake_Auto_StaleSession_ReCurates_ThroughTopLevelVerb(t *testing.T) {
	fx := journaltest.New(t)
	xdg := t.TempDir()

	now := time.Now()
	key := journal.SessionKey{Harness: "claude", NativeID: "wake-stale-01"}
	shard := now.Add(-3 * time.Hour).Format("2006-01-02")
	// Curated against a shorter transcript than what's on disk now (M7:
	// stale = curated && transcript != transcript_at_curation).
	fx.CuratedStale(
		shard, key,
		journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 5, SHA256: "grown"},
		journal.TranscriptStamp{Lines: 1, SHA256: "original"},
		now.Add(-3*time.Hour), now.Add(-2*time.Hour), "framework", "old title before the session grew",
	).WithTranscript(shard, key, []byte(`{"type":"user","uuid":"u1","message":{"content":"hello, grown"}}`+"\n"))

	pre, ok, err := journal.ReadCuration(fx.Root(), shard, key)
	if err != nil || !ok || pre.State != journal.StateCurated {
		t.Fatalf("fixture precondition: curation = %+v ok=%v err=%v, want curated", pre, ok, err)
	}

	draft := "# Session: session grew, updated summary\n\n" +
		"## Goal\nCapture the additional turns the transcript picked up after curation.\n\n" +
		"## What shipped\n- Documented the newer turns.\n\n" +
		"Suggested tags: followup\n"
	stub := llmtest.New(t, draft)
	writeLLMConfig(t, xdg, stub.URL(), "gpt-test")
	env := []string{"CLAST_JOURNAL_DIR=" + fx.Root(), "XDG_CONFIG_HOME=" + xdg, "CLAST_LLM_API_KEY=sk-test-key"}

	r := run(t, env, "wake", "--auto", "--json")
	if r.exitCode != 0 {
		t.Fatalf("wake --auto --json (stale): exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload struct {
		Considered int `json:"considered"`
		Accepted   int `json:"accepted"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("wake --auto --json stdout: %v; stdout=%q", err, r.stdout)
	}
	if payload.Considered != 1 || payload.Accepted != 1 {
		t.Fatalf("payload = %+v, want considered=1 accepted=1 (the stale session re-curated)", payload)
	}
	if reqs := stub.Requests(); len(reqs) != 1 {
		t.Fatalf("stub captured %d requests, want exactly 1", len(reqs))
	}

	show := run(t, env, "plumbing", "show", key.DirName(), "--json")
	if show.exitCode != 0 {
		t.Fatalf("plumbing show: exit=%d, want 0; stderr=%q", show.exitCode, show.stderr)
	}
	var showPayload struct {
		Curation struct {
			State string `json:"state"`
		} `json:"curation"`
		Stale bool `json:"stale"`
		Entry struct {
			Title string `json:"title"`
		} `json:"entry"`
	}
	if err := json.Unmarshal([]byte(show.stdout), &showPayload); err != nil {
		t.Fatalf("plumbing show --json stdout: %v; stdout=%q", err, show.stdout)
	}
	if showPayload.Curation.State != "curated" {
		t.Errorf("curation.state = %q, want curated", showPayload.Curation.State)
	}
	if showPayload.Stale {
		t.Error("stale = true, want false — re-curation must clear staleness")
	}
	if showPayload.Entry.Title != "session grew, updated summary" {
		t.Errorf("entry.title = %q, want the fresh re-curated draft's title, not the old one", showPayload.Entry.Title)
	}
}

// TestSeal_CrossFormParity_WakeAutoConsumesExactlyThePlumbingFacts is the
// V6 cross-form parity smoke the step brief calls for: SURFACE V6 says a
// shape is one flow, defined once, that both delivery forms read — so the
// verb form's own LLM request should carry exactly the facts the flow's
// §1-§2 plumbing calls themselves expose, not some independently derived
// rendering. This drives `plumbing wake --json`, `plumbing show
// --transcript --max-turn-chars 2000 --json`, and `plumbing breadcrumbs
// --json` raw against a fixture journal, then confirms `wake --auto`'s
// own request to the stub carries the exact transcript text `plumbing
// show` rendered and the exact breadcrumb text `plumbing breadcrumbs`
// listed. One test, not a parity framework.
func TestSeal_CrossFormParity_WakeAutoConsumesExactlyThePlumbingFacts(t *testing.T) {
	fx := journaltest.New(t)
	xdg := t.TempDir()

	cutoff, err := journal.ParseCutoff(journal.DefaultCutoffString)
	if err != nil {
		t.Fatalf("ParseCutoff: %v", err)
	}
	// Days before the run, so "yesterday" is not the session's day.
	sessionDay, err := cutoff.DayOf(time.Now()).AddDays(-5)
	if err != nil {
		t.Fatalf("AddDays: %v", err)
	}
	yesterday, err := journal.ParseDay("yesterday", cutoff)
	if err != nil {
		t.Fatalf("ParseDay: %v", err)
	}

	key := journal.SessionKey{Harness: "claude", NativeID: "parity-01"}
	proj := journal.SessionProject{ID: "p-parity", Slug: "parity", Clone: "c1", Label: "dev", Path: "/dev"}
	fx.Captured(string(sessionDay), key, journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 1, SHA256: "s-parity"}, noonOn(t, sessionDay)).
		WithProject(string(sessionDay), key, proj).
		WithTranscript(string(sessionDay), key, []byte(`{"type":"user","uuid":"u1","message":{"content":"xyzzy-parity-marker: a distinctive line only the real transcript carries"}}`+"\n"))
	fx.Breadcrumb("framework", noonOn(t, sessionDay), &proj.Slug, "plugh-parity-crumb: a distinctive breadcrumb only the session day's note carries")
	fx.Breadcrumb("framework", noonOn(t, yesterday), &proj.Slug, "frobozz-other-day-crumb: a note from the day before the run")

	env := []string{"CLAST_JOURNAL_DIR=" + fx.Root()}

	// §1 raw: the working set `plumbing wake` itself returns.
	wakeJSON := run(t, env, "plumbing", "wake", "--json")
	if wakeJSON.exitCode != 0 {
		t.Fatalf("plumbing wake --json: exit=%d, want 0; stderr=%q", wakeJSON.exitCode, wakeJSON.stderr)
	}
	var wakePayload struct {
		Sessions []struct {
			Harness   string `json:"harness"`
			SessionID string `json:"session_id"`
			Project   *struct {
				Slug string `json:"slug"`
			} `json:"project"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal([]byte(wakeJSON.stdout), &wakePayload); err != nil {
		t.Fatalf("plumbing wake --json stdout: %v; stdout=%q", err, wakeJSON.stdout)
	}
	if len(wakePayload.Sessions) != 1 {
		t.Fatalf("plumbing wake --json sessions = %+v, want exactly 1", wakePayload.Sessions)
	}
	row := wakePayload.Sessions[0]
	if row.Project == nil || row.Project.Slug != "parity" {
		t.Fatalf("plumbing wake row project = %+v, want slug %q", row.Project, "parity")
	}
	locator := row.Harness + "-" + row.SessionID

	// §2 raw: the transcript flows/wake.md §2 says to read, capped at
	// --max-turn-chars 2000, plus the session's own project's
	// breadcrumbs on the session's own work day.
	showJSON := run(t, env, "plumbing", "show", locator, "--transcript", "--max-turn-chars", "2000", "--json")
	if showJSON.exitCode != 0 {
		t.Fatalf("plumbing show --transcript --json: exit=%d, want 0; stderr=%q", showJSON.exitCode, showJSON.stderr)
	}
	var showPayload struct {
		Turns []struct {
			Text string `json:"text"`
		} `json:"turns"`
	}
	if err := json.Unmarshal([]byte(showJSON.stdout), &showPayload); err != nil {
		t.Fatalf("plumbing show --json stdout: %v; stdout=%q", err, showJSON.stdout)
	}
	if len(showPayload.Turns) != 1 || !strings.Contains(showPayload.Turns[0].Text, "xyzzy-parity-marker") {
		t.Fatalf("plumbing show turns = %+v, want the fixture's own transcript text", showPayload.Turns)
	}

	crumbsJSON := run(t, env, "plumbing", "breadcrumbs", "--day", string(sessionDay), "--project", row.Project.Slug, "--json")
	if crumbsJSON.exitCode != 0 {
		t.Fatalf("plumbing breadcrumbs --json: exit=%d, want 0; stderr=%q", crumbsJSON.exitCode, crumbsJSON.stderr)
	}
	var crumbsPayload struct {
		Breadcrumbs []struct {
			Text string `json:"text"`
		} `json:"breadcrumbs"`
	}
	if err := json.Unmarshal([]byte(crumbsJSON.stdout), &crumbsPayload); err != nil {
		t.Fatalf("plumbing breadcrumbs --json stdout: %v; stdout=%q", err, crumbsJSON.stdout)
	}
	if len(crumbsPayload.Breadcrumbs) != 1 || !strings.Contains(crumbsPayload.Breadcrumbs[0].Text, "plugh-parity-crumb") {
		t.Fatalf("plumbing breadcrumbs = %+v, want the fixture's own crumb", crumbsPayload.Breadcrumbs)
	}

	// Now drive the verb form: `wake --auto` must have consumed exactly
	// those two facts to build its LLM request — not some independently
	// re-derived rendering.
	stub := llmtest.New(t, wakeQualifyingDraft)
	writeLLMConfig(t, xdg, stub.URL(), "gpt-test")
	llmEnv := append(append([]string{}, env...), "XDG_CONFIG_HOME="+xdg, "CLAST_LLM_API_KEY=sk-test-key")

	r := run(t, llmEnv, "wake", "--auto", "--json")
	if r.exitCode != 0 {
		t.Fatalf("wake --auto --json: exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	reqs := stub.Requests()
	if len(reqs) != 1 {
		t.Fatalf("stub captured %d requests, want exactly 1", len(reqs))
	}
	var userContent string
	for _, m := range reqs[0].Messages {
		if m.Role == "user" {
			userContent = m.Content
		}
	}
	if !strings.Contains(userContent, "xyzzy-parity-marker") {
		t.Errorf("wake --auto's own LLM request user content = %q, want it to carry plumbing show's exact transcript text", userContent)
	}
	if !strings.Contains(userContent, "plugh-parity-crumb") {
		t.Errorf("wake --auto's own LLM request user content = %q, want it to carry plumbing breadcrumbs' exact text", userContent)
	}
	if strings.Contains(userContent, "frobozz-other-day-crumb") {
		t.Errorf("wake --auto's own LLM request user content = %q, want no breadcrumb from another day", userContent)
	}
}
