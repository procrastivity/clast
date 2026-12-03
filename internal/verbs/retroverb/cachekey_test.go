package retroverb_test

import (
	"context"
	"fmt"
	"reflect"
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

// TestPrompts_IgnoreSessionRefs guards the rule that forge refs never
// reach the LLM: with journal.Session.Refs set, the retro-summary and
// retro-day-digest requests are byte-identical to those without refs,
// and their cache entries are hits. Refs are linked only at render.
func TestPrompts_IgnoreSessionRefs(t *testing.T) {
	refs := []journal.Ref{
		{Ref: "!2960", Kind: journal.RefMR, URL: "https://gitlab.example.com/group/widget/-/merge_requests/2960"},
		{Ref: "#12", Kind: journal.RefIssue, URL: "https://gitlab.example.com/group/widget/-/issues/12"},
	}
	withRefs := func(r retroplumbing.Result) retroplumbing.Result {
		for gi := range r.Groups {
			g := &r.Groups[gi]
			sessions := append([]retroplumbing.SessionRow(nil), g.Sessions...)
			entries := append([]retroplumbing.EntryRow(nil), g.Entries...)
			for i := range sessions {
				sessions[i].Item.Session.Refs = refs
			}
			for i := range entries {
				entries[i].Item.Session.Refs = refs
			}
			g.Sessions, g.Entries = sessions, entries
		}
		return r
	}

	t.Run("summary", func(t *testing.T) {
		stub := llmtest.New(t, "Driver: human\nKind: work\n**MR !2960:** shipped.")
		t.Setenv("CLAST_LLM_API_KEY", "sk-test-key")
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
		client, err := llm.NewClient(cfgWith(stub.URL(), "gpt-test"))
		if err != nil {
			t.Fatalf("llm.NewClient: %v", err)
		}
		plain := oneEntryResult("2026-09-11", "body naming MR !2960 and #12")
		linked := withRefs(oneEntryResult("2026-09-11", "body naming MR !2960 and #12"))

		if _, _, err := retroverb.Summarize(context.Background(), plain, client, t.TempDir(), false); err != nil {
			t.Fatalf("Summarize (no refs): %v", err)
		}
		cacheDir := t.TempDir()
		if _, _, err := retroverb.Summarize(context.Background(), linked, client, cacheDir, false); err != nil {
			t.Fatalf("Summarize (refs): %v", err)
		}
		reqs := stub.Requests()
		if len(reqs) != 2 {
			t.Fatalf("requests = %d, want 2", len(reqs))
		}
		assertSameMessages(t, reqs[0].Messages, reqs[1].Messages)

		_, stats, err := retroverb.Summarize(context.Background(), plain, client, cacheDir, false)
		if err != nil {
			t.Fatalf("Summarize (no refs, warm): %v", err)
		}
		if stats.CacheHits != 1 || stats.Requests != 0 {
			t.Errorf("no-refs run over the refs run's cache: stats = %+v, want 1 hit", stats)
		}
	})

	t.Run("day digest", func(t *testing.T) {
		stub, client := digestClient(t, fourAnswer)
		plain := digestDoc(digestGroup{slug: "widget", sessions: fourCards(day1)})
		linked := digestDoc(digestGroup{slug: "widget", sessions: fourCards(day1)})
		for i := range linked.Groups[0].Sessions {
			linked.Groups[0].Sessions[i].Item.Session.Refs = refs
		}
		for i := range linked.Groups[0].Entries {
			linked.Groups[0].Entries[i].Item.Session.Refs = refs
		}

		build(t, plain, retroverb.AgentSessionsLine, client, t.TempDir(), false)
		cacheDir := t.TempDir()
		build(t, linked, retroverb.AgentSessionsLine, client, cacheDir, false)
		reqs := stub.Requests()
		if len(reqs) != 2 {
			t.Fatalf("requests = %d, want 2", len(reqs))
		}
		assertSameMessages(t, reqs[0].Messages, reqs[1].Messages)

		if _, stats := build(t, plain, retroverb.AgentSessionsLine, client, cacheDir, false); stats.DigestHits != 1 || stats.DigestRequests != 0 {
			t.Errorf("no-refs run over the refs run's cache: stats = %+v, want 1 hit", stats)
		}
	})
}

// assertSameMessages fails unless two requests' messages are identical
// and neither carries a URL.
func assertSameMessages[M any](t *testing.T, a, b []M) {
	t.Helper()
	if !reflect.DeepEqual(a, b) {
		t.Errorf("request with refs differs from the one without:\n%+v\nvs\n%+v", b, a)
	}
	if s := fmt.Sprintf("%+v", b); strings.Contains(s, "https://") {
		t.Errorf("request carries a URL:\n%s", s)
	}
}
