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
}

// HumanGroup is one project's part of a HumanDoc. Notes maps a session's
// DirName to the text shown under its bullet; a session with no note
// shows only its bullet.
type HumanGroup struct {
	Slug        string
	Sessions    []SessionRow
	Notes       map[string]string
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
//   - under each day, one list: a bullet per session (its entry title, or
//     its state when it has none) that ends with the short session id in
//     an HTML comment, and the session's note, trimmed, nested under it;
//   - the project's breadcrumbs, after its days, under "**Breadcrumbs**".
//
// Global breadcrumbs follow every group. Noise sessions are not listed: a
// last line counts them by reason. Blocks are separated by exactly one
// blank line, and the document ends with one newline. No byte promise
// (HANDOFF §8).
func WriteHuman(w io.Writer, d HumanDoc) error {
	singleDay := d.WindowStart == d.Day

	var blocks []string
	if singleDay {
		blocks = append(blocks, fmt.Sprintf("# Retro: %s", d.Day))
	} else {
		blocks = append(blocks, fmt.Sprintf("# Retro: %s to %s", d.WindowStart, d.Day))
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
				blocks = append(blocks, sessionList(rows, g.Notes))
			}
		} else {
			for _, day := range byDay(rows) {
				blocks = append(blocks, "**"+dayLabel(day[0].Day)+"**", sessionList(day, g.Notes))
			}
		}

		if len(g.Breadcrumbs) > 0 {
			blocks = append(blocks, "**Breadcrumbs**", breadcrumbList(g.Breadcrumbs, singleDay))
		}
	}

	if len(d.GlobalBreadcrumbs) > 0 {
		listed = true
		blocks = append(blocks, "## Global breadcrumbs", breadcrumbList(d.GlobalBreadcrumbs, singleDay))
	}

	if !listed {
		blocks = append(blocks, "Nothing happened in this window.")
	}
	if footer := noiseFooter(TallyNoise(all)); footer != "" {
		blocks = append(blocks, footer)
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

// dayLabel renders a day bucket as "Mon Jan 2" — a weekday reads better
// than an ISO date in a retro. An unparseable day renders as-is.
func dayLabel(d journal.Day) string {
	t, err := time.Parse("2006-01-02", string(d))
	if err != nil {
		return string(d)
	}
	return t.Format("Mon Jan 2")
}

// sessionList renders one bullet per row, each with its note nested
// under it.
func sessionList(rows []SessionRow, notes map[string]string) string {
	lines := make([]string, 0, len(rows))
	for _, r := range rows {
		line := fmt.Sprintf("- %s <!-- %s -->", sessionTitle(r), ShortID(r.Item.Key))
		if note := indentNote(notes[r.Item.Key.DirName()]); note != "" {
			line += "\n" + note
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// sessionTitle is a row's bullet text: the entry title when the session
// is curated and has one, else its state in parentheses ("(captured)"),
// with stale marked either way (M7).
func sessionTitle(r SessionRow) string {
	if r.Item.State() == journal.StateCurated && r.Title != "" {
		if r.Item.Stale() {
			return r.Title + " (stale)"
		}
		return r.Title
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

// breadcrumbList renders breadcrumbs as one list: local time, prefixed
// with the day label when the window spans several days.
func breadcrumbList(crumbs []journal.BreadcrumbEntry, singleDay bool) string {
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

// noiseFooter is the "Not listed: …" line for t, or "" when there is no
// noise.
func noiseFooter(t NoiseTally) string {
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
