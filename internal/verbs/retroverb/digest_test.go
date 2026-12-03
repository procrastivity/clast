package retroverb_test

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/procrastivity/clast/internal/entry"
	"github.com/procrastivity/clast/internal/journal"
	"github.com/procrastivity/clast/internal/llm"
	"github.com/procrastivity/clast/internal/llm/llmtest"
	retroplumbing "github.com/procrastivity/clast/internal/verbs/retro"
	"github.com/procrastivity/clast/internal/verbs/retroverb"
)

// digestSession is one fixture session for the digest tests: its
// native id (ShortID is "claude-" plus its first 8 characters), journal
// day, start hour, and summary card text ("" for no summary).
type digestSession struct {
	native  string
	day     journal.Day
	hour    int
	summary string
	noise   string
}

// card renders a new-format summary card.
func card(driver, kind, headline string, open ...string) string {
	s := "Driver: " + driver + "\nKind: " + kind + "\n" + headline
	for _, o := range open {
		s += "\nOpen: " + o
	}
	return s
}

// digestGroup is one fixture group: plumbing Slug, Cwd (unregistered
// groups only) and sessions.
type digestGroup struct {
	slug, cwd string
	sessions  []digestSession
}

// digestDoc folds the fixture groups into a Document through Fold, so
// GroupKey comes from Fold's own assignment.
func digestDoc(groups ...digestGroup) retroverb.Document {
	var result retroplumbing.Result
	summaries := map[string]string{}
	for _, g := range groups {
		pg := retroplumbing.ProjectGroup{Slug: g.slug, Cwd: g.cwd}
		for _, s := range g.sessions {
			d, err := time.Parse("2006-01-02", string(s.day))
			if err != nil {
				panic(err)
			}
			item := journal.WalkItem{
				Key:     journal.SessionKey{Harness: "claude", NativeID: s.native},
				Session: journal.Session{Harness: "claude", SessionID: s.native, StartedAt: d.Add(time.Duration(s.hour) * time.Hour)},
			}
			facts := retroplumbing.SessionFacts{NoiseReason: s.noise}
			pg.Sessions = append(pg.Sessions, retroplumbing.SessionRow{Item: item, Day: s.day, SessionFacts: facts})
			pg.Entries = append(pg.Entries, retroplumbing.EntryRow{
				Item: item, Day: s.day, SessionFacts: facts,
				Entry: entry.Entry{Frontmatter: entry.Frontmatter{Title: "title " + s.native}},
			})
			if s.summary != "" {
				summaries[item.Key.DirName()] = s.summary
			}
			if result.WindowStart == "" || s.day < result.WindowStart {
				result.WindowStart = s.day
			}
			if s.day > result.Day {
				result.Day = s.day
			}
		}
		result.Groups = append(result.Groups, pg)
	}
	return retroverb.Fold(result, summaries)
}

func digestClient(t *testing.T, answer string) (*llmtest.Server, *llm.Client) {
	t.Helper()
	stub := llmtest.New(t, answer)
	t.Setenv("CLAST_LLM_API_KEY", "sk-test-key")
	// The prompt pair must resolve to the embedded assets, not a host
	// override.
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	client, err := llm.NewClient(cfgWith(stub.URL(), "gpt-test"))
	if err != nil {
		t.Fatalf("llm.NewClient: %v", err)
	}
	return stub, client
}

func build(t *testing.T, doc retroverb.Document, mode retroverb.AgentSessions, client *llm.Client, cacheDir string, refresh bool) (retroverb.Digests, retroverb.RollupStats) {
	t.Helper()
	d, stats, err := retroverb.BuildDigests(context.Background(), doc, mode, client, cacheDir, refresh)
	if err != nil {
		t.Fatalf("BuildDigests: %v", err)
	}
	return d, stats
}

const day1, day2, day3 = journal.Day("2026-11-28"), journal.Day("2026-11-29"), journal.Day("2026-11-30")

func TestFold_GroupKey(t *testing.T) {
	doc := digestDoc(
		digestGroup{slug: "widget"},
		digestGroup{slug: "app (unregistered)", cwd: "/home/u/app"},
		digestGroup{slug: "-"},
	)
	var got []string
	for _, g := range doc.Groups {
		got = append(got, g.GroupKey)
	}
	if want := []string{"widget", "/home/u/app", "-"}; !reflect.DeepEqual(got, want) {
		t.Errorf("GroupKeys = %q, want %q", got, want)
	}
}

func TestBuildDigests_SingleCardMakesNoRequest(t *testing.T) {
	stub, client := digestClient(t, "unused")
	doc := digestDoc(digestGroup{slug: "widget", sessions: []digestSession{
		{native: "aaaa1111-x", day: day1, hour: 9, summary: card("agent", "work", "**#7:** Fixed the cutoff.\nMR !3 merged.", "tag v1")},
	}})

	d, stats := build(t, doc, retroverb.AgentSessionsLine, client, t.TempDir(), false)
	if n := len(stub.Requests()); n != 0 {
		t.Errorf("requests = %d, want 0", n)
	}
	if !reflect.DeepEqual(stats, (retroverb.RollupStats{DigestSkipped: 1})) {
		t.Errorf("stats = %+v, want 1 skipped", stats)
	}
	want := []retroverb.DayDigest{{
		GroupKey: "widget", Slug: "widget", Day: day1,
		Items: []retroverb.DigestItem{{Text: "**#7:** Fixed the cutoff. MR !3 merged.", Agent: true, Sessions: []string{"claude-aaaa1111"}}},
		Open:  []string{"tag v1"},
	}}
	if !reflect.DeepEqual(d.Days, want) {
		t.Errorf("Days = %+v\nwant %+v", d.Days, want)
	}
}

// fourCards is one day of four work cards: a human, then three agent.
// Native ids differ per day; their short ids (first 8 characters) are
// the same every day, so one canned answer fits every day.
func fourCards(day journal.Day) []digestSession {
	d := "-" + string(day)
	return []digestSession{
		{native: "aaaa1111" + d, day: day, hour: 9, summary: card("human", "work", "**Plan:** planned it.", "first open")},
		{native: "bbbb2222" + d, day: day, hour: 10, summary: card("agent", "work", "**Build:** built it.")},
		{native: "cccc3333" + d, day: day, hour: 11, summary: card("agent", "research", "**Probe:** probed it.", "second open")},
		{native: "dddd4444" + d, day: day, hour: 12, summary: card("agent", "work", "**Seal:** sealed it.")},
	}
}

const fourAnswer = "Here are the items:\n" +
	"- [claude-bbbb2222, claude-aaaa1111] 🤖 **Feature:** planned and built it.\n" +
	"- [claude-dddd4444,claude-cccc3333] 🤖 **Probe:** probed and sealed it.\n" +
	"- [claude-zzzz9999] stray item with an unknown id.\n"

func TestBuildDigests_MergesCardsInOneRequest(t *testing.T) {
	stub, client := digestClient(t, fourAnswer)
	doc := digestDoc(digestGroup{slug: "widget", sessions: fourCards(day1)})

	d, stats := build(t, doc, retroverb.AgentSessionsLine, client, t.TempDir(), false)
	reqs := stub.Requests()
	if len(reqs) != 1 {
		t.Fatalf("requests = %d, want 1", len(reqs))
	}
	if !reflect.DeepEqual(stats, (retroverb.RollupStats{DigestRequests: 1})) {
		t.Errorf("stats = %+v, want 1 request", stats)
	}
	user := reqs[0].Messages[len(reqs[0].Messages)-1].Content
	for _, want := range []string{
		"Project: widget\nDay: 2026-11-28\n",
		"[claude-aaaa1111] driver: human, kind: work\n**Plan:** planned it.\nOpen: first open\n\n[claude-bbbb2222] driver: agent, kind: work\n",
		"[claude-cccc3333] driver: agent, kind: research\n",
	} {
		if !strings.Contains(user, want) {
			t.Errorf("user prompt missing %q:\n%s", want, user)
		}
	}

	want := retroverb.DayDigest{
		GroupKey: "widget", Slug: "widget", Day: day1,
		Items: []retroverb.DigestItem{
			// The model's 🤖 on a merge with a human card is dropped.
			{Text: "**Feature:** planned and built it.", Agent: false, Sessions: []string{"claude-aaaa1111", "claude-bbbb2222"}},
			{Text: "**Probe:** probed and sealed it.", Agent: true, Sessions: []string{"claude-cccc3333", "claude-dddd4444"}},
		},
		Open: []string{"first open", "second open"},
	}
	if len(d.Days) != 1 || !reflect.DeepEqual(d.Days[0], want) {
		t.Errorf("Days = %+v\nwant [%+v]", d.Days, want)
	}
}

func TestBuildDigests_CacheHitAndRefresh(t *testing.T) {
	stub, client := digestClient(t, fourAnswer)
	doc := digestDoc(digestGroup{slug: "widget", sessions: fourCards(day1)})
	cacheDir := t.TempDir()

	first, _ := build(t, doc, retroverb.AgentSessionsLine, client, cacheDir, false)
	second, stats := build(t, doc, retroverb.AgentSessionsLine, client, cacheDir, false)
	if n := len(stub.Requests()); n != 1 {
		t.Errorf("requests after a repeat run = %d, want 1", n)
	}
	if !reflect.DeepEqual(stats, (retroverb.RollupStats{DigestHits: 1})) {
		t.Errorf("repeat stats = %+v, want 1 hit", stats)
	}
	if !reflect.DeepEqual(first, second) {
		t.Errorf("cached digests differ:\n%+v\n%+v", first, second)
	}
	if m, _ := filepath.Glob(filepath.Join(cacheDir, "digest", "*.json")); len(m) != 1 {
		t.Errorf("digest cache files = %q, want 1 under digest/", m)
	}

	_, stats = build(t, doc, retroverb.AgentSessionsLine, client, cacheDir, true)
	if n := len(stub.Requests()); n != 2 {
		t.Errorf("requests after --refresh = %d, want 2", n)
	}
	if !reflect.DeepEqual(stats, (retroverb.RollupStats{DigestRequests: 1})) {
		t.Errorf("refresh stats = %+v, want 1 request", stats)
	}
}

// TestBuildDigests_OverlapReuse is the step's done-when: a 1-day run,
// then a 3-day run that contains its day, requests only the new days.
func TestBuildDigests_OverlapReuse(t *testing.T) {
	stub, client := digestClient(t, fourAnswer)
	cacheDir := t.TempDir()

	one := digestDoc(digestGroup{slug: "widget", sessions: fourCards(day3)})
	build(t, one, retroverb.AgentSessionsLine, client, cacheDir, false)
	if n := len(stub.Requests()); n != 1 {
		t.Fatalf("1-day requests = %d, want 1", n)
	}

	// Day 3 holds the exact sessions of the 1-day run.
	var all []digestSession
	for _, day := range []journal.Day{day1, day2, day3} {
		all = append(all, fourCards(day)...)
	}
	three := digestDoc(digestGroup{slug: "widget", sessions: all})

	d, stats := build(t, three, retroverb.AgentSessionsLine, client, cacheDir, false)
	if n := len(stub.Requests()); n != 3 {
		t.Errorf("total requests = %d, want 3 (1 + the 2 new days)", n)
	}
	if !reflect.DeepEqual(stats, (retroverb.RollupStats{DigestHits: 1, DigestRequests: 2})) {
		t.Errorf("3-day stats = %+v, want 1 hit, 2 requests", stats)
	}
	var days []journal.Day
	for _, dd := range d.Days {
		days = append(days, dd.Day)
	}
	if want := []journal.Day{day1, day2, day3}; !reflect.DeepEqual(days, want) {
		t.Errorf("days = %v, want %v (ascending)", days, want)
	}
}

// TestBuildDigests_DisplaySlugChangeKeepsKey: an unregistered group's
// display Slug widens to its full cwd when another cwd in the window
// shares its basename; the digest key must not move with it.
func TestBuildDigests_DisplaySlugChangeKeepsKey(t *testing.T) {
	stub, client := digestClient(t, fourAnswer)
	cacheDir := t.TempDir()

	narrow := digestDoc(digestGroup{slug: "app (unregistered)", cwd: "/home/u/app", sessions: fourCards(day1)})
	build(t, narrow, retroverb.AgentSessionsLine, client, cacheDir, false)

	wide := digestDoc(
		digestGroup{slug: "/home/u/app (unregistered)", cwd: "/home/u/app", sessions: fourCards(day1)},
		digestGroup{slug: "/srv/app (unregistered)", cwd: "/srv/app"},
	)
	d, stats := build(t, wide, retroverb.AgentSessionsLine, client, cacheDir, false)
	if !reflect.DeepEqual(stats, (retroverb.RollupStats{DigestHits: 1})) {
		t.Errorf("stats = %+v, want 1 hit (display slug change must not miss)", stats)
	}
	if got := d.Days[0]; got.GroupKey != "/home/u/app" || got.Slug != "/home/u/app (unregistered)" {
		t.Errorf("GroupKey/Slug = %q/%q", got.GroupKey, got.Slug)
	}
	reqs := stub.Requests()
	if len(reqs) != 1 {
		t.Fatalf("requests = %d, want 1", len(reqs))
	}
	user := reqs[0].Messages[len(reqs[0].Messages)-1].Content
	if !strings.Contains(user, "Project: /home/u/app\n") || strings.Contains(user, "unregistered") {
		t.Errorf("user prompt must name the cwd, not the display slug:\n%s", user)
	}
}

func TestBuildDigests_ReviewsAndNoiseStayOut(t *testing.T) {
	stub, client := digestClient(t, "- [claude-aaaa1111,claude-cccc3333] **Work:** did it.")
	doc := digestDoc(digestGroup{slug: "widget", sessions: []digestSession{
		{native: "aaaa1111-x", day: day1, hour: 9, summary: card("human", "work", "**A:** did a.")},
		{native: "bbbb2222-x", day: day1, hour: 10, summary: card("agent", "review", "**MR !5:** approved.", "re-check")},
		{native: "cccc3333-x", day: day1, hour: 11, summary: "- **Shipped:** old-format bullet"},
		{native: "dddd4444-x", day: day1, hour: 12, summary: card("human", "noise", "nothing")},
		{native: "eeee5555-x", day: day1, hour: 13, noise: retroplumbing.NoiseInterrupted},
		{native: "ffff6666-x", day: day2, hour: 9, summary: card("human", "review", "**MR !6:** changes requested.")},
	}})

	d, _ := build(t, doc, retroverb.AgentSessionsLine, client, t.TempDir(), false)
	reqs := stub.Requests()
	if len(reqs) != 1 {
		t.Fatalf("requests = %d, want 1", len(reqs))
	}
	user := reqs[0].Messages[len(reqs[0].Messages)-1].Content
	for _, absent := range []string{"MR !5", "re-check", "dddd4444", "eeee5555"} {
		if strings.Contains(user, absent) {
			t.Errorf("user prompt carries %q (review or noise):\n%s", absent, user)
		}
	}
	if !strings.Contains(user, "[claude-cccc3333] driver: human, kind: work\n- **Shipped:** old-format bullet") {
		t.Errorf("old-format card should be human work:\n%s", user)
	}

	wantReviews := map[string][]retroverb.ReviewRow{"widget": {
		{Day: day1, Headline: "**MR !5:** approved.", Agent: true, Session: "claude-bbbb2222"},
		{Day: day2, Headline: "**MR !6:** changes requested.", Agent: false, Session: "claude-ffff6666"},
	}}
	if !reflect.DeepEqual(d.Reviews, wantReviews) {
		t.Errorf("Reviews = %+v\nwant %+v", d.Reviews, wantReviews)
	}
	if len(d.Days) != 1 || d.Days[0].Open != nil {
		t.Errorf("Days = %+v, want one day digest with no Open (review Open lines stay out)", d.Days)
	}
}

func TestBuildDigests_HideDropsAgentCards(t *testing.T) {
	stub, client := digestClient(t, fourAnswer)
	doc := digestDoc(digestGroup{slug: "widget", sessions: append(fourCards(day1),
		digestSession{native: "eeee5555-x", day: day1, hour: 13, summary: card("agent", "review", "**MR !5:** approved.")})})

	d, stats := build(t, doc, retroverb.AgentSessionsHide, client, t.TempDir(), false)
	if n := len(stub.Requests()); n != 0 {
		t.Errorf("requests = %d, want 0 (one human card left)", n)
	}
	if !reflect.DeepEqual(stats, (retroverb.RollupStats{DigestSkipped: 1})) {
		t.Errorf("stats = %+v, want 1 skipped", stats)
	}
	if len(d.Reviews) != 0 {
		t.Errorf("Reviews = %+v, want none (agent review hidden)", d.Reviews)
	}
	want := []retroverb.DigestItem{{Text: "**Plan:** planned it.", Sessions: []string{"claude-aaaa1111"}}}
	if len(d.Days) != 1 || !reflect.DeepEqual(d.Days[0].Items, want) || !reflect.DeepEqual(d.Days[0].Open, []string{"first open"}) {
		t.Errorf("Days = %+v, want the human card alone", d.Days)
	}
}

func TestBuildDigests_FallbackOnUnusableAnswer(t *testing.T) {
	perCard := []retroverb.DigestItem{
		{Text: "**Plan:** planned it.", Sessions: []string{"claude-aaaa1111"}},
		{Text: "**Build:** built it.", Agent: true, Sessions: []string{"claude-bbbb2222"}},
		{Text: "**Probe:** probed it.", Agent: true, Sessions: []string{"claude-cccc3333"}},
		{Text: "**Seal:** sealed it.", Agent: true, Sessions: []string{"claude-dddd4444"}},
	}
	for name, answer := range map[string]string{
		"garbage":  "I cannot help with that.",
		"lost ids": "- [claude-aaaa1111, claude-bbbb2222] **Feature:** built it.",
		"no text":  "- [claude-aaaa1111,claude-bbbb2222,claude-cccc3333,claude-dddd4444]",
	} {
		t.Run(name, func(t *testing.T) {
			_, client := digestClient(t, answer)
			doc := digestDoc(digestGroup{slug: "widget", sessions: fourCards(day1)})
			d, _ := build(t, doc, retroverb.AgentSessionsLine, client, t.TempDir(), false)
			if len(d.Days) != 1 || !reflect.DeepEqual(d.Days[0].Items, perCard) {
				t.Errorf("Items = %+v\nwant %+v", d.Days, perCard)
			}
		})
	}
}
