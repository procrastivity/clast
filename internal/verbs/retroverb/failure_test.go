package retroverb_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/procrastivity/clast/internal/clasterr"
	"github.com/procrastivity/clast/internal/journal"
	"github.com/procrastivity/clast/internal/llm"
	"github.com/procrastivity/clast/internal/llm/llmtest"
	retroplumbing "github.com/procrastivity/clast/internal/verbs/retro"
	"github.com/procrastivity/clast/internal/verbs/retroverb"
)

// pickyStub answers every request with a canned completion, except a
// request whose user prompt contains marker: that one gets HTTP 400 (a
// status the LLM client never retries) while failing is true.
type pickyStub struct {
	srv *httptest.Server

	mu       sync.Mutex
	marker   string
	failing  bool
	requests []string // the user prompt of each request, in arrival order
}

func newPickyStub(t *testing.T, canned, marker string) *pickyStub {
	t.Helper()
	p := &pickyStub{marker: marker, failing: true}
	p.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req struct {
			Messages []llmtest.Message `json:"messages"`
		}
		_ = json.Unmarshal(body, &req)
		user := ""
		for _, m := range req.Messages {
			if m.Role == "user" {
				user = m.Content
			}
		}
		p.mu.Lock()
		p.requests = append(p.requests, user)
		fail := p.failing && strings.Contains(user, p.marker)
		p.mu.Unlock()
		if fail {
			http.Error(w, "boom", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		out, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"role": "assistant", "content": canned}}}})
		_, _ = w.Write(out)
	}))
	t.Cleanup(p.srv.Close)
	return p
}

func (p *pickyStub) recover() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.failing = false
}

func (p *pickyStub) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.requests)
}

func (p *pickyStub) prompts() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.requests...)
}

func pickyClient(t *testing.T, p *pickyStub) *llm.Client {
	t.Helper()
	t.Setenv("CLAST_LLM_API_KEY", "sk-test-key")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	client, err := llm.NewClient(cfgWith(p.srv.URL, "gpt-test"))
	if err != nil {
		t.Fatalf("llm.NewClient: %v", err)
	}
	return client
}

// fiveSessions is one window day with five curated sessions; the third
// is sess-bad, the one the picky stub fails.
func fiveSessions() retroplumbing.Result {
	day := journal.Day("2026-09-11")
	result := oneEntryResult(day, "body")
	g := &result.Groups[0]
	base, baseRow := g.Entries[0], g.Sessions[0]
	g.Entries, g.Sessions = nil, nil
	for _, id := range []string{"sess-01", "sess-02", "sess-bad", "sess-04", "sess-05"} {
		row, srow := base, baseRow
		row.Item.Key.NativeID, row.Item.Session.SessionID = id, id
		row.Entry.Body = "body of " + id
		row.Entry.Title = "title of " + id
		srow.Item = row.Item
		srow.Title = "title of " + id
		g.Entries = append(g.Entries, row)
		g.Sessions = append(g.Sessions, srow)
	}
	return result
}

// TestSummarize_FailedSessionIsSkipped: one session always fails; the
// other four are summarized, the failure is in Stats, and the run does
// not abort.
func TestSummarize_FailedSessionIsSkipped(t *testing.T) {
	stub := newPickyStub(t, "- Shipped: it", "sess-bad")
	client := pickyClient(t, stub)

	summaries, stats, err := retroverb.Summarize(context.Background(), fiveSessions(), client, t.TempDir(), false)
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	if len(summaries) != 4 || stats.Requests != 4 {
		t.Errorf("got %d summaries, %d requests; want 4 and 4", len(summaries), stats.Requests)
	}
	if _, ok := summaries["claude-sess-bad"]; ok {
		t.Error("the failed session has a summary")
	}
	if len(stats.Failed) != 1 {
		t.Fatalf("Failed = %v, want one entry", stats.Failed)
	}
	var terr *clasterr.Error
	if !errors.As(stats.Failed["claude-sess-bad"], &terr) || terr.Code != "retro.llm-request-failed" {
		t.Errorf("Failed[sess-bad] = %v, want retro.llm-request-failed", stats.Failed["claude-sess-bad"])
	}

	// Fold marks it, the card shows the title and the failure note, the
	// footer counts it.
	doc := retroverb.FoldWithFailures(fiveSessions(), summaries, stats.Failed)
	var marked []string
	for _, e := range doc.Groups[0].Entries {
		if e.SummaryFailed {
			marked = append(marked, e.Entry.Title)
		}
	}
	if len(marked) != 1 || marked[0] != "title of sess-bad" {
		t.Errorf("SummaryFailed on %v, want only sess-bad", marked)
	}
	var b strings.Builder
	f := retroverb.Failures(doc, stats, retroverb.RollupStats{})
	page := retroverb.Page{
		Work:    retroverb.BuildWork(doc, retroverb.AgentSessionsLine, retroverb.Facts{}, false),
		Notices: []string{retroverb.FailureFooter(f)},
	}
	if err := retroverb.WritePage(&b, doc, page); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{
		"title of sess-bad (summary failed)",
		"_1 LLM request failed (1 session summary). Rerun to fill it in._",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if got := strings.Count(out, "- Shipped: it"); got != 4 {
		t.Errorf("%d summaries rendered, want 4:\n%s", got, out)
	}
}

// TestSummarize_RerunAfterRecovery_OnlyFailedItemsRequest: a failure is
// never cached, so a rerun after the endpoint recovers asks only for the
// failed session; the other four are cache hits.
func TestSummarize_RerunAfterRecovery_OnlyFailedItemsRequest(t *testing.T) {
	stub := newPickyStub(t, "- Shipped: it", "sess-bad")
	client := pickyClient(t, stub)
	cacheDir := t.TempDir()

	if _, _, err := retroverb.Summarize(context.Background(), fiveSessions(), client, cacheDir, false); err != nil {
		t.Fatalf("first run: %v", err)
	}
	before := stub.count()
	stub.recover()

	summaries, stats, err := retroverb.Summarize(context.Background(), fiveSessions(), client, cacheDir, false)
	if err != nil {
		t.Fatalf("second run: %v", err)
	}
	if len(summaries) != 5 || len(stats.Failed) != 0 {
		t.Errorf("got %d summaries, failed %v; want 5 and none", len(summaries), stats.Failed)
	}
	if stats.CacheHits != 4 || stats.Requests != 1 {
		t.Errorf("stats = %+v, want 4 hits and 1 request", stats)
	}
	if n := stub.count() - before; n != 1 {
		t.Errorf("second run made %d requests, want 1", n)
	}
	if last := stub.prompts()[stub.count()-1]; !strings.Contains(last, "sess-bad") {
		t.Errorf("the one request was not for sess-bad: %q", last)
	}
}

// TestSummarize_CancelStillAborts: a cancel of the parent context ends
// the run at once with an error; it is not a per-session failure.
func TestSummarize_CancelStillAborts(t *testing.T) {
	stub := llmtest.New(t, "- Shipped: it")
	stub.SetDelay(10*time.Second, 0)
	t.Setenv("CLAST_LLM_API_KEY", "sk-test-key")
	client, err := llm.NewClient(cfgWith(stub.URL(), "gpt-test"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)

	start := time.Now()
	_, stats, err := retroverb.Summarize(ctx, fiveSessions(), client, t.TempDir(), false)
	if err == nil {
		t.Fatal("Summarize: want an error after cancel, got nil")
	}
	if len(stats.Failed) != 0 {
		t.Errorf("Failed = %v, want none (a cancel aborts)", stats.Failed)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("Summarize took %v after cancel, want it at once", d)
	}
}

func TestFailureFooterAndPartialError(t *testing.T) {
	if retroverb.FailureFooter(nil) != "" || retroverb.PartialError(nil) != nil {
		t.Error("no failures: want no footer and no error")
	}
	f := []retroverb.Failure{{Kind: retroverb.FailureSummary}}
	want := "_1 LLM request failed (1 session summary). Rerun to fill it in._"
	if got := retroverb.FailureFooter(f); got != want {
		t.Errorf("footer = %q, want %q", got, want)
	}
	f = append(f, retroverb.Failure{Kind: retroverb.FailureSummary}, retroverb.Failure{Kind: retroverb.FailureRollup})
	want = "_3 LLM requests failed (2 session summaries, window pass). Rerun to fill them in._"
	if got := retroverb.FailureFooter(f); got != want {
		t.Errorf("footer = %q, want %q", got, want)
	}
	var terr *clasterr.Error
	if err := retroverb.PartialError(f); !errors.As(err, &terr) || terr.Code != "retro.llm-partial" {
		t.Errorf("PartialError = %v, want code retro.llm-partial", err)
	}
}

// retryClient builds a client with llm.retries: 1 against stub.
func retryClient(t *testing.T, stub *llmtest.Server) *llm.Client {
	t.Helper()
	t.Setenv("CLAST_LLM_API_KEY", "sk-test-key")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfg := cfgWith(stub.URL(), "gpt-test")
	cfg["llm"].(map[string]any)["retries"] = 1
	client, err := llm.NewClient(cfg)
	if err != nil {
		t.Fatalf("llm.NewClient: %v", err)
	}
	return client
}

// TestSummarize_TransientFailureThenSuccessLeavesNoTrace: one request gets
// a 503 with Retry-After: 0 (a wait of exactly zero), the retry succeeds.
// The run records no failure, has the summary, and has no footer.
func TestSummarize_TransientFailureThenSuccessLeavesNoTrace(t *testing.T) {
	stub := llmtest.New(t, "- Shipped: it")
	stub.Script(llmtest.Reply{Status: 503, Body: "x", Header: http.Header{"Retry-After": {"0"}}})
	client := retryClient(t, stub)

	result := oneEntryResult("2026-09-11", "body")
	summaries, stats, err := retroverb.Summarize(context.Background(), result, client, t.TempDir(), false)
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	if len(stats.Failed) != 0 {
		t.Errorf("Failed = %v, want none", stats.Failed)
	}
	if len(summaries) != 1 || summaries["claude-sess-01"] != "- Shipped: it" {
		t.Errorf("summaries = %v, want the one summary", summaries)
	}
	if n := len(stub.Requests()); n != 2 {
		t.Errorf("stub saw %d requests, want 2 (the 503 and the retry)", n)
	}
	doc := retroverb.FoldWithFailures(result, summaries, stats.Failed)
	f := retroverb.Failures(doc, stats, retroverb.RollupStats{})
	if footer := retroverb.FailureFooter(f); footer != "" || retroverb.PartialError(f) != nil {
		t.Errorf("footer = %q, error = %v, want none", footer, retroverb.PartialError(f))
	}
}

// slowClient returns a client against a stub that holds every reply for
// ten seconds, and a context that cancels after 100ms.
func slowClient(t *testing.T) (*llm.Client, context.Context) {
	t.Helper()
	stub := llmtest.New(t, "- Shipped: it")
	stub.SetDelay(10*time.Second, 0)
	t.Setenv("CLAST_LLM_API_KEY", "sk-test-key")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	client, err := llm.NewClient(cfgWith(stub.URL(), "gpt-test"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	return client, ctx
}

// TestBuildRollup_CancelStillAborts: a cancel ends the window pass at
// once with an error; it is not a window-pass failure.
func TestBuildRollup_CancelStillAborts(t *testing.T) {
	client, ctx := slowClient(t)

	start := time.Now()
	_, stats, err := retroverb.BuildRollup(ctx, rollupWork(), nil, client, t.TempDir(), false)
	if err == nil {
		t.Fatal("BuildRollup: want an error after cancel, got nil")
	}
	if stats.Failed != nil {
		t.Errorf("RollupFailed = %v, want nil (a cancel aborts)", stats.Failed)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("BuildRollup took %v after cancel, want it at once", d)
	}
}

// TestWriteFailureLines writes each failed item's error on its own line.
func TestWriteFailureLines(t *testing.T) {
	var b strings.Builder
	f := []retroverb.Failure{
		{Kind: retroverb.FailureSummary, ID: "claude-a", Err: errors.New("retro: summarizing session claude-a: boom")},
		{Kind: retroverb.FailureRollup, Err: errors.New("retro: rolling up the window: slow")},
	}
	if err := retroverb.WriteFailureLines(&b, f); err != nil {
		t.Fatal(err)
	}
	want := "retro: summarizing session claude-a: boom\nretro: rolling up the window: slow\n"
	if b.String() != want {
		t.Errorf("got %q, want %q", b.String(), want)
	}
	b.Reset()
	if err := retroverb.WriteFailureLines(&b, nil); err != nil || b.Len() != 0 {
		t.Errorf("no failures wrote %q, %v", b.String(), err)
	}
}
