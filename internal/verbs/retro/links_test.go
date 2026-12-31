package retro_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/procrastivity/clast/internal/journal"
	"github.com/procrastivity/clast/internal/verbs/retro"
)

const (
	mrURL    = "https://gitlab.example.com/group/widget/-/merge_requests/2960"
	prURL    = "https://github.com/acme/gadget/pull/4"
	issueURL = "https://gitlab.example.com/group/widget/-/issues/1570"
)

// linkRefs is the fixture's proven refs: one MR, one PR, one issue.
var linkRefs = []journal.Ref{
	{Ref: "!2960", Kind: journal.RefMR, URL: mrURL},
	{Ref: "#4", Kind: journal.RefPR, URL: prURL},
	{Ref: "#1570", Kind: journal.RefIssue, URL: issueURL},
}

func TestLinkRefs_TokenForms(t *testing.T) {
	for _, tc := range []struct {
		name, text, want string
		defs             []retro.LinkDef
	}{
		{"MR !N", "merged MR !2960 today", "merged [MR !2960] today", []retro.LinkDef{{"MR !2960", mrURL}}},
		{"PR #N", "opened PR #4.", "opened [PR #4].", []retro.LinkDef{{"PR #4", prURL}}},
		{"bare !N", "see !2960, then", "see [!2960], then", []retro.LinkDef{{"!2960", mrURL}}},
		{"bare #N issue", "closes #1570", "closes [#1570]", []retro.LinkDef{{"#1570", issueURL}}},
		{"bare #N pr", "(#4)", "([#4])", []retro.LinkDef{{"#4", prURL}}},
		{"bold MR", "**MR !2960:** shipped", "**[MR !2960]:** shipped", []retro.LinkDef{{"MR !2960", mrURL}}},
		{"bold bare", "**#1570:** fixed", "**[#1570]:** fixed", []retro.LinkDef{{"#1570", issueURL}}},
		{
			"bold title with PR", "**Edge publish-on-change (PR #4):** done",
			"**Edge publish-on-change ([PR #4]):** done",
			[]retro.LinkDef{{"PR #4", prURL}},
		},
		{
			"several, one definition each", "!2960 and MR !2960 and !2960",
			"[!2960] and [MR !2960] and [!2960]",
			[]retro.LinkDef{{"!2960", mrURL}, {"MR !2960", mrURL}},
		},
		{"line-start colon", "#1570: fixed", "[#1570][]: fixed", []retro.LinkDef{{"#1570", issueURL}}},
		{"list-item colon", "- **Shipped:** x\n- #1570: fixed", "- **Shipped:** x\n- [#1570][]: fixed", []retro.LinkDef{{"#1570", issueURL}}},
		{"mid-line colon", "see #1570: fixed", "see [#1570]: fixed", []retro.LinkDef{{"#1570", issueURL}}},
		{"paren after", "#1570(old)", "[#1570][](old)", []retro.LinkDef{{"#1570", issueURL}}},
		{"emoji before", "🤖 #4 built", "🤖 [#4] built", []retro.LinkDef{{"#4", prURL}}},
		{"prefix glued to a word", "SMR !2960", "SMR [!2960]", []retro.LinkDef{{"!2960", mrURL}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, defs := retro.LinkRefs(tc.text, linkRefs)
			if got != tc.want {
				t.Errorf("text = %q, want %q", got, tc.want)
			}
			if !reflect.DeepEqual(defs, tc.defs) {
				t.Errorf("defs = %+v, want %+v", defs, tc.defs)
			}
		})
	}
}

// TestLinkRefs_LeftPlain covers every token the linker must not touch:
// word boundaries, kind mismatches, unknown refs, and protected spans.
func TestLinkRefs_LeftPlain(t *testing.T) {
	for _, tc := range []struct{ name, text string }{
		{"inside a word", "abc#1570 and widget!2960"},
		{"trailing letter", "#1570a and !2960x"},
		{"HTML entity", "&#1570;"},
		{"doubled sigil", "##1570 !!2960"},
		{"escaped", `\#1570`},
		{"heading marker", "## 1570 things"},
		{"bare URL", "https://example.com/page#1570 and https://x.test/!2960"},
		{"autolink", "<https://example.com/a#1570>"},
		{"code span", "run `git show #1570` and ``a !2960 b``"},
		{"fenced block", "```\n#1570\n```\n"},
		{"tilde fence", "~~~sh\n!2960\n~~~"},
		{"HTML comment", "done <!-- claude-#1570 !2960 -->"},
		{"inline link", "[see #1570](https://example.com)"},
		{"reference link", "[#1570][x] and [!2960]"},
		{"image", "![#1570](a.png)"},
		{"unknown ref", "#99 and !99"},
		{"MR with #", "MR #1570"},
		{"PR with !", "PR !2960"},
		{"PR prefix, issue ref", "PR #1570"},
		{"MR prefix, PR ref", "MR !4"},
		{"bare ! for a PR", "!4"},
		{"no digits", "# and ! alone, #x"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, defs := retro.LinkRefs(tc.text, linkRefs)
			if got != tc.text || len(defs) != 0 {
				t.Errorf("LinkRefs(%q) = %q, %+v; want it unchanged, no defs", tc.text, got, defs)
			}
		})
	}
}

// TestLinkRefs_KindMatching pins which kinds each form matches: "!N"
// only an MR, "#N" a PR, issue or work item.
func TestLinkRefs_KindMatching(t *testing.T) {
	wi := "https://gitlab.example.com/group/widget/-/work_items/7"
	refs := []journal.Ref{
		{Ref: "#7", Kind: journal.RefWorkItem, URL: wi},
		{Ref: "!7", Kind: journal.RefIssue, URL: "https://bad.example/issue"}, // malformed: never an MR
	}
	got, defs := retro.LinkRefs("#7 and !7", refs)
	if want := "[#7] and !7"; got != want {
		t.Errorf("text = %q, want %q", got, want)
	}
	if want := []retro.LinkDef{{"#7", wi}}; !reflect.DeepEqual(defs, want) {
		t.Errorf("defs = %+v, want %+v", defs, want)
	}
}

// TestLinkRefs_Ambiguous leaves a ref plain when the refs name two URLs
// for it, and links it when two refs name the same URL.
func TestLinkRefs_Ambiguous(t *testing.T) {
	two := []journal.Ref{
		{Ref: "#12", Kind: journal.RefPR, URL: "https://github.com/acme/a/pull/12"},
		{Ref: "#12", Kind: journal.RefIssue, URL: "https://github.com/acme/b/issues/12"},
	}
	if got, defs := retro.LinkRefs("**#12:** done", two); got != "**#12:** done" || len(defs) != 0 {
		t.Errorf("ambiguous = %q, %+v; want plain", got, defs)
	}
	// "PR #12" narrows to the one PR.
	if got, _ := retro.LinkRefs("PR #12 done", two); got != "[PR #12] done" {
		t.Errorf("PR #12 = %q, want it linked to the PR", got)
	}
	same := []journal.Ref{two[0], two[0]}
	if got, _ := retro.LinkRefs("#12 done", same); got != "[#12] done" {
		t.Errorf("same URL twice = %q, want linked", got)
	}
}

// TestRefLinker_LabelCollision confirms labels are document-global: the
// same label with the same URL is defined once, and the same label
// (case-insensitively) with another URL takes a qualified label.
func TestRefLinker_LabelCollision(t *testing.T) {
	clast := "https://github.com/procrastivity/clast/pull/22"
	widget := "https://gitlab.example.com/group/widget/-/issues/22"
	other := "https://gitlab.example.com/other/widget/-/issues/22"
	l := retro.NewRefLinker()

	steps := []struct {
		text string
		url  string
		want string
		defs []retro.LinkDef
	}{
		{"**#22:** merged", clast, "**[#22]:** merged", []retro.LinkDef{{"#22", clast}}},
		{"filed #22", widget, "filed [#22][widget #22]", []retro.LinkDef{{"widget #22", widget}}},
		{"again #22", clast, "again [#22]", nil},
		{"and #22", widget, "and [#22][widget #22]", nil},
		{"also #22", other, "also [#22][other/widget #22]", []retro.LinkDef{{"other/widget #22", other}}},
	}
	for _, s := range steps {
		got := l.Link(s.text, []journal.Ref{{Ref: "#22", Kind: journal.RefIssue, URL: s.url}})
		if got != s.want {
			t.Errorf("Link(%q, %s) = %q, want %q", s.text, s.url, got, s.want)
		}
		if defs := l.Flush(); !reflect.DeepEqual(defs, s.defs) {
			t.Errorf("after %q: defs = %+v, want %+v", s.text, defs, s.defs)
		}
	}
}

// TestRefLinker_Block renders the queued definitions, a line each, and
// "" when there are none; a nil linker links nothing.
func TestRefLinker_Block(t *testing.T) {
	l := retro.NewRefLinker()
	if got := l.Block(); got != "" {
		t.Errorf("empty Block = %q", got)
	}
	l.Link("MR !2960 and #1570", linkRefs)
	want := "[MR !2960]: " + mrURL + "\n[#1570]: " + issueURL
	if got := l.Block(); got != want {
		t.Errorf("Block = %q, want %q", got, want)
	}
	if got := l.Block(); got != "" {
		t.Errorf("Block after flush = %q, want empty", got)
	}

	var none *retro.RefLinker
	if got := none.Link("#1570", linkRefs); got != "#1570" || none.Block() != "" {
		t.Errorf("nil linker linked %q", got)
	}
}

// TestLinkRefs_Idempotent confirms linked text links to itself: every
// output form is inside brackets, so a second pass changes nothing.
func TestLinkRefs_Idempotent(t *testing.T) {
	l := retro.NewRefLinker()
	l.Link("#22", []journal.Ref{{Ref: "#22", Kind: journal.RefPR, URL: "https://github.com/a/one/pull/22"}})
	once := l.Link("MR !2960, **#1570:** x\n#1570: y, and #22 (qualified)",
		append([]journal.Ref{{Ref: "#22", Kind: journal.RefPR, URL: "https://github.com/a/two/pull/22"}}, linkRefs...))
	want := "[MR !2960], **[#1570]:** x\n[#1570][]: y, and [#22][two #22] (qualified)"
	if once != want {
		t.Fatalf("first pass = %q, want %q", once, want)
	}
	twice, defs := retro.LinkRefs(once, linkRefs)
	if twice != once || len(defs) != 0 {
		t.Errorf("second pass = %q, %+v; want unchanged, no defs", twice, defs)
	}
}

func TestLinkRefs_NoRefsUnchanged(t *testing.T) {
	text := "**MR !2960:** shipped #1570"
	if got, defs := retro.LinkRefs(text, nil); got != text || defs != nil {
		t.Errorf("LinkRefs(no refs) = %q, %+v", got, defs)
	}
}

// TestWriteHuman_NeverLinks confirms plumbing retro's document stays as
// the entry wrote it, even when a session has refs.
func TestWriteHuman_NeverLinks(t *testing.T) {
	row := renderRow("dedce2b0-1111", "2026-11-17", "**MR !2960:** shipped", "")
	row.Item.Session.Refs = linkRefs
	doc := retro.HumanDoc{
		Day: "2026-11-17", WindowStart: "2026-11-17",
		Groups: []retro.HumanGroup{{
			Slug: "widget", Sessions: []retro.SessionRow{row},
			Notes: map[string]string{"claude-dedce2b0-1111": "- closes #1570"},
		}},
	}
	want := "# Retro: 2026-11-17\n\n## widget\n\n" +
		"- **MR !2960:** shipped <!-- claude-dedce2b0 -->\n  - closes #1570\n"
	if got := renderDoc(t, doc); got != want {
		t.Errorf("page =\n%s\nwant\n%s", got, want)
	}
}

// TestLinkAs: the caller's URL is used as given, a label taken by another
// URL is qualified, and no URL means no link.
func TestLinkAs(t *testing.T) {
	l := retro.NewRefLinker()
	other := "https://a.test/g/other/-/merge_requests/2960"
	got := []string{l.LinkAs("!2960", mrURL), l.LinkAs("!2960", other), l.LinkAs("!2960", mrURL), l.LinkAs("!9", "")}
	want := []string{"[!2960]", "[!2960][other !2960]", "[!2960]", "!9"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("LinkAs = %q, want %q", got, want)
	}
	if block := "[!2960]: " + mrURL + "\n[other !2960]: " + other; l.Block() != block {
		t.Errorf("definitions differ from\n%s", block)
	}
}

// TestUnprovenRefs: only a token Link reads and no ref proves counts;
// an ambiguous one (two URLs) is not unproven.
func TestUnprovenRefs(t *testing.T) {
	refs := append([]journal.Ref{
		{Ref: "!7", Kind: journal.RefMR, URL: "https://a.test/g/p/-/merge_requests/7"},
		{Ref: "!7", Kind: journal.RefMR, URL: "https://a.test/g/q/-/merge_requests/7"},
	}, linkRefs...)
	text := "MR !2960, #1570, !7, #99, `#98`, MR !97, !97, MR #96, PR #1570 and [#95]"
	got := retro.UnprovenRefs(text, refs)
	want := []string{"#99", "!97"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("UnprovenRefs = %q, want %q", got, want)
	}
}
