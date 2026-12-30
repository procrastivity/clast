package forge

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/procrastivity/clast/internal/journal"
)

const (
	glHost = "gitlab.corp.test"
	glPath = "group/sub/widget"
)

func gl(ref string) Key { return Key{Host: glHost, Path: glPath, Ref: ref} }
func gh(ref string) Key { return Key{Host: GitHubHost, Path: "acme/gadget", Ref: ref} }

// fake is a runner that records each call and answers through reply.
type fake struct {
	mu    sync.Mutex
	calls []string
	reply func(call string) (cliResult, error)
}

func (f *fake) run(_ context.Context, bin string, args []string, _ budget) (cliResult, error) {
	call := bin + " " + strings.Join(args, " ")
	f.mu.Lock()
	f.calls = append(f.calls, call)
	f.mu.Unlock()
	return f.reply(call)
}

func newFake(reply func(call string) (cliResult, error)) (*Client, *fake) {
	f := &fake{reply: reply}
	return &Client{hosts: AllowedHosts([]string{glHost + "/" + glPath}), run: f.run}, f
}

func ok(s string) (cliResult, error) { return cliResult{stdout: []byte(s)}, nil }

const mrJSON = `[{"iid":7,"title":"#3 - Add the sweep","state":"merged","description":"","web_url":"https://gitlab.corp.test/group/sub/widget/-/merge_requests/7"}]`

func TestLookup_GitLab(t *testing.T) {
	c, f := newFake(func(call string) (cliResult, error) {
		if strings.Contains(call, "/merge_requests?") {
			return ok("DEPRECATION WARNING: X is deprecated.\n" + mrJSON)
		}
		return ok(`[{"iid":3,"title":"Stale rows","state":"opened","web_url":"https://evil.test/x"}]`)
	})
	res, err := c.Lookup(context.Background(), []Key{gl("!7"), gl("!7"), gl("!8"), gl("#3")})
	if err != nil {
		t.Fatal(err)
	}
	issue := gl("#3")
	want := map[Key]Item{
		gl("!7"): {Kind: journal.RefMR, URL: "https://gitlab.corp.test/group/sub/widget/-/merge_requests/7", Title: "#3 - Add the sweep", State: StateMerged, Issue: &issue},
		// A link to another host is replaced by the built one.
		gl("#3"): {Kind: journal.RefIssue, URL: "https://gitlab.corp.test/group/sub/widget/-/issues/3", Title: "Stale rows", State: StateOpen},
	}
	if !reflect.DeepEqual(res.Items, want) {
		t.Errorf("items = %+v\nwant %+v", res.Items, want)
	}
	if !res.Missing[gl("!8")] || len(res.Missing) != 1 || len(res.Failures) != 0 {
		t.Errorf("missing = %v, failures = %v", res.Missing, res.Failures)
	}
	if len(f.calls) != 2 {
		t.Fatalf("calls = %q, want one per project and kind", f.calls)
	}
	for _, call := range f.calls {
		if !strings.HasPrefix(call, "glab api --hostname gitlab.corp.test projects/group%2Fsub%2Fwidget/") {
			t.Errorf("call = %q", call)
		}
	}
}

func TestLookup_GitHubPartialAnswer(t *testing.T) {
	c, f := newFake(func(string) (cliResult, error) {
		return cliResult{code: 1, stderr: []byte("gh: Could not resolve"), stdout: []byte(`{"data":{"repository":{
			"n4":{"__typename":"PullRequest","number":4,"title":"fix: x","state":"MERGED","url":"https://github.com/acme/gadget/pull/4","body":"","closingIssuesReferences":{"nodes":[{"url":"https://github.com/acme/gadget/issues/2"}]}},
			"n2":{"__typename":"Issue","number":2,"title":"x breaks","state":"CLOSED","url":"https://github.com/acme/gadget/issues/2"},
			"n9":null}},"errors":[{"type":"NOT_FOUND","message":"Could not resolve"}]}`)}, nil
	})
	res, err := c.Lookup(context.Background(), []Key{gh("#4"), gh("#2"), gh("#9"), gh("!4")})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Failures) != 0 || !res.Missing[gh("#9")] || len(res.Items) != 2 {
		t.Fatalf("result = %+v", res)
	}
	pr := res.Items[gh("#4")]
	if pr.Kind != journal.RefPR || pr.State != StateMerged || pr.Issue == nil || *pr.Issue != gh("#2") {
		t.Errorf("pr = %+v", pr)
	}
	if it := res.Items[gh("#2")]; it.Kind != journal.RefIssue || it.State != StateClosed {
		t.Errorf("issue = %+v", it)
	}
	if len(f.calls) != 1 {
		t.Errorf("calls = %q, want one", f.calls)
	}
}

// TestLookup_HostRule pins that no call reaches a host that is neither
// github.com nor a registered project's.
func TestLookup_HostRule(t *testing.T) {
	c, f := newFake(func(string) (cliResult, error) { return ok("[]") })
	other := Key{Host: "gitlab.other.test", Path: "g/p", Ref: "!1"}
	res, err := c.Lookup(context.Background(), []Key{other})
	if err != nil || len(f.calls) != 0 || len(res.Items)+len(res.Missing)+len(res.Failures) != 0 {
		t.Errorf("calls = %q, result = %+v, err = %v", f.calls, res, err)
	}
	if _, stats, _ := c.Facts(context.Background(), Cache{Dir: t.TempDir()}, []Key{other}); stats.Lookups != 0 || len(f.calls) != 0 {
		t.Errorf("Facts asked: %+v %q", stats, f.calls)
	}
}

func TestLookup_Failures(t *testing.T) {
	for name, tc := range map[string]struct {
		reply   func(string) (cliResult, error)
		missing bool
		want    string
	}{
		"no CLI": {func(string) (cliResult, error) {
			return cliResult{}, &cliError{errMissing, "glab", "not found on PATH"}
		}, false, "glab: not found on PATH"},
		"no login": {func(string) (cliResult, error) {
			return cliResult{code: 1, stderr: []byte("\n401 Unauthorized\nmore")}, nil
		}, false, "glab: 401 Unauthorized"},
		"no project": {func(string) (cliResult, error) {
			return cliResult{code: 1, stderr: []byte("glab: 404 Project Not Found (HTTP 404)")}, nil
		}, true, ""},
		"not JSON": {func(string) (cliResult, error) { return ok("<html>") }, false, "reading the answer"},
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := newFake(tc.reply)
			res, err := c.Lookup(context.Background(), []Key{gl("!1")})
			if err != nil {
				t.Fatal(err)
			}
			if res.Missing[gl("!1")] != tc.missing {
				t.Errorf("missing = %v, want %v", res.Missing, tc.missing)
			}
			if tc.want == "" {
				if len(res.Failures) != 0 {
					t.Errorf("failures = %v", res.Failures)
				}
				return
			}
			if len(res.Failures) != 1 || !strings.Contains(res.Failures[0].Error(), tc.want) {
				t.Errorf("failures = %v, want %q", res.Failures, tc.want)
			}
		})
	}
}

func TestLookup_GitHubBadLogin(t *testing.T) {
	c, _ := newFake(func(string) (cliResult, error) {
		return cliResult{code: 1, stdout: []byte(`{"message":"Bad credentials"}`), stderr: []byte("gh: Bad credentials (HTTP 401)")}, nil
	})
	res, err := c.Lookup(context.Background(), []Key{gh("#1")})
	if err != nil || len(res.Failures) != 1 || res.Missing[gh("#1")] {
		t.Errorf("result = %+v, err = %v; want one failure", res, err)
	}
}

func TestLookup_Canceled(t *testing.T) {
	c, _ := newFake(func(string) (cliResult, error) { return ok("[]") })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Lookup(ctx, []Key{gl("!1")}); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want canceled", err)
	}
}

func TestRelatedIssue(t *testing.T) {
	const h, p = glHost, glPath
	for name, tc := range map[string]struct {
		title, body string
		closing     []string
		want        string // "<path><ref>"
	}{
		"title":             {title: "#12 - Fix it", body: "Closes #13", want: p + "#12"},
		"draft title":       {title: "Draft: #12 Fix it", want: p + "#12"},
		"number inside":     {title: "Fix the #12 case", want: ""},
		"forge reference":   {title: "Fix", closing: []string{"https://gitlab.corp.test/a/b/-/issues/4"}, body: "Closes #5", want: "a/b#4"},
		"keyword":           {title: "&9 - Both parts", body: "Intro\n\nCloses #107.", want: p + "#107"},
		"keyword and path":  {title: "Fix", body: "fixes: group/other#6", want: "group/other#6"},
		"keyword and link":  {title: "Fix", body: "Resolves https://gitlab.corp.test/a/b/-/work_items/8", want: "a/b#8"},
		"related is no":     {title: "Fix", body: "Related to #9", want: ""},
		"code span":         {title: "Fix", body: "Writes `Closes #1` in the text", want: ""},
		"fenced":            {title: "Fix", body: "```\nCloses #1\n```\nCloses #2", want: p + "#2"},
		"template comment":  {title: "Fix", body: "<!-- Closes #1 -->\r\n", want: ""},
		"keyword then text": {title: "Fix", body: "This fixes the bug from #3", want: ""},
	} {
		t.Run(name, func(t *testing.T) {
			got := ""
			if k := relatedIssue(h, p, tc.title, tc.closing, tc.body); k != nil {
				got = k.Path + k.Ref
			}
			if got != tc.want {
				t.Errorf("relatedIssue = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseURL(t *testing.T) {
	for raw, want := range map[string]Key{
		"https://gitlab.corp.test/group/sub/widget/-/merge_requests/7": gl("!7"),
		"https://gitlab.corp.test/group/sub/widget/-/work_items/3":     gl("#3"),
		"https://github.com/acme/gadget/pull/4":                        gh("#4"),
		"https://github.com/acme/gadget/issues/2":                      gh("#2"),
		"https://gitlab.corp.test:8443/a/b/-/issues/1":                 {},
		"https://gitlab.corp.test/a/../-/issues/1":                     {},
		"https://github.com/acme/gadget":                               {},
		"http://gitlab.corp.test/a/b/-/issues/1":                       {},
	} {
		got, ok := ParseURL(raw)
		if ok != (want != Key{}) || (ok && got != want) {
			t.Errorf("ParseURL(%s) = %+v, %v; want %+v", raw, got, ok, want)
		}
	}
}

func TestFacts_Cache(t *testing.T) {
	now := time.Date(2026, 9, 11, 12, 0, 0, 0, time.UTC)
	down := false
	c, f := newFake(func(call string) (cliResult, error) {
		if down {
			return cliResult{}, &cliError{errMissing, "glab", "not found on PATH"}
		}
		if strings.Contains(call, "/merge_requests?") {
			return ok(mrJSON)
		}
		return ok(`[{"iid":3,"title":"Stale rows","state":"opened"}]`)
	})
	cache := Cache{Dir: filepath.Join(t.TempDir(), "forge"), now: func() time.Time { return now }}
	keys := []Key{gl("!7"), gl("#3"), gl("#99")} // merged, open, missing
	facts := func() (Result, FactStats) {
		t.Helper()
		f.calls = nil
		res, stats, err := c.Facts(context.Background(), cache, keys)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Items) != 2 || !res.Missing[gl("#99")] {
			t.Errorf("result = %+v, want two items and one missing", res)
		}
		return res, stats
	}

	if _, s := facts(); s != (FactStats{Lookups: 3}) {
		t.Errorf("cold: %+v", s)
	}
	if _, s := facts(); s != (FactStats{Hits: 3}) || len(f.calls) != 0 {
		t.Errorf("warm: %+v, calls %q", s, f.calls)
	}
	now = now.Add(25 * time.Hour)
	if _, s := facts(); s != (FactStats{Hits: 1, Lookups: 2}) {
		t.Errorf("a day later: %+v, want only the merged item cached", s)
	}
	cache.Refresh = true
	if _, s := facts(); s != (FactStats{Lookups: 3}) {
		t.Errorf("refresh: %+v", s)
	}
	cache.Refresh = false
	now = now.Add(25 * time.Hour)
	down = true
	if res, s := facts(); s != (FactStats{Hits: 1, Lookups: 2, Stale: 2}) || len(res.Failures) != 1 {
		t.Errorf("forge down: %+v, failures %v; want the stale copies", s, res.Failures)
	}

	// A torn file is a miss, not an error.
	down = false
	if err := os.WriteFile(cache.path(gl("!7")), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, s := facts(); s.Hits != 0 {
		t.Errorf("torn file: %+v", s)
	}
}

// TestRealRun covers the production runner with scripts for binaries.
func TestRealRun(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("okcli", `echo "$1"`)
	write("failcli", "echo partial; echo broken >&2; exit 3")
	write("bigcli", "printf 0123456789")
	write("slowcli", "exec sleep 30")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	b := budget{timeout: time.Minute, maxBytes: 9}

	if res, err := realRun(context.Background(), "okcli", []string{"hi"}, b); err != nil || string(res.stdout) != "hi\n" {
		t.Errorf("okcli = %q, %v", res.stdout, err)
	}
	if res, err := realRun(context.Background(), "failcli", nil, b); err != nil || res.code != 3 || string(res.stdout) != "partial\n" {
		t.Errorf("failcli = %+v, %v", res, err)
	}
	for bin, kind := range map[string]errKind{"nosuchcli": errMissing, "bigcli": errCap} {
		var ce *cliError
		if _, err := realRun(context.Background(), bin, nil, b); !errors.As(err, &ce) || ce.kind != kind {
			t.Errorf("%s: err = %v, want kind %d", bin, err, kind)
		}
	}

	old := callBudget
	callBudget.timeout = 50 * time.Millisecond
	defer func() { callBudget = old }()
	var ce *cliError
	if _, err := (&Client{run: realRun}).cli(context.Background(), "slowcli", nil); !errors.As(err, &ce) || ce.kind != errTimeout {
		t.Errorf("slowcli: err = %v, want a timeout", err)
	}
}
