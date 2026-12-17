package cli_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/procrastivity/clast/internal/journal"
	"github.com/procrastivity/clast/internal/registry"
)

// --- remote keys from remotekey (Matter remotekey-adoption) ---

func writeKeyedProjectE2E(t *testing.T, journalDir, slug, remote string) {
	t.Helper()
	p := journal.Project{ID: registry.NewSource().Next(), Slug: slug, Remote: remote, IdentityRemote: "origin"}
	if err := journal.WriteProject(journalDir, slug, p); err != nil {
		t.Fatalf("WriteProject(%s): %v", slug, err)
	}
}

// TestE2E_RemoteKey_InitDropsPort: a port remote is stored without its port
// through the real binary.
func TestE2E_RemoteKey_InitDropsPort(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}
	dir := initGitRepo(t, "p")
	addGitRemote(t, dir, "origin", "ssh://git@gitlab.example.com:2222/g/p.git")

	if r := runIn(t, dir, env, "init"); r.exitCode != 0 {
		t.Fatalf("init: exit=%d stdout=%q stderr=%q", r.exitCode, r.stdout, r.stderr)
	}
	p, ok, err := journal.ReadProject(journalDir, "p")
	if err != nil || !ok {
		t.Fatalf("ReadProject: ok=%v err=%v", ok, err)
	}
	if p.Remote != "gitlab.example.com/g/p" {
		t.Fatalf("stored key = %q, want %q", p.Remote, "gitlab.example.com/g/p")
	}
}

// TestE2E_RemoteKey_MergeRefusesInitAndDoctorReports: two projects whose
// stored keys share one current key make init refuse (exit 3) and doctor
// report both the legacy key and the merge (advisory, exit 0).
func TestE2E_RemoteKey_MergeRefusesInitAndDoctorReports(t *testing.T) {
	journalDir := t.TempDir()
	env := []string{"CLAST_JOURNAL_DIR=" + journalDir}
	writeKeyedProjectE2E(t, journalDir, "p-legacy", "gitlab.example.com:2222/g/p")
	writeKeyedProjectE2E(t, journalDir, "p", "gitlab.example.com/g/p")

	dir := initGitRepo(t, "p-clone")
	addGitRemote(t, dir, "origin", "https://gitlab.example.com/g/p.git")
	r := runIn(t, dir, env, "init", "--json")
	if r.exitCode != 3 {
		t.Fatalf("init on a merge: exit=%d, want 3; stdout=%q stderr=%q", r.exitCode, r.stdout, r.stderr)
	}
	var envelope struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(r.stderr), &envelope); err != nil {
		t.Fatalf("init --json stderr is not one JSON value: %v; stderr=%q", err, r.stderr)
	}
	if envelope.Error.Code != "refusal.remote-key-merge" || !strings.Contains(envelope.Error.Message, "p, p-legacy") {
		t.Fatalf("init error = %+v, want refusal.remote-key-merge naming both slugs", envelope.Error)
	}

	d := runIn(t, t.TempDir(), env, "doctor", "--json")
	if d.exitCode != 0 {
		t.Fatalf("doctor: exit=%d, want 0 (advisory findings); stdout=%q stderr=%q", d.exitCode, d.stdout, d.stderr)
	}
	var payload struct {
		Findings []struct {
			Code string `json:"code"`
		} `json:"findings"`
	}
	if err := json.Unmarshal([]byte(d.stdout), &payload); err != nil {
		t.Fatalf("doctor --json stdout is not one JSON value: %v; stdout=%q", err, d.stdout)
	}
	codes := make([]string, len(payload.Findings))
	for i, f := range payload.Findings {
		codes[i] = f.Code
	}
	for _, want := range []string{"advisory.legacy-remote-key", "advisory.remote-key-merge"} {
		if !containsString(codes, want) {
			t.Errorf("doctor findings = %v, want %s", codes, want)
		}
	}
}
