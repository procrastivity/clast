package forge

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// cacheTTL is how long an open item and a not-found answer stay fresh.
// A merged or closed item does not expire: its title and issue are
// settled, and a rare reopening costs only a stale label until --refresh.
const cacheTTL = 24 * time.Hour

// Cache keeps lookup answers on disk, one JSON file per key, so an
// unchanged item is asked for once. It is disposable: an unreadable file
// is a miss, and a failed write is ignored.
type Cache struct {
	// Dir is the cache's own directory; Facts creates it on first write.
	Dir string
	// Refresh asks the forge for every key and rewrites its file. A stale
	// copy is still served when that lookup fails.
	Refresh bool

	now func() time.Time // time.Now when nil
}

// FactStats counts where Facts' answers came from.
type FactStats struct {
	Hits    int // fresh cache files
	Lookups int // keys asked for
	Stale   int // expired copies served because their lookup failed
}

// record is one cache file. Item is nil for a not-found answer.
type record struct {
	FetchedAt time.Time `json:"fetched_at"`
	Item      *Item     `json:"item"`
}

func (r record) fresh(now time.Time) bool {
	if r.Item != nil && (r.Item.State == StateMerged || r.Item.State == StateClosed) {
		return true
	}
	age := now.Sub(r.FetchedAt)
	return age >= 0 && age < cacheTTL
}

// Facts answers keys from cache, and looks up the ones it does not hold
// fresh. A key on a host outside the client's Hosts is skipped, cached
// or not. The error is only ever ctx's.
func (c *Client) Facts(ctx context.Context, cache Cache, keys []Key) (Result, FactStats, error) {
	now := time.Now
	if cache.now != nil {
		now = cache.now
	}
	var stats FactStats
	res := Result{Items: map[Key]Item{}, Missing: map[Key]bool{}}
	use := func(k Key, r record) {
		if r.Item != nil {
			res.Items[k] = *r.Item
		} else {
			res.Missing[k] = true
		}
	}

	stale := map[Key]record{}
	seen := map[Key]bool{}
	var ask []Key
	for _, k := range keys {
		if seen[k] || !k.Valid() || !c.hosts[k.Host] {
			continue
		}
		seen[k] = true
		if r, ok := cache.get(k); ok {
			if !cache.Refresh && r.fresh(now()) {
				stats.Hits++
				use(k, r)
				continue
			}
			stale[k] = r
		}
		ask = append(ask, k)
	}
	if len(ask) == 0 {
		return res, stats, nil
	}

	got, err := c.Lookup(ctx, ask)
	if err != nil {
		return Result{}, stats, err
	}
	stats.Lookups = len(ask)
	res.Failures = got.Failures
	for _, k := range ask {
		r := record{FetchedAt: now().UTC()}
		if it, ok := got.Items[k]; ok {
			r.Item = &it
		} else if !got.Missing[k] {
			if old, ok := stale[k]; ok {
				stats.Stale++
				use(k, old)
			}
			continue
		}
		use(k, r)
		cache.put(k, r)
	}
	return res, stats, nil
}

// path returns k's file: <dir>/<host>/<escaped path>/<mr|n>-<N>.json.
// k is Valid, so no segment can climb out of dir.
func (c Cache) path(k Key) string {
	series := "n-"
	if strings.HasPrefix(k.Ref, "!") {
		series = "mr-"
	}
	return filepath.Join(c.Dir, url.PathEscape(k.Host), url.PathEscape(k.Path), series+k.Ref[1:]+".json")
}

func (c Cache) get(k Key) (record, bool) {
	data, err := os.ReadFile(c.path(k))
	if err != nil {
		return record{}, false
	}
	var r record
	if json.Unmarshal(data, &r) != nil || r.FetchedAt.IsZero() || (r.Item != nil && (r.Item.Title == "" || r.Item.URL == "")) {
		return record{}, false
	}
	return r, true
}

// put writes r through a temporary file, so a reader never sees half of
// it. Losing a write costs one repeat lookup.
func (c Cache) put(k Key, r record) {
	path := c.path(k)
	data, err := json.Marshal(r)
	if err != nil || os.MkdirAll(filepath.Dir(path), 0o755) != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil || os.Rename(tmp.Name(), path) != nil {
		_ = os.Remove(tmp.Name())
	}
}
