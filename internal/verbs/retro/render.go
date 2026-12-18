package retro

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/procrastivity/clast/internal/journal"
)

// HumanDoc is what the human (Markdown) renderer draws: a retro window,
// grouped by project, with an optional note for each session. Plumbing
// retro builds one from its Result (Result.HumanDoc: the note is the
// entry body); retroverb builds one from its folded Document (the note is
// the summary). One renderer keeps the two verbs' layouts the same.
type HumanDoc struct {
	Day               journal.Day
	WindowStart       journal.Day
	Groups            []HumanGroup
	GlobalBreadcrumbs []journal.BreadcrumbEntry

	// Legend, when not "", is a line under the "# Retro:" heading that
	// explains a marker the bullets use.
	Legend string
	// Notices are lines after the noise footer, one block each — what
	// the caller left out on purpose, beyond noise.
	Notices []string
	// LinkRefs links the forge refs each session's bullet and note name
	// (RefLinker, with the session's journal.Session.Refs), with the
	// definitions at the end of the project's section. Plumbing retro
	// leaves it off: its notes are whole entry bodies.
	LinkRefs bool
}

// HumanGroup is one project's part of a HumanDoc. Notes maps a session's
// DirName to the text shown under its bullet; a session with no note
// shows only its bullet. Titles maps a session's DirName to its bullet
// text, in place of its entry title or state; a session with no title
// there gets the default.
type HumanGroup struct {
	Slug        string
	Sessions    []SessionRow
	Notes       map[string]string
	Titles      map[string]string
	Breadcrumbs []journal.BreadcrumbEntry
}

// HumanDoc returns r as the human renderer's input, with each curated
// session's entry body as its note.
func (r Result) HumanDoc() HumanDoc {
	groups := make([]HumanGroup, len(r.Groups))
	for i, g := range r.Groups {
		notes := make(map[string]string, len(g.Entries))
		for _, e := range g.Entries {
			notes[e.Item.Key.DirName()] = e.Entry.Body
		}
		groups[i] = HumanGroup{Slug: g.Slug, Sessions: g.Sessions, Notes: notes, Breadcrumbs: g.Breadcrumbs}
	}
	return HumanDoc{Day: r.Day, WindowStart: r.WindowStart, Groups: groups, GlobalBreadcrumbs: r.GlobalBreadcrumbs}
}

// UnprojectedHeading is the heading of the no-project group.
const UnprojectedHeading = "(no project)"

// WriteHuman renders d as a Markdown document, project → day → session:
//
//   - a "## <project>" heading per group, in d's group order;
//   - inside it, a bold day label ("**Tue Nov 17**") per day that has a
//     listed session, oldest first — left out when the window is a single
//     day;
//   - under each day, one list: a bullet per session (its Titles text,
//     else its entry title, else its state) that ends with the short
//     session id in an HTML comment, and the session's note, trimmed,
//     nested under it. A Titles text of several lines puts its first
//     line on the bullet and nests the rest before the note;
//   - the project's breadcrumbs, after its days, under "**Breadcrumbs**";
//   - with LinkRefs, the link reference definitions the project's
//     bullets and notes used (RefLinker), last in its section. A session
//     with no refs links nothing, and a section with no link has no
//     definitions block.
//
// A Legend line follows the "# Retro:" heading. Global breadcrumbs follow
// every group. Noise sessions are not listed: a line counts them by
// reason, and the Notices follow it. Blocks are separated by exactly one
// blank line, and the document ends with one newline. No byte promise
// for human output.
func WriteHuman(w io.Writer, d HumanDoc) error {
	singleDay := d.WindowStart == d.Day

	var blocks []string
	if singleDay {
		blocks = append(blocks, fmt.Sprintf("# Retro: %s", d.Day))
	} else {
		blocks = append(blocks, fmt.Sprintf("# Retro: %s to %s", d.WindowStart, d.Day))
	}
	if d.Legend != "" {
		blocks = append(blocks, d.Legend)
	}

	var linker *RefLinker
	if d.LinkRefs {
		linker = NewRefLinker()
	}

	var all []SessionRow
	listed := false
	for _, g := range d.Groups {
		all = append(all, g.Sessions...)
		var rows []SessionRow
		for _, r := range g.Sessions {
			if !r.Noise() {
				rows = append(rows, r)
			}
		}
		if len(rows) == 0 && len(g.Breadcrumbs) == 0 {
			continue
		}
		listed = true

		heading := displaySlug(g.Slug)
		if heading == "" {
			heading = UnprojectedHeading
		}
		blocks = append(blocks, "## "+heading)

		if singleDay {
			if len(rows) > 0 {
				blocks = append(blocks, sessionList(rows, g, linker))
			}
		} else {
			for _, day := range byDay(rows) {
				blocks = append(blocks, "**"+DayLabel(day[0].Day)+"**", sessionList(day, g, linker))
			}
		}

		if len(g.Breadcrumbs) > 0 {
			blocks = append(blocks, "**Breadcrumbs**", BreadcrumbList(g.Breadcrumbs, singleDay))
		}
		if defs := linker.Block(); defs != "" {
			blocks = append(blocks, defs)
		}
	}

	if len(d.GlobalBreadcrumbs) > 0 {
		listed = true
		blocks = append(blocks, "## Global breadcrumbs", BreadcrumbList(d.GlobalBreadcrumbs, singleDay))
	}

	if !listed {
		blocks = append(blocks, "Nothing happened in this window.")
	}
	if footer := NoiseFooter(TallyNoise(all)); footer != "" {
		blocks = append(blocks, footer)
	}
	for _, n := range d.Notices {
		if n != "" {
			blocks = append(blocks, n)
		}
	}

	_, err := io.WriteString(w, strings.Join(blocks, "\n\n")+"\n")
	return err
}

// byDay splits rows (oldest first) into one slice per day, days
// ascending.
func byDay(rows []SessionRow) [][]SessionRow {
	index := map[journal.Day]int{}
	var days [][]SessionRow
	for _, r := range rows {
		i, ok := index[r.Day]
		if !ok {
			i = len(days)
			index[r.Day] = i
			days = append(days, nil)
		}
		days[i] = append(days[i], r)
	}
	sort.SliceStable(days, func(i, j int) bool { return days[i][0].Day < days[j][0].Day })
	return days
}

// DayLabel renders a day bucket as "Mon Jan 2" — a weekday reads better
// than an ISO date in a retro. An unparseable day renders as-is.
func DayLabel(d journal.Day) string {
	t, err := time.Parse("2006-01-02", string(d))
	if err != nil {
		return string(d)
	}
	return t.Format("Mon Jan 2")
}

// sessionList renders one bullet per row (g's Titles text or the row's
// own title), each with the rest of a several-line title and then its
// note nested under it. linker (nil: no links) links the refs of each
// row's session in its bullet and nested text.
func sessionList(rows []SessionRow, g HumanGroup, linker *RefLinker) string {
	lines := make([]string, 0, len(rows))
	for _, r := range rows {
		key := r.Item.Key.DirName()
		refs := r.Item.Session.Refs
		title, rest, _ := strings.Cut(strings.TrimSpace(g.Titles[key]), "\n")
		title = linker.Link(sessionTitle(r, strings.TrimSpace(title)), refs)
		line := fmt.Sprintf("- %s <!-- %s -->", title, ShortID(r.Item.Key))
		if note := indentNote(linker.Link(rest+"\n"+g.Notes[key], refs)); note != "" {
			line += "\n" + note
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// sessionTitle is a row's bullet text: title when it is not "", else the
// entry title when the session is curated and has one, else its state in
// parentheses ("(captured)"), with stale marked either way (M7).
func sessionTitle(r SessionRow, title string) string {
	if title == "" && r.Item.State() == journal.StateCurated {
		title = r.Title
	}
	if title != "" {
		if r.Item.Stale() {
			return title + " (stale)"
		}
		return title
	}
	s := string(r.Item.State())
	if r.Item.Stale() {
		s += ", stale"
	}
	return "(" + s + ")"
}

// ShortID is a session's short display id: the harness, a dash, and the
// first 8 characters of the native id ("claude-dedce2b0").
func ShortID(key journal.SessionKey) string {
	id := key.NativeID
	if len(id) > 8 {
		id = id[:8]
	}
	return key.Harness + "-" + id
}

// indentNote trims note and indents every non-blank line by two spaces,
// so Markdown nests it under a list bullet. Runs of blank lines collapse
// to one, and blank lines carry no trailing spaces.
func indentNote(note string) string {
	note = strings.TrimSpace(note)
	if note == "" {
		return ""
	}
	var out []string
	blank := false
	for _, line := range strings.Split(note, "\n") {
		line = strings.TrimRight(line, " \t\r")
		if line == "" {
			blank = true
			continue
		}
		if blank {
			out = append(out, "")
			blank = false
		}
		out = append(out, "  "+line)
	}
	return strings.Join(out, "\n")
}

// BreadcrumbList renders breadcrumbs as one list: local time, prefixed
// with the day label when the window spans several days.
func BreadcrumbList(crumbs []journal.BreadcrumbEntry, singleDay bool) string {
	layout := "Mon Jan 2 15:04"
	if singleDay {
		layout = "15:04"
	}
	lines := make([]string, len(crumbs))
	for i, c := range crumbs {
		lines[i] = fmt.Sprintf("- %s  %s", c.At.Local().Format(layout), c.Text)
	}
	return strings.Join(lines, "\n")
}

// NoiseFooter is the "Not listed: …" line for t, or "" when there is no
// noise.
func NoiseFooter(t NoiseTally) string {
	if t.Total == 0 {
		return ""
	}
	noun := "sessions"
	if t.Total == 1 {
		noun = "session"
	}
	parts := make([]string, len(t.ByReason))
	for i, rc := range t.ByReason {
		parts[i] = fmt.Sprintf("%d %s", rc.Count, rc.Reason)
	}
	return fmt.Sprintf("Not listed: %d %s with no real work (%s)", t.Total, noun, strings.Join(parts, ", "))
}
