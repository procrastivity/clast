package pi_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/procrastivity/clast/internal/journal"
	"github.com/procrastivity/clast/internal/source/pi"
)

// TestCaptureInterrupted pins pi's interrupt fact: an assistant message
// with stopReason "aborted" (the run stopped mid-reply) on the
// conversation's leaf path; an abort on an abandoned branch does not
// count, and a normal session has none.
func TestCaptureInterrupted(t *testing.T) {
	ts := func(s int) string { return fmt.Sprintf("2026-05-01T10:00:%02d.000Z", s) }
	aborted := `,"content":[],"stopReason":"aborted","errorMessage":"Operation aborted"`

	cases := []struct {
		name string
		in   string
		want bool
	}{
		{"normal", hdr + msg("a", "", ts(1), "user", "") + msg("b", "a", ts(2), "assistant", content1), false},
		{"aborted on leaf path", hdr + msg("a", "", ts(1), "user", "") + msg("b", "a", ts(2), "assistant", aborted), true},
		{"aborted on abandoned branch", hdr + msg("a", "", ts(1), "user", "") + msg("b", "a", ts(2), "assistant", aborted) +
			msg("c", "a", ts(3), "assistant", content1), false},
		{"aborted then answered on the leaf path", hdr + msg("a", "", ts(1), "user", "") + msg("b", "a", ts(2), "assistant", aborted) +
			msg("c", "b", ts(3), "assistant", content1), false},
		{"broken path falls back to whole file", hdr + msg("a", "b", ts(1), "user", "") + msg("b", "a", ts(2), "assistant", aborted), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, _, _, err := capturing(t, "s1", tc.in)
			if err != nil {
				t.Fatal(err)
			}
			if f.EndedInterrupted != tc.want {
				t.Errorf("EndedInterrupted = %v, want %v", f.EndedInterrupted, tc.want)
			}
			r, err := pi.NewAt("x").RescanFacts(t.Context(), strings.NewReader(tc.in), journal.Session{SessionID: "s1"})
			if err != nil {
				t.Fatal(err)
			}
			if r.EndedInterrupted != tc.want || r.Counts != f.Counts {
				t.Errorf("rescan = %+v, want interrupted=%v counts=%+v", r, tc.want, f.Counts)
			}
		})
	}

	t.Run("rescan rejects a copy of another session", func(t *testing.T) {
		_, err := pi.NewAt("x").RescanFacts(t.Context(), strings.NewReader(hdr), journal.Session{SessionID: "other"})
		if err == nil {
			t.Error("want an error for a header id mismatch")
		}
	})
}
