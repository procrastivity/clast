package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/procrastivity/clast/internal/journal"
)

// --- retro.default_day (Matter window-overrides): the configured day a bare retro ends on ---

// writeRetroConfig plants content as the user's config.yaml under a fresh
// XDG_CONFIG_HOME and returns that directory for the env.
func writeRetroConfig(t *testing.T, content string) string {
	t.Helper()
	xdg := t.TempDir()
	path := filepath.Join(xdg, "clast", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return xdg
}

// retroDays returns today and yesterday under the shipped 04:00 cutoff,
// resolved against the real clock the same way the built binary does
// (TestPlumbingRetro_DefaultDay_IsYesterday's own derivation: the binary
// has no now() seam).
func retroDays(t *testing.T) (today, yesterday journal.Day) {
	t.Helper()
	cutoff, err := journal.ParseCutoff(journal.DefaultCutoffString)
	if err != nil {
		t.Fatalf("ParseCutoff: %v", err)
	}
	today = cutoff.DayOf(time.Now())
	yesterday, err = today.AddDays(-1)
	if err != nil {
		t.Fatalf("AddDays: %v", err)
	}
	return today, yesterday
}

// retroPayloadDay runs args, requires exit 0, and returns the --json
// payload's day.
func retroPayloadDay(t *testing.T, env []string, args ...string) string {
	t.Helper()
	r := run(t, env, args...)
	if r.exitCode != 0 {
		t.Fatalf("%v: exit=%d, want 0; stderr=%q", args, r.exitCode, r.stderr)
	}
	var payload struct {
		Day string `json:"day"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &payload); err != nil {
		t.Fatalf("%v stdout is not one JSON value: %v; stdout=%q", args, err, r.stdout)
	}
	return payload.Day
}

// TestRetro_DefaultDay_ConfigToday_BothVerbs confirms a bare retro (no
// positional) ends on the configured retro.default_day, for plumbing
// retro and the top-level verb alike. The window is empty, so the
// top-level verb needs no llm configuration.
func TestRetro_DefaultDay_ConfigToday_BothVerbs(t *testing.T) {
	today, _ := retroDays(t)
	xdg := writeRetroConfig(t, "retro:\n  default_day: today\n")
	env := []string{"CLAST_JOURNAL_DIR=" + t.TempDir(), "XDG_CONFIG_HOME=" + xdg}

	for _, verb := range [][]string{{"plumbing", "retro"}, {"retro"}} {
		if got := retroPayloadDay(t, env, append(verb, "--json")...); got != string(today) {
			t.Errorf("%v --json day = %q, want %q (retro.default_day: today)", verb, got, today)
		}
	}
}

// TestRetro_DefaultDay_PositionalWins confirms an explicit <day> wins
// over retro.default_day.
func TestRetro_DefaultDay_PositionalWins(t *testing.T) {
	_, yesterday := retroDays(t)
	xdg := writeRetroConfig(t, "retro:\n  default_day: today\n")
	env := []string{"CLAST_JOURNAL_DIR=" + t.TempDir(), "XDG_CONFIG_HOME=" + xdg}

	for _, verb := range [][]string{{"plumbing", "retro"}, {"retro"}} {
		if got := retroPayloadDay(t, env, append(verb, "yesterday", "--json")...); got != string(yesterday) {
			t.Errorf("%v yesterday --json day = %q, want %q (the positional)", verb, got, yesterday)
		}
	}
}

// TestRetro_DefaultDay_UserSectionWithoutKey_IsYesterday confirms the
// shallow config merge: a user retro section without default_day replaces
// the shipped section whole, and a bare retro still ends on yesterday.
func TestRetro_DefaultDay_UserSectionWithoutKey_IsYesterday(t *testing.T) {
	_, yesterday := retroDays(t)
	xdg := writeRetroConfig(t, "retro: {}\n")
	env := []string{"CLAST_JOURNAL_DIR=" + t.TempDir(), "XDG_CONFIG_HOME=" + xdg}

	if got := retroPayloadDay(t, env, "plumbing", "retro", "--json"); got != string(yesterday) {
		t.Errorf("plumbing retro --json day = %q, want %q (a retro section without default_day means yesterday)", got, yesterday)
	}
}

// TestPlumbingRetro_DefaultDay_FixedDateRefused confirms a YYYY-MM-DD
// retro.default_day is refused (a fixed date in a config file goes
// stale) with an error naming the key and the value — and that the key
// is not read at all when a positional <day> is given.
func TestPlumbingRetro_DefaultDay_FixedDateRefused(t *testing.T) {
	xdg := writeRetroConfig(t, "retro:\n  default_day: 2026-01-01\n")
	env := []string{"CLAST_JOURNAL_DIR=" + t.TempDir(), "XDG_CONFIG_HOME=" + xdg}

	r := run(t, env, "plumbing", "retro", "--json")
	if r.exitCode == 0 {
		t.Fatalf("plumbing retro --json (default_day: 2026-01-01): exit=0, want non-zero; stdout=%q", r.stdout)
	}
	if !strings.Contains(r.stderr, "retro.default_day") || !strings.Contains(r.stderr, "2026-01-01") {
		t.Errorf("stderr = %q, want it to name retro.default_day and the value 2026-01-01", r.stderr)
	}

	if got := retroPayloadDay(t, env, "plumbing", "retro", "2026-03-10", "--json"); got != "2026-03-10" {
		t.Errorf("plumbing retro 2026-03-10 --json day = %q, want 2026-03-10 (positional given: key not read)", got)
	}
}

// TestRetro_DefaultDay_BadValue_ValidationConfig confirms the top-level
// verb reports a bad retro.default_day as validation.config (exit 1, the
// --json error envelope), the same posture as its day_cutoff handling.
func TestRetro_DefaultDay_BadValue_ValidationConfig(t *testing.T) {
	xdg := writeRetroConfig(t, "retro:\n  default_day: tomorrow\n")
	env := []string{"CLAST_JOURNAL_DIR=" + t.TempDir(), "XDG_CONFIG_HOME=" + xdg}

	r := run(t, env, "retro", "--json")
	if r.exitCode != 1 {
		t.Fatalf("retro --json (default_day: tomorrow): exit=%d, want 1; stderr=%q", r.exitCode, r.stderr)
	}
	if r.stdout != "" {
		t.Errorf("stdout = %q, want empty on failure", r.stdout)
	}
	envelope := parseErrorEnvelope(t, r.stderr)
	if envelope.Error.Code != "validation.config" {
		t.Errorf("error code = %q, want validation.config", envelope.Error.Code)
	}
	if !strings.Contains(r.stderr, "retro.default_day") || !strings.Contains(r.stderr, "tomorrow") {
		t.Errorf("stderr = %q, want it to name retro.default_day and the value tomorrow", r.stderr)
	}
}
