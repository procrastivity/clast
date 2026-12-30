package retroverb

import (
	"context"
	"fmt"
	"os"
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

// ConfirmRefs returns doc with each session's refs extended by the ones
// its shown text names, its transcript does not prove, and the forge
// confirms in the session's own project. RefLinker then links them like
// any proven ref. doc itself is not changed: --json keeps the captured
// refs. An unconfirmed ref, and every ref of a failed lookup, stays as
// it was. The error is only ever ctx's.
func ConfirmRefs(ctx context.Context, doc Document, remotes Remotes, lookup ForgeLookup) (Document, forge.Result, forge.FactStats, error) {
	wanted := map[string][]forge.Key{} // by session
	var all []forge.Key
	for _, g := range doc.Groups {
		texts := make(map[string]string, len(g.Entries))
		for _, e := range g.Entries {
			texts[e.Item.Key.DirName()] = e.Summary
		}
		for _, row := range g.Sessions {
			if row.Noise() {
				continue
			}
			id := row.Item.Key.DirName()
			text := texts[id]
			if text == "" {
				text = row.Title
			}
			unproven := retroplumbing.UnprovenRefs(text, row.Item.Session.Refs)
			if len(unproven) == 0 {
				continue
			}
			host, path, ok := strings.Cut(remotes.keyFor(ctx, g.Slug, row.Item.Session), "/")
			if !ok {
				continue
			}
			for _, short := range unproven {
				k := forge.Key{Host: host, Path: path, Ref: short}
				wanted[id] = append(wanted[id], k)
				all = append(all, k)
			}
		}
	}
	if len(all) == 0 {
		return doc, forge.Result{}, forge.FactStats{}, nil
	}
	res, stats, err := lookup(ctx, all)
	if err != nil {
		return doc, res, stats, err
	}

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
	return out, res, stats, nil
}

// confirmRefs is ConfirmRefs against the real registry, CLIs and cache.
// note is what to say on stderr: failed lookups, and with verbose where
// the answers came from; "" for nothing.
func confirmRefs(ctx context.Context, root string, doc Document, refresh, verbose bool) (page Document, note string, err error) {
	remotes, err := LoadRemotes(root)
	if err != nil {
		return doc, "", err
	}
	dir, err := retrocache.ForgeDir()
	if err != nil {
		return doc, "", err
	}
	client := forge.New(remotes.Hosts())
	cache := forge.Cache{Dir: dir, Refresh: refresh}
	page, res, stats, err := ConfirmRefs(ctx, doc, remotes, func(ctx context.Context, keys []forge.Key) (forge.Result, forge.FactStats, error) {
		return client.Facts(ctx, cache, keys)
	})
	if err != nil {
		return doc, "", err
	}
	var lines []string
	if verbose {
		lines = append(lines, fmt.Sprintf("retro: forge refs: %d confirmed (%d cache hit(s), %d looked up)", len(res.Items), stats.Hits, stats.Lookups))
	}
	if l := forgeFailureLine(res.Failures); l != "" {
		lines = append(lines, l)
	}
	return page, strings.Join(lines, "\n"), nil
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
	return fmt.Sprintf("retro: forge lookup failed, some refs stay unlinked: %s%s", failures[0].Error(), more)
}
