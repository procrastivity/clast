package claude

import (
	"context"
	"strings"
	"testing"

	"github.com/procrastivity/clast/internal/journal"
)

// scanLines folds lines through the capture scan, the same pass Capture
// runs.
func scanLines(t *testing.T, lines ...string) facts {
	t.Helper()
	cs := newCaptureScan()
	if _, err := cs.Write([]byte(strings.Join(lines, "\n") + "\n")); err != nil {
		t.Fatal(err)
	}
	cs.finish()
	return cs.facts
}

const (
	promptLine = `{"type":"user","uuid":"u1","timestamp":"2026-09-01T10:00:00.000Z","message":{"role":"user","content":"Fix the widget"}}`
	replyLine  = `{"type":"assistant","uuid":"a1","timestamp":"2026-09-01T10:00:05.000Z","message":{"role":"assistant","content":[{"type":"text","text":"On it."}]}}`
)

// TestScanInterruptMarker pins interrupt detection: Claude Code's
// "[Request interrupted by user…]" record, in both variants and both
// content shapes, sets EndedInterrupted and never counts as a human prompt.
func TestScanInterruptMarker(t *testing.T) {
	cases := []struct {
		name string
		line string
	}{
		{"blocks", `{"type":"user","uuid":"u2","timestamp":"2026-09-01T10:00:09.000Z","interruptedMessageId":"x","message":{"role":"user","content":[{"type":"text","text":"[Request interrupted by user]"}]}}`},
		{"blocks for tool use", `{"type":"user","uuid":"u2","timestamp":"2026-09-01T10:00:09.000Z","message":{"role":"user","content":[{"type":"text","text":"[Request interrupted by user for tool use]"}]}}`},
		{"string", `{"type":"user","uuid":"u2","timestamp":"2026-09-01T10:00:09.000Z","message":{"role":"user","content":"[Request interrupted by user]"}}`},
		{"string for tool use", `{"type":"user","uuid":"u2","timestamp":"2026-09-01T10:00:09.000Z","message":{"role":"user","content":"[Request interrupted by user for tool use]"}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := scanLines(t, promptLine, replyLine, tc.line)
			if !f.EndedInterrupted {
				t.Error("EndedInterrupted = false, want true")
			}
			if f.UserCount != 1 || f.AssistantCount != 1 {
				t.Errorf("counts = %d/%d, want 1/1 (the marker is not a prompt)", f.UserCount, f.AssistantCount)
			}
		})
	}
}

// TestScanInterruptThenContinued pins the "ended" half: an interrupt the
// session went on past — a rejected tool call followed by more replies —
// is not an ended-interrupted session. On real data that shape carried a
// full planning session (52 replies, one mid-session tool rejection).
func TestScanInterruptThenContinued(t *testing.T) {
	marker := `{"type":"user","uuid":"u2","timestamp":"2026-09-01T10:00:09.000Z","message":{"role":"user","content":[{"type":"text","text":"[Request interrupted by user for tool use]"}]}}`
	laterReply := `{"type":"assistant","uuid":"a2","timestamp":"2026-09-01T10:00:20.000Z","message":{"role":"assistant","content":[{"type":"text","text":"Understood, trying another way."}]}}`
	f := scanLines(t, promptLine, replyLine, marker, laterReply)
	if f.EndedInterrupted {
		t.Error("EndedInterrupted = true after a later reply, want false")
	}
	// A second interrupt that the transcript ends at sets it again.
	f = scanLines(t, promptLine, replyLine, marker, laterReply, strings.Replace(marker, `"u2"`, `"u3"`, 1))
	if !f.EndedInterrupted {
		t.Error("EndedInterrupted = false when the transcript ends at an interrupt, want true")
	}
}

// TestScanNoInterrupt pins the negative cases: an ordinary session, and
// records that merely quote the marker inside longer text (a prompt, a
// tool result), are not interrupts.
func TestScanNoInterrupt(t *testing.T) {
	quotedPrompt := `{"type":"user","uuid":"u2","timestamp":"2026-09-01T10:00:09.000Z","message":{"role":"user","content":"why did I see [Request interrupted by user] earlier?"}}`
	quotedResult := `{"type":"user","uuid":"u3","timestamp":"2026-09-01T10:00:10.000Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"[Request interrupted by user]"}]}}`
	f := scanLines(t, promptLine, replyLine, quotedPrompt, quotedResult)
	if f.EndedInterrupted {
		t.Error("EndedInterrupted = true, want false")
	}
	if f.UserCount != 2 {
		t.Errorf("UserCount = %d, want 2", f.UserCount)
	}

	for _, id := range []string{simpleID, noopID, truncatedID, forkID} {
		got, err := scanTranscript(discoveredByID(t, id).Path)
		if err != nil {
			t.Fatal(err)
		}
		if got.EndedInterrupted {
			t.Errorf("fixture %s: EndedInterrupted = true, want false", id)
		}
	}
}

// TestRescanFactsMatchesCapture pins the facts-backfill seam: rescanning
// a copy yields the same EndedInterrupted the capture scan does.
func TestRescanFactsMatchesCapture(t *testing.T) {
	marker := `{"type":"user","uuid":"u2","timestamp":"2026-09-01T10:00:09.000Z","message":{"role":"user","content":[{"type":"text","text":"[Request interrupted by user for tool use]"}]}}`
	for _, tc := range []struct {
		body string
		want bool
	}{
		{promptLine + "\n" + replyLine + "\n" + marker + "\n", true},
		{promptLine + "\n" + replyLine + "\n", false},
	} {
		f, err := fixtureSource().RescanFacts(context.Background(), strings.NewReader(tc.body), journal.Session{})
		if err != nil {
			t.Fatal(err)
		}
		if f.EndedInterrupted != tc.want {
			t.Errorf("EndedInterrupted = %v, want %v", f.EndedInterrupted, tc.want)
		}
		if f.Counts.User != 1 || f.Counts.Assistant != 1 {
			t.Errorf("counts = %+v, want 1/1", f.Counts)
		}
	}
}
