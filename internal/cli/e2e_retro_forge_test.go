package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/procrastivity/clast/internal/journal"
	"github.com/procrastivity/clast/internal/llm/llmtest"
)

// TestRetro_Forge_ConfirmsBareRefs drives the built binary with a fake
// glab on PATH: a ref only the summary names is looked up in the
// session's own project and linked, once per cache lifetime; --json and
// retro.forge: off make no call; a failing glab costs one stderr line.
func TestRetro_Forge_ConfirmsBareRefs(t *testing.T) {
	journalDir := t.TempDir()
	if err := journal.WriteProject(journalDir, "widget", journal.Project{
		ID: "p-widget", Slug: "widget", Remote: "gitlab.corp.test/group/widget",
	}); err != nil {
		t.Fatal(err)
	}
	_, day := retroDays(t)
	writeBriefEntry(t, journalDir, string(day), journal.SessionKey{Harness: "claude", NativeID: "forge-01"}, noonOn(t, day),
		journal.SessionProject{ID: "p-widget", Slug: "widget", Clone: "c1", Label: "dev", Path: "/dev"}, "moved the docs")

	stub := llmtest.New(t, "Driver: human\nKind: work\n\n**Docs:** Moved them for issue #12, not #99.")
	config := func(extra string) string {
		xdg := t.TempDir()
		writeLLMConfig(t, xdg, stub.URL(), "gpt-test")
		f, err := os.OpenFile(filepath.Join(xdg, "clast", "config.yaml"), os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		if _, err := f.WriteString("\n" + extra); err != nil {
			t.Fatal(err)
		}
		return xdg
	}

	bin, calls := t.TempDir(), filepath.Join(t.TempDir(), "calls")
	glab := func(body string) {
		if err := os.WriteFile(filepath.Join(bin, "glab"), []byte("#!/bin/sh\necho \"$*\" >> '"+calls+"'\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	took := func() []string {
		data, _ := os.ReadFile(calls)
		_ = os.Remove(calls)
		return strings.Fields(strings.ReplaceAll(strings.TrimSpace(string(data)), " ", "_"))
	}
	env := func(xdg, cache string) []string {
		return []string{
			"CLAST_JOURNAL_DIR=" + journalDir, "XDG_CONFIG_HOME=" + xdg, "XDG_CACHE_HOME=" + cache,
			"CLAST_LLM_API_KEY=sk-test-key", "PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"),
		}
	}
	const (
		plain = "issue #12, not #99."
		def   = "[#12]: https://gitlab.corp.test/group/widget/-/work_items/12\n"
	)
	auto, off, cache := config(""), config("retro:\n  forge: off\n"), t.TempDir()
	glab(`echo '[{"iid":12,"title":"Move the docs","state":"opened","web_url":"https://gitlab.corp.test/group/widget/-/work_items/12"}]'`)

	r := run(t, env(auto, cache), "retro", "--json")
	if r.exitCode != 0 || strings.Contains(r.stdout, "work_items") {
		t.Errorf("--json: exit=%d stdout=%q stderr=%q", r.exitCode, r.stdout, r.stderr)
	}
	r = run(t, env(off, cache), "retro")
	if r.exitCode != 0 || !strings.Contains(r.stdout, plain) {
		t.Errorf("forge off: exit=%d stdout=%q stderr=%q", r.exitCode, r.stdout, r.stderr)
	}
	if got := took(); len(got) != 0 {
		t.Errorf("--json and forge: off called glab: %q", got)
	}

	for i, want := range []int{1, 0} {
		r = run(t, env(auto, cache), "retro")
		if r.exitCode != 0 || !strings.Contains(r.stdout, "issue [#12], not #99.") || !strings.Contains(r.stdout, def) || r.stderr != "" {
			t.Errorf("run %d: exit=%d stdout=%q stderr=%q", i, r.exitCode, r.stdout, r.stderr)
		}
		if got := took(); len(got) != want {
			t.Errorf("run %d: glab calls = %q, want %d", i, got, want)
		}
	}

	glab("echo '401 Unauthorized' >&2; exit 1")
	r = run(t, env(auto, t.TempDir()), "retro")
	if r.exitCode != 0 || !strings.Contains(r.stdout, plain) {
		t.Errorf("failing glab: exit=%d stdout=%q", r.exitCode, r.stdout)
	}
	if want := "retro: forge lookup failed, some refs stay unlinked: gitlab.corp.test/group/widget: glab: 401 Unauthorized\n"; r.stderr != want {
		t.Errorf("failing glab: stderr = %q, want %q", r.stderr, want)
	}

	r = run(t, env(config("retro:\n  forge: always\n"), cache), "retro", "--json")
	if e := parseErrorEnvelope(t, r.stderr); r.exitCode != 1 || e.Error.Code != "validation.config" || !strings.Contains(r.stderr, "retro.forge") {
		t.Errorf("bad retro.forge: exit=%d stderr=%q", r.exitCode, r.stderr)
	}
}
