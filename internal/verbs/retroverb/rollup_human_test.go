package retroverb_test

import (
	"strings"
	"testing"
	"time"

	"github.com/procrastivity/clast/internal/journal"
	retroplumbing "github.com/procrastivity/clast/internal/verbs/retro"
	"github.com/procrastivity/clast/internal/verbs/retroverb"
)

// rollupDoc is a folded document over start..day:
// gadget (reviews only), widget (work, a breadcrumb, and an interrupted
// session), zeta (only a judged-noise session: no heading), the
// no-project bucket, and a global breadcrumb. agent-01 is an agent card,
// so mode hide counts it.
func rollupDoc(start, day journal.Day) retroverb.Document {
	result, summaries := cardResult(day, start, map[string][]cardSession{
		"gadget": {{id: "ffff6666", title: "review", day: "2026-09-09", summary: "Driver: human\nKind: review\n**!5:** approved."}},
		"widget": {
			{id: "aaaa1111", title: "cutoff", day: start, summary: "Driver: human\nKind: work\n**#12:** fixed the cutoff bug."},
			{id: "agent-01", title: "cache", day: start, summary: "Driver: agent\nKind: work\n**Retro cache:** built it."},
			{id: "intr-001", title: "interrupted", day: start, noise: retroplumbing.NoiseInterrupted},
		},
		"zeta": {{id: "noise-01", title: "warm-up", day: day, summary: "Driver: human\nKind: noise\nA warm-up only."}},
		"-":    {{id: "eeee5555", title: "dotfiles", day: "2026-09-09", summary: "- **Shipped:** dotfiles"}},
	}, "gadget", "widget", "zeta", "-")
	doc := retroverb.Fold(result, summaries)
	at := time.Date(2026, 9, 10, 15, 4, 0, 0, time.Local)
	slug := "widget"
	doc.Groups[1].Breadcrumbs = []journal.BreadcrumbEntry{{Breadcrumb: journal.Breadcrumb{At: at, Slug: &slug, Text: "ask about the release"}}}
	doc.GlobalBreadcrumbs = []journal.BreadcrumbEntry{{Breadcrumb: journal.Breadcrumb{At: at, Text: "book the retro room"}}}
	return doc
}

// renderRollup draws doc as --rollup does, with r's sections.
func renderRollup(t *testing.T, doc retroverb.Document, r retroverb.Rollup, mode retroverb.AgentSessions) string {
	t.Helper()
	var b strings.Builder
	page := retroverb.Page{
		Work: retroverb.BuildWork(doc, mode, retroverb.Facts{}, true), Glance: r.Glance,
		Carry: retroverb.BuildCarryOver(doc, retroverb.Facts{}, r.CarryOver),
	}
	if err := retroverb.WritePage(&b, doc, page); err != nil {
		t.Fatalf("WritePage: %v", err)
	}
	out := b.String()
	if strings.Contains(out, "\n\n\n") || !strings.HasSuffix(out, "\n") || strings.HasSuffix(out, "\n\n") {
		t.Errorf("output has a run of blank lines or does not end in exactly one newline:\n%q", out)
	}
	return out
}

// TestWritePage_Rollup_MultiDay pins the multi-day roll-up page: title,
// At a glance and a rule, projects in group order with day
// labels, the review table, project and global breadcrumbs, a rule and
// Carry-over, then the noise footer. zeta has nothing to show and gets no
// heading.
func TestWritePage_Rollup_MultiDay(t *testing.T) {
	got := renderRollup(t, rollupDoc("2026-09-08", "2026-09-10"), retroverb.Rollup{
		Glance:    []string{"**widget:** #12 merged.", "**gadget:** 1 review."},
		CarryOver: []retroverb.CarryLine{{Project: "widget", Ref: "#12", Topic: "cutoff bug", Text: "Release it."}, {Text: "**Docs:** as written."}},
	}, retroverb.AgentSessionsLine)
	want := "# Retro: 2026-09-08 to 2026-09-10\n\n" +
		"## At a glance\n\n" +
		"- **widget:** #12 merged.\n" +
		"- **gadget:** 1 review.\n\n" +
		"---\n\n" +
		"## gadget\n\n" +
		"**Reviews**\n\n" +
		"| Day | Issue | MR | State | Notes |\n" +
		"|---|---|---|---|---|\n" +
		"| Wed Sep 9 |  | **review** |  | **!5:** approved. |\n\n" +
		"## widget\n\n" +
		"**Tue Sep 8**\n\n" +
		"- **#12:** fixed the cutoff bug. <!-- claude-aaaa1111 -->\n" +
		"- **Retro cache:** built it. <!-- claude-agent-01 -->\n\n" +
		"**Breadcrumbs**\n\n" +
		"- Thu Sep 10 15:04  ask about the release\n\n" +
		"## (no project)\n\n" +
		"**Wed Sep 9**\n\n" +
		"- dotfiles <!-- claude-eeee5555 -->\n" +
		"  - **Shipped:** dotfiles\n\n" +
		"## Global breadcrumbs\n\n" +
		"- Thu Sep 10 15:04  book the retro room\n\n" +
		"---\n\n" +
		"## Carry-over\n\n" +
		"- **#12 cutoff bug** (widget)\n  - Release it.\n- **Docs:** as written.\n\n" +
		"Not listed: 2 sessions with no real work (1 interrupted, 1 judged noise)\n"
	if got != want {
		t.Errorf("page =\n%s\nwant\n%s", got, want)
	}
}

// TestWritePage_Rollup_HideNotice confirms mode hide keeps the Hidden
// notice after the noise footer, and drops the empty
// sections with it.
func TestWritePage_Rollup_HideNotice(t *testing.T) {
	got := renderRollup(t, rollupDoc("2026-09-08", "2026-09-10"), retroverb.Rollup{}, retroverb.AgentSessionsHide)
	if !strings.HasSuffix(got, "Not listed: 2 sessions with no real work (1 interrupted, 1 judged noise)\n\n"+
		"Hidden: 1 agent-run session (--agent-sessions line to show)\n") {
		t.Errorf("page =\n%s\nwant the noise footer, then the Hidden notice, last", got)
	}
	if strings.Contains(got, "## At a glance") || strings.Contains(got, "---\n\n") {
		t.Errorf("page =\n%s\nwant no At a glance and no rule", got)
	}
}

// TestWritePage_NothingToShow confirms a window with no work says so.
func TestWritePage_NothingToShow(t *testing.T) {
	doc := retroverb.Document{Day: "2026-09-10", WindowStart: "2026-09-08"}
	want := "# Retro: 2026-09-08 to 2026-09-10\n\nNothing happened in this window.\n"
	if got := renderRollup(t, doc, retroverb.Rollup{}, retroverb.AgentSessionsLine); got != want {
		t.Errorf("page =\n%s\nwant\n%s", got, want)
	}
}
