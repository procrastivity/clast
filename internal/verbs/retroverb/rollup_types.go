package retroverb

// Rollup is the window pass's output (BuildRollup): the "At a glance"
// bullets (one per project with work, at most) and the Carry-over items
// still open at the window end. A Glance bullet is a Markdown list-item
// text without the leading "- ".
type Rollup struct {
	Glance    []string
	CarryOver []CarryLine
}

// CarryLine is one Carry-over line, as the model wrote it:
// "<project> | <id> <words> | <text>". A line in another form has only
// Text.
type CarryLine struct {
	Project string // as the prompt named it (projectName)
	Ref     string // "" when the work has no id
	Topic   string // the words, "" when the line has none
	Text    string
}

// RollupStats is the --verbose accounting of the window pass, kept apart
// from the card summaries' Stats.
type RollupStats struct {
	Hits, Requests int
	// Failed is the window pass's error when its request failed (the page
	// then has no At a glance and no Carry-over), else nil.
	Failed error
}
