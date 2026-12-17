package checks

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/procrastivity/clast/internal/journal"
	"github.com/procrastivity/clast/internal/registry"
)

func checksKeyedProject(t *testing.T, root, slug, remote string) {
	t.Helper()
	p := journal.Project{ID: registry.NewSource().Next(), Slug: slug, Remote: remote, IdentityRemote: "origin"}
	if err := journal.WriteProject(root, slug, p); err != nil {
		t.Fatalf("WriteProject(%s): %v", slug, err)
	}
}

func checksFindingsByCode(findings []Finding, code string) []Finding {
	var out []Finding
	for _, f := range findings {
		if f.Code == code {
			out = append(out, f)
		}
	}
	return out
}

func TestRemoteKeyFindings_CleanJournalReportsNothing(t *testing.T) {
	root := t.TempDir()
	checksKeyedProject(t, root, "widget", "github.com/acme/widget")
	checksKeyedProject(t, root, "gadget", "example.org/acme/gadget")
	checksKeyedProject(t, root, "local", "")

	findings, err := RemoteKeyFindings(root)
	if err != nil {
		t.Fatalf("RemoteKeyFindings: %v", err)
	}
	if len(findings) != 0 {
		t.Fatalf("findings = %+v, want none", findings)
	}
}

func TestRemoteKeyFindings_MissingJournalReportsNothing(t *testing.T) {
	findings, err := RemoteKeyFindings(filepath.Join(t.TempDir(), "absent"))
	if err != nil {
		t.Fatalf("RemoteKeyFindings: %v", err)
	}
	if len(findings) != 0 {
		t.Fatalf("findings = %+v, want none", findings)
	}
}

func TestRemoteKeyFindings_LegacyKeyOffersAdoptWithoutWriting(t *testing.T) {
	root := t.TempDir()
	checksKeyedProject(t, root, "p", "gitlab.example.com:2222/g/p")

	findings, err := RemoteKeyFindings(root)
	if err != nil {
		t.Fatalf("RemoteKeyFindings: %v", err)
	}
	if len(findings) != 1 || findings[0].Code != RemoteKeyLegacyCode {
		t.Fatalf("findings = %+v, want one %s finding", findings, RemoteKeyLegacyCode)
	}
	for _, want := range []string{`"p"`, "gitlab.example.com:2222/g/p", `"gitlab.example.com/g/p"`, "clast adopt"} {
		if !strings.Contains(findings[0].Message, want) {
			t.Errorf("message = %q, want it to contain %q", findings[0].Message, want)
		}
	}
	project, _, err := journal.ReadProject(root, "p")
	if err != nil {
		t.Fatal(err)
	}
	if project.Remote != "gitlab.example.com:2222/g/p" {
		t.Fatalf("doctor changed the stored key to %q; report-only check must not write", project.Remote)
	}
}

func TestRemoteKeyFindings_MergeNamesEverySlug(t *testing.T) {
	root := t.TempDir()
	checksKeyedProject(t, root, "p-ssh", "gitlab.example.com:2222/g/p")
	checksKeyedProject(t, root, "p-https", "https:gitlab.example.com:8443/g/p")
	checksKeyedProject(t, root, "p", "gitlab.example.com/g/p")
	checksKeyedProject(t, root, "other", "gitlab.example.com/g/other")

	findings, err := RemoteKeyFindings(root)
	if err != nil {
		t.Fatalf("RemoteKeyFindings: %v", err)
	}
	if legacy := checksFindingsByCode(findings, RemoteKeyLegacyCode); len(legacy) != 2 {
		t.Errorf("legacy findings = %+v, want one per legacy key", legacy)
	}
	merges := checksFindingsByCode(findings, RemoteKeyMergeCode)
	if len(merges) != 1 {
		t.Fatalf("merge findings = %+v, want one", merges)
	}
	msg := merges[0].Message
	for _, want := range []string{"p, p-https, p-ssh", `"gitlab.example.com/g/p"`, "no automatic merge"} {
		if !strings.Contains(msg, want) {
			t.Errorf("merge message = %q, want it to contain %q", msg, want)
		}
	}
	if strings.Contains(msg, "other") {
		t.Errorf("merge message = %q names an unrelated project", msg)
	}
}

func TestRemoteKeyFindings_InvalidKeyGivesReason(t *testing.T) {
	root := t.TempDir()
	checksKeyedProject(t, root, "p", "gitlab.example.com/g/p.git")

	findings, err := RemoteKeyFindings(root)
	if err != nil {
		t.Fatalf("RemoteKeyFindings: %v", err)
	}
	if len(findings) != 1 || findings[0].Code != RemoteKeyInvalidCode {
		t.Fatalf("findings = %+v, want one %s finding", findings, RemoteKeyInvalidCode)
	}
	if !strings.Contains(findings[0].Message, "remotekey: rekey") {
		t.Errorf("message = %q, want remotekey's reason", findings[0].Message)
	}
}

func TestRegistryFindings_MovedCloneMatchesLegacyStoredKey(t *testing.T) {
	root := t.TempDir()
	checksKeyedProject(t, root, "p", "gitlab.example.com:2222/g/p")
	dir := checksRegistryRepo(t, "p-clone")
	checksRegistryRemote(t, dir, "origin", "ssh://git@gitlab.example.com:2222/g/p.git")
	registered := checksRegistryRegister(t, root, dir)
	moved := filepath.Join(filepath.Dir(dir), "p-moved")
	if err := os.Rename(dir, moved); err != nil {
		t.Fatalf("move clone: %v", err)
	}

	findings, err := RegistryFindings(context.Background(), root, moved)
	if err != nil {
		t.Fatalf("RegistryFindings: %v", err)
	}
	if len(findings) != 1 || findings[0].Code != RegistryMovedCloneCode {
		t.Fatalf("findings = %+v, want one %s finding", findings, RegistryMovedCloneCode)
	}
	if !strings.Contains(findings[0].Message, "clast relink "+registered.Clone.ID) {
		t.Errorf("message = %q, want concrete relink candidate %q", findings[0].Message, registered.Clone.ID)
	}
}
