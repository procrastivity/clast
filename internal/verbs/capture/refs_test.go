package capture

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/procrastivity/clast/internal/journal"
	"github.com/procrastivity/clast/internal/source"
)

// Every forge host in these tests is made up.
const (
	refMR       = "https://gitlab.corp.internal/team/app/-/merge_requests/42"
	refIssue    = "https://git.acme.dev/a/b/-/issues/7"
	refPR       = "https://github.com/acme/widget/pull/17"
	refSubagent = "https://gitlab.corp.internal/team/app/-/work_items/9"
	refMeta     = "https://gitlab.corp.internal/team/app/-/issues/1000"
)

var liveSeq int

// appendLive adds an assistant record saying text to the live
// session's transcript in home — the transcript grows.
func appendLive(t *testing.T, home, text string) {
	t.Helper()
	liveSeq++
	path := filepath.Join(home, "projects", "-home-user-Code-demo", liveID+".jsonl")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	uuid := fmt.Sprintf("30000000-cccc-4ccc-8ccc-%012d", liveSeq)
	if _, err := f.WriteString(line("/home/user/Code/demo", uuid, "assistant", text, "2026-09-01T10:00:05.000Z")); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// writeSubagent gives the live session one subagent transcript, plus a
// meta sidecar whose link must not count (it is not a transcript).
func writeSubagent(t *testing.T, home, text string) {
	t.Helper()
	dir := filepath.Join(home, "projects", "-home-user-Code-demo", liveID, "subagents")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	rec := line("/home/user/Code/demo", "40000000-dddd-4ddd-8ddd-000000000001", "assistant", text, "2026-09-01T10:00:03.000Z")
	if err := os.WriteFile(filepath.Join(dir, "agent-a1.jsonl"), []byte(rec), 0o644); err != nil {
		t.Fatal(err)
	}
	meta := fmt.Sprintf(`{"agentType":"Explore","description":"look at %s"}`, refMeta)
	if err := os.WriteFile(filepath.Join(dir, "agent-a1.meta.json"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readLive(t *testing.T, root string) journal.Session {
	t.Helper()
	s, ok, err := journal.ReadSession(root, "2026-09-01", liveKey)
	if err != nil || !ok {
		t.Fatalf("ReadSession: ok=%v err=%v", ok, err)
	}
	return s
}

func urls(refs []journal.Ref) []string {
	var out []string
	for _, r := range refs {
		out = append(out, r.URL)
	}
	return out
}

// A fresh capture records refs from the committed copies: the main
// transcript first, then the subagent copy (its duplicate dropped), the
// meta sidecar ignored. A grown transcript's recapture recomputes them.
func TestRunRecordsRefsFromCommittedCopies(t *testing.T) {
	home, root := writeHome(t), t.TempDir()
	appendLive(t, home, "opened "+refMR+"/diffs\nand "+refPR+"#discussion")
	writeSubagent(t, home, "found "+refIssue+" and "+refSubagent+", see "+refMR)
	d := deps(t, home, root)

	if _, diags, _, err := Run(context.Background(), d); err != nil || len(diags) != 0 {
		t.Fatalf("Run: err=%v diags=%v", err, diags)
	}
	live := readLive(t, root)
	want := []journal.Ref{
		{Ref: "!42", Kind: journal.RefMR, URL: refMR},
		{Ref: "#17", Kind: journal.RefPR, URL: refPR},
		{Ref: "#7", Kind: journal.RefIssue, URL: refIssue},
		{Ref: "#9", Kind: journal.RefWorkItem, URL: refSubagent},
	}
	if !reflect.DeepEqual(live.Refs, want) || live.FactsVersion != source.FactsVersion {
		t.Errorf("fresh capture: refs=%v facts_version=%d, want %v/%d", live.Refs, live.FactsVersion, want, source.FactsVersion)
	}
	noop, _, err := journal.ReadSession(root, "2026-09-02", noopKey)
	if err != nil {
		t.Fatal(err)
	}
	if noop.Refs != nil {
		t.Errorf("noop refs = %v, want none", noop.Refs)
	}

	const grown = "https://git.acme.dev/a/b/-/merge_requests/8"
	appendLive(t, home, "follow-up "+grown)
	captured, diags, _, err := Run(context.Background(), d)
	if err != nil || len(diags) != 0 || len(captured) != 1 || !captured[0].Recaptured {
		t.Fatalf("recapture: captured=%v diags=%v err=%v", captured, diags, err)
	}
	if got := urls(readLive(t, root).Refs); !reflect.DeepEqual(got, []string{refMR, refPR, grown, refIssue, refSubagent}) {
		t.Errorf("recaptured refs = %v", got)
	}
}

// Refs keep the first maxRefs links in scan order.
func TestRunCapsRefs(t *testing.T) {
	home, root := writeHome(t), t.TempDir()
	var b strings.Builder
	for i := 1; i <= maxRefs+10; i++ {
		fmt.Fprintf(&b, "https://git.acme.dev/a/b/-/issues/%d ", i)
	}
	appendLive(t, home, b.String())

	if _, diags, _, err := Run(context.Background(), deps(t, home, root)); err != nil || len(diags) != 0 {
		t.Fatalf("Run: err=%v diags=%v", err, diags)
	}
	refs := readLive(t, root).Refs
	if len(refs) != maxRefs {
		t.Fatalf("got %d refs, want %d", len(refs), maxRefs)
	}
	if refs[0].Ref != "#1" || refs[maxRefs-1].Ref != fmt.Sprintf("#%d", maxRefs) {
		t.Errorf("refs run %s..%s, want #1..#%d", refs[0].Ref, refs[maxRefs-1].Ref, maxRefs)
	}
}

// A session recorded at version 1 gains refs from its committed copies,
// silently and in place: captured_at and the fingerprint stand, and its
// recorded EndedInterrupted is not recomputed — that fact predates
// version 1. A version 0 session gets both facts. The next sweep
// rewrites nothing.
func TestRunBackfillsRefs(t *testing.T) {
	home, root := writeHome(t), t.TempDir()
	appendLive(t, home, "opened "+refMR)
	appendInterrupt(t, home, "/home/user/Code/demo")
	writeSubagent(t, home, "found "+refIssue)
	d := deps(t, home, root)
	if _, _, _, err := Run(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	want := []string{refMR, refIssue}
	if got := urls(readLive(t, root).Refs); !reflect.DeepEqual(got, want) {
		t.Fatalf("fresh refs = %v, want %v", got, want)
	}

	for _, c := range []struct {
		name            string
		version         int
		wantInterrupted bool
		offline         bool
	}{
		// A version 1 document's EndedInterrupted is taken as recorded:
		// stored false here (the transcript says true) proves the backfill
		// did not recompute it.
		{"version 1", 1, false, false},
		{"version 0", 0, true, false},
		{"journal only version 1", 1, false, true},
		{"journal only version 0", 0, true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := d
			if c.offline {
				d.Sources = nil
			}
			legacy := makeLegacy(t, root, "2026-09-01", liveKey)
			legacy.FactsVersion = c.version
			legacy.Refs = nil
			if err := journal.WriteSession(root, "2026-09-01", liveKey, legacy); err != nil {
				t.Fatal(err)
			}

			captured, diags, _, err := Run(context.Background(), d)
			if err != nil || len(diags) != 0 || len(captured) != 0 {
				t.Fatalf("backfill sweep: captured=%v diags=%v err=%v", captured, diags, err)
			}
			s := readLive(t, root)
			if got := urls(s.Refs); !reflect.DeepEqual(got, want) {
				t.Errorf("backfilled refs = %v, want %v", got, want)
			}
			if s.EndedInterrupted != c.wantInterrupted || s.FactsVersion != source.FactsVersion {
				t.Errorf("backfilled: interrupted=%v facts_version=%d, want %v/%d", s.EndedInterrupted, s.FactsVersion, c.wantInterrupted, source.FactsVersion)
			}
			if !s.CapturedAt.Equal(legacy.CapturedAt) || s.Transcript != legacy.Transcript || s.Counts != legacy.Counts {
				t.Errorf("refs backfill changed capture facts: %+v vs %+v", s, legacy)
			}

			path := journal.SessionJSONPath(root, "2026-09-01", liveKey)
			before, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			stable := treeHash(t, root)
			captured, diags, _, err = Run(context.Background(), d)
			if err != nil || len(diags) != 0 || len(captured) != 0 {
				t.Fatalf("follow-up sweep: captured=%v diags=%v err=%v", captured, diags, err)
			}
			if after := treeHash(t, root); after != stable {
				t.Error("follow-up sweep changed journal bytes")
			}
			if after, err := os.Stat(path); err != nil || !os.SameFile(before, after) {
				t.Errorf("follow-up sweep replaced session.json: %v", err)
			}
		})
	}
}

func TestJournalOnlyMissingTranscriptRetries(t *testing.T) {
	home, root := writeHome(t), t.TempDir()
	appendLive(t, home, refMR)
	d := deps(t, home, root)
	if _, _, _, err := Run(t.Context(), d); err != nil {
		t.Fatal(err)
	}
	const shard = "2026-09-01"
	s := readLive(t, root)
	s.FactsVersion, s.Refs = 1, nil
	if err := journal.WriteSession(root, shard, liveKey, s); err != nil {
		t.Fatal(err)
	}
	path, err := journal.TranscriptPath(root, shard, liveKey, s.Transcript.Artifact)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+".saved"); err != nil {
		t.Fatal(err)
	}
	d.Sources = nil
	d.Harness = "pi"
	if _, diags, _, err := Run(t.Context(), d); err != nil || len(diags) != 0 {
		t.Fatalf("unrelated harness: err=%v diags=%v", err, diags)
	}
	d.Harness = ""
	if _, diags, _, err := Run(t.Context(), d); err != nil || len(diags) != 1 || !os.IsNotExist(diags[0].Err) {
		t.Fatalf("missing transcript: err=%v diags=%v", err, diags)
	}
	if got := readLive(t, root); !reflect.DeepEqual(got, s) {
		t.Fatalf("failed repair changed session: %+v", got)
	}
	if err := os.Rename(path+".saved", path); err != nil {
		t.Fatal(err)
	}
	if _, diags, _, err := Run(t.Context(), d); err != nil || len(diags) != 0 {
		t.Fatalf("retry: err=%v diags=%v", err, diags)
	}
	if got := readLive(t, root); got.FactsVersion != source.FactsVersion || !reflect.DeepEqual(urls(got.Refs), []string{refMR}) {
		t.Fatalf("retry: version=%d refs=%v", got.FactsVersion, got.Refs)
	}
}

// A refs read that fails on a fresh capture is a diagnostic, and the
// session is stamped below the refs version so the next sweep's
// backfill retries it.
func TestRunRefsReadFailureIsRetried(t *testing.T) {
	home, root := writeHome(t), t.TempDir()
	appendLive(t, home, "opened "+refMR)
	d := deps(t, home, root)
	if _, _, _, err := Run(context.Background(), d); err != nil {
		t.Fatal(err)
	}

	// An unreadable subagents path: a file where the directory belongs.
	appendLive(t, home, "more")
	sub := journal.SubagentsDir(root, "2026-09-01", liveKey)
	if err := os.WriteFile(sub, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, diags, _, err := Run(context.Background(), d)
	if err != nil || len(diags) != 1 {
		t.Fatalf("Run: err=%v diags=%v, want one diagnostic", err, diags)
	}
	s := readLive(t, root)
	if s.Refs != nil || s.FactsVersion != refsFactsVersion-1 {
		t.Errorf("after failed read: refs=%v facts_version=%d, want none/%d", s.Refs, s.FactsVersion, refsFactsVersion-1)
	}

	if err := os.Remove(sub); err != nil {
		t.Fatal(err)
	}
	captured, diags, _, err := Run(context.Background(), d)
	if err != nil || len(diags) != 0 || len(captured) != 0 {
		t.Fatalf("retry sweep: captured=%v diags=%v err=%v", captured, diags, err)
	}
	s = readLive(t, root)
	if got := urls(s.Refs); !reflect.DeepEqual(got, []string{refMR}) || s.FactsVersion != source.FactsVersion {
		t.Errorf("retried: refs=%v facts_version=%d", got, s.FactsVersion)
	}
}
