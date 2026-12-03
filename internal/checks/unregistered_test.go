package checks

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/procrastivity/clast/internal/journal"
)

// unregisteredSession describes one session.json fixture for the
// UnregisteredCwdFindings tests.
type unregisteredSession struct {
	id      string
	machine string
	started time.Time
	cwd     string
	project bool
}

func writeUnregisteredSessions(t *testing.T, root string, sessions []unregisteredSession) {
	t.Helper()
	for _, s := range sessions {
		key := journal.SessionKey{Harness: "claude", NativeID: s.id}
		sess := journal.Session{
			Machine:      s.machine,
			Cwd:          s.cwd,
			StartedAt:    s.started,
			LastActiveAt: s.started.Add(10 * time.Minute),
			CapturedAt:   s.started.Add(15 * time.Minute),
			Transcript:   journal.TranscriptFingerprint{Format: "claude-jsonl", Lines: 1, SHA256: s.id},
		}
		if s.project {
			sess.Project = &journal.SessionProject{ID: "p1", Slug: "clast", Clone: "c1", Path: s.cwd}
		}
		if err := journal.WriteSession(root, s.started.Format("2006-01-02"), key, sess); err != nil {
			t.Fatalf("WriteSession(%s): %v", s.id, err)
		}
	}
}

func unregisteredFixtureWindow(t *testing.T) (journal.Cutoff, *journal.Day) {
	t.Helper()
	cutoff, err := journal.ParseCutoff(journal.DefaultCutoffString)
	if err != nil {
		t.Fatal(err)
	}
	since := journal.Day("2026-11-20")
	return cutoff, &since
}

var unregisteredInWindow = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func TestUnregisteredCwdFindings_AllResolvedIsClean(t *testing.T) {
	root := t.TempDir()
	dir := t.TempDir()
	writeUnregisteredSessions(t, root, []unregisteredSession{
		{id: "a", machine: "here", started: unregisteredInWindow, cwd: dir, project: true},
		{id: "b", machine: "here", started: unregisteredInWindow, cwd: dir, project: true},
	})
	cutoff, since := unregisteredFixtureWindow(t)

	got, err := UnregisteredCwdFindings(root, "here", since, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("findings = %v, want none", got)
	}
}

func TestUnregisteredCwdFindings_EmptyJournalIsClean(t *testing.T) {
	cutoff, since := unregisteredFixtureWindow(t)
	got, err := UnregisteredCwdFindings(filepath.Join(t.TempDir(), "missing"), "here", since, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("findings = %v, want none", got)
	}
}

func TestUnregisteredCwdFindings_CountAndSortedCwds(t *testing.T) {
	root := t.TempDir()
	base := t.TempDir()
	alpha := filepath.Join(base, "alpha")
	zulu := filepath.Join(base, "zulu")
	for _, d := range []string{alpha, zulu} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeUnregisteredSessions(t, root, []unregisteredSession{
		{id: "z1", machine: "here", started: unregisteredInWindow, cwd: zulu},
		{id: "a1", machine: "here", started: unregisteredInWindow, cwd: alpha},
		{id: "z2", machine: "here", started: unregisteredInWindow.Add(time.Hour), cwd: zulu},
		{id: "ok", machine: "here", started: unregisteredInWindow, cwd: alpha, project: true},
	})
	cutoff, since := unregisteredFixtureWindow(t)

	got, err := UnregisteredCwdFindings(root, "here", since, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	codes := findingCodes(got)
	want := []string{UnregisteredSessionsCode, UnregisteredCwdCode, UnregisteredCwdCode}
	if !reflect.DeepEqual(codes, want) {
		t.Fatalf("codes = %v, want %v; findings=%v", codes, want, got)
	}
	if !strings.Contains(got[0].Message, "3 session(s) on here since 2026-11-20") {
		t.Errorf("summary = %q, want the total 3 and the window", got[0].Message)
	}
	if want := "found: 1 session(s) in " + alpha + " have no project; run `clast init` in " + alpha; got[1].Message != want {
		t.Errorf("first hint = %q, want %q", got[1].Message, want)
	}
	if want := "found: 2 session(s) in " + zulu + " have no project; run `clast init` in " + zulu; got[2].Message != want {
		t.Errorf("second hint = %q, want %q", got[2].Message, want)
	}
}

func TestUnregisteredCwdFindings_IgnoresOtherMachinesAndOutsideWindow(t *testing.T) {
	root := t.TempDir()
	here := t.TempDir()
	elsewhere := t.TempDir()
	old := t.TempDir()
	writeUnregisteredSessions(t, root, []unregisteredSession{
		{id: "mine", machine: "here", started: unregisteredInWindow, cwd: here},
		{id: "theirs", machine: "there", started: unregisteredInWindow, cwd: elsewhere},
		{id: "old", machine: "here", started: time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC), cwd: old},
	})
	cutoff, since := unregisteredFixtureWindow(t)

	got, err := UnregisteredCwdFindings(root, "here", since, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("findings = %v, want the summary and one hint", got)
	}
	if !strings.Contains(got[0].Message, "found: 1 session(s)") {
		t.Errorf("summary = %q, want a total of 1", got[0].Message)
	}
	if !strings.Contains(got[1].Message, "run `clast init` in "+here) {
		t.Errorf("hint = %q, want it to name %s", got[1].Message, here)
	}

	// A nil since (the "all" window) brings the old session back in.
	all, err := UnregisteredCwdFindings(root, "here", nil, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 || !strings.Contains(all[0].Message, "found: 2 session(s) on here in any window") {
		t.Fatalf("findings with no window = %v, want a total of 2 and two hints", all)
	}
}

func TestUnregisteredCwdFindings_VanishedOrMissingCwdCountsWithoutHint(t *testing.T) {
	root := t.TempDir()
	live := t.TempDir()
	gone := filepath.Join(t.TempDir(), "deleted-clone")
	writeUnregisteredSessions(t, root, []unregisteredSession{
		{id: "live", machine: "here", started: unregisteredInWindow, cwd: live},
		{id: "gone", machine: "here", started: unregisteredInWindow, cwd: gone},
		{id: "nocwd", machine: "here", started: unregisteredInWindow},
	})
	cutoff, since := unregisteredFixtureWindow(t)

	got, err := UnregisteredCwdFindings(root, "here", since, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("findings = %v, want the summary and one hint", got)
	}
	if !strings.Contains(got[0].Message, "found: 3 session(s)") {
		t.Errorf("summary = %q, want a total of 3", got[0].Message)
	}
	for _, f := range got {
		if strings.Contains(f.Message, gone) {
			t.Errorf("finding %q names the vanished cwd, want no hint for it", f.Message)
		}
	}
	if !strings.Contains(got[1].Message, "run `clast init` in "+live) {
		t.Errorf("hint = %q, want it to name %s", got[1].Message, live)
	}

	// Every finding stays advisory, so it never fails doctor.
	for _, f := range got {
		if !strings.HasPrefix(f.Code, "advisory.") {
			t.Errorf("code %q is not advisory; this check must never fail doctor", f.Code)
		}
	}
}

func findingCodes(fs []Finding) []string {
	out := make([]string, len(fs))
	for i, f := range fs {
		out[i] = f.Code
	}
	return out
}
