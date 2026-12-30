package retroverb_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/procrastivity/clast/internal/clasterr"
	"github.com/procrastivity/clast/internal/llm"
	"github.com/procrastivity/clast/internal/llm/llmtest"
	"github.com/procrastivity/clast/internal/verbs/retroverb"
)

// rollupAnswer is a well-formed window-pass completion.
const rollupAnswer = "## At a glance\n" +
	"- **widget:** #12 cutoff fix merged. Retro cache shipped.\n" +
	"- **gadget:** 1 review.\n\n" +
	"## Carry-over\n" +
	"- widget | #12 cutoff bug | Release it.\n"

// rollupWork is a hand-built Work over 2026-09-08..10: two days of widget
// work (one agent topic with a request under it, Open lines on both days),
// a no-project day, and a review-only group (gadget).
func rollupWork() retroverb.Work {
	note := func(session, text string, agent bool) []retroverb.WorkNote {
		return []retroverb.WorkNote{{Session: session, Text: text, Agent: agent}}
	}
	return retroverb.Work{
		Days: []retroverb.DayWork{
			{
				GroupKey: "widget", Slug: "widget", Day: "2026-09-08",
				Items: []*retroverb.WorkItem{
					{Ref: &retroverb.WorkRef{ID: "#12"}, Topic: "cutoff bug", Notes: note("claude-aaaa1111", "Fixed the day cutoff.", false)},
					{
						Topic: "Retro cache", Notes: note("claude-bbbb2222", "Built it,\nthen measured it.", true),
						Items: []*retroverb.WorkItem{{Ref: &retroverb.WorkRef{ID: "!3"}, Notes: note("claude-bbbb2222", "Merged.", true)}},
					},
				},
				Open: []string{"release #12", "docs pass"},
			},
			{
				GroupKey: "widget", Slug: "widget", Day: "2026-09-10",
				Items: []*retroverb.WorkItem{{Ref: &retroverb.WorkRef{ID: "#12"}, Notes: note("claude-dddd4444", "Merged.", false)}},
				Open:  []string{"release #12"},
			},
			{
				GroupKey: "-", Slug: "-", Day: "2026-09-09",
				Items: []*retroverb.WorkItem{{Text: "Tidied the dotfiles.", Notes: note("claude-eeee5555", "", false)}},
			},
		},
		Reviews: map[string][]retroverb.ReviewRow{
			"gadget": {{Day: "2026-09-09", Topic: "a", Note: "Approved.", Session: "claude-ffff6666"}},
			"widget": {
				{Day: "2026-09-08", Topic: "b", Note: "Two gaps.", Session: "claude-gggg7777"},
				{Day: "2026-09-10", Topic: "b", Note: "Approved.", Agent: true, Session: "claude-hhhh8888"},
			},
		},
	}
}

func rollupClient(t *testing.T, answer string) (*llmtest.Server, *llm.Client) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir()) // the shipped prompt pair, not a host override
	stub := llmtest.New(t, answer)
	t.Setenv("CLAST_LLM_API_KEY", "sk-test-key")
	client, err := llm.NewClient(cfgWith(stub.URL(), "gpt-test"))
	if err != nil {
		t.Fatalf("llm.NewClient: %v", err)
	}
	return stub, client
}

// TestBuildRollup_PromptFromWork confirms the one request's user
// prompt is the work as compact text: its day span as the
// window, project → day → items, review counts (a
// review-only group too), and each Open line labelled with its project
// and day; and that the answer parses into the Rollup.
func TestBuildRollup_PromptFromWork(t *testing.T) {
	stub, client := rollupClient(t, rollupAnswer)

	r, stats, err := retroverb.BuildRollup(context.Background(), rollupWork(), nil, client, t.TempDir(), false)
	if err != nil {
		t.Fatalf("BuildRollup: %v", err)
	}
	want := retroverb.Rollup{
		Glance:    []string{"**widget:** #12 cutoff fix merged. Retro cache shipped.", "**gadget:** 1 review."},
		CarryOver: []retroverb.CarryLine{{Project: "widget", Ref: "#12", Topic: "cutoff bug", Text: "Release it."}},
	}
	if !reflect.DeepEqual(r, want) {
		t.Errorf("rollup = %#v, want %#v", r, want)
	}
	if !reflect.DeepEqual(stats, (retroverb.RollupStats{Requests: 1})) {
		t.Errorf("stats = %+v, want 1 request", stats)
	}

	reqs := stub.Requests()
	if len(reqs) != 1 {
		t.Fatalf("stub captured %d requests, want 1", len(reqs))
	}
	if sys := reqs[0].Messages[0].Content; !strings.Contains(sys, "## At a glance") || !strings.Contains(sys, "## Carry-over") {
		t.Errorf("system prompt does not name both sections:\n%s", sys)
	}
	wantUser := "Window: 2026-09-08 to 2026-09-10\n\n" +
		"Work, by project and day:\n\n" +
		"Project: widget\n" +
		"Reviews: 2\n" +
		"2026-09-08:\n" +
		"- #12 cutoff bug: Fixed the day cutoff.\n" +
		"- Retro cache: Built it, then measured it.\n" +
		"- !3: Merged.\n" +
		"2026-09-10:\n" +
		"- #12: Merged.\n\n" +
		"Project: (no project)\n" +
		"2026-09-09:\n" +
		"- Tidied the dotfiles.\n\n" +
		"Project: gadget\n" +
		"Reviews: 1\n\n" +
		"Open lines, by project and day:\n\n" +
		"- widget, 2026-09-08: release #12\n" +
		"- widget, 2026-09-08: docs pass\n" +
		"- widget, 2026-09-10: release #12\n"
	if got := reqs[0].Messages[1].Content; got != wantUser {
		t.Errorf("user prompt =\n%s\nwant\n%s", got, wantUser)
	}
}

// TestBuildRollup_SecondRunCacheHit confirms an identical Work
// is served from <cacheDir>/rollup with no request.
func TestBuildRollup_SecondRunCacheHit(t *testing.T) {
	stub, client := rollupClient(t, rollupAnswer)
	cacheDir := t.TempDir()

	first, _, err := retroverb.BuildRollup(context.Background(), rollupWork(), nil, client, cacheDir, false)
	if err != nil {
		t.Fatalf("BuildRollup (first): %v", err)
	}
	if files, _ := filepath.Glob(filepath.Join(cacheDir, "rollup", "*.json")); len(files) != 1 {
		t.Errorf("cache files under rollup/ = %v, want exactly 1", files)
	}

	stub.Fail(500, "must never be called on a cache hit")
	second, stats, err := retroverb.BuildRollup(context.Background(), rollupWork(), nil, client, cacheDir, false)
	if err != nil {
		t.Fatalf("BuildRollup (second): %v", err)
	}
	if !reflect.DeepEqual(stats, (retroverb.RollupStats{Hits: 1})) {
		t.Errorf("second stats = %+v, want 1 hit, 0 requests", stats)
	}
	if !reflect.DeepEqual(first, second) {
		t.Errorf("second rollup = %#v, want the first %#v", second, first)
	}
	if n := len(stub.Requests()); n != 1 {
		t.Errorf("stub captured %d requests, want 1 (the first run only)", n)
	}
}

// TestBuildRollup_ChangedWorkMisses confirms changed work renders a
// different prompt, so the cache misses.
func TestBuildRollup_ChangedWorkMisses(t *testing.T) {
	stub, client := rollupClient(t, rollupAnswer)
	cacheDir := t.TempDir()
	if _, _, err := retroverb.BuildRollup(context.Background(), rollupWork(), nil, client, cacheDir, false); err != nil {
		t.Fatalf("BuildRollup: %v", err)
	}
	d := rollupWork()
	d.Days[1].Items[0].Notes[0].Text = "Merged and released."
	_, stats, err := retroverb.BuildRollup(context.Background(), d, nil, client, cacheDir, false)
	if err != nil {
		t.Fatalf("BuildRollup (changed): %v", err)
	}
	if stats.Requests != 1 || stats.Hits != 0 || len(stub.Requests()) != 2 {
		t.Errorf("stats = %+v, requests = %d, want a fresh request", stats, len(stub.Requests()))
	}
}

// TestBuildRollup_Refresh confirms refresh skips the cache read, calls
// the endpoint and rewrites the entry.
func TestBuildRollup_Refresh(t *testing.T) {
	stub, client := rollupClient(t, rollupAnswer)
	cacheDir := t.TempDir()
	if _, _, err := retroverb.BuildRollup(context.Background(), rollupWork(), nil, client, cacheDir, false); err != nil {
		t.Fatalf("BuildRollup: %v", err)
	}

	stub.SetResponse("## At a glance\n- **widget:** refreshed.\n\n## Carry-over\n")
	r, stats, err := retroverb.BuildRollup(context.Background(), rollupWork(), nil, client, cacheDir, true)
	if err != nil {
		t.Fatalf("BuildRollup (refresh): %v", err)
	}
	if !reflect.DeepEqual(stats, (retroverb.RollupStats{Requests: 1})) || len(stub.Requests()) != 2 {
		t.Errorf("refresh stats = %+v, requests = %d, want 1 new request", stats, len(stub.Requests()))
	}
	if want := (retroverb.Rollup{Glance: []string{"**widget:** refreshed."}}); !reflect.DeepEqual(r, want) {
		t.Errorf("refresh rollup = %#v, want %#v", r, want)
	}

	stub.Fail(500, "must never be called after the refresh rewrote the cache")
	r, stats, err = retroverb.BuildRollup(context.Background(), rollupWork(), nil, client, cacheDir, false)
	if err != nil {
		t.Fatalf("BuildRollup (after refresh): %v", err)
	}
	if stats.Hits != 1 || r.Glance[0] != "**widget:** refreshed." {
		t.Errorf("after refresh: stats = %+v, rollup = %#v, want the refreshed answer from the cache", stats, r)
	}
}

// TestBuildRollup_NoWorkItems_NoCall confirms a window with no work
// item (nothing, or reviews only) makes no request.
func TestBuildRollup_NoWorkItems_NoCall(t *testing.T) {
	stub, client := rollupClient(t, rollupAnswer)
	stub.Fail(500, "must never be called without work items")
	for name, d := range map[string]retroverb.Work{
		"empty":        {},
		"reviews only": {Reviews: rollupWork().Reviews},
	} {
		r, stats, err := retroverb.BuildRollup(context.Background(), d, nil, client, t.TempDir(), false)
		if err != nil || !reflect.DeepEqual(r, retroverb.Rollup{}) || !reflect.DeepEqual(stats, (retroverb.RollupStats{})) {
			t.Errorf("%s: rollup = %#v, stats = %+v, err = %v, want zero values", name, r, stats, err)
		}
	}
	if n := len(stub.Requests()); n != 0 {
		t.Errorf("stub captured %d requests, want 0", n)
	}
}

// TestBuildRollup_Garbage_EmptyNotCached confirms an answer with neither
// section parses to the zero Rollup with no error, and is not cached: the
// next run asks again.
func TestBuildRollup_Garbage_EmptyNotCached(t *testing.T) {
	_, client := rollupClient(t, "I could not find anything to summarize.")
	cacheDir := t.TempDir()
	for run := 1; run <= 2; run++ {
		r, stats, err := retroverb.BuildRollup(context.Background(), rollupWork(), nil, client, cacheDir, false)
		if err != nil {
			t.Fatalf("run %d: BuildRollup: %v", run, err)
		}
		if !reflect.DeepEqual(r, retroverb.Rollup{}) || stats.Requests != 1 {
			t.Errorf("run %d: rollup = %#v, stats = %+v, want empty and 1 request", run, r, stats)
		}
	}
	if _, err := os.Stat(filepath.Join(cacheDir, "rollup")); err == nil {
		if files, _ := filepath.Glob(filepath.Join(cacheDir, "rollup", "*.json")); len(files) != 0 {
			t.Errorf("cache files = %v, want none for an unparseable answer", files)
		}
	}
}

// TestBuildRollup_RequestFailure confirms a failed request is recorded
// as a retro.llm-request-failed error in the stats, with the zero Rollup
// and no cache entry, and is not an error of BuildRollup itself.
func TestBuildRollup_RequestFailure(t *testing.T) {
	stub, client := rollupClient(t, rollupAnswer)
	stub.Fail(400, "boom")
	cacheDir := t.TempDir()
	r, stats, err := retroverb.BuildRollup(context.Background(), rollupWork(), nil, client, cacheDir, false)
	if err != nil {
		t.Fatalf("BuildRollup: %v, want the failure in stats", err)
	}
	if !reflect.DeepEqual(r, retroverb.Rollup{}) {
		t.Errorf("rollup = %+v, want zero", r)
	}
	var terr *clasterr.Error
	if !errors.As(stats.Failed, &terr) || terr.Code != "retro.llm-request-failed" ||
		!strings.Contains(terr.Message, "rolling up the window") {
		t.Errorf("Failed = %v, want retro.llm-request-failed for the window pass", stats.Failed)
	}
	if files, _ := filepath.Glob(filepath.Join(cacheDir, "rollup", "*")); len(files) != 0 {
		t.Errorf("cache files = %v, want none for a failure", files)
	}
}

func TestParseRollup(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want retroverb.Rollup
	}{
		{
			name: "both sections",
			in:   rollupAnswer,
			want: retroverb.Rollup{
				Glance:    []string{"**widget:** #12 cutoff fix merged. Retro cache shipped.", "**gadget:** 1 review."},
				CarryOver: []retroverb.CarryLine{{Project: "widget", Ref: "#12", Topic: "cutoff bug", Text: "Release it."}},
			},
		},
		{
			name: "carry-over missing",
			in:   "## At a glance\n- **widget:** shipped.\n",
			want: retroverb.Rollup{Glance: []string{"**widget:** shipped."}},
		},
		{
			name: "glance missing, carry over spelled with a space",
			in:   "### Carry over:\n* **#12:** release it.\n",
			want: retroverb.Rollup{CarryOver: []retroverb.CarryLine{{Text: "**#12:** release it."}}},
		},
		{
			name: "garbage",
			in:   "Here is your retro!\n- a stray bullet\n# Retro\nnothing",
			want: retroverb.Rollup{},
		},
		{
			name: "fenced, CRLF, bold headings, numbered items, wrapped lines",
			in: "```markdown\r\n**At a glance:**\r\n1. **widget:** shipped the cache,\r\n   then measured it.\r\n2) **gadget:** 1 review.\r\n\r\n" +
				"**Carry-over**\r\n+ **#12:** release it.\r\n```\r\n",
			want: retroverb.Rollup{
				Glance:    []string{"**widget:** shipped the cache, then measured it.", "**gadget:** 1 review."},
				CarryOver: []retroverb.CarryLine{{Text: "**#12:** release it."}},
			},
		},
		{
			name: "preamble, rules, other headings and None items dropped",
			in: "Sure. Here are the sections.\n\n## At a glance\n\nIntro text.\n- **widget:** shipped.\n\n---\n\n" +
				"## Notes\n- not an item\n\n## Carry-over\n- None.\n- (none)\n\nThat is all.",
			want: retroverb.Rollup{Glance: []string{"**widget:** shipped."}},
		},
		{
			name: "a blank line ends an item",
			in:   "## Carry-over\n- **#12:** release it.\n\nThe rest is open too.\n",
			want: retroverb.Rollup{CarryOver: []retroverb.CarryLine{{Text: "**#12:** release it."}}},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := retroverb.ParseRollup(c.in); !reflect.DeepEqual(got, c.want) {
				t.Errorf("ParseRollup =\n%#v\nwant\n%#v", got, c.want)
			}
		})
	}
}

// TestBuildRollup_PromptHasTitles: with labels, a ref reads in the prompt
// as its title, also where the page hides it, and a request names its
// issue.
func TestBuildRollup_PromptHasTitles(t *testing.T) {
	stub, client := rollupClient(t, rollupAnswer)
	doc, facts, labels := knownDoc(t, workCard("human", "work", "Topic: x", "Ref: !46", "Note: Merged."))
	w := retroverb.BuildWork(doc, retroverb.AgentSessionsLine, facts, true)
	if _, _, err := retroverb.BuildRollup(context.Background(), w, labels, client, t.TempDir(), false); err != nil {
		t.Fatal(err)
	}
	if got, want := stub.Requests()[0].Messages[1].Content, "- !46 Parser 4 breaking changes (issue #51): Merged.\n"; !strings.Contains(got, want) {
		t.Errorf("user prompt =\n%s\nwant it to contain\n%s", got, want)
	}
}
