// End-to-end tests for `--since` on the top-level wake, brief and doctor
// verbs (Matter window-overrides, owner decision 2026-12-17). Each case
// seeds data about 30 days old, outside the shipped -14d `since` config
// default, and shows the flag widens the window past it. No case needs an
// LLM: with no llm config, an empty working set (or brief) stops cold and
// exits 0, while a non-empty one fails with validation.llm-not-configured
// — so that failure proves the flag let the old data in.
package cli_test

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/procrastivity/clast/internal/journal"
)

// sinceFlagOldDay returns the day bucket 30 days before today under the
// shipped day cutoff: outside the -14d default, inside -60d and all.
func sinceFlagOldDay(t *testing.T) journal.Day {
	t.Helper()
	cutoff, err := journal.ParseCutoff(journal.DefaultCutoffString)
	if err != nil {
		t.Fatalf("ParseCutoff: %v", err)
	}
	day, err := cutoff.DayOf(time.Now()).AddDays(-30)
	if err != nil {
		t.Fatalf("AddDays: %v", err)
	}
	return day
}

// requireLLMNotConfigured asserts r failed with validation.llm-not-configured
// (exit 1): the run got past its empty stop, so its window was non-empty.
func requireLLMNotConfigured(t *testing.T, r result, what string) {
	t.Helper()
	if r.exitCode != 1 {
		t.Fatalf("%s: exit=%d, want 1 (a non-empty window reaches the llm client); stdout=%q stderr=%q", what, r.exitCode, r.stdout, r.stderr)
	}
	if code := parseErrorEnvelope(t, r.stderr).Error.Code; code != "validation.llm-not-configured" {
		t.Errorf("%s: error code = %q, want %q", what, code, "validation.llm-not-configured")
	}
}

// TestWake_SinceFlag_WidensWorkingSetPastConfigDefault: a captured session
// 30 days old is outside the default window, so `wake --auto` stops cold
// with nothing to curate; `--since all` and `--since -60d` take it into the
// working set (in both --auto and interactive runs), which then needs the
// llm config this fixture does not have.
func TestWake_SinceFlag_WidensWorkingSetPastConfigDefault(t *testing.T) {
	journalDir := t.TempDir()
	xdg := t.TempDir() // no config.yaml: no llm config at all
	day := sinceFlagOldDay(t)
	wakeSessionWithTranscript(t, journalDir, string(day),
		journal.SessionKey{Harness: "claude", NativeID: "wake-since-old"}, noonOn(t, day))
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir, "XDG_CONFIG_HOME=" + xdg, "CLAST_LLM_API_KEY="}

	r := run(t, env, "wake", "--auto", "--json")
	if r.exitCode != 0 {
		t.Fatalf("wake --auto --json (default window): exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload struct {
		Considered int `json:"considered"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("wake --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if payload.Considered != 0 {
		t.Errorf("considered = %d, want 0 (the session is outside the default window)", payload.Considered)
	}

	human := run(t, env, "wake", "--auto")
	if human.exitCode != 0 || !strings.Contains(human.stdout, "Nothing to curate") {
		t.Errorf("wake --auto (default window): exit=%d stdout=%q, want exit 0 and the empty working set", human.exitCode, human.stdout)
	}

	for _, args := range [][]string{
		{"wake", "--auto", "--since", "all", "--json"},
		{"wake", "--auto", "--since", "-60d", "--json"},
		{"wake", "--since", "all", "--json"},
	} {
		requireLLMNotConfigured(t, run(t, env, args...), strings.Join(args, " "))
	}
}

// TestBrief_SinceFlag_WidensRecentEntriesPastConfigDefault: a curated
// entry 30 days old is outside the default window, so `brief widget` is
// empty and stops cold; `--since all` and `--since -60d` gather it, and
// the run then needs the llm config this fixture does not have.
func TestBrief_SinceFlag_WidensRecentEntriesPastConfigDefault(t *testing.T) {
	journalDir := t.TempDir()
	xdg := t.TempDir() // no config.yaml: no llm config at all
	if err := journal.WriteProject(journalDir, "widget", journal.Project{ID: "p-widget", Slug: "widget"}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}
	day := sinceFlagOldDay(t)
	writeBriefEntry(t, journalDir, string(day),
		journal.SessionKey{Harness: "claude", NativeID: "widget-old"}, noonOn(t, day),
		journal.SessionProject{ID: "p-widget", Slug: "widget", Clone: "c1", Label: "dev", Path: "/dev"},
		"an old entry")
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir, "XDG_CONFIG_HOME=" + xdg, "CLAST_LLM_API_KEY=sk-test-key"}

	r := run(t, env, "brief", "widget", "--json")
	if r.exitCode != 0 {
		t.Fatalf("brief widget --json (default window): exit=%d, want 0; stderr=%q", r.exitCode, r.stderr)
	}
	var payload struct {
		Empty bool `json:"empty"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("brief --json stdout is not one JSON value: %v; stdout=%q", err, r.stdout)
	}
	if !payload.Empty {
		t.Error("empty = false, want true (the entry is outside the default window)")
	}

	for _, args := range [][]string{
		{"brief", "widget", "--since", "all", "--json"},
		{"brief", "widget", "--since", "-60d", "--json"},
	} {
		requireLLMNotConfigured(t, run(t, env, args...), strings.Join(args, " "))
	}
}

// TestDoctor_SinceFlag_WidensUnregisteredCwdCheck: a session 30 days old
// in an existing, unregistered cwd gets no finding in the default window;
// `doctor --since all` scans it and names `clast init` for that cwd.
func TestDoctor_SinceFlag_WidensUnregisteredCwdCheck(t *testing.T) {
	machine, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	clone := t.TempDir()
	day := sinceFlagOldDay(t)
	at := noonOn(t, day)
	key := journal.SessionKey{Harness: "claude", NativeID: "unregistered-old"}
	if err := journal.WriteSession(root, string(day), key, journal.Session{
		Machine:      machine,
		Cwd:          clone,
		StartedAt:    at,
		LastActiveAt: at,
		CapturedAt:   at,
		Transcript:   journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 1, SHA256: key.NativeID},
	}); err != nil {
		t.Fatal(err)
	}
	env := []string{"CLAST_JOURNAL_DIR=" + root}
	hint := fmt.Sprintf("advisory.unregistered-cwd: found: 1 session(s) in %s have no project; run `clast init` in %s", clone, clone)

	r := run(t, env, "doctor")
	if r.exitCode != 0 {
		t.Fatalf("doctor (default window): exit=%d, want 0; stdout=%q stderr=%q", r.exitCode, r.stdout, r.stderr)
	}
	if strings.Contains(r.stdout, "advisory.unregistered-cwd") {
		t.Errorf("doctor (default window) stdout = %q, want no unregistered-cwd finding for a session outside the window", r.stdout)
	}

	wide := run(t, env, "doctor", "--since", "all")
	if wide.exitCode != 0 {
		t.Fatalf("doctor --since all: exit=%d, want 0 (advisory findings); stdout=%q stderr=%q", wide.exitCode, wide.stdout, wide.stderr)
	}
	if !strings.Contains(wide.stdout, hint) {
		t.Errorf("doctor --since all stdout = %q, want it to contain %q", wide.stdout, hint)
	}
}

// TestSinceFlag_BadValue_ExitsUsage: a malformed --since value on each of
// the three verbs is a usage error (exit 2), the same as `plumbing wake
// --since` — not the validation.config a bad since config key gets.
func TestSinceFlag_BadValue_ExitsUsage(t *testing.T) {
	journalDir := t.TempDir()
	if err := journal.WriteProject(journalDir, "widget", journal.Project{ID: "p-widget", Slug: "widget"}); err != nil {
		t.Fatalf("WriteProject: %v", err)
	}
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}

	for _, args := range [][]string{
		{"plumbing", "wake", "--since", "5d"},
		{"wake", "--since", "5d"},
		{"wake", "--auto", "--since", "5d"},
		{"brief", "widget", "--since", "5d"},
		{"doctor", "--since", "5d"},
	} {
		r := run(t, env, args...)
		if r.exitCode != 2 {
			t.Errorf("%s: exit=%d, want 2 (usage); stdout=%q stderr=%q", strings.Join(args, " "), r.exitCode, r.stdout, r.stderr)
		}
	}
}
