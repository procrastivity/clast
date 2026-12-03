package retroverb_test

import (
	"strings"
	"testing"

	"github.com/procrastivity/clast/internal/journal"
	"github.com/procrastivity/clast/internal/verbs/retroverb"
)

// Proven forge links for the link-rendering fixtures.
const (
	widgetIssue12 = "https://gitlab.example.com/group/widget/-/issues/12"
	widgetMR5     = "https://gitlab.example.com/group/widget/-/merge_requests/5"
	otherMR5      = "https://gitlab.example.com/group/other/-/merge_requests/5"
	gadgetPR12    = "https://github.com/acme/gadget/pull/12"
	gadgetMR5     = "https://gitlab.example.com/group/gadget/-/merge_requests/5"
	dotfiles12    = "https://github.com/me/dotfiles/issues/12"
)

// setRefs gives the session with native id its refs, on its session row
// and its entry, as capture would have recorded them in session.json.
func setRefs(t *testing.T, doc *retroverb.Document, native string, refs ...journal.Ref) {
	t.Helper()
	found := false
	for gi := range doc.Groups {
		g := &doc.Groups[gi]
		for i := range g.Sessions {
			if g.Sessions[i].Item.Key.NativeID == native {
				g.Sessions[i].Item.Session.Refs = refs
				found = true
			}
		}
		for i := range g.Entries {
			if g.Entries[i].Item.Key.NativeID == native {
				g.Entries[i].Item.Session.Refs = refs
			}
		}
	}
	if !found {
		t.Fatalf("no session %q in the fixture", native)
	}
}

// TestHumanDoc_LinksRefs pins the card page with refs: a unique ref is
// linked (in a headline and in an old-format summary's nested text), an
// ambiguous one stays plain, a ref the session did not prove stays
// plain, and each project's definitions close its section.
func TestHumanDoc_LinksRefs(t *testing.T) {
	doc := mixedDriverDoc()
	setRefs(t, &doc, "human-01", journal.Ref{Ref: "#12", Kind: journal.RefIssue, URL: widgetIssue12})
	setRefs(t, &doc, "mixed-01",
		journal.Ref{Ref: "!5", Kind: journal.RefMR, URL: widgetMR5},
		journal.Ref{Ref: "!5", Kind: journal.RefMR, URL: otherMR5})
	// agent-01 proves nothing: its "#61" stays plain.
	doc.Groups[0].Entries[3].Summary = "- **Shipped:** the cache for #12\n- **Open:** docs"
	setRefs(t, &doc, "old-0001", journal.Ref{Ref: "#12", Kind: journal.RefIssue, URL: widgetIssue12})

	got := renderMode(t, doc, retroverb.AgentSessionsLine)
	want := "# Retro: 2026-09-11\n\n" +
		"🤖 = mostly agent-run (agents built it; the user planned or reviewed).\n\n" +
		"## widget\n\n" +
		"- **[#12]:** fixed the cutoff bug. <!-- claude-human-01 -->\n" +
		"- **!5:** reworked the fold, <!-- claude-mixed-01 -->\n" +
		"  then the renderer followed.\n" +
		"- 🤖 **#61:** built the pages. <!-- claude-agent-01 -->\n" +
		"- old title <!-- claude-old-0001 -->\n" +
		"  - **Shipped:** the cache for [#12]\n" +
		"  - **Open:** docs\n\n" +
		"[#12]: " + widgetIssue12 + "\n\n" +
		"Not listed: 2 sessions with no real work (1 interrupted, 1 judged noise)\n"
	if got != want {
		t.Errorf("page =\n%s\nwant\n%s", got, want)
	}
}

// TestHumanDoc_LinksRefs_LabelCollision confirms one label meaning two
// URLs in two projects: the first project defines "[#12]", the second
// links through a qualified label, and a multi-day page puts each
// project's definitions after its days and breadcrumbs.
func TestHumanDoc_LinksRefs_LabelCollision(t *testing.T) {
	result, summaries := cardResult("2026-09-12", "2026-09-11", map[string][]cardSession{
		"gadget": {{id: "gadget01", title: "g", day: "2026-09-11", summary: "Driver: human\nKind: work\n**PR #12:** merged."}},
		"widget": {
			{id: "widget01", title: "w", day: "2026-09-11", summary: "Driver: human\nKind: work\n#12: fixed."},
			{id: "widget02", title: "w2", day: "2026-09-12", summary: "Driver: human\nKind: work\nreleased #12 with !5."},
		},
	}, "gadget", "widget")
	doc := retroverb.Fold(result, summaries)
	setRefs(t, &doc, "gadget01", journal.Ref{Ref: "#12", Kind: journal.RefPR, URL: gadgetPR12})
	setRefs(t, &doc, "widget01", journal.Ref{Ref: "#12", Kind: journal.RefIssue, URL: widgetIssue12})
	setRefs(t, &doc, "widget02",
		journal.Ref{Ref: "#12", Kind: journal.RefIssue, URL: widgetIssue12},
		journal.Ref{Ref: "!5", Kind: journal.RefMR, URL: widgetMR5})

	got := renderMode(t, doc, retroverb.AgentSessionsLine)
	want := "# Retro: 2026-09-11 to 2026-09-12\n\n" +
		"## gadget\n\n" +
		"**Fri Sep 11**\n\n" +
		"- **[PR #12]:** merged. <!-- claude-gadget01 -->\n\n" +
		"[PR #12]: " + gadgetPR12 + "\n\n" +
		"## widget\n\n" +
		"**Fri Sep 11**\n\n" +
		"- [#12][]: fixed. <!-- claude-widget01 -->\n\n" +
		"**Sat Sep 12**\n\n" +
		"- released [#12] with [!5]. <!-- claude-widget02 -->\n\n" +
		"[#12]: " + widgetIssue12 + "\n" +
		"[!5]: " + widgetMR5 + "\n"
	if got != want {
		t.Errorf("page =\n%s\nwant\n%s", got, want)
	}

	// A bare "#12" in gadget too collides with widget's: qualified.
	doc.Groups[0].Entries[0].Card.Headline = "#12 merged."
	got = renderMode(t, doc, retroverb.AgentSessionsLine)
	for _, want := range []string{
		"- [#12] merged. <!-- claude-gadget01 -->\n\n[#12]: " + gadgetPR12 + "\n\n## widget",
		"- [#12][widget #12]: fixed. <!-- claude-widget01 -->",
		"- released [#12][widget #12] with [!5]. <!-- claude-widget02 -->\n\n" +
			"[widget #12]: " + widgetIssue12 + "\n[!5]: " + widgetMR5 + "\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("page =\n%s\nwant it to contain\n%s", got, want)
		}
	}
}

// TestHumanDoc_RefsWithoutTokens_Unchanged confirms refs alone change
// nothing: sessions with refs but no ref token in their text render as
// if they had none.
func TestHumanDoc_RefsWithoutTokens_Unchanged(t *testing.T) {
	plain := renderMode(t, mixedDriverDoc(), retroverb.AgentSessionsFull)
	doc := mixedDriverDoc()
	setRefs(t, &doc, "human-01", journal.Ref{Ref: "#99", Kind: journal.RefIssue, URL: widgetIssue12})
	setRefs(t, &doc, "agent-01", journal.Ref{Ref: "!61", Kind: journal.RefMR, URL: widgetMR5})
	if got := renderMode(t, doc, retroverb.AgentSessionsFull); got != plain {
		t.Errorf("page with unused refs =\n%s\nwant\n%s", got, plain)
	}
}

// TestWriteRollupHuman_LinksRefs pins the roll-up page with refs: a
// digest item links its sessions' refs, an item whose session proved
// nothing stays plain, a review row links its session's refs, At a
// glance and Carry-over link the window's refs (plain when the window
// proves two URLs for a ref), and each section's definitions close it.
func TestWriteRollupHuman_LinksRefs(t *testing.T) {
	doc := rollupDoc("2026-09-08", "2026-09-10")
	setRefs(t, &doc, "aaaa1111", journal.Ref{Ref: "#12", Kind: journal.RefIssue, URL: widgetIssue12})
	setRefs(t, &doc, "ffff6666", journal.Ref{Ref: "!5", Kind: journal.RefMR, URL: gadgetMR5})
	setRefs(t, &doc, "eeee5555", journal.Ref{Ref: "#12", Kind: journal.RefIssue, URL: dotfiles12})

	d := rollupDigests()
	d.Days[2].Items[0].Text = "**#12:** tidied the dotfiles."
	r := retroverb.Rollup{
		Glance:    []string{"**widget:** #12 merged.", "**gadget:** !5 approved."},
		CarryOver: []string{"**#12:** release it.", "**!5:** follow up."},
	}
	got := renderRollup(t, doc, d, r, retroverb.AgentSessionsLine)
	want := "# Retro: 2026-09-08 to 2026-09-10\n\n" +
		"🤖 = mostly agent-run (agents built it; the user planned or reviewed).\n\n" +
		"## At a glance\n\n" +
		"- **widget:** #12 merged.\n" +
		"- **gadget:** [!5] approved.\n\n" +
		"[!5]: " + gadgetMR5 + "\n\n" +
		"---\n\n" +
		"## gadget\n\n" +
		"**Reviews**\n\n" +
		"| Day | Review |\n" +
		"|---|---|\n" +
		"| Wed Sep 9 | **[!5]:** approved. |\n\n" +
		"## widget\n\n" +
		"**Tue Sep 8**\n\n" +
		"- **[#12]:** fixed the cutoff bug. <!-- claude-aaaa1111 -->\n" +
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
		"[#12]: " + widgetIssue12 + "\n\n" +
		"## (no project)\n\n" +
		"**Wed Sep 9**\n\n" +
		"- **[#12][dotfiles #12]:** tidied the dotfiles. <!-- claude-eeee5555 -->\n\n" +
		"[dotfiles #12]: " + dotfiles12 + "\n\n" +
		"## Global breadcrumbs\n\n" +
		"- Thu Sep 10 15:04  book the retro room\n\n" +
		"---\n\n" +
		"## Carry-over\n\n" +
		"- **#12:** release it.\n" +
		"- **[!5]:** follow up.\n\n" +
		"Not listed: 2 sessions with no real work (1 interrupted, 1 judged noise)\n"
	if got != want {
		t.Errorf("page =\n%s\nwant\n%s", got, want)
	}
}

// TestWriteRollupHuman_CarryOverDefinitions confirms a ref first linked
// in Carry-over is defined right after it, and that a page whose
// sessions prove nothing renders as before.
func TestWriteRollupHuman_CarryOverDefinitions(t *testing.T) {
	r := retroverb.Rollup{CarryOver: []string{"**#12:** release it."}}
	plain := renderRollup(t, rollupDoc("2026-09-08", "2026-09-10"), rollupDigests(), r, retroverb.AgentSessionsLine)

	doc := rollupDoc("2026-09-08", "2026-09-10")
	setRefs(t, &doc, "agent-01", journal.Ref{Ref: "#12", Kind: journal.RefIssue, URL: widgetIssue12})
	got := renderRollup(t, doc, rollupDigests(), r, retroverb.AgentSessionsLine)
	want := "## Carry-over\n\n- **[#12]:** release it.\n\n[#12]: " + widgetIssue12 + "\n\nNot listed:"
	if !strings.Contains(got, want) {
		t.Errorf("page =\n%s\nwant it to contain\n%s", got, want)
	}
	if strings.Contains(plain, "[#12]") {
		t.Errorf("page without refs links:\n%s", plain)
	}
}
