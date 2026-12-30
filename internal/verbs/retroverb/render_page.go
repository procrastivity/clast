package retroverb

import (
	"fmt"
	"io"
	"strings"

	"github.com/procrastivity/clast/internal/forge"
	"github.com/procrastivity/clast/internal/journal"
	retroplumbing "github.com/procrastivity/clast/internal/verbs/retro"
)

// Page is what WritePage draws beside the document.
type Page struct {
	Work Work
	// Labels are the words beside a ref (BuildLabels). A ref with none
	// shows its item's Topic.
	Labels map[forge.Key]Label
	// Rollup holds the window pass's sections, the zero value for none.
	Rollup Rollup
	// Notices are the last lines of the page, one block each.
	Notices []string
}

// WritePage renders the human page of `clast retro`, with or without
// --rollup: they differ only in what Page holds.
//
//   - "# Retro: <start> to <end>" ("# Retro: <day>" for a single day),
//     then the 🤖 legend when the page has a 🤖;
//   - "## At a glance" with its bullets, then a "---" rule (when there is
//     a bullet);
//   - per group, in document order, a "## <project>" heading. For each
//     day with work, a bold day label (none in a single-day window) and
//     its list (writeItem). Then "**Reviews**" with a table, the group's
//     breadcrumbs, and the link definitions its section uses. A group
//     with none of these has no heading;
//   - the global breadcrumbs;
//   - a "---" rule and "## Carry-over" with its bullets (when it has any);
//   - the noise footer, the Hidden line (mode hide), and p.Notices.
//
// Each ref that heads an item is linked, and so are the refs that a
// session's own transcript proves in its note. At a glance and Carry-over
// use every session's refs. Each section's definitions close it.
//
// Blocks are separated by exactly one blank line, and the page ends with
// one newline.
func WritePage(w io.Writer, doc Document, p Page) error {
	singleDay := doc.WindowStart == doc.Day
	r := &pageWriter{labels: p.Labels, linker: retroplumbing.NewRefLinker()}
	var all []journal.Ref
	for _, g := range doc.Groups {
		for _, row := range g.Sessions {
			all = append(all, row.Item.Session.Refs...)
		}
	}

	// At a glance comes first on the page, so it is linked first: the
	// linker qualifies a label only when a later section reuses it for
	// another URL.
	var glance []string
	if len(p.Rollup.Glance) > 0 {
		glance = append(glance, "## At a glance", bulletList(linkEach(r.linker, p.Rollup.Glance, all)))
		glance = appendDefs(glance, r.linker)
		glance = append(glance, "---")
	}

	days := map[string][]DayWork{}
	for _, d := range p.Work.Days {
		days[d.GroupKey] = append(days[d.GroupKey], d)
	}
	var body []string
	for _, g := range doc.Groups {
		reviews := p.Work.Reviews[g.GroupKey]
		if len(days[g.GroupKey]) == 0 && len(reviews) == 0 && len(g.Breadcrumbs) == 0 {
			continue
		}
		heading := displaySlug(g.Slug)
		if heading == "" {
			heading = retroplumbing.UnprojectedHeading
		}
		body = append(body, "## "+heading)
		for _, d := range days[g.GroupKey] {
			if !singleDay {
				body = append(body, "**"+retroplumbing.DayLabel(d.Day)+"**")
			}
			var lines []string
			for _, it := range d.Items {
				lines = append(lines, r.item(it, "", false, false)...)
			}
			body = append(body, strings.Join(lines, "\n"))
		}
		if len(reviews) > 0 {
			body = append(body, "**Reviews**", r.reviewTable(reviews))
		}
		if len(g.Breadcrumbs) > 0 {
			body = append(body, "**Breadcrumbs**", retroplumbing.BreadcrumbList(g.Breadcrumbs, singleDay))
		}
		body = appendDefs(body, r.linker)
	}
	if len(doc.GlobalBreadcrumbs) > 0 {
		body = append(body, "## Global breadcrumbs", retroplumbing.BreadcrumbList(doc.GlobalBreadcrumbs, singleDay))
	}
	if len(body) == 0 {
		body = append(body, "Nothing happened in this window.")
	}

	title := fmt.Sprintf("# Retro: %s to %s", doc.WindowStart, doc.Day)
	if singleDay {
		title = fmt.Sprintf("# Retro: %s", doc.Day)
	}
	blocks := []string{title}
	if r.marked {
		blocks = append(blocks, agentLegend)
	}
	blocks = append(blocks, glance...)
	blocks = append(blocks, body...)
	if len(p.Rollup.CarryOver) > 0 {
		blocks = append(blocks, "---", "## Carry-over", bulletList(linkEach(r.linker, p.Rollup.CarryOver, all)))
		blocks = appendDefs(blocks, r.linker)
	}
	for _, n := range append([]string{retroplumbing.NoiseFooter(doc.NoiseTally()), hiddenNotice(p.Work.Hidden)}, p.Notices...) {
		if n != "" {
			blocks = append(blocks, n)
		}
	}
	_, err := io.WriteString(w, strings.Join(blocks, "\n\n")+"\n")
	return err
}

// pageWriter holds one page's link and legend state.
type pageWriter struct {
	labels map[forge.Key]Label
	linker *retroplumbing.RefLinker
	marked bool // a 🤖 is on the page
}

// robot returns the 🤖 marker when on, and notes that the page has one.
func (r *pageWriter) robot(on bool) string {
	if !on {
		return ""
	}
	r.marked = true
	return agentMarker
}

// item renders it as list lines at indent. The heading line holds only
// what names the work; every note is a bullet under it. The heading is
// bold at the top level. The 🤖 stands on the highest line whose sessions
// were all agent-run (marked: a line above has it).
//
// underTopic is set for the refs under a session's topic: they are that
// session's, and the topic's note already carries its id.
func (r *pageWriter) item(it *WorkItem, indent string, marked, underTopic bool) []string {
	robot := r.robot(!marked && it.AgentRun())
	marked = marked || robot != ""

	if it.Text != "" {
		n := it.Notes[0]
		first, rest, _ := strings.Cut(it.Text+"\n"+n.Text, "\n")
		line := indent + "- " + robot + r.linker.Link(first, n.refs) + comment(n.Session)
		lines := []string{line}
		if body := retroplumbing.IndentNote(r.linker.Link(rest, n.refs)); body != "" {
			lines = append(lines, body)
		}
		return append(lines, openLines(n.Open, indent)...)
	}

	var head string
	if it.Ref != nil {
		head = r.linker.LinkAs(it.Ref.ID, it.Ref.URL)
		if words := r.words(it, indent != "" && !underTopic); words != "" {
			head += " " + words
		}
	} else {
		head = escapeMarkdown(it.Topic)
	}
	if indent == "" {
		head = "**" + head + "**"
	}
	if w := reviewWord(it.Review, it.State); w != "" {
		head += " (" + w + ")"
	}
	if len(it.More) > 0 {
		head += " (" + rangeParts(it.More, func(ref WorkRef) string { return r.linker.LinkAs(ref.ID, ref.URL) }) + ")"
	}
	lines := []string{indent + "- " + robot + head}

	below := indent + "  "
	for _, n := range it.Notes {
		id := comment(n.Session)
		if underTopic {
			id = ""
		}
		mark := r.robot(!marked && n.Agent)
		if n.Text == "" {
			lines[0] += id
		} else {
			lines = append(lines, below+"- "+mark+r.linker.Link(oneLine(n.Text), n.refs)+id)
		}
		lines = append(lines, openLines(n.Open, indent)...)
	}
	for _, sub := range it.Items {
		lines = append(lines, r.item(sub, below, marked, it.Ref == nil)...)
	}
	return lines
}

// words are what stands beside a ref: its label, or its topic when the
// forge gave no title. A label that only repeats the issue's title is
// left out under that issue.
func (r *pageWriter) words(it *WorkItem, underIssue bool) string {
	l, ok := r.labels[it.Ref.Key]
	switch {
	case !ok:
		return escapeMarkdown(it.Topic)
	case l.Same && underIssue:
		return ""
	default:
		return escapeMarkdown(l.Text)
	}
}

// reviewTable renders review rows as a Markdown "Day | Review" table, "|"
// escaped, with 🤖 before an agent-run review.
func (r *pageWriter) reviewTable(rows []ReviewRow) string {
	lines := []string{"| Day | Review |", "|---|---|"}
	for _, row := range rows {
		cell := r.linker.Link(strings.ReplaceAll(oneLine(row.Headline), "|", `\|`), row.refs)
		lines = append(lines, fmt.Sprintf("| %s | %s%s |", retroplumbing.DayLabel(row.Day), r.robot(row.Agent), cell))
	}
	return strings.Join(lines, "\n")
}

// comment is a session's id in an HTML comment, for the end of a line.
func comment(session string) string { return " <!-- " + session + " -->" }

// openLines renders a card's Open items as bullets under a line at
// indent.
func openLines(open []string, indent string) []string {
	lines := make([]string, len(open))
	for i, o := range open {
		lines[i] = indent + "  - Open: " + o
	}
	return lines
}

// escapeMarkdown escapes the characters of s, a title or a topic, that
// would start Markdown or HTML. Code spans stay as written.
func escapeMarkdown(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		c := s[i]
		if c == '`' {
			if j := strings.IndexByte(s[i+1:], '`'); j > 0 {
				b.WriteString(s[i : i+j+2])
				i += j + 2
				continue
			}
		}
		switch c {
		case '\\', '`', '*', '[', ']', '<', '|':
			b.WriteByte('\\')
		case '_':
			// Inside a word an underscore is literal.
			if i == 0 || i+1 == len(s) || s[i-1] == ' ' || s[i+1] == ' ' {
				b.WriteByte('\\')
			}
		}
		b.WriteByte(c)
		i++
	}
	return b.String()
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

// bulletList renders items as a Markdown list, one "- <item>" each.
func bulletList(items []string) string {
	lines := make([]string, len(items))
	for i, it := range items {
		lines[i] = "- " + it
	}
	return strings.Join(lines, "\n")
}
