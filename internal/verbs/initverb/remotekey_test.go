package initverb

import (
	"strings"
	"testing"

	"github.com/procrastivity/clast/internal/clasterr"
	"github.com/procrastivity/clast/internal/journal"
	"github.com/procrastivity/clast/internal/registry"
)

// writeKeyedProject writes a project.json with the given stored key, the
// way an older clast (or another machine) left it in a shared journal.
func writeKeyedProject(t *testing.T, root, slug, remote string) journal.Project {
	t.Helper()
	p := journal.Project{ID: registry.NewSource().Next(), Slug: slug, Remote: remote, IdentityRemote: "origin"}
	if err := journal.WriteProject(root, slug, p); err != nil {
		t.Fatalf("WriteProject(%s): %v", slug, err)
	}
	return p
}

// TestInit_PortRemote_DropsPortAndJoinsPortlessClone: the stored key has no
// port, so a second clone of the same repository over https registers into
// the same project.
func TestInit_PortRemote_DropsPortAndJoinsPortlessClone(t *testing.T) {
	root := t.TempDir()
	a := newRepo(t, "p-ssh")
	addRemote(t, a, "origin", "ssh://git@gitlab.example.com:2222/g/p.git")
	b := newRepo(t, "p-https")
	addRemote(t, b, "origin", "https://gitlab.example.com/g/p")

	first, err := Run(ctx, root, a, Options{})
	if err != nil {
		t.Fatalf("Run(a): %v", err)
	}
	if first.Project.Remote != "gitlab.example.com/g/p" {
		t.Fatalf("stored key = %q, want %q (port dropped)", first.Project.Remote, "gitlab.example.com/g/p")
	}
	second, err := Run(ctx, root, b, Options{})
	if err != nil {
		t.Fatalf("Run(b): %v", err)
	}
	if second.Outcome != OutcomeRegistered || second.Project.ID != first.Project.ID {
		t.Fatalf("second clone: outcome %s project %s, want %s into project %s",
			second.Outcome, second.Project.ID, OutcomeRegistered, first.Project.ID)
	}
}

// TestInit_LegacyStoredKey_MatchesWithoutDuplicate: a stored key that still
// carries a port matches its clone through registry.CurrentKey. init
// registers the clone into that project, creates no second project, and
// does not rewrite the stored key (that is `clast adopt`'s job).
func TestInit_LegacyStoredKey_MatchesWithoutDuplicate(t *testing.T) {
	root := t.TempDir()
	legacy := writeKeyedProject(t, root, "p", "gitlab.example.com:2222/g/p")
	dir := newRepo(t, "p-clone")
	addRemote(t, dir, "origin", "ssh://git@gitlab.example.com:2222/g/p.git")

	result, err := Run(ctx, root, dir, Options{})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Outcome != OutcomeRegistered || result.Project.ID != legacy.ID {
		t.Fatalf("outcome %s project %s, want %s into the legacy project %s", result.Outcome, result.Project.ID, OutcomeRegistered, legacy.ID)
	}
	projects, _, err := journal.ListProjects(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(projects) != 1 {
		t.Fatalf("journal holds %d projects, want 1 (no duplicate)", len(projects))
	}
	if projects[0].Remote != "gitlab.example.com:2222/g/p" {
		t.Errorf("stored key = %q, want the legacy key left as is", projects[0].Remote)
	}
}

// TestInit_RemoteKeyMerge_Refuses: two projects whose stored keys share one
// current key are a merge. init refuses, names both slugs, and writes
// nothing.
func TestInit_RemoteKeyMerge_Refuses(t *testing.T) {
	root := t.TempDir()
	writeKeyedProject(t, root, "p-legacy", "gitlab.example.com:2222/g/p")
	writeKeyedProject(t, root, "p", "gitlab.example.com/g/p")
	dir := newRepo(t, "p-clone")
	addRemote(t, dir, "origin", "https://gitlab.example.com/g/p.git")

	before := hashTree(t, root)
	_, err := Run(ctx, root, dir, Options{})
	wantClasterr(t, err, "refusal.remote-key-merge")
	if after := hashTree(t, root); before != after {
		t.Error("a refused init wrote to the journal tree; want no write on refusal")
	}
	msg := err.(*clasterr.Error).Message
	for _, want := range []string{"p-legacy", "p,", "by hand"} {
		if !strings.Contains(msg, want) {
			t.Errorf("merge message = %q, want it to contain %q", msg, want)
		}
	}
}

// TestInit_UnparseableRemote_Refuses: a URL remotekey.Normalize refuses
// keeps clast's error code; the message is remotekey's reason.
func TestInit_UnparseableRemote_Refuses(t *testing.T) {
	root := t.TempDir()
	dir := newRepo(t, "widget")
	addRemote(t, dir, "origin", "https://example.com/g/p%20q.git")

	_, err := Run(ctx, root, dir, Options{})
	wantClasterr(t, err, "validation.unparseable-remote")
	if msg := err.(*clasterr.Error).Message; !strings.HasPrefix(msg, "remotekey: normalize") {
		t.Errorf("message = %q, want remotekey's reason", msg)
	}
}
