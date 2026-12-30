package retroverb_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/procrastivity/clast/internal/forge"
	"github.com/procrastivity/clast/internal/journal"
	"github.com/procrastivity/clast/internal/verbs/retroverb"
)

func TestParseRollup_CarryLine(t *testing.T) {
	tests := []struct {
		name, in string
		want     retroverb.CarryLine
	}{
		{"id and words", "widget | !46 shim | Ship it.", retroverb.CarryLine{Project: "widget", Ref: "!46", Topic: "shim", Text: "Ship it."}},
		{"emphasis and a repository", "**widget** | **gadget!3: dump** | Ship it.", retroverb.CarryLine{Project: "widget", Ref: "gadget!3", Topic: "dump", Text: "Ship it."}},
		{"id only", "widget | !46 | Ship it.", retroverb.CarryLine{Project: "widget", Ref: "!46", Text: "Ship it."}},
		{"words only", "widget | release v2 | Ship it.", retroverb.CarryLine{Project: "widget", Topic: "release v2", Text: "Ship it."}},
		{"a bar in the text", "widget | !46 shim | a | b", retroverb.CarryLine{Project: "widget", Ref: "!46", Topic: "shim", Text: "a | b"}},
		{"several ids", "widget | !46, !50 shim | Ship them.", retroverb.CarryLine{Project: "widget", Topic: "!46, !50 shim", Text: "Ship them."}},
		{"two fields", "widget | ship it", retroverb.CarryLine{Text: "widget | ship it"}},
		{"an empty field", "widget | | ship it", retroverb.CarryLine{Text: "widget | | ship it"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := retroverb.ParseRollup("## Carry-over\n- " + tt.in + "\n").CarryOver
			if want := []retroverb.CarryLine{tt.want}; !reflect.DeepEqual(got, want) {
				t.Errorf("CarryOver = %+v\nwant %+v", got, want)
			}
		})
	}
}

// knownDoc is one widget session and one gadget session over two days,
// with known's facts. The gadget session links widget's !46.
func knownDoc(t *testing.T, widgetCard string) (retroverb.Document, retroverb.Facts, map[forge.Key]retroverb.Label) {
	t.Helper()
	facts, labels := known()
	result, summaries := cardResult("2026-09-11", "2026-09-10", map[string][]cardSession{
		"widget": {{id: "s1", title: "t", summary: widgetCard}},
		"gadget": {{id: "s2", title: "t", summary: workCard("human", "work", "Topic: x", "Note: y.")}},
	}, "widget", "gadget")
	doc := retroverb.Fold(result, summaries)
	setRefs(t, &doc, "s2", journal.Ref{Ref: "!46", Kind: journal.RefMR, URL: "https://" + widgetProject + "/-/merge_requests/46"})
	facts.Homes = map[string]string{"claude-s1": widgetProject, "claude-s2": gadgetProject}
	return doc, facts, labels
}

func section(t *testing.T, page, from string) string {
	t.Helper()
	_, after, ok := strings.Cut(page, from+"\n\n")
	if !ok {
		t.Fatalf("page has no %q:\n%s", from, page)
	}
	text, _, _ := strings.Cut(after, "\n\n")
	return strings.TrimSuffix(text, "\n")
}

// TestWritePage_CarryOver: Go adds the titles and the issue, lines on one
// issue share its bullet, and an id is read in its line's project.
func TestWritePage_CarryOver(t *testing.T) {
	doc, facts, labels := knownDoc(t, workCard("human", "work", "Topic: x", "Note: y."))
	r := retroverb.ParseRollup(strings.Join([]string{
		"## Carry-over",
		"- widget | !46 shim | A thread on !46 is open.",
		"- widget | !404 lost work | It is not there.",
		"- gadget | !46 other work | It needs widget.",
		"- widget | !50 drop | Not merged.",
		"- widget | release of v2 | Not started.",
		"- widget | docs moves !58 and !59 | Merge both.",
		"- nowhere | #7 odd | Unknown project.",
		"- **As** written",
	}, "\n"))
	var b strings.Builder
	page := retroverb.Page{Labels: labels, Facts: facts, Carry: retroverb.BuildCarryOver(doc, facts, r.CarryOver)}
	if err := retroverb.WritePage(&b, doc, page); err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"- **[#51] Parser 4 breaking changes** (widget)",
		"  - [!46]",
		"    - A thread on [!46] is open.",
		"    - It needs widget.",
		"  - [!50] drop the shim",
		"    - Not merged.",
		"- **Lost work** (widget)",
		"  - It is not there.",
		"- **Release of v2** (widget)",
		"  - Not started.",
		"- **Docs moves** ([!58], [!59]) (widget)",
		"  - Merge both.",
		"- **#7 odd** (nowhere)",
		"  - Unknown project.",
		"- **As** written",
	}, "\n")
	if got := section(t, b.String(), "## Carry-over"); got != want {
		t.Errorf("Carry-over =\n%s\nwant\n%s", got, want)
	}
}

// TestWritePage_Glance: an id links in the project that its bullet names.
func TestWritePage_Glance(t *testing.T) {
	doc, facts, labels := knownDoc(t, workCard("human", "work", "Topic: x", "Note: y."))
	facts.Items[key(gadgetProject, "!46")] = forge.Item{Kind: journal.RefMR, URL: "https://" + gadgetProject + "/-/merge_requests/46"}
	var b strings.Builder
	page := retroverb.Page{Labels: labels, Facts: facts, Glance: []string{"**widget:** Dropped the shim (!46).", "**Gadget**: Merged the dump (!46)."}}
	if err := retroverb.WritePage(&b, doc, page); err != nil {
		t.Fatal(err)
	}
	want := "- **widget:** Dropped the shim ([!46]).\n- **gadget:** Merged the dump ([!46][gadget !46])."
	if got := section(t, b.String(), "## At a glance"); got != want {
		t.Errorf("At a glance =\n%s\nwant\n%s", got, want)
	}
}

func TestWritePage_ReviewTable(t *testing.T) {
	tests := []struct {
		name    string
		card    []string
		noForge bool
		want    string
	}{
		{"title repeats the issue's", []string{"State: approved", "Topic: x", "Ref: !46", "Note: Fine."}, false, "| **[#51] Parser 4 breaking changes** | [!46] | Approved | Fine. |"},
		{"own title", []string{"State: changes", "Topic: x", "Ref: !50", "Note: a | b."}, false, `| **[#51] Parser 4 breaking changes** | [!50] drop the shim | Changes | a \| b. |`},
		{"no issue, no state", []string{"Topic: x", "Ref: !58", "Note: Fine."}, false, "|  | **[!58] part 58** |  | Fine. |"},
		{"no request", []string{"State: none", "Topic: design talk", "Note: Read it."}, false, "|  | **Design talk** | None | Read it. |"},
		{"an issue only", []string{"State: comment", "Topic: plan", "Ref: #61", "Note: Read it."}, false, "| **[#61] Lift the `<2.1` cap** | Plan | Comment | Read it. |"},
		{"a filed issue", []string{"State: approved", "Topic: x", "Ref: !46 | Read it", "Ref: #61 | Filed it", "Note: Fine."}, false, "| **[#51] Parser 4 breaking changes** | [!46] | Approved | Fine. (also [#61]) |"},
		{"two requests", []string{"State: approved", "Topic: x", "Ref: !46 | a", "Ref: !50 | b", "Note: Fine."}, false, "| **[#51] Parser 4 breaking changes** | [!46]<br>[!50] drop the shim | Approved | Fine. |"},
		{"no forge", []string{"State: approved", "Topic: the shim", "Ref: !46 | a", "Ref: !50 | b", "Note: Fine."}, true, "|  | **The shim (!46, !50)** | Approved | Fine. |"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc, facts, labels := knownDoc(t, workCard("human", "review", tt.card...))
			if tt.noForge {
				facts, labels = retroverb.Facts{}, nil
			}
			var b strings.Builder
			page := retroverb.Page{Work: retroverb.BuildWork(doc, retroverb.AgentSessionsLine, facts, true), Labels: labels, Facts: facts}
			if err := retroverb.WritePage(&b, doc, page); err != nil {
				t.Fatal(err)
			}
			table := section(t, b.String(), "**Reviews**")
			_, row, _ := strings.Cut(table[strings.LastIndex(table, "\n")+1:], " | ")
			if row = "| " + row; !strings.HasPrefix(table, "| Day | Issue | MR | State | Notes |\n") || row != tt.want {
				t.Errorf("table =\n%s\nwant the row to end\n%s", table, tt.want)
			}
		})
	}
}
