package retroverb_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/procrastivity/clast/internal/entry"
	"github.com/procrastivity/clast/internal/journal"
	"github.com/procrastivity/clast/internal/llm"
	"github.com/procrastivity/clast/internal/llm/llmtest"
	retroplumbing "github.com/procrastivity/clast/internal/verbs/retro"
	"github.com/procrastivity/clast/internal/verbs/retroverb"
)

// TestSummarize_WindowWidth_StillCacheHit pins the cache key to
// per-session facts only: a session summarized in a one-day retro (its
// own day) must be a cache hit in a three-day window that contains it,
// and the reverse. Only the window's other session costs a request. A
// window fact (the window's start or end day, or how many sessions it
// holds) leaking into the key would re-summarize every session each time
// the window changed.
func TestSummarize_WindowWidth_StillCacheHit(t *testing.T) {
	stub := llmtest.New(t, "- Shipped: fixed the bug")
	t.Setenv("CLAST_LLM_API_KEY", "sk-test-key")
	client, err := llm.NewClient(cfgWith(stub.URL(), "gpt-test"))
	if err != nil {
		t.Fatalf("llm.NewClient: %v", err)
	}

	day := journal.Day("2026-09-11")
	facts := retroplumbing.SessionFacts{Duration: 47 * time.Minute, Subagents: 2}
	single := oneEntryResult(day, "unchanged body")
	single.Groups[0].Sessions[0].SessionFacts = facts
	single.Groups[0].Entries[0].SessionFacts = facts

	// The same session, inside 2026-09-10 .. 2026-09-12, beside a second
	// session on the window's last day.
	wide := oneEntryResult(day, "unchanged body")
	wide.WindowStart, wide.Day = "2026-09-10", "2026-09-12"
	wide.Groups[0].Sessions[0].SessionFacts = facts
	wide.Groups[0].Entries[0].SessionFacts = facts
	otherItem := journal.WalkItem{
		Key: journal.SessionKey{Harness: "claude", NativeID: "sess-02"},
		Session: journal.Session{
			Harness: "claude", SessionID: "sess-02",
			StartedAt:    time.Date(2026, 9, 12, 14, 0, 0, 0, time.UTC),
			LastActiveAt: time.Date(2026, 9, 12, 15, 0, 0, 0, time.UTC),
			Counts:       journal.SessionCounts{User: 5, Assistant: 9},
		},
		CurationPresent: true,
		Curation:        journal.Curation{State: journal.StateCurated},
	}
	g := &wide.Groups[0]
	g.Sessions = append(g.Sessions, retroplumbing.SessionRow{Item: otherItem, Day: "2026-09-12", Title: "other work"})
	g.Entries = append(g.Entries, retroplumbing.EntryRow{
		Item: otherItem, Day: "2026-09-12",
		Entry: entry.Entry{Frontmatter: entry.Frontmatter{Title: "other work"}, Body: "other body"},
	})

	for _, tc := range []struct {
		name          string
		first, second retroplumbing.Result
		wantRequests  int
	}{
		{"one day then three days", single, wide, 1},
		{"three days then one day", wide, single, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cacheDir := t.TempDir()
			if _, _, err := retroverb.Summarize(context.Background(), tc.first, client, cacheDir, false); err != nil {
				t.Fatalf("Summarize (first window): %v", err)
			}
			before := len(stub.Requests())

			summaries, stats, err := retroverb.Summarize(context.Background(), tc.second, client, cacheDir, false)
			if err != nil {
				t.Fatalf("Summarize (second window): %v", err)
			}
			if stats.CacheHits != 1 || stats.Requests != tc.wantRequests {
				t.Errorf("second window stats = %+v, want 1 hit (claude-sess-01), %d requests", stats, tc.wantRequests)
			}
			if got := len(stub.Requests()) - before; got != tc.wantRequests {
				t.Errorf("second window made %d requests, want %d", got, tc.wantRequests)
			}
			if got := summaries["claude-sess-01"]; got != "- Shipped: fixed the bug" {
				t.Errorf("claude-sess-01 summary = %q, want the cached completion", got)
			}
		})
	}
}

// TestSummarize_PromptCarriesSessionHints confirms the per-session hints
// reach the rendered user prompt: the entry's title and tags, the
// session's duration and message counts, and its subagent count.
func TestSummarize_PromptCarriesSessionHints(t *testing.T) {
	stub := llmtest.New(t, "Driver: human\nKind: work\n**Wake:** fixed ordering.")
	t.Setenv("CLAST_LLM_API_KEY", "sk-test-key")
	client, err := llm.NewClient(cfgWith(stub.URL(), "gpt-test"))
	if err != nil {
		t.Fatalf("llm.NewClient: %v", err)
	}

	result := oneEntryResult("2026-09-11", "body")
	facts := retroplumbing.SessionFacts{Duration: 2*time.Hour + 5*time.Minute, Subagents: 3}
	result.Groups[0].Entries[0].SessionFacts = facts
	if _, _, err := retroverb.Summarize(context.Background(), result, client, t.TempDir(), false); err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	user := stub.Requests()[0].Messages[1].Content
	for _, want := range []string{
		"- Title: fixed the wake ordering bug",
		"- Tags: bugfix",
		"- Duration: 2 h 05 min",
		"- Messages: 3 from the user, 4 from the assistant",
		"- Subagents: 3",
	} {
		if !strings.Contains(user, want) {
			t.Errorf("rendered user prompt lacks %q:\n%s", want, user)
		}
	}
}
