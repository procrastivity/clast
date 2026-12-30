package retroverb

import (
	"context"
	"fmt"
	"os"
	"path"
	"strings"

	"github.com/procrastivity/remotekey"

	"github.com/procrastivity/clast/internal/forge"
	"github.com/procrastivity/clast/internal/journal"
	"github.com/procrastivity/clast/internal/registry"
	"github.com/procrastivity/clast/internal/retrocache"
	retroplumbing "github.com/procrastivity/clast/internal/verbs/retro"
)

// A summary can name a ref its session's transcript never linked ("issue
// #1749", typed or read from a CLI's output). Confirming it takes two
// facts: the group's own project, from its remote, and the forge's word
// that the project has such an item.

// ForgeLookup answers keys (forge.Client.Facts with its cache bound).
type ForgeLookup func(ctx context.Context, keys []forge.Key) (forge.Result, forge.FactStats, error)

// Remotes names each group's project on its forge.
type Remotes struct {
	bySlug map[string]string // registered slug -> remote key
	origin func(ctx context.Context, dir string) string
}

// LoadRemotes reads the registered projects' remote keys from the
// journal at root.
func LoadRemotes(root string) (Remotes, error) {
	view, _, err := registry.Load(root)
	if err != nil {
		return Remotes{}, err
	}
	r := Remotes{bySlug: map[string]string{}, origin: originKey}
	for _, p := range view.Projects {
		if key := registry.CurrentKey(p.Project.Remote); key != "" {
			r.bySlug[p.Project.Slug] = key
		}
	}
	return r, nil
}

// Hosts is the host rule for these projects (forge.AllowedHosts).
func (r Remotes) Hosts() forge.Hosts {
	keys := make([]string, 0, len(r.bySlug))
	for _, k := range r.bySlug {
		keys = append(keys, k)
	}
	return forge.AllowedHosts(keys)
}

// keyFor returns the remote key of a session's project: its group's
// registered remote, else the origin of the session's working directory
// when that still exists, else "".
func (r Remotes) keyFor(ctx context.Context, slug string, s journal.Session) string {
	if key := r.bySlug[slug]; key != "" {
		return key
	}
	if s.Cwd == "" || r.origin == nil {
		return ""
	}
	return r.origin(ctx, s.Cwd)
}

// originKey is the remote key of dir's origin, "" when it has none.
func originKey(ctx context.Context, dir string) string {
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return ""
	}
	remotes, err := registry.Remotes(ctx, dir)
	if err != nil {
		return ""
	}
	key, err := remotekey.Normalize(remotes["origin"])
	if err != nil {
		return ""
	}
	return key
}

// Facts returns what is known offline about doc's refs: the home project
// of each session whose card or text names a ref, and the registered
// projects by name.
func (r Remotes) Facts(ctx context.Context, doc Document) Facts {
	f := Facts{Homes: map[string]string{}, Repos: map[string]string{}}
	several := map[string]bool{}
	for _, key := range r.bySlug {
		name := strings.ToLower(path.Base(key))
		if have := f.Repos[name]; have != "" && have != key {
			several[name] = true
		}
		f.Repos[name] = key
	}
	for name := range several {
		delete(f.Repos, name) // two projects share the name: it says nothing
	}
	for slug, key := range r.bySlug {
		f.Repos[strings.ToLower(slug)] = key
	}

	byCwd := map[string]string{} // unregistered: one git call per folder
	for _, g := range doc.Groups {
		texts := g.shownTexts()
		for _, row := range g.Sessions {
			id := row.Item.Key.DirName()
			t, ok := texts[id]
			if !ok || (len(t.refs) == 0 && !textID.MatchString(t.text)) {
				continue
			}
			cwd := row.Item.Session.Cwd
			if r.bySlug[g.Slug] != "" {
				f.Homes[id] = r.bySlug[g.Slug]
				continue
			}
			if _, ok := byCwd[cwd]; !ok {
				byCwd[cwd] = r.keyFor(ctx, g.Slug, row.Item.Session)
			}
			f.Homes[id] = byCwd[cwd]
		}
	}
	return f
}

// shownText is what the page shows of one session: its summary (or its
// title), and its card's refs and Open lines.
type shownText struct {
	text string
	refs []CardRef
	open []string
}

// shownTexts returns g's listed sessions' texts by SessionKey.DirName.
func (g FoldedGroup) shownTexts() map[string]shownText {
	out := make(map[string]shownText, len(g.Sessions))
	for _, row := range g.sessions() {
		if !row.Noise() {
			out[row.Item.Key.DirName()] = shownText{text: row.Title}
		}
	}
	for _, e := range g.Entries {
		id := e.Item.Key.DirName()
		if t, ok := out[id]; ok && e.Summary != "" {
			t.text, t.refs, t.open = e.Summary, e.Card.Refs, e.Card.Open
			out[id] = t
		}
	}
	return out
}

// ConfirmRefs asks lookup about doc's refs, and returns what the forge
// said two ways:
//
//   - doc, with each session's refs extended by the ones its shown text
//     names, its transcript does not prove, and the forge confirms in the
//     session's own project. RefLinker then links them like any proven
//     ref. The doc passed in is not changed: --json keeps the captured
//     refs.
//   - f, with the items its cards' refs name and their issues, for
//     BuildWork and BuildLabels. With open, the items their Open lines
//     name too, for BuildCarryOver.
//
// An unconfirmed ref, and every ref of a failed lookup, stays as it was.
// The error is only ever ctx's.
func ConfirmRefs(ctx context.Context, doc Document, f Facts, open bool, lookup ForgeLookup) (Document, Facts, forge.FactStats, []forge.Failure, error) {
	wanted := map[string][]forge.Key{} // by session
	seen := map[forge.Key]bool{}
	var all []forge.Key
	ask := func(k forge.Key) {
		if !seen[k] {
			seen[k] = true
			all = append(all, k)
		}
	}
	for _, g := range doc.Groups {
		texts := g.shownTexts()
		for _, row := range g.Sessions {
			id := row.Item.Key.DirName()
			t, ok := texts[id]
			if !ok {
				continue
			}
			for _, r := range f.resolve(row, t.refs) {
				if r.Key != (forge.Key{}) {
					ask(r.Key)
				}
			}
			if open {
				for _, m := range textID.FindAllStringSubmatch(strings.Join(t.open, "\n"), -1) {
					if r, ok := f.ref(row.Item.Session.Refs, f.Homes[id], m[1]); ok && r.Key != (forge.Key{}) {
						ask(r.Key)
					}
				}
			}
			host, project, ok := strings.Cut(f.Homes[id], "/")
			if !ok {
				continue
			}
			for _, short := range retroplumbing.UnprovenRefs(t.text, row.Item.Session.Refs) {
				k := forge.Key{Host: host, Path: project, Ref: short}
				wanted[id] = append(wanted[id], k)
				ask(k)
			}
		}
	}
	if len(all) == 0 {
		return doc, f, forge.FactStats{}, nil, nil
	}
	res, stats, err := lookup(ctx, all)
	if err != nil {
		return doc, f, stats, nil, err
	}
	res, more, err := WithIssues(ctx, res, lookup)
	stats.Hits += more.Hits
	stats.Lookups += more.Lookups
	if err != nil {
		return doc, f, stats, nil, err
	}
	f.Items, f.Missing = res.Items, res.Missing

	out := doc
	out.Groups = make([]FoldedGroup, len(doc.Groups))
	for i, g := range doc.Groups {
		g.Sessions = append([]retroplumbing.SessionRow(nil), g.Sessions...)
		for j := range g.Sessions {
			s := &g.Sessions[j].Item
			var confirmed []journal.Ref
			for _, k := range wanted[s.Key.DirName()] {
				if it, ok := res.Items[k]; ok {
					confirmed = append(confirmed, it.Ref(k))
				}
			}
			if len(confirmed) > 0 {
				refs := append([]journal.Ref(nil), s.Session.Refs...)
				s.Session.Refs = append(refs, confirmed...)
			}
		}
		out.Groups[i] = g
	}
	return out, f, stats, res.Failures, nil
}

// confirmRefs is ConfirmRefs against the real CLIs and cache. note is
// what to say on stderr: failed lookups, and with verbose where the
// answers came from; "" for nothing.
func confirmRefs(ctx context.Context, doc Document, remotes Remotes, facts Facts, open, refresh, verbose bool) (page Document, known Facts, note string, err error) {
	dir, err := retrocache.ForgeDir()
	if err != nil {
		return doc, facts, "", err
	}
	client := forge.New(remotes.Hosts())
	cache := forge.Cache{Dir: dir, Refresh: refresh}
	page, known, stats, failures, err := ConfirmRefs(ctx, doc, facts, open, func(ctx context.Context, keys []forge.Key) (forge.Result, forge.FactStats, error) {
		return client.Facts(ctx, cache, keys)
	})
	if err != nil {
		return doc, facts, "", err
	}
	var lines []string
	if verbose {
		lines = append(lines, fmt.Sprintf("retro: forge refs: %d found (%d cache hit(s), %d looked up)", len(known.Items), stats.Hits, stats.Lookups))
	}
	if l := forgeFailureLine(failures); l != "" {
		lines = append(lines, l)
	}
	return page, known, strings.Join(lines, "\n"), nil
}

// forgeFailureLine is the one stderr line for a run's failed lookups,
// "" when there were none.
func forgeFailureLine(failures []forge.Failure) string {
	if len(failures) == 0 {
		return ""
	}
	more := ""
	if n := len(failures) - 1; n > 0 {
		more = fmt.Sprintf(" (and %d more)", n)
	}
	return fmt.Sprintf("retro: forge lookup failed, some refs have no title or link: %s%s", failures[0].Error(), more)
}
