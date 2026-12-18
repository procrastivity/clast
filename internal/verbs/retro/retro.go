// Package retro implements `clast plumbing retro [<day>]` (SURFACE
// V8/V20): the retro shape's project→day document. It is a pure query —
// one journal.Walk plus one journal.ReadBreadcrumbsForDay per day in the
// window, no writes, no LLM calls (V7/V11: the fingerprinted summary
// cache is llm-verbs' own private state, never this verb's) — composing
// over internal/query the same way every other query verb does (M4: no
// side index).
package retro

import (
	"path/filepath"
	"sort"
	"time"

	"github.com/procrastivity/clast/internal/entry"
	"github.com/procrastivity/clast/internal/journal"
	"github.com/procrastivity/clast/internal/query"
)

// unprojectedKey groups every session with no frozen project (engineering/specs/capture.md: a
// captured session need not belong to one) into one bucket, keyed
// distinctly from any real slug — wake's own convention (V8/V20),
// reused here rather than invented afresh.
const unprojectedKey = "-"

// unregisteredSuffix marks a group of project-less sessions that share a
// working directory (journal.Session.Cwd): a clone this machine never
// registered. The group's Slug reads "<basename of cwd> (unregistered)"
// — never a valid registry slug, so it cannot collide with one.
const unregisteredSuffix = " (unregistered)"

// SessionRow is one of the window's sessions: state and, when curated,
// its entry's title (v8: "the day's sessions with state and titles"). A
// curated session whose entry.md fails to parse still lists, just
// without a title — the same tolerant posture wake/sessions already take
// (engineering/architecture/sources.md), not brief's own drop-the-row posture for gathered content.
type SessionRow struct {
	Item  journal.WalkItem
	Day   journal.Day
	Title string
	SessionFacts
}

// SessionFacts are the per-session facts retro derives from the journal
// rather than reading verbatim off session.json: how long the session
// ran, how many subagent transcripts capture kept beside it, and whether
// it is noise (no real work — see NoiseReason). Both SessionRow and
// EntryRow carry them, so retroverb can skip a noise entry without a
// second lookup.
type SessionFacts struct {
	// Duration is last_active_at - started_at (SessionDuration).
	Duration time.Duration
	// Subagents is the number of subagents/*.meta.json files in the
	// session's journal directory (journal.CountSubagents).
	Subagents int
	// NoiseReason is "" for a session with real work, else one of the
	// Noise* reason constants (NoiseReason's precedence).
	NoiseReason string
}

// Noise reports whether the session is noise: no real work, so a
// presentable retro lists it only as a count (NoiseTally).
func (f SessionFacts) Noise() bool { return f.NoiseReason != "" }

// The noise reasons, in NoiseReason's precedence order. They are stable
// strings: the --json payload carries them as noise_reason and a
// renderer shows them as counts by reason.
const (
	// NoiseDismissed: the session's curation state is dismissed.
	NoiseDismissed = "dismissed"
	// NoiseNotSubstantive: capture recorded substantive=false (for
	// claude, no assistant reply in the main transcript).
	NoiseNotSubstantive = "not substantive"
	// NoiseInterrupted: at most one user message, and either an
	// interrupt marker or under noiseMinDuration of activity — a start
	// that was abandoned.
	NoiseInterrupted = "interrupted"
	// NoiseJudged: the session's summary card says Kind noise — the
	// summary model judged it no real work. NoiseReason never returns it
	// (plumbing retro has no summaries); retroverb sets it on the rows it
	// renders, so the footer counts those sessions last.
	NoiseJudged = "judged noise"
)

// noiseReasons is every noise reason in precedence order — NoiseTally's
// output order, with NoiseJudged after the deterministic reasons.
var noiseReasons = []string{NoiseDismissed, NoiseNotSubstantive, NoiseInterrupted, NoiseJudged}

// noiseMinDuration is the activity span below which a session with a
// single user message is noise even without an interrupt marker (a
// stray keystroke, a "hello").
const noiseMinDuration = 15 * time.Second

// SessionDuration is s.LastActiveAt - s.StartedAt, or 0 when either
// timestamp is unset or the difference is negative (a clock or capture
// oddity is "unknown", never a negative span).
func SessionDuration(s journal.Session) time.Duration {
	if s.StartedAt.IsZero() || s.LastActiveAt.IsZero() {
		return 0
	}
	d := s.LastActiveAt.Sub(s.StartedAt)
	if d < 0 {
		return 0
	}
	return d
}

// NoiseReason classifies one session as noise or not, from facts the
// journal already records — no transcript or entry text is read. The
// first rule that matches names the reason:
//
//  1. state dismissed → NoiseDismissed
//  2. substantive false → NoiseNotSubstantive
//  3. counts.user <= 1, and either the user interrupted the session
//     (session.interrupted, a capture fact) or SessionDuration < 15s
//     → NoiseInterrupted
//
// Duration alone is a weak signal: a one-prompt session can do real
// work in 20-50 seconds, so the long threshold hid real sessions on real
// data. The interrupt marker is what separates a kickoff the user
// stopped from a short answered question (wip finding, 2026-12-03).
//
// It returns "" for a session with real work.
func NoiseReason(state journal.CurationState, s journal.Session) string {
	switch {
	case state == journal.StateDismissed:
		return NoiseDismissed
	case !s.Substantive:
		return NoiseNotSubstantive
	case s.Counts.User <= 1 && (s.EndedInterrupted || SessionDuration(s) < noiseMinDuration):
		return NoiseInterrupted
	default:
		return ""
	}
}

// sessionFacts derives one walked session's SessionFacts. An unreadable
// subagents directory counts as zero — the same tolerant posture an
// unparseable entry.md already gets in buildGroups.
func sessionFacts(root string, it journal.WalkItem) SessionFacts {
	subagents, err := journal.CountSubagents(root, it.Shard, it.Key)
	if err != nil {
		subagents = 0
	}
	return SessionFacts{
		Duration:    SessionDuration(it.Session),
		Subagents:   subagents,
		NoiseReason: NoiseReason(it.State(), it.Session),
	}
}

// ReasonCount is one noise reason and how many sessions it covers.
type ReasonCount struct {
	Reason string
	Count  int
}

// NoiseTally counts noise sessions, by reason: the data behind a
// renderer's "Not listed: N sessions with no real work (…)" footer.
type NoiseTally struct {
	// Total is the number of noise sessions.
	Total int
	// ByReason has one element per reason with a non-zero count, in
	// NoiseReason's precedence order (dismissed, not substantive,
	// interrupted), then judged noise.
	ByReason []ReasonCount
}

// TallyNoise counts the noise sessions in rows, by reason. Callers pass
// every row of every group (Result.NoiseTally does this for plumbing
// retro's own Result; retroverb's Document does the same for its groups).
func TallyNoise(rows []SessionRow) NoiseTally {
	counts := map[string]int{}
	var t NoiseTally
	for _, r := range rows {
		if !r.Noise() {
			continue
		}
		t.Total++
		counts[r.NoiseReason]++
	}
	for _, reason := range noiseReasons {
		if n := counts[reason]; n > 0 {
			t.ByReason = append(t.ByReason, ReasonCount{Reason: reason, Count: n})
		}
	}
	return t
}

// NoiseTally counts the noise sessions across every group in r.
func (r Result) NoiseTally() NoiseTally {
	var rows []SessionRow
	for _, g := range r.Groups {
		rows = append(rows, g.Sessions...)
	}
	return TallyNoise(rows)
}

// EntryRow is one curated session's entry body within the window (V8:
// "entries — the entry body for sessions that have one"). A torn
// entry.md contributes no row at all here — brief's own posture for
// gathered content (internal/verbs/brief/brief.go's gatherEntries): there
// is nothing for the flow to read from an unreadable document, even
// though the same session still lists in Sessions above.
type EntryRow struct {
	Item  journal.WalkItem
	Day   journal.Day
	Entry entry.Entry
	SessionFacts
}

// ProjectGroup is one project's slice of the window: its sessions,
// entries, and breadcrumbs (V8's "per project" grouping). Slug is
// unprojectedKey for the no-project bucket; command.go renders that as
// "" (no project) on the way out, the same "" convention brief's own
// CurrentWorkspace already uses for "no value".
//
// A project-less session that recorded a cwd groups by that cwd instead,
// in an unregistered group: Cwd is the full working directory, and Slug
// is its display name, "<basename> (unregistered)" — or "<cwd>
// (unregistered)" when two cwds in the window share a basename, so two
// different clones never merge into one group. Downstream consumers
// (retroverb, analyzeverb) render Slug as-is, so the display name is the
// slug rather than a second field every consumer must learn.
type ProjectGroup struct {
	Slug        string
	Cwd         string
	Sessions    []SessionRow
	Entries     []EntryRow
	Breadcrumbs []journal.BreadcrumbEntry
}

// Result is plumbing retro's project→day document (SURFACE V8/V11).
type Result struct {
	// Day is the resolved target day — the positional, default yesterday
	// (command.go resolves it through journal.ParseDay before Run ever
	// sees it, the same seam sessions/breadcrumbs already use).
	Day journal.Day
	// WindowStart is the window's lower bound, inclusive. Equal to Day
	// when --since was not given: V8's "--since <dur> widens to a
	// window" reads as widening AWAY from the single day, so the day
	// itself is always the window's upper bound and --since's absence is
	// a one-day window, not an unrestricted one (finding — see
	// command.go's flag doc for the full reasoning, including why "all"
	// is not accepted here the way sessions'/wake's/brief's own --since
	// is).
	WindowStart journal.Day
	// Groups is every project with activity in the window (a session, or
	// a breadcrumb naming it): registered projects first, alphabetically
	// by slug; then unregistered (cwd-keyed) groups, alphabetically by
	// their display slug; then the no-project bucket last. Finding:
	// unlike wake's own "most-recently-active project first", retro has
	// no natural recency to sort a breadcrumb-only group against a
	// session-bearing one on equal footing, so alphabetical is the
	// simpler, still-deterministic call.
	Groups []ProjectGroup
	// GlobalBreadcrumbs is every slug-null breadcrumb in the window —
	// not attached to any project group. Finding: V8 groups sessions/
	// entries/breadcrumbs "per project", and a global crumb by
	// definition names none; brief's own precedent (gatherBreadcrumbs)
	// scopes breadcrumbs to one already-resolved project only, so there
	// is no existing per-project home for a global crumb to fall back
	// to here either.
	GlobalBreadcrumbs []journal.BreadcrumbEntry
}

// Run assembles retro's project→day document for the window
// [windowStart, day] (inclusive; windowStart == day when --since was not
// given) — one journal.Walk for sessions, one journal.ReadBreadcrumbsForDay
// per day in the window for breadcrumbs.
func Run(root string, day, windowStart journal.Day, cutoff journal.Cutoff) (Result, error) {
	items, _, err := journal.Walk(root)
	if err != nil {
		return Result{}, err
	}
	windowed := windowSessions(items, windowStart, day, cutoff)

	crumbs, err := gatherBreadcrumbs(root, windowStart, day, cutoff)
	if err != nil {
		return Result{}, err
	}

	return Result{
		Day:               day,
		WindowStart:       windowStart,
		Groups:            buildGroups(root, windowed, crumbs, cutoff),
		GlobalBreadcrumbs: globalBreadcrumbs(crumbs),
	}, nil
}

// windowSessions restricts items to the window [windowStart, day]:
// query.Apply's own Since gives the lower bound (day bucket >=
// windowStart, the same shared machinery sessions/wake/brief already
// compose over), and the loop below adds the upper bound query.Filter has
// no field for — retro is anchored to a fixed day, never to "now", so
// there is no existing helper for this half.
func windowSessions(items []journal.WalkItem, windowStart, day journal.Day, cutoff journal.Cutoff) []journal.WalkItem {
	matched := query.Apply(items, query.Filter{Since: &windowStart}, cutoff)
	var out []journal.WalkItem
	for _, it := range matched {
		if cutoff.DayOf(it.Session.StartedAt) <= day {
			out = append(out, it)
		}
	}
	return out
}

// gatherBreadcrumbs reads every day in [windowStart, day] through
// journal.ReadBreadcrumbsForDay (M8's own day-bucketed reader, already
// tolerant of a torn line — diags are dropped here exactly as brief's own
// gatherBreadcrumbs already drops them) and merges the results in day
// order.
func gatherBreadcrumbs(root string, windowStart, day journal.Day, cutoff journal.Cutoff) ([]journal.BreadcrumbEntry, error) {
	var all []journal.BreadcrumbEntry
	d := windowStart
	for {
		entries, _, err := journal.ReadBreadcrumbsForDay(root, d, cutoff)
		if err != nil {
			return nil, err
		}
		all = append(all, entries...)
		if d == day {
			return all, nil
		}
		next, err := d.AddDays(1)
		if err != nil {
			return nil, err
		}
		d = next
	}
}

// groupKind orders the three kinds of group: registered projects,
// then unregistered cwds, then the no-project bucket.
type groupKind int

const (
	kindRegistered groupKind = iota
	kindUnregistered
	kindUnprojected
)

// groupKey identifies one group internally: a registered slug, a full
// cwd (unregistered), or the no-project bucket. Keeping the kind apart
// from the name means a cwd can never collide with a slug.
type groupKey struct {
	kind groupKind
	name string
}

// projectKey is a session's grouping key: its frozen project's slug; or,
// with no project, its recorded cwd (an unregistered clone); or the
// no-project bucket when it has neither (a session captured before Cwd
// was recorded). The slug half is wake's own projectKey, repeated here
// (no verb package imports another verb's package in this codebase; see
// brief.go's workspaceKey for the same recurring duplication).
func projectKey(it journal.WalkItem) groupKey {
	if it.Session.Project != nil {
		return groupKey{kind: kindRegistered, name: it.Session.Project.Slug}
	}
	if it.Session.Cwd != "" {
		return groupKey{kind: kindUnregistered, name: filepath.Clean(it.Session.Cwd)}
	}
	return groupKey{kind: kindUnprojected}
}

// groupSlugs maps every key to its group's Slug: the registered slug
// itself, unprojectedKey for the no-project bucket, and for an
// unregistered cwd "<basename> (unregistered)" — or the full cwd in
// place of the basename when another cwd in the window shares it.
func groupSlugs(keys []groupKey) map[groupKey]string {
	baseCount := map[string]int{}
	for _, k := range keys {
		if k.kind == kindUnregistered {
			baseCount[filepath.Base(k.name)]++
		}
	}
	slugs := make(map[groupKey]string, len(keys))
	for _, k := range keys {
		switch k.kind {
		case kindRegistered:
			slugs[k] = k.name
		case kindUnregistered:
			name := filepath.Base(k.name)
			if baseCount[name] > 1 {
				name = k.name
			}
			slugs[k] = name + unregisteredSuffix
		default:
			slugs[k] = unprojectedKey
		}
	}
	return slugs
}

// buildGroups assembles every ProjectGroup: sessions and entries from
// windowed (sorted chronologically once, up front, so each group's own
// slice comes out already oldest-first — the same "sort once" approach
// wake's buildRows takes), and breadcrumbs from crumbs, keyed by
// *Breadcrumb.Slug. A project named only by a breadcrumb (no session in
// the window) still gets its own group — V8 lists breadcrumbs as one more
// per-project fact alongside sessions/entries, not something gated on a
// session existing first.
func buildGroups(root string, windowed []journal.WalkItem, crumbs []journal.BreadcrumbEntry, cutoff journal.Cutoff) []ProjectGroup {
	type building struct {
		sessions    []SessionRow
		entries     []EntryRow
		breadcrumbs []journal.BreadcrumbEntry
	}
	byKey := map[groupKey]*building{}
	ensure := func(key groupKey) *building {
		g, ok := byKey[key]
		if !ok {
			g = &building{}
			byKey[key] = g
		}
		return g
	}

	sortedItems := make([]journal.WalkItem, len(windowed))
	copy(sortedItems, windowed)
	sort.SliceStable(sortedItems, func(i, j int) bool {
		return sortedItems[i].Session.StartedAt.Before(sortedItems[j].Session.StartedAt)
	})
	for _, it := range sortedItems {
		g := ensure(projectKey(it))
		row := SessionRow{Item: it, Day: cutoff.DayOf(it.Session.StartedAt), SessionFacts: sessionFacts(root, it)}
		if it.State() == journal.StateCurated {
			if e, ok, err := entry.Read(journal.EntryPath(root, it.Shard, it.Key)); err == nil && ok {
				row.Title = e.Title
				g.entries = append(g.entries, EntryRow{Item: it, Day: row.Day, Entry: e, SessionFacts: row.SessionFacts})
			}
		}
		g.sessions = append(g.sessions, row)
	}

	sortedCrumbs := make([]journal.BreadcrumbEntry, len(crumbs))
	copy(sortedCrumbs, crumbs)
	sort.SliceStable(sortedCrumbs, func(i, j int) bool { return sortedCrumbs[i].At.Before(sortedCrumbs[j].At) })
	for _, c := range sortedCrumbs {
		if c.Slug == nil {
			continue // global; gathered separately by globalBreadcrumbs.
		}
		g := ensure(groupKey{kind: kindRegistered, name: *c.Slug})
		g.breadcrumbs = append(g.breadcrumbs, c)
	}

	keys := make([]groupKey, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	slugs := groupSlugs(keys)
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].kind != keys[j].kind {
			return keys[i].kind < keys[j].kind
		}
		if slugs[keys[i]] != slugs[keys[j]] {
			return slugs[keys[i]] < slugs[keys[j]]
		}
		return keys[i].name < keys[j].name
	})

	groups := make([]ProjectGroup, 0, len(keys))
	for _, k := range keys {
		g := byKey[k]
		pg := ProjectGroup{Slug: slugs[k], Sessions: g.sessions, Entries: g.entries, Breadcrumbs: g.breadcrumbs}
		if k.kind == kindUnregistered {
			pg.Cwd = k.name
		}
		groups = append(groups, pg)
	}
	return groups
}

// globalBreadcrumbs returns every slug-null breadcrumb in crumbs,
// chronological — brief's own gatherBreadcrumbs sort, repeated here.
func globalBreadcrumbs(crumbs []journal.BreadcrumbEntry) []journal.BreadcrumbEntry {
	var out []journal.BreadcrumbEntry
	for _, c := range crumbs {
		if c.Slug == nil {
			out = append(out, c)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out
}
