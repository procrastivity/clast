package retroverb

// Rollup is the window pass's output (BuildRollup): the "At a glance"
// bullets (one per project with work, at most) and the Carry-over items
// still open at the window end. Both are Markdown list-item texts without
// the leading "- ".
type Rollup struct {
	Glance    []string
	CarryOver []string
}

// RollupStats is the --verbose accounting of the window pass, kept apart
// from the card summaries' Stats.
type RollupStats struct {
	Hits, Requests int
	// Failed is the window pass's error when its request failed (the page
	// then has no At a glance and no Carry-over), else nil.
	Failed error
}
