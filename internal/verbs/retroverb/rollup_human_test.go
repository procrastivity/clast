package retroverb_test

import (
	"strings"
	"testing"
	"time"

	"github.com/procrastivity/clast/internal/journal"
	retroplumbing "github.com/procrastivity/clast/internal/verbs/retro"
	"github.com/procrastivity/clast/internal/verbs/retroverb"
)

// rollupDoc is the folded document behind rollupDigests, over start..day:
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

func renderRollup(t *testing.T, doc retroverb.Document, d retroverb.Digests, r retroverb.Rollup, mode retroverb.AgentSessions) string {
	t.Helper()
	var b strings.Builder
	if err := retroverb.WriteRollupHuman(&b, doc, d, r, mode); err != nil {
		t.Fatalf("WriteRollupHuman: %v", err)
	}
	out := b.String()
	if strings.Contains(out, "\n\n\n") || !strings.HasSuffix(out, "\n") || strings.HasSuffix(out, "\n\n") {
		t.Errorf("output has a run of blank lines or does not end in exactly one newline:\n%q", out)
	}
	return out
}

// TestWriteRollupHuman_MultiDay pins the multi-day page: title, legend,
// At a glance and a rule, projects in group order with day labels,
// digest items with their ids (an old-format item's later lines nested),
// the review table, project and global breadcrumbs, a rule and
// Carry-over, then the noise footer. zeta has nothing to show and gets
// no heading.
func TestWriteRollupHuman_MultiDay(t *testing.T) {
	d := rollupDigests()
	d.Days[2].Items[0].Text = "- **Shipped:** dotfiles\n- **Open:** the rest"
	r := retroverb.Rollup{
		Glance:    []string{"**widget:** #12 merged.", "**gadget:** 1 review."},
		CarryOver: []string{"**#12:** release it."},
	}
	got := renderRollup(t, rollupDoc("2026-09-08", "2026-09-10"), d, r, retroverb.AgentSessionsLine)
	want := "# Retro: 2026-09-08 to 2026-09-10\n\n" +
		"🤖 = mostly agent-run (agents built it; the user planned or reviewed).\n\n" +
		"## At a glance\n\n" +
		"- **widget:** #12 merged.\n" +
		"- **gadget:** 1 review.\n\n" +
		"---\n\n" +
		"## gadget\n\n" +
		"**Reviews**\n\n" +
		"| Day | Review |\n" +
		"|---|---|\n" +
		"| Wed Sep 9 | **!5:** approved. |\n\n" +
		"## widget\n\n" +
		"**Tue Sep 8**\n\n" +
		"- **#12:** fixed the cutoff bug. <!-- claude-aaaa1111 -->\n" +
		"- 🤖 **Retro cache:** built it, <!-- claude-bbbb2222 claude-cccc3333 -->\n" +
		"  then measured it.\n\n" +
		"**Thu Sep 10**\n\n" +
		"- **#12:** merged. <!-- claude-dddd4444 -->\n\n" +
		"**Reviews**\n\n" +
		"| Day | Review |\n" +
		"|---|---|\n" +
		"| Tue Sep 8 | **!3:** changes \\| requested. |\n" +
		"| Thu Sep 10 | 🤖 **!3 r2:** approved. |\n\n" +
		"**Breadcrumbs**\n\n" +
		"- Thu Sep 10 15:04  ask about the release\n\n" +
		"## (no project)\n\n" +
		"**Wed Sep 9**\n\n" +
		"- **Shipped:** dotfiles <!-- claude-eeee5555 -->\n" +
		"  - **Open:** the rest\n\n" +
		"## Global breadcrumbs\n\n" +
		"- Thu Sep 10 15:04  book the retro room\n\n" +
		"---\n\n" +
		"## Carry-over\n\n" +
		"- **#12:** release it.\n\n" +
		"Not listed: 2 sessions with no real work (1 interrupted, 1 judged noise)\n"
	if got != want {
		t.Errorf("page =\n%s\nwant\n%s", got, want)
	}
}

// TestWriteRollupHuman_SingleDay confirms a single-day page: the one-day
// title, no day labels, no At a glance or Carry-over (and no rules), and
// no legend when nothing shown is agent-run.
func TestWriteRollupHuman_SingleDay(t *testing.T) {
	day := journal.Day("2026-09-08")
	d := retroverb.Digests{
		Days: []retroverb.DayDigest{{
			GroupKey: "widget", Slug: "widget", Day: day,
			Items: []retroverb.DigestItem{{Text: "**#12:** fixed the cutoff bug.", Sessions: []string{"claude-aaaa1111"}}},
			Open:  []string{"release it"},
		}},
		Reviews: map[string][]retroverb.ReviewRow{"gadget": {{Day: day, Headline: "**!5:** approved.", Session: "claude-ffff6666"}}},
	}
	doc := rollupDoc(day, day)
	doc.GlobalBreadcrumbs = nil
	doc.Groups[1].Breadcrumbs = nil
	got := renderRollup(t, doc, d, retroverb.Rollup{}, retroverb.AgentSessionsLine)
	want := "# Retro: 2026-09-08\n\n" +
		"## gadget\n\n" +
		"**Reviews**\n\n" +
		"| Day | Review |\n" +
		"|---|---|\n" +
		"| Tue Sep 8 | **!5:** approved. |\n\n" +
		"## widget\n\n" +
		"- **#12:** fixed the cutoff bug. <!-- claude-aaaa1111 -->\n\n" +
		"Not listed: 2 sessions with no real work (1 interrupted, 1 judged noise)\n"
	if got != want {
		t.Errorf("page =\n%s\nwant\n%s", got, want)
	}
}

// TestWriteRollupHuman_HideNotice confirms mode hide keeps the Hidden
// notice after the noise footer, as the default page does.
func TestWriteRollupHuman_HideNotice(t *testing.T) {
	got := renderRollup(t, rollupDoc("2026-09-08", "2026-09-10"), retroverb.Digests{}, retroverb.Rollup{}, retroverb.AgentSessionsHide)
	if !strings.HasSuffix(got, "Not listed: 2 sessions with no real work (1 interrupted, 1 judged noise)\n\n"+
		"Hidden: 1 agent-run session (--agent-sessions line to show)\n") {
		t.Errorf("page =\n%s\nwant the noise footer, then the Hidden notice, last", got)
	}
	if strings.Contains(got, "🤖") || strings.Contains(got, "## At a glance") || strings.Contains(got, "---") {
		t.Errorf("page =\n%s\nwant no legend, no At a glance and no rule", got)
	}
}

// TestWriteRollupHuman_EmptyProjectsSuppressed confirms a group with no
// digest item, review row or breadcrumb has no heading, and a window
// with nothing to show says so.
func TestWriteRollupHuman_EmptyProjectsSuppressed(t *testing.T) {
	doc := rollupDoc("2026-09-08", "2026-09-10")
	doc.GlobalBreadcrumbs = nil
	doc.Groups[1].Breadcrumbs = nil
	d := retroverb.Digests{Days: []retroverb.DayDigest{{GroupKey: "widget", Slug: "widget", Day: "2026-09-08"}}} // no items
	got := renderRollup(t, doc, d, retroverb.Rollup{}, retroverb.AgentSessionsLine)
	want := "# Retro: 2026-09-08 to 2026-09-10\n\n" +
		"Nothing happened in this window.\n\n" +
		"Not listed: 2 sessions with no real work (1 interrupted, 1 judged noise)\n"
	if got != want {
		t.Errorf("page =\n%s\nwant\n%s", got, want)
	}
}
