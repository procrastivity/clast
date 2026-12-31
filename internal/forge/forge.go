// Package forge looks up what a forge ref names: the title, state and
// related issue of a GitLab merge request or issue, or of a GitHub pull
// request or issue. It is read-only and runs the forges' own CLIs
// (`glab api`, `gh api graphql`) with the logins they already hold
// (engineering/decisions/0019-retro-reads-forge-titles.md): clast stores
// and passes no forge credential.
//
// A lookup costs one CLI call per project (per maxPerCall numbers).
// Nothing here decides which host may be contacted except Hosts: a
// transcript can hold a link to any host, so Client.Lookup refuses every
// key whose host is not in the client's Hosts.
package forge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/procrastivity/clast/internal/journal"
)

// GitHubHost is the one host this package reads as GitHub; every other
// host is read as GitLab (internal/forgeref's rule).
const GitHubHost = "github.com"

const (
	// maxPerCall is how many numbers one CLI call asks for.
	maxPerCall = 50
	// maxParallel is how many CLI calls run at once.
	maxParallel = 4
)

// callBudget is one CLI call's limits. A page of 50 merge requests with
// long descriptions is well under 1 MiB.
var callBudget = budget{timeout: 15 * time.Second, maxBytes: 16 << 20}

// Key names one item. Ref is its short form: "!N" for a GitLab merge
// request, "#N" for an issue on either forge or a GitHub pull request
// (GitHub numbers both in one series).
type Key struct {
	Host string // lowercase, no port
	Path string // "owner/repo", "group/sub/project"
	Ref  string
}

// GitHub reports whether k is on github.com.
func (k Key) GitHub() bool { return k.Host == GitHubHost }

// Valid reports whether k can name an item: a host, a path of two or
// more segments (exactly two on GitHub), and "!N" (GitLab only) or "#N"
// with N a positive number of at most nine digits.
func (k Key) Valid() bool {
	segs := strings.Split(k.Path, "/")
	if k.Host == "" || len(segs) < 2 || (k.GitHub() && (len(segs) != 2 || strings.HasPrefix(k.Ref, "!"))) {
		return false
	}
	for _, s := range segs {
		if s == "" || s == "." || s == ".." {
			return false
		}
	}
	return k.number() > 0
}

// number returns N, or 0 when Ref is not "!N" or "#N".
func (k Key) number() int {
	if len(k.Ref) < 2 || len(k.Ref) > 10 || (k.Ref[0] != '!' && k.Ref[0] != '#') {
		return 0
	}
	n := 0
	for _, c := range k.Ref[1:] {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
	}
	return n
}

// ParseURL returns the key of a canonical forge link (journal.Ref.URL).
// ok is false for a URL that is no such link, or whose host has a port:
// a registered project's host never has one, so the host rule would
// refuse it.
func ParseURL(raw string) (Key, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Port() != "" {
		return Key{}, false
	}
	k := Key{Host: strings.ToLower(u.Hostname())}
	path := strings.Trim(u.Path, "/")
	var kind, num string
	if k.GitHub() {
		segs := strings.Split(path, "/")
		if len(segs) != 4 {
			return Key{}, false
		}
		k.Path, kind, num = segs[0]+"/"+segs[1], segs[2], segs[3]
	} else {
		project, rest, ok := strings.Cut(path, "/-/")
		if !ok {
			return Key{}, false
		}
		k.Path = project
		kind, num, _ = strings.Cut(rest, "/")
	}
	switch kind {
	case "merge_requests":
		k.Ref = "!" + num
	case "issues", "work_items", "pull":
		k.Ref = "#" + num
	default:
		return Key{}, false
	}
	return k, k.Valid()
}

// The states of an Item, the same words for both forges.
const (
	StateOpen   = "open"
	StateMerged = "merged"
	StateClosed = "closed"
)

// Item is what a forge says about one ref.
type Item struct {
	Kind  string `json:"kind"` // a journal.Ref kind: mr, pr or issue
	URL   string `json:"url"`
	Title string `json:"title"`
	State string `json:"state"`
	// Issue is the issue a merge or pull request works on (relatedIssue),
	// nil when it names none. It is a claim of the request's own text: a
	// lookup of the issue itself can still find nothing.
	Issue *Key `json:"issue,omitempty"`
}

// Ref returns the item as a journal.Ref, k's short form with the item's
// kind and link.
func (it Item) Ref(k Key) journal.Ref { return journal.Ref{Ref: k.Ref, Kind: it.Kind, URL: it.URL} }

// Result is a Lookup's answer. A key is in at most one of the two maps'
// roles: in Items when the forge has it, in Missing when the forge
// answered that it does not (or that the login cannot see it), and in
// neither when its call failed or its host is not allowed.
type Result struct {
	Items    map[Key]Item
	Missing  map[Key]bool
	Failures []Failure
}

// Failure is one failed project lookup.
type Failure struct {
	Host string
	Path string
	Err  error
}

func (f Failure) Error() string { return fmt.Sprintf("%s/%s: %v", f.Host, f.Path, f.Err) }

// Hosts is the set of hosts a lookup may contact.
type Hosts map[string]bool

// AllowedHosts is the host rule: github.com, and the host of each
// registered project's remote key ("<host>/<path>"; "" is skipped).
func AllowedHosts(remoteKeys []string) Hosts {
	h := Hosts{GitHubHost: true}
	for _, k := range remoteKeys {
		if host, path, ok := strings.Cut(k, "/"); ok && host != "" && path != "" {
			h[strings.ToLower(host)] = true
		}
	}
	return h
}

// Client looks up refs on the hosts it is allowed to contact.
type Client struct {
	hosts Hosts
	run   runFunc
}

// New returns a Client that runs the real glab and gh.
func New(hosts Hosts) *Client { return &Client{hosts: hosts, run: realRun} }

// project is one CLI call's subject.
type project struct {
	host, path string
	mr         bool // GitLab merge requests; else issues, or GitHub's shared series
}

// Lookup asks the forges about keys. Invalid keys, repeats and keys on a
// host outside the client's Hosts are skipped without a call. The error
// is only ever ctx's: a failed call is a Failure in the Result, one per
// project.
func (c *Client) Lookup(ctx context.Context, keys []Key) (Result, error) {
	res := Result{Items: map[Key]Item{}, Missing: map[Key]bool{}}
	byProject := map[project][]Key{}
	seen := map[Key]bool{}
	for _, k := range keys {
		if seen[k] || !k.Valid() || !c.hosts[k.Host] {
			continue
		}
		seen[k] = true
		p := project{host: k.Host, path: k.Path, mr: k.Ref[0] == '!'}
		byProject[p] = append(byProject[p], k)
	}

	type call struct {
		p    project
		keys []Key
	}
	var calls []call
	for p, ks := range byProject {
		sort.Slice(ks, func(i, j int) bool { return ks[i].number() < ks[j].number() })
		for len(ks) > 0 {
			n := min(len(ks), maxPerCall)
			calls = append(calls, call{p, ks[:n]})
			ks = ks[n:]
		}
	}

	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		sem  = make(chan struct{}, maxParallel)
		fail = map[project]error{}
	)
	for _, cl := range calls {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			ask := c.gitlab
			if cl.p.host == GitHubHost {
				ask = c.github
			}
			items, err := ask(ctx, cl.p, cl.keys)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				fail[cl.p] = err
				return
			}
			for _, k := range cl.keys {
				if it, ok := items[k.number()]; ok {
					res.Items[k] = it
				} else {
					res.Missing[k] = true
				}
			}
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	for p, err := range fail {
		res.Failures = append(res.Failures, Failure{Host: p.host, Path: p.path, Err: err})
	}
	sort.Slice(res.Failures, func(i, j int) bool { return res.Failures[i].Error() < res.Failures[j].Error() })
	return res, nil
}

// gitlab asks one GitLab project for the merge requests or issues in
// keys, through the REST list endpoint. A 404 (no such project, or one
// the login cannot see) means none exists.
func (c *Client) gitlab(ctx context.Context, p project, keys []Key) (map[int]Item, error) {
	list, kind := "issues", journal.RefIssue
	if p.mr {
		list, kind = "merge_requests", journal.RefMR
	}
	q := url.Values{"scope": {"all"}, "per_page": {strconv.Itoa(maxPerCall)}}
	for _, k := range keys {
		q.Add("iids[]", strconv.Itoa(k.number()))
	}
	endpoint := "projects/" + url.PathEscape(p.path) + "/" + list + "?" + q.Encode()
	out, err := c.cli(ctx, "glab", []string{"api", "--hostname", p.host, endpoint})
	if err != nil {
		var ce *cliError
		if errors.As(err, &ce) && ce.kind == errExit && strings.Contains(ce.detail, "HTTP 404") {
			return nil, nil
		}
		return nil, err
	}
	var rows []struct {
		IID         int    `json:"iid"`
		Title       string `json:"title"`
		State       string `json:"state"`
		Description string `json:"description"`
		WebURL      string `json:"web_url"`
	}
	// glab writes its deprecation warnings to stdout, before the answer.
	if i := bytes.Index(out, []byte("\n[")); i >= 0 && !bytes.HasPrefix(out, []byte("[")) {
		out = out[i+1:]
	}
	if err := json.Unmarshal(out, &rows); err != nil {
		return nil, fmt.Errorf("glab api: reading the answer: %w", err)
	}
	items := make(map[int]Item, len(rows))
	for _, r := range rows {
		it := Item{Kind: kind, URL: r.WebURL, Title: r.Title, State: gitlabState(r.State)}
		if !strings.HasPrefix(it.URL, "https://"+p.host+"/") {
			it.URL = fmt.Sprintf("https://%s/%s/-/%s/%d", p.host, p.path, list, r.IID)
		}
		if p.mr {
			it.Issue = relatedIssue(p.host, p.path, r.Title, nil, r.Description)
		}
		items[r.IID] = it
	}
	return items, nil
}

func gitlabState(s string) string {
	switch s {
	case "merged", "closed":
		return s
	}
	return StateOpen // opened, locked
}

// github asks one GitHub repository for the issues and pull requests in
// keys, in one GraphQL query. gh exits non-zero when any number does not
// exist, with the rest of the data on stdout, so the answer is read
// whatever the exit code.
func (c *Client) github(ctx context.Context, p project, keys []Key) (map[int]Item, error) {
	owner, name, _ := strings.Cut(p.path, "/")
	var q strings.Builder
	q.WriteString("query($owner:String!,$name:String!){repository(owner:$owner,name:$name){")
	for _, k := range keys {
		fmt.Fprintf(&q, "n%d:issueOrPullRequest(number:%d){...f}", k.number(), k.number())
	}
	q.WriteString("}}fragment f on IssueOrPullRequest{__typename " +
		"...on Issue{number title state url}" +
		"...on PullRequest{number title state url body closingIssuesReferences(first:1){nodes{url}}}}")

	out, err := c.cli(ctx, "gh", []string{
		"api", "graphql", "--hostname", GitHubHost,
		"-f", "owner=" + owner, "-f", "name=" + name, "-f", "query=" + q.String(),
	})
	var ce *cliError
	if err != nil && (!errors.As(err, &ce) || ce.kind != errExit) {
		return nil, err
	}
	var ans struct {
		Data struct {
			Repository map[string]*struct {
				Type    string `json:"__typename"`
				Number  int    `json:"number"`
				Title   string `json:"title"`
				State   string `json:"state"`
				URL     string `json:"url"`
				Body    string `json:"body"`
				Closing struct {
					Nodes []struct {
						URL string `json:"url"`
					} `json:"nodes"`
				} `json:"closingIssuesReferences"`
			} `json:"repository"`
		} `json:"data"`
		Errors []struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"errors"`
	}
	if jerr := json.Unmarshal(out, &ans); jerr != nil {
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("gh api: reading the answer: %w", jerr)
	}
	for _, e := range ans.Errors {
		if e.Type != "NOT_FOUND" {
			return nil, fmt.Errorf("gh api: %s", e.Message)
		}
	}
	if err != nil && len(ans.Errors) == 0 {
		return nil, err // a REST-style error body, such as a bad login
	}
	items := make(map[int]Item, len(ans.Data.Repository))
	for _, r := range ans.Data.Repository {
		if r == nil {
			continue
		}
		it := Item{Kind: journal.RefIssue, URL: r.URL, Title: r.Title, State: githubState(r.State)}
		if r.Type == "PullRequest" {
			it.Kind = journal.RefPR
			var closing []string
			for _, n := range r.Closing.Nodes {
				closing = append(closing, n.URL)
			}
			it.Issue = relatedIssue(p.host, p.path, r.Title, closing, r.Body)
		}
		items[r.Number] = it
	}
	return items, nil
}

func githubState(s string) string {
	switch s {
	case "MERGED":
		return StateMerged
	case "CLOSED":
		return StateClosed
	}
	return StateOpen
}
