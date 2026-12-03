package retroverb

import (
	"fmt"
	"io"
	"strings"

	"github.com/procrastivity/clast/internal/journal"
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
// Forge refs are linked as WriteHuman links them (retroplumbing.RefLinker,
// one per page): a digest item with the refs of the sessions it names,
// a review row with its session's refs, and At a glance and Carry-over
// with the refs of every session in the window. Each section's link
// reference definitions close it: At a glance's before its "---" rule,
// a project's after its breadcrumbs, Carry-over's after its bullets. A
// page whose sessions have no refs is unchanged.
//
// Blocks are separated by exactly one blank line, and the page ends
// with one newline.
//
// Each of notices that is not "" follows the Hidden notice as its own
// block (the failure footer).
func WriteRollupHuman(w io.Writer, doc Document, d Digests, r Rollup, mode AgentSessions, notices ...string) error {
	singleDay := doc.WindowStart == doc.Day
	linker := retroplumbing.NewRefLinker()
	byID, all := windowRefs(doc)

	// At a glance comes first on the page, so it is linked first: the
	// linker qualifies a label only when a later section reuses it for
	// another URL.
	var glance []string
	if len(r.Glance) > 0 {
		glance = append(glance, "## At a glance", bulletList(linkEach(linker, r.Glance, all)))
		glance = appendDefs(glance, linker)
		glance = append(glance, "---")
	}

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
		link := func(text string, ids ...string) string {
			var refs []journal.Ref
			for _, id := range ids {
				refs = append(refs, byID[g.GroupKey][id]...)
			}
			return linker.Link(text, refs)
		}
		body = append(body, "## "+heading)
		for _, day := range days {
			if !singleDay {
				body = append(body, "**"+retroplumbing.DayLabel(day.Day)+"**")
			}
			list, agent := digestList(day.Items, link)
			marked = marked || agent
			body = append(body, list)
		}
		if len(reviews) > 0 {
			table, agent := reviewTable(reviews, link)
			marked = marked || agent
			body = append(body, "**Reviews**", table)
		}
		if len(g.Breadcrumbs) > 0 {
			body = append(body, "**Breadcrumbs**", retroplumbing.BreadcrumbList(g.Breadcrumbs, singleDay))
		}
		body = appendDefs(body, linker)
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
	blocks = append(blocks, glance...)
	if len(body) == 0 {
		body = append(body, "Nothing happened in this window.")
	}
	blocks = append(blocks, body...)
	if len(r.CarryOver) > 0 {
		blocks = append(blocks, "---", "## Carry-over", bulletList(linkEach(linker, r.CarryOver, all)))
		blocks = appendDefs(blocks, linker)
	}
	if footer := retroplumbing.NoiseFooter(doc.NoiseTally()); footer != "" {
		blocks = append(blocks, footer)
	}
	for _, n := range doc.HumanDoc(mode).Notices {
		if n != "" {
			blocks = append(blocks, n)
		}
	}

	for _, n := range notices {
		if n != "" {
			blocks = append(blocks, n)
		}
	}

	_, err := io.WriteString(w, strings.Join(blocks, "\n\n")+"\n")
	return err
}

// windowRefs returns the forge refs of doc's sessions: per group (by
// GroupKey), each session's refs by its short id (the ids digest items
// and review rows carry), and every session's refs together.
func windowRefs(doc Document) (byID map[string]map[string][]journal.Ref, all []journal.Ref) {
	byID = map[string]map[string][]journal.Ref{}
	for _, g := range doc.Groups {
		ids := map[string][]journal.Ref{}
		for _, row := range g.Sessions {
			refs := row.Item.Session.Refs
			if len(refs) == 0 {
				continue
			}
			id := retroplumbing.ShortID(row.Item.Key)
			ids[id] = append(ids[id], refs...)
			all = append(all, refs...)
		}
		byID[g.GroupKey] = ids
	}
	return byID, all
}

// linkEach links each of items with refs.
func linkEach(linker *retroplumbing.RefLinker, items []string, refs []journal.Ref) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = linker.Link(it, refs)
	}
	return out
}

// appendDefs appends the linker's pending definitions to blocks as one
// block, when there are any.
func appendDefs(blocks []string, linker *retroplumbing.RefLinker) []string {
	if defs := linker.Block(); defs != "" {
		return append(blocks, defs)
	}
	return blocks
}

// digestList renders a day's digest items, one bullet each: "🤖 " for
// an agent item, the text's first line, and the item's session ids in
// an HTML comment; the text's later lines nest under the bullet. A
// several-line text (an old-format summary kept verbatim, such as
// "- **Shipped:** …\n- **Open:** …") loses the list marker of its first
// line, which the bullet replaces, so the page never shows "- - ".
// agent reports whether any item has the marker. link links an item's
// text with the refs of the sessions it names.
func digestList(items []DigestItem, link func(text string, ids ...string) string) (list string, agent bool) {
	lines := make([]string, 0, len(items))
	for _, it := range items {
		first, rest, multi := strings.Cut(strings.TrimSpace(link(it.Text, it.Sessions...)), "\n")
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
// row has the marker. link links a headline with its session's refs.
func reviewTable(rows []ReviewRow, link func(text string, ids ...string) string) (table string, agent bool) {
	lines := []string{"| Day | Review |", "|---|---|"}
	for _, r := range rows {
		cell := link(strings.ReplaceAll(oneLine(r.Headline), "|", `\|`), r.Session)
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
