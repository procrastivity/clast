package retroverb

import (
	"context"
	"maps"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/procrastivity/clast/internal/config"
	"github.com/procrastivity/clast/internal/forge"
	"github.com/procrastivity/clast/internal/llm"
	"github.com/procrastivity/clast/internal/llm/llmtest"
	retroplumbing "github.com/procrastivity/clast/internal/verbs/retro"
)

func TestCleanTitle(t *testing.T) {
	for in, want := range map[string]string{
		"Fix the export":                         "Fix the export",
		"Draft: #150 - Billing: stale balance":   "Billing: stale balance",
		"WIP: draft: Export":                     "Export",
		"#7 Export":                              "Export",
		"#7: Export":                             "Export",
		"150 - Export":                           "Export",
		"48213: Export":                          "Export",
		"48213 Export":                           "Export",
		"2 exports fail at once":                 "2 exports fail at once",
		"[required][4.2] Upgrade the parser":     "Upgrade the parser",
		"feat(cli)!: add --since":                "add --since",
		"tests: cover the export":                "cover the export",
		"Fixes: not a type":                      "Fixes: not a type",
		"  two\tspaces \n and a line ":           "two spaces and a line",
		"[only a tag]":                           "[only a tag]",
		"":                                       "",
		"Export the [draft] report (#12) again ": "Export the [draft] report (#12) again",
	} {
		if got := cleanTitle(in); got != want {
			t.Errorf("cleanTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSameTitle(t *testing.T) {
	if !sameTitle("Move `x` to lib", "move x to Lib.") {
		t.Error("punctuation and case must not matter")
	}
	if sameTitle("Move x", "Move y") || sameTitle("!!", "??") {
		t.Error("different or wordless titles are not the same")
	}
}

func TestCheckLabel(t *testing.T) {
	const title = "Upgrade the parser from 4.1 to 4.2"
	for answer, want := range map[string]bool{
		"Upgrade the parser to 4.2":   true,
		"Upgrade the parser to 4.3":   false, // a number the title lacks
		"Upgrade the parser to 42":    false,
		"":                            false,
		"Upgrade\nthe parser":         false,
		strings.Repeat("é", 30):       true, // characters, not bytes
		strings.Repeat("é", 30) + ".": false,
	} {
		if got := checkLabel(answer, title, 30); got != want {
			t.Errorf("checkLabel(%q) = %v, want %v", answer, got, want)
		}
	}
}

func TestCutTitle(t *testing.T) {
	for _, tc := range []struct {
		in   string
		n    int
		want string
	}{
		{"short", 10, "short"},
		{"one two three", 13, "one two three"},
		{"one two three", 12, "one two…"},
		{"one two three", 8, "one two…"},
		{"one, two three", 6, "one…"},
		{"éééééééééé", 5, "éééé…"},
	} {
		got := cutTitle(tc.in, tc.n)
		if got != tc.want || utf8.RuneCountInString(got) > tc.n {
			t.Errorf("cutTitle(%q, %d) = %q, want %q", tc.in, tc.n, got, tc.want)
		}
	}
}

func TestLabelWords(t *testing.T) {
	for chars, want := range map[int][2]int{70: {8, 10}, 30: {3, 4}, 105: {12, 15}} {
		if about, most := labelWords(chars); about != want[0] || most != want[1] {
			t.Errorf("labelWords(%d) = %d, %d, want %v", chars, about, most, want)
		}
	}
}

var labelLimits = retroplumbing.LabelLimits{Title: 20, Label: 35}

func labelClient(t *testing.T, answer string) (*llmtest.Server, *llm.Client) {
	t.Helper()
	stub := llmtest.New(t, answer)
	t.Setenv("CLAST_LLM_API_KEY", "sk-test-key")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	client, err := llm.NewClient(config.Config{"llm": config.Config{
		"base_url": stub.URL(), "model": "gpt-test", "stream": false, "retries": 0,
	}})
	if err != nil {
		t.Fatal(err)
	}
	return stub, client
}

func lkey(ref string) forge.Key {
	return forge.Key{Host: "git.example.com", Path: "acme/shop", Ref: ref}
}

func titled(kind, title string) forge.Item { return forge.Item{Kind: kind, Title: title} }

func under(it forge.Item, issue string) forge.Item {
	k := lkey(issue)
	it.Issue = &k
	return it
}

func TestBuildLabels(t *testing.T) {
	const long = "Billing: the balance stays stale after a refund"
	for name, tc := range map[string]struct {
		items    map[forge.Key]forge.Item
		answer   string
		noClient bool
		want     Label // of !1
		requests int
		rejected int
	}{
		"short title": {
			items: map[forge.Key]forge.Item{lkey("!1"): titled("mr", "feat: add --since")},
			want:  Label{Text: "add --since"},
		},
		"long title": {
			items:  map[forge.Key]forge.Item{lkey("!1"): titled("mr", long)},
			answer: " Billing: the balance stays stale\n", requests: 1,
			want: Label{Text: "Billing: the balance stays stale"},
		},
		"equal to its issue": {
			items: map[forge.Key]forge.Item{
				lkey("!1"): under(titled("mr", "#2 - Stale balance"), "#2"), lkey("#2"): titled("issue", "Stale balance."),
			},
			want: Label{Text: "Stale balance", Same: true},
		},
		"short under an issue asks": {
			items: map[forge.Key]forge.Item{
				lkey("!1"): under(titled("mr", "Fix old balance"), "#2"), lkey("#2"): titled("issue", "Stale balance"),
			},
			answer: "Same.", requests: 1,
			want: Label{Text: "Fix old balance", Same: true},
		},
		"unknown issue is no issue": {
			items: map[forge.Key]forge.Item{lkey("!1"): under(titled("mr", "Fix old balance"), "#2")},
			want:  Label{Text: "Fix old balance"},
		},
		"too long an answer": {
			items:  map[forge.Key]forge.Item{lkey("!1"): titled("mr", long)},
			answer: long, requests: 1, rejected: 1,
			want: Label{Text: "Billing: the balance stays stale…"},
		},
		"no client": {
			items: map[forge.Key]forge.Item{lkey("!1"): titled("mr", long)}, noClient: true,
			want: Label{Text: "Billing: the balance stays stale…"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			stub, client := labelClient(t, tc.answer)
			if tc.noClient {
				client = nil
			}
			got, stats, err := BuildLabels(context.Background(), tc.items, labelLimits, client, t.TempDir(), false)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(tc.items) || got[lkey("!1")] != tc.want {
				t.Errorf("labels = %+v, want !1 = %+v", got, tc.want)
			}
			if n := len(stub.Requests()); n != tc.requests || stats.Requests != tc.requests || stats.Rejected != tc.rejected {
				t.Errorf("requests = %d, stats = %+v, want %d requests, %d rejected", n, stats, tc.requests, tc.rejected)
			}
		})
	}
}

// A lone issue whose title is long can not be "same": there is nothing
// beside it to repeat.
func TestBuildLabels_SameNeedsAnIssue(t *testing.T) {
	_, client := labelClient(t, "same")
	got, _, err := BuildLabels(context.Background(),
		map[forge.Key]forge.Item{lkey("#2"): titled("issue", "The balance stays stale after a refund")},
		labelLimits, client, t.TempDir(), false)
	if err != nil {
		t.Fatal(err)
	}
	if got[lkey("#2")].Same {
		t.Errorf("label = %+v, want Same false", got[lkey("#2")])
	}
}

func TestBuildLabels_Cache(t *testing.T) {
	stub, client := labelClient(t, "The balance stays stale")
	items := map[forge.Key]forge.Item{lkey("!1"): titled("mr", "The balance stays stale after a refund")}
	dir := t.TempDir()
	run := func(refresh bool) LabelStats {
		t.Helper()
		_, stats, err := BuildLabels(context.Background(), items, labelLimits, client, dir, refresh)
		if err != nil {
			t.Fatal(err)
		}
		return stats
	}
	if s := run(false); s.Requests != 1 {
		t.Errorf("cold run: %+v", s)
	}
	if s := run(false); s.Hits != 1 || s.Requests != 0 {
		t.Errorf("warm run: %+v", s)
	}
	if s := run(true); s.Requests != 1 {
		t.Errorf("refresh: %+v", s)
	}
	if n := len(stub.Requests()); n != 2 {
		t.Errorf("requests = %d, want 2", n)
	}
}

// A failed request costs the page nothing, and is not cached.
func TestBuildLabels_FailedRequest(t *testing.T) {
	stub, client := labelClient(t, "The balance stays stale")
	stub.Fail(http.StatusBadRequest, "no")
	items := map[forge.Key]forge.Item{lkey("!1"): titled("mr", "The balance stays stale after a refund")}
	dir := t.TempDir()
	got, stats, err := BuildLabels(context.Background(), items, labelLimits, client, dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if got[lkey("!1")].Text != "The balance stays stale after a…" || stats.Failed[lkey("!1")] == nil {
		t.Errorf("label = %+v, stats = %+v", got[lkey("!1")], stats)
	}
	stub.SetResponse("The balance stays stale")
	if _, stats, err = BuildLabels(context.Background(), items, labelLimits, client, dir, false); err != nil || stats.Requests != 1 {
		t.Errorf("rerun: %+v, %v", stats, err)
	}
}

func TestBuildLabels_Canceled(t *testing.T) {
	_, client := labelClient(t, "x")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	items := map[forge.Key]forge.Item{lkey("!1"): titled("mr", "The balance stays stale after a refund")}
	if _, _, err := BuildLabels(ctx, items, labelLimits, client, t.TempDir(), false); err == nil {
		t.Error("want the context's error")
	}
}

func TestWithIssues(t *testing.T) {
	res := forge.Result{
		Items: map[forge.Key]forge.Item{
			lkey("!1"): under(titled("mr", "a"), "#2"),
			lkey("!3"): under(titled("mr", "b"), "#2"),
			lkey("!4"): under(titled("mr", "c"), "#5"),
			lkey("#5"): titled("issue", "known"),
			lkey("!6"): under(titled("mr", "d"), "#7"),
		},
		Missing: map[forge.Key]bool{lkey("#7"): true},
	}
	before := maps.Clone(res.Items)
	var asked []forge.Key
	got, _, err := WithIssues(context.Background(), res, func(_ context.Context, keys []forge.Key) (forge.Result, forge.FactStats, error) {
		asked = append(asked, keys...)
		return forge.Result{Items: map[forge.Key]forge.Item{lkey("#2"): titled("issue", "found")}}, forge.FactStats{Lookups: 1}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(asked, []forge.Key{lkey("#2")}) {
		t.Errorf("asked = %v, want #2 once", asked)
	}
	if got.Items[lkey("#2")].Title != "found" || len(got.Items) != 6 || !got.Missing[lkey("#7")] {
		t.Errorf("result = %+v", got)
	}
	if !reflect.DeepEqual(res.Items, before) {
		t.Error("WithIssues changed its input")
	}
}
