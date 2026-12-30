package retroverb_test

import (
	"strings"
	"testing"
	"time"

	"github.com/procrastivity/clast/internal/entry"
	"github.com/procrastivity/clast/internal/journal"
	retroplumbing "github.com/procrastivity/clast/internal/verbs/retro"
	"github.com/procrastivity/clast/internal/verbs/retroverb"
)

// cardSession is one curated session for the card-rendering tests: an
// 8-character native id (so the short id is the whole id), its day, its
// entry title, a deterministic noise reason ("" for real work), and the
// summary the stub model "returned" for it ("" for none).
type cardSession struct {
	id, title, noise, summary string
	day                       journal.Day
}

// cardResult builds a Result with one group per slug, each session a
// curated one with an entry body, in the given order.
func cardResult(day, start journal.Day, groups map[string][]cardSession, order ...string) (retroplumbing.Result, map[string]string) {
	summaries := map[string]string{}
	result := retroplumbing.Result{Day: day, WindowStart: start}
	for _, slug := range order {
		g := retroplumbing.ProjectGroup{Slug: slug}
		for _, s := range groups[slug] {
			d := s.day
			if d == "" {
				d = day
			}
			item := journal.WalkItem{
				Key: journal.SessionKey{Harness: "claude", NativeID: s.id},
				Session: journal.Session{
					Harness: "claude", SessionID: s.id,
					StartedAt: time.Date(2026, 9, 11, 9, 0, 0, 0, time.UTC),
					Counts:    journal.SessionCounts{User: 3, Assistant: 4},
				},
				CurationPresent: true,
				Curation:        journal.Curation{State: journal.StateCurated},
			}
			facts := retroplumbing.SessionFacts{NoiseReason: s.noise}
			g.Sessions = append(g.Sessions, retroplumbing.SessionRow{Item: item, Day: d, Title: s.title, SessionFacts: facts})
			g.Entries = append(g.Entries, retroplumbing.EntryRow{
				Item: item, Day: d, SessionFacts: facts,
				Entry: entry.Entry{Frontmatter: entry.Frontmatter{Title: s.title}, Body: "the full entry body"},
			})
			if s.summary != "" {
				summaries[item.Key.DirName()] = s.summary
			}
		}
		result.Groups = append(result.Groups, g)
	}
	return result, summaries
}

func renderMode(t *testing.T, doc retroverb.Document, mode retroverb.AgentSessions) string {
	t.Helper()
	var b strings.Builder
	page := retroverb.Page{Work: retroverb.BuildWork(doc, mode, retroverb.Facts{}, false)}
	if err := retroverb.WritePage(&b, doc, page); err != nil {
		t.Fatalf("WritePage: %v", err)
	}
	out := b.String()
	if strings.Contains(out, "\n\n\n") {
		t.Errorf("output has a run of blank lines:\n%s", out)
	}
	if strings.Contains(out, "the full entry body") {
		t.Errorf("output carries a full entry body:\n%s", out)
	}
	return out
}

// mixedDriverDoc is one single-day window with one session per card
// shape: human (with an Open line), mixed (two-line headline), agent
// (with Open lines), old format, judged noise, and an interrupted
// session (deterministic noise, never summarized).
func mixedDriverDoc() retroverb.Document {
	day := journal.Day("2026-09-11")
	result, summaries := cardResult(day, day, map[string][]cardSession{
		"widget": {
			{id: "human-01", title: "human title", summary: "Driver: human\nKind: work\n**#12:** fixed the cutoff bug.\nOpen: release it"},
			{id: "mixed-01", title: "mixed title", summary: "Driver: mixed\nKind: review\n**!5:** reworked the fold,\nthen the renderer followed."},
			{id: "agent-01", title: "agent title", summary: "Driver: agent\nKind: work\n**#61:** built the pages.\nOpen: docs pass\nOpen: second reviewer"},
			{id: "old-0001", title: "old title", summary: "- **Shipped:** the cache\n- **Open:** docs"},
			{id: "noise-01", title: "noise title", summary: "Driver: human\nKind: noise\nA warm-up only."},
			{id: "intr-001", title: "interrupted title", noise: retroplumbing.NoiseInterrupted},
		},
	}, "widget")
	return retroverb.Fold(result, summaries)
}

// TestWritePage_Line_CardsPerDriver confirms the default rendering per
// card: a human or mixed card's headline replaces the title (a second
// headline line nests), Open lines are not shown, an agent card is one
// "🤖 <headline>" bullet with the legend under the heading, an old-format
// summary keeps the title bullet with the summary nested, and a judged
// noise card is left out and counted last in the footer.
func TestWritePage_Line_CardsPerDriver(t *testing.T) {
	got := renderMode(t, mixedDriverDoc(), retroverb.AgentSessionsLine)
	want := "# Retro: 2026-09-11\n\n" +
		"🤖 = mostly agent-run (agents built it; the user planned or reviewed).\n\n" +
		"## widget\n\n" +
		"- **#12:** fixed the cutoff bug. <!-- claude-human-01 -->\n" +
		"- **!5:** reworked the fold, <!-- claude-mixed-01 -->\n" +
		"  then the renderer followed.\n" +
		"- 🤖 **#61:** built the pages. <!-- claude-agent-01 -->\n" +
		"- old title <!-- claude-old-0001 -->\n" +
		"  - **Shipped:** the cache\n" +
		"  - **Open:** docs\n\n" +
		"Not listed: 2 sessions with no real work (1 interrupted, 1 judged noise)\n"
	if got != want {
		t.Errorf("line =\n%s\nwant\n%s", got, want)
	}
}

// TestWritePage_Hide_AgentLeftOutAndCounted confirms --agent-sessions
// hide: the agent session is gone (and so is the legend), and a Hidden
// line follows the noise footer.
func TestWritePage_Hide_AgentLeftOutAndCounted(t *testing.T) {
	got := renderMode(t, mixedDriverDoc(), retroverb.AgentSessionsHide)
	want := "# Retro: 2026-09-11\n\n" +
		"## widget\n\n" +
		"- **#12:** fixed the cutoff bug. <!-- claude-human-01 -->\n" +
		"- **!5:** reworked the fold, <!-- claude-mixed-01 -->\n" +
		"  then the renderer followed.\n" +
		"- old title <!-- claude-old-0001 -->\n" +
		"  - **Shipped:** the cache\n" +
		"  - **Open:** docs\n\n" +
		"Not listed: 2 sessions with no real work (1 interrupted, 1 judged noise)\n\n" +
		"Hidden: 1 agent-run session (--agent-sessions line to show)\n"
	if got != want {
		t.Errorf("hide =\n%s\nwant\n%s", got, want)
	}
}

// TestWritePage_Full_AgentPlusOpen confirms --agent-sessions full: the
// agent session keeps its 🤖 bullet (and the legend) and nests its Open
// lines; the human card's Open line stays hidden.
func TestWritePage_Full_AgentPlusOpen(t *testing.T) {
	got := renderMode(t, mixedDriverDoc(), retroverb.AgentSessionsFull)
	want := "# Retro: 2026-09-11\n\n" +
		"🤖 = mostly agent-run (agents built it; the user planned or reviewed).\n\n" +
		"## widget\n\n" +
		"- **#12:** fixed the cutoff bug. <!-- claude-human-01 -->\n" +
		"- **!5:** reworked the fold, <!-- claude-mixed-01 -->\n" +
		"  then the renderer followed.\n" +
		"- 🤖 **#61:** built the pages. <!-- claude-agent-01 -->\n" +
		"  - Open: docs pass\n" +
		"  - Open: second reviewer\n" +
		"- old title <!-- claude-old-0001 -->\n" +
		"  - **Shipped:** the cache\n" +
		"  - **Open:** docs\n\n" +
		"Not listed: 2 sessions with no real work (1 interrupted, 1 judged noise)\n"
	if got != want {
		t.Errorf("full =\n%s\nwant\n%s", got, want)
	}
}

// TestWritePage_Full_MultiLineAgentHeadline confirms a full-mode agent
// card nests its later headline lines before its Open lines.
func TestWritePage_Full_MultiLineAgentHeadline(t *testing.T) {
	day := journal.Day("2026-09-11")
	result, summaries := cardResult(day, day, map[string][]cardSession{
		"widget": {{id: "agent-01", title: "t", summary: "Driver: agent\nKind: work\nfirst line\nsecond line\nOpen: follow up"}},
	}, "widget")
	got := renderMode(t, retroverb.Fold(result, summaries), retroverb.AgentSessionsFull)
	want := "# Retro: 2026-09-11\n\n🤖 = mostly agent-run (agents built it; the user planned or reviewed).\n\n## widget\n\n" +
		"- 🤖 first line <!-- claude-agent-01 -->\n" +
		"  second line\n" +
		"  - Open: follow up\n"
	if got != want {
		t.Errorf("full =\n%s\nwant\n%s", got, want)
	}
}

// TestWritePage_Legend_AbsentWithoutAgentLine confirms the 🤖 legend is
// only printed when a 🤖 bullet is: not for human-only cards, and not
// for an agent card that is judged noise.
func TestWritePage_Legend_AbsentWithoutAgentLine(t *testing.T) {
	day := journal.Day("2026-09-11")
	result, summaries := cardResult(day, day, map[string][]cardSession{
		"widget": {
			{id: "human-01", title: "t", summary: "Driver: human\nKind: work\nheadline"},
			{id: "agent-01", title: "t", summary: "Driver: agent\nKind: noise\nnothing happened"},
		},
	}, "widget")
	got := renderMode(t, retroverb.Fold(result, summaries), retroverb.AgentSessionsLine)
	if strings.Contains(got, "🤖") {
		t.Errorf("output has a 🤖 with no agent line shown:\n%s", got)
	}
	if !strings.Contains(got, "(1 judged noise)") {
		t.Errorf("output does not count the judged-noise agent card:\n%s", got)
	}
}

// TestWritePage_EmptyGroupAndDaySuppressed confirms a group or day left
// with no session after hiding or judged noise gets no heading or day
// label, in a multi-day window.
func TestWritePage_EmptyGroupAndDaySuppressed(t *testing.T) {
	mon, tue := journal.Day("2026-11-16"), journal.Day("2026-11-17")
	result, summaries := cardResult(tue, mon, map[string][]cardSession{
		"agents": {{id: "agent-01", title: "t", day: mon, summary: "Driver: agent\nKind: work\nagent work"}},
		"quiet":  {{id: "noise-01", title: "t", day: mon, summary: "Driver: human\nKind: noise\nwarm-up"}},
		"widget": {
			{id: "agent-02", title: "t", day: mon, summary: "Driver: agent\nKind: work\nmonday agent work"},
			{id: "human-01", title: "t", day: tue, summary: "Driver: human\nKind: work\ntuesday work"},
		},
	}, "agents", "quiet", "widget")
	doc := retroverb.Fold(result, summaries)

	got := renderMode(t, doc, retroverb.AgentSessionsHide)
	want := "# Retro: 2026-11-16 to 2026-11-17\n\n" +
		"## widget\n\n" +
		"**Tue Nov 17**\n\n" +
		"- tuesday work <!-- claude-human-01 -->\n\n" +
		"Not listed: 1 session with no real work (1 judged noise)\n\n" +
		"Hidden: 2 agent-run sessions (--agent-sessions line to show)\n"
	if got != want {
		t.Errorf("hide =\n%s\nwant\n%s", got, want)
	}

	line := renderMode(t, doc, retroverb.AgentSessionsLine)
	for _, want := range []string{"## agents\n\n**Mon Nov 16**\n\n- 🤖 agent work", "**Mon Nov 16**\n\n- 🤖 monday agent work"} {
		if !strings.Contains(line, want) {
			t.Errorf("line output does not contain %q:\n%s", want, line)
		}
	}
	if strings.Contains(line, "## quiet") || strings.Contains(line, "Hidden:") {
		t.Errorf("line output lists the judged-noise-only group or a Hidden line:\n%s", line)
	}
}

// TestDocumentNoiseTally_CountsJudgedNoiseLast confirms the tally adds
// judged-noise cards after the deterministic reasons.
func TestDocumentNoiseTally_CountsJudgedNoiseLast(t *testing.T) {
	tally := mixedDriverDoc().NoiseTally()
	want := []retroplumbing.ReasonCount{
		{Reason: retroplumbing.NoiseInterrupted, Count: 1},
		{Reason: retroplumbing.NoiseJudged, Count: 1},
	}
	if tally.Total != 2 || len(tally.ByReason) != 2 || tally.ByReason[0] != want[0] || tally.ByReason[1] != want[1] {
		t.Errorf("NoiseTally = %+v, want 2: %+v", tally, want)
	}
}

func TestParseAgentSessions(t *testing.T) {
	for _, v := range []string{"line", "hide", "full"} {
		if got, err := retroverb.ParseAgentSessions(v); err != nil || string(got) != v {
			t.Errorf("ParseAgentSessions(%q) = %q, %v; want %q, nil", v, got, err, v)
		}
	}
	for _, v := range []string{"", "Line", "none"} {
		if _, err := retroverb.ParseAgentSessions(v); err == nil {
			t.Errorf("ParseAgentSessions(%q) = nil error, want one", v)
		}
	}
}
