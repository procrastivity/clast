package retroverb

import (
	"fmt"
	"io"
	"strings"

	retroplumbing "github.com/procrastivity/clast/internal/verbs/retro"
)

// WriteRollupHuman renders the --rollup page: doc's window, its day
// digests and review rows (d), and the window pass's sections (r):
//
//   - "# Retro: <start> to <end>" ("# Retro: <day>" for a single day),
//     then the 🤖 legend when a shown item or review row is agent-run;
//   - "## At a glance" with r.Glance's bullets, then a "---" rule (only
//     when r.Glance has items; a single-day window never has them);
//   - per group, in doc's group order, a "## <project>" heading, then
//     for each day with digest items a bold day label (none for a single
//     day) and one "- [🤖 ]<text> <!-- <ids> -->" bullet per item (the
//     later lines of a several-line item nest under it); then, under
//     "**Reviews**", a "Day | Review" table of the group's review rows;
//     then the group's breadcrumbs, as WriteHuman shows them. A group
//     with no digest item, review row or breadcrumb gets no heading;
//   - the global breadcrumbs, as WriteHuman shows them;
//   - a "---" rule and "## Carry-over" with r.CarryOver's bullets (only
//     when it has items);
//   - the noise footer and the Hidden notice (mode hide), as WriteHuman
//     shows them.
//
// Blocks are separated by exactly one blank line, and the page ends
// with one newline.
func WriteRollupHuman(w io.Writer, doc Document, d Digests, r Rollup, mode AgentSessions) error {
	singleDay := doc.WindowStart == doc.Day

	byGroup := map[string][]DayDigest{}
	for _, day := range d.Days {
		if len(day.Items) > 0 {
			byGroup[day.GroupKey] = append(byGroup[day.GroupKey], day)
		}
	}

	var body []string
	marked := false
	for _, g := range doc.Groups {
		days, reviews := byGroup[g.GroupKey], d.Reviews[g.GroupKey]
		if len(days) == 0 && len(reviews) == 0 && len(g.Breadcrumbs) == 0 {
			continue
		}
		heading := displaySlug(g.Slug)
		if heading == "" {
			heading = retroplumbing.UnprojectedHeading
		}
		body = append(body, "## "+heading)
		for _, day := range days {
			if !singleDay {
				body = append(body, "**"+retroplumbing.DayLabel(day.Day)+"**")
			}
			list, agent := digestList(day.Items)
			marked = marked || agent
			body = append(body, list)
		}
		if len(reviews) > 0 {
			table, agent := reviewTable(reviews)
			marked = marked || agent
			body = append(body, "**Reviews**", table)
		}
		if len(g.Breadcrumbs) > 0 {
			body = append(body, "**Breadcrumbs**", retroplumbing.BreadcrumbList(g.Breadcrumbs, singleDay))
		}
	}
	if len(doc.GlobalBreadcrumbs) > 0 {
		body = append(body, "## Global breadcrumbs", retroplumbing.BreadcrumbList(doc.GlobalBreadcrumbs, singleDay))
	}

	var blocks []string
	if singleDay {
		blocks = append(blocks, fmt.Sprintf("# Retro: %s", doc.Day))
	} else {
		blocks = append(blocks, fmt.Sprintf("# Retro: %s to %s", doc.WindowStart, doc.Day))
	}
	if marked {
		blocks = append(blocks, agentLegend)
	}
	if len(r.Glance) > 0 {
		blocks = append(blocks, "## At a glance", bulletList(r.Glance), "---")
	}
	if len(body) == 0 {
		body = append(body, "Nothing happened in this window.")
	}
	blocks = append(blocks, body...)
	if len(r.CarryOver) > 0 {
		blocks = append(blocks, "---", "## Carry-over", bulletList(r.CarryOver))
	}
	if footer := retroplumbing.NoiseFooter(doc.NoiseTally()); footer != "" {
		blocks = append(blocks, footer)
	}
	for _, n := range doc.HumanDoc(mode).Notices {
		if n != "" {
			blocks = append(blocks, n)
		}
	}

	_, err := io.WriteString(w, strings.Join(blocks, "\n\n")+"\n")
	return err
}

// digestList renders a day's digest items, one bullet each: "🤖 " for
// an agent item, the text's first line, and the item's session ids in
// an HTML comment; the text's later lines nest under the bullet. A
// several-line text (an old-format summary kept verbatim, such as
// "- **Shipped:** …\n- **Open:** …") loses the list marker of its first
// line, which the bullet replaces, so the page never shows "- - ".
// agent reports whether any item has the marker.
func digestList(items []DigestItem) (list string, agent bool) {
	lines := make([]string, 0, len(items))
	for _, it := range items {
		first, rest, multi := strings.Cut(strings.TrimSpace(it.Text), "\n")
		first = strings.TrimSpace(first)
		if multi {
			if t, ok := bulletText(first); ok {
				first = t
			}
		}
		line := "- "
		if it.Agent {
			line += agentMarker
			agent = true
		}
		line += first
		if len(it.Sessions) > 0 {
			line += " <!-- " + strings.Join(it.Sessions, " ") + " -->"
		}
		if nested := indentLines(rest); nested != "" {
			line += "\n" + nested
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n"), agent
}

// indentLines trims text and indents each non-blank line by two spaces,
// dropping blank lines, so it nests under a list bullet.
func indentLines(text string) string {
	var out []string
	for _, l := range strings.Split(strings.TrimSpace(text), "\n") {
		if l = strings.TrimRight(l, " \t\r"); strings.TrimSpace(l) != "" {
			out = append(out, "  "+l)
		}
	}
	return strings.Join(out, "\n")
}

// reviewTable renders review rows as a Markdown "Day | Review" table:
// the day as "Tue Nov 17", the headline on one line with "|" escaped,
// "🤖 " before an agent-run review's headline. agent reports whether any
// row has the marker.
func reviewTable(rows []ReviewRow) (table string, agent bool) {
	lines := []string{"| Day | Review |", "|---|---|"}
	for _, r := range rows {
		cell := strings.ReplaceAll(oneLine(r.Headline), "|", `\|`)
		if r.Agent {
			cell = agentMarker + cell
			agent = true
		}
		lines = append(lines, fmt.Sprintf("| %s | %s |", retroplumbing.DayLabel(r.Day), cell))
	}
	return strings.Join(lines, "\n"), agent
}

// bulletList renders items as a Markdown list, one "- <item>" each.
func bulletList(items []string) string {
	lines := make([]string, len(items))
	for i, it := range items {
		lines[i] = "- " + it
	}
	return strings.Join(lines, "\n")
}
