package capture

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/procrastivity/clast/internal/journal"
	"github.com/procrastivity/clast/internal/source"
	"github.com/procrastivity/clast/internal/source/claude"
)

// appendInterrupt adds Claude Code's interrupt record to the live
// session's transcript in home.
func appendInterrupt(t *testing.T, home, cwd string) {
	t.Helper()
	path := filepath.Join(home, "projects", "-home-user-Code-demo", liveID+".jsonl")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	rec := fmt.Sprintf(`{"parentUuid":null,"isSidechain":false,"type":"user","message":{"role":"user","content":[{"type":"text","text":"[Request interrupted by user]"}]},"uuid":"10000000-aaaa-4aaa-8aaa-000000000003","timestamp":"2026-09-01T10:00:02.000Z","userType":"external","cwd":%q,"sessionId":"x","version":"2.1.226","gitBranch":"main"}`, cwd) + "\n"
	if _, err := f.WriteString(rec); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// makeLegacy rewrites a captured session.json as a pre-facts_version
// document would look: no version stamp, no interrupt fact.
func makeLegacy(t *testing.T, root, shard string, key journal.SessionKey) journal.Session {
	t.Helper()
	s, ok, err := journal.ReadSession(root, shard, key)
	if err != nil || !ok {
		t.Fatalf("ReadSession: ok=%v err=%v", ok, err)
	}
	s.FactsVersion = 0
	s.EndedInterrupted = false
	if err := journal.WriteSession(root, shard, key, s); err != nil {
		t.Fatal(err)
	}
	return s
}

var (
	liveKey = journal.SessionKey{Harness: "claude", NativeID: liveID}
	noopKey = journal.SessionKey{Harness: "claude", NativeID: noopID}
)

func TestRunFreshCaptureRecordsInterruptAndFactsVersion(t *testing.T) {
	home, root := writeHome(t), t.TempDir()
	appendInterrupt(t, home, "/home/user/Code/demo")

	if _, diags, _, err := Run(context.Background(), deps(t, home, root)); err != nil || len(diags) != 0 {
		t.Fatalf("Run: err=%v diags=%v", err, diags)
	}

	live, _, err := journal.ReadSession(root, "2026-09-01", liveKey)
	if err != nil {
		t.Fatal(err)
	}
	if !live.EndedInterrupted || live.FactsVersion != source.FactsVersion {
		t.Errorf("live: interrupted=%v facts_version=%d, want true/%d", live.EndedInterrupted, live.FactsVersion, source.FactsVersion)
	}
	if live.Counts.User != 1 {
		t.Errorf("live counts.user = %d, want 1 (the marker is not a prompt)", live.Counts.User)
	}
	noop, _, err := journal.ReadSession(root, "2026-09-02", noopKey)
	if err != nil {
		t.Fatal(err)
	}
	if noop.EndedInterrupted || noop.FactsVersion != source.FactsVersion {
		t.Errorf("noop: interrupted=%v facts_version=%d, want false/%d", noop.EndedInterrupted, noop.FactsVersion, source.FactsVersion)
	}
}

// A session captured before facts were versioned gets the interrupt fact
// backfilled from its committed copy — silently, with captured_at, the
// fingerprint, and counts preserved, curation untouched and not stale —
// and the next sweep is byte-stable.
func TestRunBackfillsFactsForLegacySession(t *testing.T) {
	home, root := writeHome(t), t.TempDir()
	appendInterrupt(t, home, "/home/user/Code/demo")
	d := deps(t, home, root)
	if _, _, _, err := Run(context.Background(), d); err != nil {
		t.Fatal(err)
	}

	legacy := makeLegacy(t, root, "2026-09-01", liveKey)
	makeLegacy(t, root, "2026-09-02", noopKey)
	if err := journal.WriteCuration(root, "2026-09-01", liveKey, journal.Curation{
		State: journal.StateCurated, At: d.Now(), Machine: "m",
		TranscriptAtCuration: &journal.TranscriptStamp{Lines: legacy.Transcript.Lines, SHA256: legacy.Transcript.SHA256},
	}); err != nil {
		t.Fatal(err)
	}
	curationPath := journal.CurationJSONPath(root, "2026-09-01", liveKey)
	curationBefore, err := os.ReadFile(curationPath)
	if err != nil {
		t.Fatal(err)
	}
	// Claude has pruned its history, but the journal still has both copies.
	if err := os.RemoveAll(filepath.Join(home, "projects")); err != nil {
		t.Fatal(err)
	}

	captured, diags, _, err := Run(context.Background(), d)
	if err != nil || len(diags) != 0 || len(captured) != 0 {
		t.Fatalf("facts backfill sweep: captured=%v diags=%v err=%v", captured, diags, err)
	}

	s, _, err := journal.ReadSession(root, "2026-09-01", liveKey)
	if err != nil {
		t.Fatal(err)
	}
	if !s.EndedInterrupted || s.FactsVersion != source.FactsVersion {
		t.Errorf("backfilled: interrupted=%v facts_version=%d", s.EndedInterrupted, s.FactsVersion)
	}
	if !s.CapturedAt.Equal(legacy.CapturedAt) || s.Transcript != legacy.Transcript || s.Counts != legacy.Counts {
		t.Errorf("facts backfill changed capture facts: %+v vs %+v", s, legacy)
	}
	noop, _, err := journal.ReadSession(root, "2026-09-02", noopKey)
	if err != nil {
		t.Fatal(err)
	}
	if noop.EndedInterrupted || noop.FactsVersion != source.FactsVersion {
		t.Errorf("noop backfilled: interrupted=%v facts_version=%d", noop.EndedInterrupted, noop.FactsVersion)
	}

	curationAfter, err := os.ReadFile(curationPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(curationAfter) != string(curationBefore) {
		t.Error("facts backfill rewrote curation.json")
	}
	items, _, err := journal.Walk(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if it.Key == liveKey && it.Stale() {
			t.Error("facts backfill made the curated session stale")
		}
	}

	stable := treeHash(t, root)
	captured, diags, _, err = Run(context.Background(), d)
	if err != nil || len(diags) != 0 || len(captured) != 0 {
		t.Fatalf("follow-up sweep: captured=%v diags=%v err=%v", captured, diags, err)
	}
	if after := treeHash(t, root); after != stable {
		t.Error("follow-up sweep changed journal bytes")
	}
}

// rescanProbe is the claude source with a hook run before each rescan —
// the point between the project backfill and the session.json write.
type rescanProbe struct {
	*claude.Source
	before func(prior journal.Session)
}

func (p rescanProbe) RescanFacts(ctx context.Context, r io.Reader, prior journal.Session) (source.Facts, error) {
	p.before(prior)
	return p.Source.RescanFacts(ctx, r, prior)
}

// A legacy projectless session whose clone is registered now gets the
// project and the facts backfilled in the same sweep with one
// session.json write: nothing is on disk yet when the rescan runs, and
// the written document carries both.
func TestRunBackfillsProjectAndFactsInOneWrite(t *testing.T) {
	repo := gitRepo(t)
	home, root := writeHomeAt(t, repo), t.TempDir()
	appendInterrupt(t, home, repo)
	d := deps(t, home, root)
	if _, _, _, err := Run(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	legacy := makeLegacy(t, root, "2026-09-01", liveKey)
	makeLegacy(t, root, "2026-09-02", noopKey)
	sessionPath := journal.SessionJSONPath(root, "2026-09-01", liveKey)
	legacyBytes, err := os.ReadFile(sessionPath)
	if err != nil {
		t.Fatal(err)
	}

	registerClone(t, root, "demo", repo)
	rescans := 0
	d.Sources = []source.Source{rescanProbe{
		Source: claude.NewAt(home),
		before: func(prior journal.Session) {
			if prior.SessionID != liveID {
				return
			}
			rescans++
			onDisk, err := os.ReadFile(sessionPath)
			if err != nil {
				t.Error(err)
				return
			}
			if string(onDisk) != string(legacyBytes) {
				t.Error("session.json was written before the facts backfill ran")
			}
		},
	}}

	captured, diags, _, err := Run(context.Background(), d)
	if err != nil || len(diags) != 0 {
		t.Fatalf("Run: err=%v diags=%v", err, diags)
	}
	if rescans != 1 {
		t.Errorf("live session rescanned %d times, want 1", rescans)
	}
	if len(captured) != 2 {
		t.Fatalf("captured %d rows, want 2 project backfills", len(captured))
	}
	for _, c := range captured {
		if !c.ProjectBackfilled || c.Recaptured || c.AutoDismissed {
			t.Errorf("want a pure project backfill row, got %+v", c)
		}
	}

	s, _, err := journal.ReadSession(root, "2026-09-01", liveKey)
	if err != nil {
		t.Fatal(err)
	}
	if s.Project == nil || s.Project.Slug != "demo" {
		t.Errorf("project not backfilled: %+v", s.Project)
	}
	if !s.EndedInterrupted || s.FactsVersion != source.FactsVersion {
		t.Errorf("facts not backfilled: interrupted=%v facts_version=%d", s.EndedInterrupted, s.FactsVersion)
	}
	if !s.CapturedAt.Equal(legacy.CapturedAt) || s.Transcript != legacy.Transcript {
		t.Errorf("backfill changed capture facts: %+v vs %+v", s, legacy)
	}

	stable := treeHash(t, root)
	captured, diags, _, err = Run(context.Background(), d)
	if err != nil || len(diags) != 0 || len(captured) != 0 {
		t.Fatalf("follow-up sweep: captured=%v diags=%v err=%v", captured, diags, err)
	}
	if after := treeHash(t, root); after != stable {
		t.Error("follow-up sweep changed journal bytes")
	}
}
