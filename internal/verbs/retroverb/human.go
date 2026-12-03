package retroverb

import (
	"fmt"
	"strings"

	retroplumbing "github.com/procrastivity/clast/internal/verbs/retro"
)

// AgentSessions is how the human document shows a session whose card
// says Driver agent (--agent-sessions). It never changes --json.
type AgentSessions string

const (
	// AgentSessionsLine (the default) shows an agent session as one
	// "🤖 <headline>" bullet, with no Open lines.
	AgentSessionsLine AgentSessions = "line"
	// AgentSessionsHide leaves agent sessions out and counts them in a
	// "Hidden: …" line after the noise footer.
	AgentSessionsHide AgentSessions = "hide"
	// AgentSessionsFull shows an agent session's "🤖 <headline>" bullet
	// and nests its Open lines under it.
	AgentSessionsFull AgentSessions = "full"
)

// ParseAgentSessions validates an --agent-sessions value. An unknown
// value is a plain (usage, exit 2) error.
func ParseAgentSessions(v string) (AgentSessions, error) {
	switch m := AgentSessions(v); m {
	case AgentSessionsLine, AgentSessionsHide, AgentSessionsFull:
		return m, nil
	}
	return "", fmt.Errorf("retro: invalid --agent-sessions %q: want line, hide, or full", v)
}

// agentMarker starts an agent session's bullet in line mode; agentLegend
// explains it under the "# Retro:" heading when at least one bullet uses
// it.
const (
	agentMarker = "🤖 "
	agentLegend = "🤖 = mostly agent-run (agents built it; the user planned or reviewed)."
)

// summaryFailedMark follows the title of a session whose summary request
// failed.
const summaryFailedMark = "(summary failed)"

// judgedNoise reports whether c is a new-format card whose Kind says the
// model judged the session no real work.
func judgedNoise(c Card) bool { return c.Structured && c.Kind == KindNoise }

// sessions returns g's session rows as the human document counts them: a
// copy, with NoiseReason set to retroplumbing.NoiseJudged on each
// session whose card is judged noise (a session the deterministic rule
// already calls noise keeps its own reason; it has no card).
func (g FoldedGroup) sessions() []retroplumbing.SessionRow {
	judged := map[string]bool{}
	for _, e := range g.Entries {
		if judgedNoise(e.Card) {
			judged[e.Item.Key.DirName()] = true
		}
	}
	rows := make([]retroplumbing.SessionRow, len(g.Sessions))
	for i, r := range g.Sessions {
		if !r.Noise() && judged[r.Item.Key.DirName()] {
			r.NoiseReason = retroplumbing.NoiseJudged
		}
		rows[i] = r
	}
	return rows
}

// NoiseTally counts the document's noise sessions by reason — the data
// for a "Not listed: N sessions with no real work (…)" footer: the
// deterministic reasons, as retroplumbing.Result.NoiseTally counts them
// for the result it folds, then the sessions whose card is judged noise.
func (d Document) NoiseTally() retroplumbing.NoiseTally {
	var rows []retroplumbing.SessionRow
	for _, g := range d.Groups {
		rows = append(rows, g.sessions()...)
	}
	return retroplumbing.TallyNoise(rows)
}

// HumanDoc returns d as plumbing retro's human renderer input, rendering
// each entry's summary card (flows/retro.md §4):
//
//   - an old-format summary (Card.Structured false): the session's title
//     bullet with the whole summary nested under it, as before cards;
//   - a human or mixed card: the headline in place of the title (a
//     several-line headline nests its later lines), Open lines not shown;
//   - an agent card, by mode: line puts "🤖 " before the headline; hide
//     leaves the session out and counts it in a "Hidden: …" notice; full
//     keeps the "🤖 " bullet and nests its Open lines as
//     "- Open: <item>";
//   - a session whose summary request failed: its title and
//     "(summary failed)", with no note;
//   - a judged-noise card (Kind noise): left out, counted in the noise
//     footer as "judged noise".
//
// Each shown bullet and nested text links the forge refs its session's
// transcript proved (LinkRefs; retroplumbing.RefLinker), with the
// definitions at the end of the project's section.
//
// The legend line explaining 🤖 is set only when a 🤖 bullet is shown.
// A group or day left with no session shows no heading (WriteHuman).
func (d Document) HumanDoc(mode AgentSessions) retroplumbing.HumanDoc {
	var hidden int
	var marked bool
	groups := make([]retroplumbing.HumanGroup, len(d.Groups))
	for i, g := range d.Groups {
		cards := make(map[string]FoldedEntry, len(g.Entries))
		for _, e := range g.Entries {
			cards[e.Item.Key.DirName()] = e
		}
		notes := map[string]string{}
		titles := map[string]string{}
		var rows []retroplumbing.SessionRow
		for _, r := range g.sessions() {
			key := r.Item.Key.DirName()
			e, ok := cards[key]
			if r.Noise() || !ok {
				rows = append(rows, r)
				continue
			}
			if e.SummaryFailed {
				title := r.Title
				if title == "" {
					title = e.Entry.Title
				}
				titles[key] = strings.TrimSpace(title + " " + summaryFailedMark)
				rows = append(rows, r)
				continue
			}
			c := e.Card
			if !c.Structured {
				notes[key] = e.Summary
				rows = append(rows, r)
				continue
			}
			headline := c.Headline
			if headline == "" {
				headline = r.Title
			}
			if c.Driver == DriverAgent {
				switch mode {
				case AgentSessionsHide:
					hidden++
					continue
				case AgentSessionsFull:
					notes[key] = openLines(c.Open)
					headline = agentMarker + headline
					marked = true
				default:
					headline = agentMarker + headline
					marked = true
				}
			}
			titles[key] = headline
			rows = append(rows, r)
		}
		groups[i] = retroplumbing.HumanGroup{Slug: g.Slug, Sessions: rows, Notes: notes, Titles: titles, Breadcrumbs: g.Breadcrumbs}
	}

	doc := retroplumbing.HumanDoc{Day: d.Day, WindowStart: d.WindowStart, Groups: groups, GlobalBreadcrumbs: d.GlobalBreadcrumbs, LinkRefs: true}
	if marked {
		doc.Legend = agentLegend
	}
	if hidden > 0 {
		noun := "sessions"
		if hidden == 1 {
			noun = "session"
		}
		doc.Notices = []string{fmt.Sprintf("Hidden: %d agent-run %s (--agent-sessions line to show)", hidden, noun)}
	}
	return doc
}

// openLines renders a card's Open items as a nested list, one
// "- Open: <item>" line each.
func openLines(open []string) string {
	lines := make([]string, len(open))
	for i, o := range open {
		lines[i] = "- Open: " + o
	}
	return strings.Join(lines, "\n")
}
