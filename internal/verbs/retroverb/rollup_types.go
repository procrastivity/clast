package retroverb

// Roll-up contract (retro-rollup Matter, two-level design). Level 1
// (digest.go) turns one (project, day)'s cards into a DayDigest; level 2
// (rollup.go) turns the window's digests into a Rollup. This file holds
// only the types the two levels and the renderer share.

import "github.com/procrastivity/clast/internal/journal"

// DigestItem is one bullet of a day digest: one piece of work, possibly
// merged from several same-day cards. Agent is true when every card
// merged into it was agent-driven (rendered with the 🤖 marker).
// Sessions lists the merged sessions' short ids (retroplumbing.ShortID),
// in started_at order, for the HTML comment after the bullet.
type DigestItem struct {
	Text     string
	Agent    bool
	Sessions []string
}

// DayDigest is level 1's output for one (project, day): the day's
// work cards (Kind work or research) merged into items. Review cards and
// noise never enter a digest. GroupKey is the window-independent group
// identity (registered slug, or the full cwd of an unregistered group);
// Slug is the display name the document shows.
type DayDigest struct {
	GroupKey string
	Slug     string
	Day      journal.Day
	Items    []DigestItem
	// Open is every Open line of the day's work cards, verbatim, in
	// card order — level 2's Carry-over input. Never rendered per day.
	Open []string
}

// ReviewRow is one review card (Kind review), rendered by Go into the
// project's review table; reviews never go through the LLM digest.
type ReviewRow struct {
	Day      journal.Day
	Headline string
	Agent    bool
	Session  string
}

// Rollup is level 2's output for a window: the "At a glance" bullets
// (one per project with work, at most) and the Carry-over items still
// open at the window end. Both are Markdown list-item texts without the
// leading "- ".
type Rollup struct {
	Glance    []string
	CarryOver []string
}

// RollupStats is the --verbose accounting of the roll-up's calls, kept
// apart from the card summaries' Stats.
type RollupStats struct {
	DigestHits, DigestRequests, DigestSkipped int
	RollupHits, RollupRequests                int

	// DigestFailed lists the days whose digest request failed, in
	// document order. Each day shows its card items instead.
	DigestFailed []DigestFailure
	// RollupFailed is the window pass's error when its request failed
	// (the page then has no At a glance and no Carry-over), else nil.
	RollupFailed error
}

// DigestFailure is one day digest whose LLM request failed.
type DigestFailure struct {
	GroupKey string
	Slug     string
	Day      journal.Day
	Err      error

	index int // the day's position in Digests.Days, for ordering
}

// Digests is level 1's whole output for a window: every (project, day)
// digest in document order (group order, then day ascending), and each
// group's review rows keyed by GroupKey, in day then started_at order.
type Digests struct {
	Days    []DayDigest
	Reviews map[string][]ReviewRow
}

// BuildDigests (level 1) lives in digest.go.

// BuildRollup (level 2) lives in rollup.go.
