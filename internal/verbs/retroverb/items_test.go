package retroverb_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/procrastivity/clast/internal/forge"
	"github.com/procrastivity/clast/internal/journal"
	"github.com/procrastivity/clast/internal/verbs/retroverb"

	retroplumbing "github.com/procrastivity/clast/internal/verbs/retro"
)

const (
	widgetProject = "gitlab.example.com/group/widget"
	gadgetProject = "gitlab.example.com/group/gadget"
)

func key(project, ref string) forge.Key {
	host, path, _ := strings.Cut(project, "/")
	return forge.Key{Host: host, Path: path, Ref: ref}
}

// known is a forge with a few widget and gadget items: !46 and !50 work on
// #51, !60 on #61, !32 on none, and !58 to !80 on none.
func known() (retroverb.Facts, map[forge.Key]retroverb.Label) {
	f := retroverb.Facts{
		Homes:   map[string]string{},
		Repos:   map[string]string{"gadget": gadgetProject},
		Items:   map[forge.Key]forge.Item{},
		Missing: map[forge.Key]bool{key(widgetProject, "!404"): true},
	}
	labels := map[forge.Key]retroverb.Label{}
	add := func(project, ref, title, issue string, same bool) {
		k := key(project, ref)
		it := forge.Item{Kind: journal.RefMR, Title: title, URL: "https://" + project + "/-/merge_requests/" + ref[1:]}
		if ref[0] == '#' {
			it.Kind, it.URL = journal.RefIssue, "https://"+project+"/-/issues/"+ref[1:]
		}
		if issue != "" {
			parent := key(widgetProject, issue)
			it.Issue = &parent
		}
		f.Items[k], labels[k] = it, retroverb.Label{Text: title, Same: same}
	}
	add(widgetProject, "#51", "Parser 4 breaking changes", "", false)
	add(widgetProject, "!46", "Parser 4 breaking changes", "#51", true)
	add(widgetProject, "!50", "drop the shim", "#51", false)
	add(widgetProject, "#61", "Lift the `<2.1` cap", "", false)
	add(widgetProject, "!60", "raise the constraints", "#61", false)
	add(widgetProject, "!32", "one [home] for *settings*", "", false)
	add(gadgetProject, "!3", "stop writing the old index", "", false)
	add(gadgetProject, "!4", "write the index once", "#51", false)
	for n := 58; n <= 80; n++ {
		if n != 60 {
			add(widgetProject, fmt.Sprintf("!%d", n), fmt.Sprintf("part %d", n), "", false)
		}
	}
	return f, labels
}

// workCard is a card in the current format.
func workCard(driver, kind string, lines ...string) string {
	return "Driver: " + driver + "\nKind: " + kind + "\n" + strings.Join(lines, "\n")
}

// dayList renders one widget day of sessions (ids s1, s2, …) and returns
// its list, with the links' brackets kept.
func dayList(t *testing.T, mode retroverb.AgentSessions, facts retroverb.Facts, labels map[forge.Key]retroverb.Label, cards ...string) string {
	t.Helper()
	day := journal.Day("2026-09-11")
	var sessions []cardSession
	for i, c := range cards {
		id := fmt.Sprintf("s%d", i+1)
		sessions = append(sessions, cardSession{id: id, title: "title " + id, summary: c})
		if facts.Homes != nil {
			facts.Homes["claude-"+id] = widgetProject
		}
	}
	result, summaries := cardResult(day, day, map[string][]cardSession{"widget": sessions}, "widget")
	doc := retroverb.Fold(result, summaries)
	var b strings.Builder
	page := retroverb.Page{Work: retroverb.BuildWork(doc, mode, facts, false), Labels: labels}
	if err := retroverb.WritePage(&b, doc, page); err != nil {
		t.Fatal(err)
	}
	_, list, ok := strings.Cut(b.String(), "## widget\n\n")
	if !ok {
		t.Fatalf("no widget section:\n%s", b.String())
	}
	list, _, _ = strings.Cut(list, "\n\n")
	return strings.TrimSuffix(list, "\n")
}

// TestBuildWork_Grouping covers each grouping rule on the page it makes.
func TestBuildWork_Grouping(t *testing.T) {
	six := []string{"Topic: six matters"}
	for n := 70; n <= 75; n++ {
		six = append(six, fmt.Sprintf("Ref: !%d | Did part %d", n, n))
	}
	many := []string{"Topic: client split plan"}
	for n := 58; n <= 80; n++ {
		if n != 60 && n != 62 {
			many = append(many, fmt.Sprintf("Ref: !%d", n))
		}
	}

	tests := []struct {
		name  string
		cards []string
		want  []string
	}{
		{
			name: "a request nests under its issue, and a repeated title is hidden",
			cards: []string{
				workCard("human", "work", "Topic: lenient int", "Ref: !46", "Note: Replaced getInt()."),
			},
			want: []string{
				"- **[#51] Parser 4 breaking changes**",
				"  - [!46]",
				"    - Replaced getInt(). <!-- claude-s1 -->",
			},
		},
		{
			name: "two sessions on one request share it, and a second request joins the issue",
			cards: []string{
				workCard("human", "work", "Topic: lenient int", "Ref: !46", "Note: Replaced getInt()."),
				workCard("human", "work", "Topic: shim", "Ref: !50", "Note: Dropped it."),
				workCard("human", "work", "Topic: merge", "Ref: !46", "Note: Merged."),
			},
			want: []string{
				"- **[#51] Parser 4 breaking changes**",
				"  - [!46]",
				"    - Replaced getInt(). <!-- claude-s1 -->",
				"    - Merged. <!-- claude-s3 -->",
				"  - [!50] drop the shim",
				"    - Dropped it. <!-- claude-s2 -->",
			},
		},
		{
			name: "a request with no issue stands alone, its title escaped",
			cards: []string{
				workCard("human", "work", "Topic: templates", "Ref: !32", "Note: Dropped the sync script."),
			},
			want: []string{
				`- **[!32] one \[home\] for \*settings\***`,
				"  - Dropped the sync script. <!-- claude-s1 -->",
			},
		},
		{
			name: "the issue of a listed request is dropped, and the whole note stays",
			cards: []string{
				workCard("human", "review", "State: approved", "Topic: cap", "Ref: !60 | Reviewed round 2", "Ref: #61 | Recorded sign-off", "Note: Verified five fixes."),
			},
			want: []string{
				"- **[#61] Lift the `<2.1` cap**",
				"  - [!60] raise the constraints (approved)",
				"    - Verified five fixes. <!-- claude-s1 -->",
			},
		},
		{
			name: "one session on two issues, one other repository and one bare issue",
			cards: []string{
				workCard("human", "work", "Topic: upgrades", "Ref: !46 | Moved the packages", "Ref: !60 | Raised the cap",
					"Ref: gadget!3 | Opened the fix", "Ref: #51 | Not shown", "Note: Upgraded 46 packages."),
			},
			want: []string{
				"- **[#51] Parser 4 breaking changes**",
				"  - [!46]",
				"    - Moved the packages <!-- claude-s1 -->",
				"- **[#61] Lift the `<2.1` cap**",
				"  - [!60] raise the constraints",
				"    - Raised the cap <!-- claude-s1 -->",
				"- **[gadget!3] stop writing the old index**",
				"  - Opened the fix <!-- claude-s1 -->",
			},
		},
		{
			name: "a request in another repository keeps its prefix under this one's issue",
			cards: []string{
				workCard("human", "work", "Topic: dump", "Ref: gadget!4", "Note: Read it once."),
			},
			want: []string{
				"- **[#51] Parser 4 breaking changes**",
				"  - [gadget!4] write the index once",
				"    - Read it once. <!-- claude-s1 -->",
			},
		},
		{
			name:  "six requests with no issue are listed under the topic",
			cards: []string{workCard("agent", "work", append(six, "Note: Planned and merged six.")...)},
			want: []string{
				"- **Six matters**",
				"  - Planned and merged six. <!-- claude-s1 -->",
				"  - [!70] part 70", "    - Did part 70",
				"  - [!71] part 71", "    - Did part 71",
				"  - [!72] part 72", "    - Did part 72",
				"  - [!73] part 73", "    - Did part 73",
				"  - [!74] part 74", "    - Did part 74",
				"  - [!75] part 75", "    - Did part 75",
			},
		},
		{
			name:  "more than six are counted on the topic's line",
			cards: []string{workCard("agent", "work", append(many, "Note: Built the client.")...)},
			want: []string{
				"- **Client split plan** (21 MRs, [!58] to [!80])",
				"  - Built the client. <!-- claude-s1 -->",
			},
		},
		{
			name: "more than six in several repositories are listed, runs joined",
			cards: []string{workCard("human", "work", "Topic: fleet audit", "Ref: !70 | a", "Ref: !71 | b", "Ref: !72 | c", "Ref: !73 | d",
				"Ref: gadget!3 | e", "Ref: other!9 | f", "Ref: other!12 | g", "Note: Shipped it.")},
			want: []string{
				"- **Fleet audit** ([!70] to [!73], [gadget!3], other!9, other!12)",
				"  - Shipped it. <!-- claude-s1 -->",
			},
		},
		{
			name: "two sessions with no ref are two topics",
			cards: []string{
				workCard("human", "work", "Topic: demo setup", "Note: Found the cause."),
				workCard("human", "work", "Topic: widget demo", "Note: Fixed it."),
			},
			want: []string{
				"- **Demo setup**",
				"  - Found the cause. <!-- claude-s1 -->",
				"- **widget demo**",
				"  - Fixed it. <!-- claude-s2 -->",
			},
		},
		{
			name: "agent-run sessions read like any other",
			cards: []string{
				workCard("agent", "work", "Topic: a", "Ref: !46", "Note: Built it."),
				workCard("human", "work", "Topic: b", "Ref: !46", "Note: Merged it."),
				workCard("agent", "work", "Topic: c", "Ref: !50", "Note: Built that."),
			},
			want: []string{
				"- **[#51] Parser 4 breaking changes**",
				"  - [!46]",
				"    - Built it. <!-- claude-s1 -->",
				"    - Merged it. <!-- claude-s2 -->",
				"  - [!50] drop the shim",
				"    - Built that. <!-- claude-s3 -->",
			},
		},
		{
			name: "a ref the forge does not have is dropped",
			cards: []string{
				workCard("human", "work", "Topic: wrong id", "Ref: !404", "Note: Did it."),
			},
			want: []string{"- **Wrong id**", "  - Did it. <!-- claude-s1 -->"},
		},
		{
			name: "review states",
			cards: []string{
				workCard("human", "review", "State: none", "Topic: a", "Ref: !32", "Note: Read it."),
				workCard("human", "review", "Topic: loose review", "Note: Read that."),
			},
			want: []string{
				`- **[!32] one \[home\] for \*settings\*** (not posted)`,
				"  - Read it. <!-- claude-s1 -->",
				"- **Loose review** (review)",
				"  - Read that. <!-- claude-s2 -->",
			},
		},
		{
			name: "a card with no note keeps its session id on the heading",
			cards: []string{
				workCard("human", "work", "Topic: templates", "Ref: !32"),
			},
			want: []string{`- **[!32] one \[home\] for \*settings\*** <!-- claude-s1 -->`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			facts, labels := known()
			got := dayList(t, retroverb.AgentSessionsLine, facts, labels, tt.cards...)
			if want := strings.Join(tt.want, "\n"); got != want {
				t.Errorf("list =\n%s\nwant\n%s", got, want)
			}
		})
	}
}

// TestBuildWork_FullShowsOpenOnce: mode full adds an agent session's Open
// lines after its first note only.
func TestBuildWork_FullShowsOpenOnce(t *testing.T) {
	facts, labels := known()
	got := dayList(t, retroverb.AgentSessionsFull, facts, labels,
		workCard("agent", "work", "Topic: two", "Ref: !58 | One", "Ref: !59 | Two", "Note: Both.", "Open: ship it"))
	want := "- **Two**\n  - Both. <!-- claude-s1 -->\n  - Open: ship it\n" +
		"  - [!58] part 58\n    - One\n  - [!59] part 59\n    - Two"
	if got != want {
		t.Errorf("list =\n%s\nwant\n%s", got, want)
	}
}

// TestBuildWork_NoForge: with no facts a lone ref shows the session's
// topic as its words, and nothing nests under an issue.
func TestBuildWork_NoForge(t *testing.T) {
	got := dayList(t, retroverb.AgentSessionsLine, retroverb.Facts{}, nil,
		workCard("human", "work", "Topic: lenient int", "Ref: !46", "Note: Replaced getInt()."),
		workCard("human", "work", "Topic: docs move", "Ref: #49", "Note: Filed it."))
	want := "- **!46 lenient int**\n  - Replaced getInt(). <!-- claude-s1 -->\n" +
		"- **#49 docs move**\n  - Filed it. <!-- claude-s2 -->"
	if got != want {
		t.Errorf("list =\n%s\nwant\n%s", got, want)
	}
}

// TestBuildWork_ResolvesRefs covers which project an id is in.
func TestBuildWork_ResolvesRefs(t *testing.T) {
	mr := func(project, n string) journal.Ref {
		return journal.Ref{Ref: "!" + n, Kind: journal.RefMR, URL: "https://" + project + "/-/merge_requests/" + n}
	}
	const third = "gitlab.example.com/group/third"
	tests := []struct {
		name, id, home string
		proven         []journal.Ref
		want           retroverb.WorkRef
	}{
		{"home project, unproven", "!5", widgetProject, nil, retroverb.WorkRef{ID: "!5", Key: key(widgetProject, "!5")}},
		{
			"home wins over another project's link", "!5", widgetProject,
			[]journal.Ref{mr(gadgetProject, "5"), mr(widgetProject, "5")},
			retroverb.WorkRef{ID: "!5", Key: key(widgetProject, "!5"), Kind: "mr", URL: mr(widgetProject, "5").URL},
		},
		{
			"the only link names another project", "!5", widgetProject,
			[]journal.Ref{mr(gadgetProject, "5")},
			retroverb.WorkRef{ID: "gadget!5", Key: key(gadgetProject, "!5"), Kind: "mr", URL: mr(gadgetProject, "5").URL},
		},
		{
			"#N is !N when only that is proven", "#5", widgetProject,
			[]journal.Ref{mr(widgetProject, "5")},
			retroverb.WorkRef{ID: "!5", Key: key(widgetProject, "!5"), Kind: "mr", URL: mr(widgetProject, "5").URL},
		},
		{
			"#N stays an issue when that is proven too", "#5", widgetProject,
			[]journal.Ref{mr(widgetProject, "5"), {Ref: "#5", Kind: "issue", URL: "https://" + widgetProject + "/-/issues/5"}},
			retroverb.WorkRef{ID: "#5", Key: key(widgetProject, "#5"), Kind: "issue", URL: "https://" + widgetProject + "/-/issues/5"},
		},
		{"a prefix finds a registered project", "gadget!5", widgetProject, nil, retroverb.WorkRef{ID: "gadget!5", Key: key(gadgetProject, "!5")}},
		{
			"a prefix finds a proven project", "third!5", widgetProject,
			[]journal.Ref{mr(third, "5"), mr(widgetProject, "5")},
			retroverb.WorkRef{ID: "third!5", Key: key(third, "!5"), Kind: "mr", URL: mr(third, "5").URL},
		},
		{"the session's own name is no prefix", "widget!5", widgetProject, nil, retroverb.WorkRef{ID: "!5", Key: key(widgetProject, "!5")}},
		{"an unknown prefix stays as written", "nope!5", widgetProject, nil, retroverb.WorkRef{ID: "nope!5"}},
		{"no home, two projects: as written", "!5", "", []journal.Ref{mr(gadgetProject, "5"), mr(widgetProject, "5")}, retroverb.WorkRef{ID: "!5"}},
		{"GitHub has no !N", "!5", "github.com/me/app", nil, retroverb.WorkRef{ID: "#5", Key: key("github.com/me/app", "#5")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			day := journal.Day("2026-09-11")
			result, summaries := cardResult(day, day, map[string][]cardSession{
				"widget": {{id: "s1", title: "t", summary: workCard("human", "work", "Topic: x", "Ref: "+tt.id, "Note: y.")}},
			}, "widget")
			doc := retroverb.Fold(result, summaries)
			setRefs(t, &doc, "s1", tt.proven...)
			w := retroverb.BuildWork(doc, retroverb.AgentSessionsLine, retroverb.Facts{
				Homes: map[string]string{"claude-s1": tt.home}, Repos: map[string]string{"gadget": gadgetProject},
			}, true)
			if got := w.Days[0].Items[0].Ref; got == nil || *got != tt.want {
				t.Errorf("ref = %+v\nwant  %+v", got, tt.want)
			}
		})
	}
}

// TestBuildWork_Rollup: reviews become rows, an uncurated session is left
// out, and the day's Open lines are kept for the window pass.
func TestBuildWork_Rollup(t *testing.T) {
	day := journal.Day("2026-09-11")
	result, summaries := cardResult(day, day, map[string][]cardSession{"widget": {
		{id: "s1", title: "t", summary: workCard("human", "work", "Topic: x", "Note: y.", "Open: !5: ship it")},
		{id: "s2", title: "t", summary: workCard("agent", "review", "State: changes", "Topic: cap", "Ref: !60", "Note: Two gaps.")},
		{id: "s3", title: "never curated"},
	}}, "widget")
	result.Groups[0].Entries = result.Groups[0].Entries[:2]
	doc := retroverb.Fold(result, summaries)

	w := retroverb.BuildWork(doc, retroverb.AgentSessionsLine, retroverb.Facts{}, true)
	if len(w.Days) != 1 || len(w.Days[0].Items) != 1 || !reflect.DeepEqual(w.Days[0].Open, []string{"!5: ship it"}) {
		t.Errorf("Days = %+v, want one day of one item with its Open line", w.Days)
	}
	want := []retroverb.ReviewRow{{Day: day, Session: "claude-s2", Agent: true, Topic: "Cap", Requests: []retroverb.WorkRef{{ID: "!60"}}, State: "changes", Note: "Two gaps."}}
	if !reflect.DeepEqual(w.Reviews["widget"], want) {
		t.Errorf("Reviews = %+v\nwant %+v", w.Reviews["widget"], want)
	}
	if plain := retroverb.BuildWork(doc, retroverb.AgentSessionsLine, retroverb.Facts{}, false); len(plain.Days[0].Items) != 3 || len(plain.Reviews) != 0 {
		t.Errorf("plain page = %+v, want all three sessions as items", plain)
	}
}

func TestFold_GroupKey(t *testing.T) {
	doc := retroverb.Fold(retroplumbing.Result{Groups: []retroplumbing.ProjectGroup{
		{Slug: "widget"}, {Slug: "app (unregistered)", Cwd: "/home/u/app"}, {Slug: "-"},
	}}, nil)
	var got []string
	for _, g := range doc.Groups {
		got = append(got, g.GroupKey)
	}
	if want := []string{"widget", "/home/u/app", "-"}; !reflect.DeepEqual(got, want) {
		t.Errorf("GroupKeys = %q, want %q", got, want)
	}
}
