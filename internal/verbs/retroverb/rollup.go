package retroverb

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/procrastivity/clast/internal/clasterr"
	"github.com/procrastivity/clast/internal/forge"
	"github.com/procrastivity/clast/internal/journal"
	"github.com/procrastivity/clast/internal/llm"
	"github.com/procrastivity/clast/internal/progress"
	"github.com/procrastivity/clast/internal/prompt"
	"github.com/procrastivity/clast/internal/retrocache"
)

// rollupCacheSubdir is the window pass's cache directory under retrocache.Dir():
// the window pass's completions live apart from the per-entry summaries.
const rollupCacheSubdir = "rollup"

// BuildRollup makes the window pass: one LLM call over the window's work
// (prompt.RetroRollup) writes the "At a glance" and "Carry-over"
// sections, parsed by ParseRollup.
//
// No call is made, and the zero Rollup is returned, when w has no work
// item (reviews alone never need one).
//
// Cache: the key is retrocache.Fingerprint(rendered pair, client.Model())
// in filepath.Join(cacheDir, "rollup"). The rendered pair depends only on
// w: the window it names is the span from the earliest to the latest day
// in w (work and reviews), not the --since/--days edges, so the same work
// renders identically and makes no request. labels name w's refs in the
// prompt as the page does, so a title that changes on its forge, or a
// lookup that fails, makes one new request. refresh skips the read and
// rewrites the entry.
//
// A completion in which neither section heading is found parses to the
// zero Rollup with no error (the page renders without the two sections)
// and is not cached, so the next run asks again. A request failure is
// recorded in RollupStats.Failed (a retro.llm-request-failed error) and
// returns the zero Rollup with no error, and is never cached. A cancel of
// ctx still returns the error.
func BuildRollup(ctx context.Context, w Work, labels map[forge.Key]Label, client *llm.Client, cacheDir string, refresh bool) (Rollup, RollupStats, error) {
	var stats RollupStats
	if len(w.Days) == 0 {
		return Rollup{}, stats, nil
	}

	rendered, err := prompt.Render(prompt.RetroRollup, rollupPromptData(w, labels))
	if err != nil {
		return Rollup{}, stats, clasterr.New("retro.prompt-unavailable",
			fmt.Sprintf("retro: resolving the retro-rollup prompt pair: %v", err))
	}

	dir := filepath.Join(cacheDir, rollupCacheSubdir)
	key := retrocache.Fingerprint(rendered, client.Model())
	if !refresh {
		if cached, ok := retrocache.Get(dir, key); ok {
			stats.Hits++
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
		wrapped := clasterr.New(codeLLMRequestFailed,
			fmt.Sprintf("retro: rolling up the window: %v", err))
		if isSkippable(ctx, wrapped) {
			stats.Failed = wrapped
			return Rollup{}, stats, nil
		}
		return Rollup{}, stats, wrapped
	}
	stats.Requests++

	r, found := parseRollup(text)
	if found {
		// Best-effort, as for a summary (retrocache.Put's doc).
		_ = retrocache.Put(dir, key, text)
	}
	return r, stats, nil
}

// rollupPromptData maps w onto prompt.RetroRollup's placeholders:
// {{start}} and {{end}} (the earliest and latest day in w), {{work}} and
// {{open}}.
//
// {{work}} is one block per project, in w.Days' first-appearance order,
// then the review-only projects sorted by GroupKey:
//
//	Project: <slug>
//	Reviews: <n>              (only when the project has reviews)
//	<YYYY-MM-DD>:
//	- <ids and topic>: <note>
//
// {{open}} is every day's Open line, as "- <slug>, <YYYY-MM-DD>: <line>",
// in the same order, or "none". A project reads as its GroupKey: a
// registered slug, an unregistered group's full cwd, or "(no project)".
// All text is flattened to one line.
func rollupPromptData(w Work, labels map[forge.Key]Label) map[string]string {
	var order []string
	days := map[string][]DayWork{}
	for _, d := range w.Days {
		if _, ok := days[d.GroupKey]; !ok {
			order = append(order, d.GroupKey)
		}
		days[d.GroupKey] = append(days[d.GroupKey], d)
	}
	var reviewOnly []string
	for key, rows := range w.Reviews {
		if _, ok := days[key]; !ok && len(rows) > 0 {
			reviewOnly = append(reviewOnly, key)
		}
	}
	sort.Strings(reviewOnly)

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
	for _, key := range append(order, reviewOnly...) {
		name := projectName(key)
		lines := []string{"Project: " + name}
		if n := len(w.Reviews[key]); n > 0 {
			lines = append(lines, fmt.Sprintf("Reviews: %d", n))
			for _, r := range w.Reviews[key] {
				span(r.Day)
			}
		}
		for _, d := range days[key] {
			span(d.Day)
			lines = append(lines, string(d.Day)+":")
			for _, it := range d.Items {
				for _, l := range it.promptLines(labels, "") {
					lines = append(lines, "- "+l)
				}
			}
			for _, o := range d.Open {
				if o = oneLine(o); o != "" {
					open = append(open, fmt.Sprintf("- %s, %s: %s", name, d.Day, o))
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
		"start": string(start),
		"end":   string(end),
		"work":  strings.Join(blocks, "\n\n"),
		"open":  openText,
	}
}

// projectName is a group as the window pass's prompt and answer name it.
func projectName(groupKey string) string {
	if groupKey == unprojectedSlug {
		return unprojectedLabel
	}
	return groupKey
}

// oneLine joins text's non-blank lines with single spaces.
func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// ParseRollup parses a window-pass completion into a Rollup, tolerantly:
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
//   - A Carry-over item is split into its fields (parseCarryLine).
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

	var glance, carry []string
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
				section, found = &glance, true
			case "carry":
				section, found = &carry, true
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
	r := Rollup{Glance: dropEmptyItems(glance)}
	for _, line := range dropEmptyItems(carry) {
		r.CarryOver = append(r.CarryOver, parseCarryLine(line))
	}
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
