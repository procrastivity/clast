package retroverb

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/procrastivity/clast/internal/clasterr"
	"github.com/procrastivity/clast/internal/journal"
	"github.com/procrastivity/clast/internal/llm"
	"github.com/procrastivity/clast/internal/progress"
	"github.com/procrastivity/clast/internal/prompt"
	"github.com/procrastivity/clast/internal/retrocache"
)

// rollupCacheSubdir is level 2's cache directory under retrocache.Dir():
// the window pass's completions live apart from the per-entry summaries.
const rollupCacheSubdir = "rollup"

// BuildRollup is level 2 of the roll-up: one LLM call over the window's
// day digests (prompt.RetroRollup) writes the "At a glance" and
// "Carry-over" sections, parsed by ParseRollup. stats is BuildDigests'
// result; BuildRollup adds its one hit or request to it.
//
// No call is made, and the zero Rollup is returned, when no digest has
// an item (no work cards in the window; reviews alone never need one).
//
// Cache: the key is retrocache.Fingerprint(rendered pair, client.Model())
// in filepath.Join(cacheDir, "rollup"). The rendered pair depends only on
// d: the window it names is the span from the earliest to the latest day
// in d (digests and review rows), not the --since/--days edges, so an
// identical set of digests renders identically and makes no request. refresh skips
// the read and rewrites the entry.
//
// A completion in which neither section heading is found parses to the
// zero Rollup with no error (the page renders without the two sections)
// and is not cached, so the next run asks again. A request failure is
// recorded in stats.RollupFailed (a retro.llm-request-failed error) and
// returns the zero Rollup with no error, and is never cached. A cancel of
// ctx still returns the error.
func BuildRollup(ctx context.Context, d Digests, client *llm.Client, cacheDir string, refresh bool, stats RollupStats) (Rollup, RollupStats, error) {
	if !hasDigestItems(d) {
		return Rollup{}, stats, nil
	}

	rendered, err := prompt.Render(prompt.RetroRollup, rollupPromptData(d))
	if err != nil {
		return Rollup{}, stats, clasterr.New("retro.prompt-unavailable",
			fmt.Sprintf("retro: resolving the retro-rollup prompt pair: %v", err))
	}

	dir := filepath.Join(cacheDir, rollupCacheSubdir)
	key := retrocache.Fingerprint(rendered, client.Model())
	if !refresh {
		if cached, ok := retrocache.Get(dir, key); ok {
			stats.RollupHits++
			return ParseRollup(cached), stats, nil
		}
	}

	// One request, often the longest of the run: show its own status
	// line with the call's phases, so the screen is never blank while it
	// waits. A nil reporter (progress off) makes these no-ops.
	rep := progress.FromContext(ctx)
	rep.Status("rolling up the window")
	defer rep.Clear()
	text, err := client.Complete(withRetryLabel(ctx, "window pass", rep.Observer()), rendered.System, rendered.User)
	if err != nil {
		wrapped := clasterr.New("retro.llm-request-failed",
			fmt.Sprintf("retro: rolling up the window: %v", err))
		if isSkippable(ctx, wrapped) {
			stats.RollupFailed = wrapped
			return Rollup{}, stats, nil
		}
		return Rollup{}, stats, wrapped
	}
	stats.RollupRequests++

	r, found := parseRollup(text)
	if found {
		// Best-effort, as for a summary (retrocache.Put's doc).
		_ = retrocache.Put(dir, key, text)
	}
	return r, stats, nil
}

// hasDigestItems reports whether any day digest of d has an item.
func hasDigestItems(d Digests) bool {
	for _, day := range d.Days {
		if len(day.Items) > 0 {
			return true
		}
	}
	return false
}

// rollupPromptData maps d onto prompt.RetroRollup's placeholders:
// {{start}} and {{end}} (the earliest and latest day in d), {{digests}}
// and {{open}}.
//
// {{digests}} is one block per project, in d.Days' first-appearance
// order, then the review-only projects sorted by GroupKey:
//
//	Project: <slug>
//	Reviews: <n>              (only when the project has reviews)
//	<YYYY-MM-DD>:
//	- [🤖 ]<item text>
//
// {{open}} is every day's Open line, as "- <slug>, <YYYY-MM-DD>: <line>",
// in the same order, or "none". A project reads as the day-digest prompt
// names it (digestProject): its GroupKey, so a registered slug or an
// unregistered group's full cwd, and "(no project)" for the no-project
// bucket. Item and Open text is flattened to one line.
func rollupPromptData(d Digests) map[string]string {
	type project struct {
		label string
		days  []DayDigest
	}
	var order []string
	byKey := map[string]*project{}
	add := func(key string) *project {
		p, ok := byKey[key]
		if !ok {
			p = &project{label: digestProject(key)}
			byKey[key] = p
			order = append(order, key)
		}
		return p
	}
	for _, day := range d.Days {
		p := add(day.GroupKey)
		p.days = append(p.days, day)
	}
	var reviewOnly []string
	for key := range d.Reviews {
		if _, ok := byKey[key]; !ok && len(d.Reviews[key]) > 0 {
			reviewOnly = append(reviewOnly, key)
		}
	}
	sort.Strings(reviewOnly)
	for _, key := range reviewOnly {
		add(key)
	}

	var start, end journal.Day
	span := func(day journal.Day) {
		if start == "" || day < start {
			start = day
		}
		if day > end {
			end = day
		}
	}

	var blocks, open []string
	for _, key := range order {
		p := byKey[key]
		lines := []string{"Project: " + p.label}
		if n := len(d.Reviews[key]); n > 0 {
			lines = append(lines, fmt.Sprintf("Reviews: %d", n))
			for _, r := range d.Reviews[key] {
				span(r.Day)
			}
		}
		for _, day := range p.days {
			span(day.Day)
			if len(day.Items) > 0 {
				lines = append(lines, string(day.Day)+":")
				for _, it := range day.Items {
					text := oneLine(it.Text)
					if it.Agent {
						text = agentMarker + text
					}
					lines = append(lines, "- "+text)
				}
			}
			for _, o := range day.Open {
				if o = oneLine(o); o != "" {
					open = append(open, fmt.Sprintf("- %s, %s: %s", p.label, day.Day, o))
				}
			}
		}
		blocks = append(blocks, strings.Join(lines, "\n"))
	}

	openText := "none"
	if len(open) > 0 {
		openText = strings.Join(open, "\n")
	}
	return map[string]string{
		"start":   string(start),
		"end":     string(end),
		"digests": strings.Join(blocks, "\n\n"),
		"open":    openText,
	}
}

// oneLine joins text's non-blank lines with single spaces.
func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// ParseRollup parses a level-2 completion into a Rollup, tolerantly:
//
//   - Line endings are normalized; code fence lines ("```…") and
//     horizontal rules ("---", "***") are ignored.
//   - A section starts at a heading line: any number of "#", or a line
//     wholly in bold, whose text (case-insensitive, a trailing ":"
//     dropped) is "at a glance" or "carry-over" (also "carry over",
//     "carryover"). Any other "#" heading ends the section.
//   - In a section, a bullet line ("- ", "* ", "+ ", "1. ", "1) ", at any
//     indent) starts an item; a non-bullet line right after it (no blank
//     line between) is joined to the item with one space. Other text in
//     or outside a section is dropped.
//   - An empty item, or one that only says there is nothing ("None",
//     "n/a", "Nothing open"), is dropped.
//
// A missing section is a nil slice. Text with no section heading at all
// parses to the zero Rollup. ParseRollup never fails.
func ParseRollup(text string) Rollup {
	r, _ := parseRollup(text)
	return r
}

// parseRollup is ParseRollup, also reporting whether a section heading
// was found (BuildRollup caches only such a completion).
func parseRollup(text string) (Rollup, bool) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")

	var r Rollup
	var section *[]string
	found := false
	open := false // the section's last item takes continuation lines
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case line == "", strings.HasPrefix(line, "```"), isRule(line):
			open = false
			continue
		}
		if name, ok := sectionHeading(line); ok {
			switch name {
			case "glance":
				section, found = &r.Glance, true
			case "carry":
				section, found = &r.CarryOver, true
			default:
				section = nil
			}
			open = false
			continue
		}
		if section == nil {
			continue
		}
		if item, ok := bulletText(line); ok {
			*section = append(*section, item)
			open = true
			continue
		}
		if open {
			s := *section
			s[len(s)-1] = strings.TrimSpace(s[len(s)-1] + " " + line)
		}
	}
	r.Glance = dropEmptyItems(r.Glance)
	r.CarryOver = dropEmptyItems(r.CarryOver)
	return r, found
}

// sectionHeading reports whether line is a heading and, if so, which
// section it starts: "glance", "carry", or "" for any other "#" heading.
// A line wholly in bold is a heading only when it names a section.
func sectionHeading(line string) (string, bool) {
	hashed := strings.HasPrefix(line, "#")
	bold := !hashed && strings.HasPrefix(line, "**") && strings.HasSuffix(line, "**") && len(line) > 4
	if !hashed && !bold {
		return "", false
	}
	s := strings.TrimLeft(line, "#")
	s = strings.TrimSpace(strings.Trim(strings.TrimSpace(s), "*"))
	s = strings.TrimSpace(strings.TrimSuffix(s, ":"))
	s = strings.ToLower(strings.Trim(s, "*"))
	switch s {
	case "at a glance":
		return "glance", true
	case "carry-over", "carry over", "carryover":
		return "carry", true
	}
	if hashed {
		return "", true
	}
	return "", false
}

// bulletText returns the text of a list-item line ("- ", "* ", "+ ",
// "1. ", "1) "), trimmed.
func bulletText(line string) (string, bool) {
	for _, p := range []string{"- ", "* ", "+ "} {
		if strings.HasPrefix(line, p) {
			return strings.TrimSpace(line[len(p):]), true
		}
	}
	i := 0
	for i < len(line) && line[i] >= '0' && line[i] <= '9' {
		i++
	}
	if i > 0 && i+1 < len(line) && (line[i] == '.' || line[i] == ')') && line[i+1] == ' ' {
		return strings.TrimSpace(line[i+2:]), true
	}
	return "", false
}

// isRule reports whether line is a Markdown horizontal rule.
func isRule(line string) bool {
	if len(line) < 3 {
		return false
	}
	c := line[0]
	if c != '-' && c != '*' && c != '_' {
		return false
	}
	return strings.Trim(line, string(c)+" ") == ""
}

// dropEmptyItems removes the items that are empty or only say there is
// nothing to list; it returns nil when none is left.
func dropEmptyItems(items []string) []string {
	var out []string
	for _, it := range items {
		norm := strings.ToLower(strings.Trim(it, " *_.()"))
		switch norm {
		case "", "none", "nothing", "n/a", "none open", "nothing open", "nothing is open", "nothing is still open":
			continue
		}
		out = append(out, it)
	}
	return out
}
