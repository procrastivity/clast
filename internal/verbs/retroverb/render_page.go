package retroverb

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/procrastivity/clast/internal/forge"
	retroplumbing "github.com/procrastivity/clast/internal/verbs/retro"
)

// Page is what WritePage draws beside the document.
type Page struct {
	Work Work
	// Labels are the words beside a ref (BuildLabels). A ref with none
	// shows its item's Topic.
	Labels map[forge.Key]Label
	// Facts are the ones Work was built with. They say which project an id
	// in At a glance is in.
	Facts Facts
	// Glance and Carry are the window pass's sections, nil for none.
	Glance []string
	Carry  []CarryItem
	// Notices are the last lines of the page, one block each.
	Notices []string
}

// WritePage renders the human page of `clast retro`, with or without
// --rollup: they differ only in what Page holds.
//
//   - "# Retro: <start> to <end>" ("# Retro: <day>" for a single day),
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
// use the refs of the project they name. Each section's definitions close
// it.
//
// Blocks are separated by exactly one blank line, and the page ends with
// one newline.
func WritePage(w io.Writer, doc Document, p Page) error {
	singleDay := doc.WindowStart == doc.Day
	r := &pageWriter{labels: p.Labels, linker: retroplumbing.NewRefLinker()}

	// At a glance comes first on the page, so it is linked first: the
	// linker qualifies a label only when a later section reuses it for
	// another URL.
	var glance []string
	if len(p.Glance) > 0 {
		glance = append(glance, "## At a glance", r.glance(doc, p))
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
				lines = append(lines, r.item(it, "", false)...)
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
	blocks = append(blocks, glance...)
	blocks = append(blocks, body...)
	if len(p.Carry) > 0 {
		var lines []string
		for _, c := range p.Carry {
			item := r.item(c.Item, "", false)
			if c.Project != "" {
				name := " (" + escapeMarkdown(c.Project) + ")"
				if c.Project == unprojectedLabel {
					name = " " + unprojectedLabel
				}
				item[0] += name
			}
			lines = append(lines, item...)
		}
		blocks = append(blocks, "---", "## Carry-over", strings.Join(lines, "\n"))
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

// pageWriter holds one page's labels and link state.
type pageWriter struct {
	labels map[forge.Key]Label
	linker *retroplumbing.RefLinker
}

// item renders it as list lines at indent. The heading line holds only
// what names the work; every note is a bullet under it. The heading is
// bold at the top level.
//
// underTopic is set for the refs under a session's topic: they are that
// session's, and the topic's note already carries its id.
func (r *pageWriter) item(it *WorkItem, indent string, underTopic bool) []string {
	if it.Text != "" {
		n := it.Notes[0]
		first, rest, _ := strings.Cut(it.Text+"\n"+n.Text, "\n")
		line := indent + "- " + r.linker.Link(first, n.refs) + comment(n.Session)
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
		head += " (" + rangeParts(it.More, r.link) + ")"
	}
	lines := []string{indent + "- " + head}

	below := indent + "  "
	for _, n := range it.Notes {
		id := comment(n.Session)
		if underTopic {
			id = ""
		}
		if n.Text == "" {
			lines[0] += id
		} else {
			lines = append(lines, below+"- "+r.linker.Link(oneLine(n.Text), n.refs)+id)
		}
		lines = append(lines, openLines(n.Open, indent)...)
	}
	for _, sub := range it.Items {
		lines = append(lines, r.item(sub, below, it.Ref == nil)...)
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

// glance renders the At a glance bullets. Each links the ids of the
// project it starts with, and names it as the page's heading does.
func (r *pageWriter) glance(doc Document, p Page) string {
	lines := make([]string, len(p.Glance))
	for i, bullet := range p.Glance {
		if name, text, refs, ok := p.Facts.glanceProject(doc, bullet); ok {
			lines[i] = "- **" + escapeMarkdown(name) + ":** " + r.linker.Link(text, refs)
		} else {
			lines[i] = "- " + r.linker.Link(bullet, doc.refs())
		}
	}
	return strings.Join(lines, "\n")
}

// reviewTable renders review rows as a Markdown table. The issue is bold,
// or what stands in the MR cell when there is no issue.
func (r *pageWriter) reviewTable(rows []ReviewRow) string {
	lines := []string{"| Day | Issue | MR | State | Notes |", "|---|---|---|---|---|"}
	for _, row := range rows {
		issues := make([]string, len(row.Issues))
		for i, ref := range row.Issues {
			issues[i] = "**" + r.named(ref, "") + "**"
		}
		mr := r.requestCell(row)
		if len(issues) == 0 {
			mr = "**" + mr + "**"
		}
		notes := r.linker.Link(strings.ReplaceAll(oneLine(row.Note), "|", `\|`), row.refs)
		if len(row.Others) > 0 {
			notes = strings.TrimSpace(notes + " (also " + rangeParts(row.Others, r.link) + ")")
		}
		lines = append(lines, fmt.Sprintf("| %s | %s | %s | %s | %s |",
			retroplumbing.DayLabel(row.Day), strings.Join(issues, "<br>"), mr, stateCell(row.State), notes))
	}
	return strings.Join(lines, "\n")
}

// requestCell names what a review was of: its requests with their titles,
// or its topic. Requests with no title share the topic.
func (r *pageWriter) requestCell(row ReviewRow) string {
	topic := escapeMarkdown(row.Topic)
	switch n := len(row.Requests); {
	case n == 0:
		return topic
	case n == 1:
		return r.named(row.Requests[0], row.Topic)
	case n > maxListedRefs || slices.ContainsFunc(row.Requests, func(ref WorkRef) bool { _, ok := r.labels[ref.Key]; return !ok }):
		return topic + " (" + rangeParts(row.Requests, r.link) + ")"
	}
	cells := make([]string, len(row.Requests))
	for i, ref := range row.Requests {
		cells[i] = r.named(ref, "")
	}
	return strings.Join(cells, "<br>")
}

func (r *pageWriter) link(ref WorkRef) string { return r.linker.LinkAs(ref.ID, ref.URL) }

// named is a linked ref with its words, as a table cell has it: a request
// beside its issue.
func (r *pageWriter) named(ref WorkRef, topic string) string {
	words := r.words(&WorkItem{Ref: &ref, Topic: topic}, true)
	return strings.TrimSpace(r.link(ref) + " " + words)
}

// stateCell is a review's verdict in the table: None, Comment, Changes or
// Approved, or blank when the card names none.
func stateCell(state string) string {
	if state == "" {
		return ""
	}
	return strings.ToUpper(state[:1]) + state[1:]
}

// comment is a session's id in an HTML comment, for the end of a line, or
// "" for a note of no one session.
func comment(session string) string {
	if session == "" {
		return ""
	}
	return " <!-- " + session + " -->"
}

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

// appendDefs appends the linker's pending definitions to blocks as one
// block, when there are any.
func appendDefs(blocks []string, linker *retroplumbing.RefLinker) []string {
	if defs := linker.Block(); defs != "" {
		return append(blocks, defs)
	}
	return blocks
}
