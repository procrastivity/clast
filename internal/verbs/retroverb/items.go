package retroverb

// Grouping: the window's cards sorted into day, then issue, then merge or
// pull request. BuildWork is a pure function of the document and what is
// known about its refs (Facts); render_page.go draws the result.

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/procrastivity/clast/internal/forge"
	"github.com/procrastivity/clast/internal/journal"
	retroplumbing "github.com/procrastivity/clast/internal/verbs/retro"
)

// maxListedRefs is the most refs one session lists under its topic. A
// session with more shows them as one range or count on the topic's line.
const maxListedRefs = 6

// Facts is what BuildWork knows about refs beyond the cards. The zero
// value knows nothing: refs then stand as the cards write them.
type Facts struct {
	// Homes is each session's own project, as a remote key
	// ("host/group/project"), by SessionKey.DirName.
	Homes map[string]string
	// Repos finds another project's remote key by the name a card puts
	// before an id ("widget" in "widget!12").
	Repos map[string]string
	// Items and Missing are the forge's answers (forge.Result).
	Items   map[forge.Key]forge.Item
	Missing map[forge.Key]bool
}

// Work is a window's work, grouped.
type Work struct {
	// Days holds every (project, day) with an item, in document order:
	// group order, then day ascending.
	Days []DayWork
	// Reviews holds the review sessions by GroupKey, in day then start
	// order, when BuildWork kept them out of Days.
	Reviews map[string][]ReviewRow
	// Hidden counts the agent sessions that mode hide left out.
	Hidden int
}

// DayWork is one project's work on one day. GroupKey is the
// window-independent group identity (FoldedGroup.GroupKey).
type DayWork struct {
	GroupKey string
	Slug     string
	Day      journal.Day
	// Items are in order of the first session that worked on them.
	Items []*WorkItem
	// Open is every Open line of the day's sessions, as the cards write
	// them: the window pass's Carry-over input.
	Open []string
}

// WorkItem is one bullet with what nests under it. It is one of:
//
//   - a ref (Ref set): an issue with its sessions' Notes and its merge
//     requests as Items, or a merge request with its Notes;
//   - a topic (Topic set, Ref nil): one session that names no ref, or
//     several that share no issue. Notes holds the session's own note,
//     Items the refs, or More when there are too many to list;
//   - plain text (Text set): a session with no card in the current
//     format. Its one Note holds what nests under the text.
type WorkItem struct {
	Ref *WorkRef
	// Topic is the words for a ref too, when its forge title is unknown.
	// It is set only by a session that worked on that ref alone.
	Topic string
	Text  string
	// Review is true when a review session worked on the ref, and State
	// is the last verdict one posted ("" when the card names none).
	Review bool
	State  string
	Notes  []WorkNote
	Items  []*WorkItem
	More   []WorkRef
}

// WorkRef is one ref as the page writes it: the short id, with the
// repository's name in front when it is in another project than the
// session's. Key is zero when the ref's project is unknown, and URL is ""
// when nothing proves the ref.
type WorkRef struct {
	ID   string
	Key  forge.Key
	Kind string // a journal.Ref kind, "" when unknown
	URL  string
}

// WorkNote is one session's note on one item. Session is its short id
// (retroplumbing.ShortID).
type WorkNote struct {
	Session string
	Text    string
	Agent   bool
	// Open is the session's Open lines, on its first note only and only
	// for an agent session in mode full.
	Open []string

	refs []journal.Ref // the session's proven refs, for linking Text
}

// ReviewRow is one review session, for the roll-up page's table.
type ReviewRow struct {
	Day     journal.Day
	Session string
	Agent   bool
	// Topic names the review when it has no Requests, or none with a
	// known title.
	Topic string
	// Requests are the merge or pull requests reviewed. Issues are the
	// ones they belong to, or with no request the issues on the card.
	Requests, Issues []WorkRef
	// Others are the card's issues when it has requests too: a follow-up
	// that the reviewer filed, for example.
	Others []WorkRef
	State  string // "" when the card names none
	Note   string

	refs []journal.Ref
}

// BuildWork groups doc's sessions. The rules, per project and day, for a
// session whose card names its work (Card.ByRef):
//
//   - Its refs are resolved against its own proven refs and f
//     (Facts.resolve). An issue whose merge request the session also
//     lists is dropped, since that request stands under it.
//   - A merge or pull request stands under its issue, and one with no
//     known issue stands alone. An issue the session worked on directly
//     is an item of its own. Several sessions on one ref share its item,
//     each with its own note.
//   - A session with one ref gives it the whole session's note. With
//     several, each ref gets its Ref line's note.
//   - Two or more requests with no issue are listed under the session's
//     topic, after the session's note. When the session has more than
//     maxListedRefs refs with no issue, the topic's line counts them.
//   - A session with no ref is a topic.
//
// Any other session is a plain item: its headline (or title), with the
// rest of its summary nested. Noise is left out, and mode hide leaves out
// agent sessions.
//
// rollup is the roll-up page's selection: reviews go to Work.Reviews, and
// a session with no entry is left out.
func BuildWork(doc Document, mode AgentSessions, f Facts, rollup bool) Work {
	out := Work{Reviews: map[string][]ReviewRow{}}
	names := doc.names()
	for _, g := range doc.Groups {
		entries := make(map[string]FoldedEntry, len(g.Entries))
		for _, e := range g.Entries {
			entries[e.Item.Key.DirName()] = e
		}
		var rows []retroplumbing.SessionRow
		for _, r := range g.sessions() {
			if !r.Noise() {
				rows = append(rows, r)
			}
		}
		sort.SliceStable(rows, func(i, j int) bool {
			if rows[i].Day != rows[j].Day {
				return rows[i].Day < rows[j].Day
			}
			return rows[i].Item.Session.StartedAt.Before(rows[j].Item.Session.StartedAt)
		})

		var day *dayBuilder
		flush := func() {
			if day != nil && len(day.work.Items) > 0 {
				out.Days = append(out.Days, day.work)
			}
			day = nil
		}
		for _, r := range rows {
			if day == nil || day.work.Day != r.Day {
				flush()
				day = &dayBuilder{
					work:  DayWork{GroupKey: g.GroupKey, Slug: g.Slug, Day: r.Day},
					byRef: map[forge.Key]*WorkItem{},
				}
			}
			e, ok := entries[r.Item.Key.DirName()]
			if !ok && rollup {
				continue
			}
			agent := e.Card.Driver == DriverAgent
			if agent && mode == AgentSessionsHide {
				out.Hidden++
				continue
			}
			s := session{
				row: r, entry: e, curated: ok,
				note: WorkNote{Session: retroplumbing.ShortID(r.Item.Key), Agent: agent, refs: r.Item.Session.Refs},
			}
			if agent && mode == AgentSessionsFull {
				s.note.Open = e.Card.Open
			}
			if e.Card.ByRef {
				s.refs = f.resolve(r, e.Card.Refs)
				s.topic = headingCase(e.Card.Topic, names)
				if s.topic == "" {
					s.topic = r.Title
				}
			}
			if rollup && e.Card.Structured && e.Card.Kind == KindReview {
				out.Reviews[g.GroupKey] = append(out.Reviews[g.GroupKey], s.reviewRow())
				continue
			}
			day.work.Open = append(day.work.Open, e.Card.Open...)
			if e.Card.ByRef {
				day.add(s)
			} else {
				day.work.Items = append(day.work.Items, s.plain())
			}
		}
		flush()
	}
	return out
}

// names are the projects' names, in lower case.
func (d Document) names() map[string]bool {
	names := map[string]bool{}
	for _, g := range d.Groups {
		names[strings.ToLower(g.Slug)] = true
	}
	return names
}

// session is one session on its way into a day's items.
type session struct {
	row     retroplumbing.SessionRow
	entry   FoldedEntry
	curated bool
	topic   string
	refs    []sessionRef
	note    WorkNote // its Text is set per item
}

type sessionRef struct {
	WorkRef
	note   string
	parent *WorkRef // its issue, when the forge has it
}

// isRequest reports whether r is a merge or pull request. An unknown "#N"
// is read as an issue.
func (r WorkRef) isRequest() bool {
	return r.Kind == journal.RefMR || r.Kind == journal.RefPR || (r.Kind == "" && strings.Contains(r.ID, "!"))
}

// identity is what makes two refs the same item on one day.
func (r WorkRef) identity() forge.Key {
	if r.Key == (forge.Key{}) {
		return forge.Key{Ref: strings.ToLower(r.ID)}
	}
	return r.Key
}

// dayBuilder collects one day's items.
type dayBuilder struct {
	work  DayWork
	byRef map[forge.Key]*WorkItem
}

// add places one ByRef session.
func (d *dayBuilder) add(s session) {
	whole := s.entry.Card.Note
	if s.row.Item.Stale() {
		whole = strings.TrimSpace(whole + " (stale)")
	}
	note := func(text string) WorkNote {
		n := s.note
		n.Text = text
		s.note.Open = nil // on the session's first note only
		return n
	}

	if len(s.refs) == 1 {
		it := d.at(s.refs[0])
		if it.Topic == "" {
			it.Topic = s.entry.Card.Topic
		}
		s.mark(it)
		it.Notes = append(it.Notes, note(whole))
		return
	}

	var listed, alone []sessionRef
	for _, r := range s.refs {
		switch {
		case r.note == "" || (r.parent == nil && r.isRequest()):
			listed = append(listed, r)
		case r.parent == nil:
			alone = append(alone, r)
		}
	}
	if len(listed)+len(alone) > maxListedRefs {
		listed, alone = nil, nil
		for _, r := range s.refs {
			if r.note == "" || r.parent == nil {
				listed = append(listed, r)
			}
		}
	}

	// The refs that stand under an issue or alone, in the card's order.
	// One listed ref needs no topic above it.
	single := len(listed) == 1
	placed := false
	for _, r := range s.refs {
		if !single && slices.ContainsFunc(listed, func(l sessionRef) bool { return l.identity() == r.identity() }) {
			continue
		}
		text := r.note
		if text == "" {
			text = whole
		}
		it := d.at(r)
		s.mark(it)
		it.Notes = append(it.Notes, note(text))
		placed = true
	}
	if placed && (single || len(listed) == 0) {
		return
	}

	topic := &WorkItem{Topic: s.topic, Notes: []WorkNote{note(whole)}}
	if len(listed) > maxListedRefs {
		for _, r := range listed {
			topic.More = append(topic.More, r.WorkRef)
		}
	} else {
		for _, r := range listed {
			ref := r.WorkRef
			sub := &WorkItem{Ref: &ref}
			s.mark(sub)
			sub.Notes = []WorkNote{note(r.note)}
			topic.Items = append(topic.Items, sub)
		}
	}
	if s.entry.Card.Kind == KindReview && len(topic.Items) == 0 {
		topic.Review, topic.State = true, s.entry.Card.State
	}
	d.work.Items = append(d.work.Items, topic)
}

// mark puts a review session's verdict on a request.
func (s session) mark(it *WorkItem) {
	if s.entry.Card.Kind != KindReview || it.Ref.Kind == journal.RefIssue || it.Ref.Kind == journal.RefWorkItem {
		return
	}
	it.Review = true
	if s.entry.Card.State != "" {
		it.State = s.entry.Card.State
	}
}

// at returns r's item, made in its place (under its issue, or alone) when
// the day does not have it yet.
func (d *dayBuilder) at(r sessionRef) *WorkItem {
	if it := d.byRef[r.identity()]; it != nil {
		return it
	}
	ref := r.WorkRef
	it := &WorkItem{Ref: &ref}
	if r.parent != nil {
		issue := d.at(sessionRef{WorkRef: *r.parent})
		issue.Items = append(issue.Items, it)
	} else {
		d.work.Items = append(d.work.Items, it)
	}
	d.byRef[r.identity()] = it
	return it
}

// plain is the item of a session with no ByRef card.
func (s session) plain() *WorkItem {
	c := s.entry.Card
	var text, body string
	switch {
	case !s.curated:
	case s.entry.SummaryFailed:
		text = strings.TrimSpace(s.title() + " " + summaryFailedMark)
	case !c.Structured:
		body = s.entry.Summary
	default:
		first, rest, _ := strings.Cut(c.Headline, "\n")
		text, body = first, rest
	}
	n := s.note
	n.Text = body
	return &WorkItem{Text: retroplumbing.SessionTitle(s.row, text), Notes: []WorkNote{n}}
}

func (s session) title() string {
	if s.row.Title != "" {
		return s.row.Title
	}
	return s.entry.Entry.Title
}

// reviewRow is a review session as a row of the table.
func (s session) reviewRow() ReviewRow {
	c := s.entry.Card
	row := ReviewRow{
		Day: s.row.Day, Agent: s.note.Agent, Session: s.note.Session, refs: s.note.refs,
		Topic: s.topic, State: c.State, Note: c.Note,
	}
	if !c.ByRef {
		row.Topic, row.Note = s.title(), oneLine(c.Headline)
		return row
	}
	for _, r := range s.refs {
		if !r.isRequest() {
			row.Others = append(row.Others, r.WorkRef)
			continue
		}
		row.Requests = append(row.Requests, r.WorkRef)
		if r.parent != nil && !slices.ContainsFunc(row.Issues, func(i WorkRef) bool { return i.identity() == r.parent.identity() }) {
			row.Issues = append(row.Issues, *r.parent)
		}
	}
	if len(row.Requests) == 0 {
		row.Issues, row.Others = row.Others, nil
	}
	return row
}

// reviewWord is a review's verdict as the page writes it, "" for no
// review.
func reviewWord(review bool, state string) string {
	switch {
	case !review:
		return ""
	case state == "":
		return "review"
	case state == StateNone:
		return "not posted"
	default:
		return state
	}
}

// headingCase is a topic as a heading: its first letter in upper case,
// unless its first word is a project's name or has a digit or a capital
// of its own.
func headingCase(topic string, names map[string]bool) string {
	first, _, _ := strings.Cut(topic, " ")
	if first == "" || names[strings.ToLower(first)] || strings.ContainsFunc(first, func(r rune) bool {
		return !unicode.IsLower(r) && r != '-' && r != ',' && r != '\''
	}) {
		return topic
	}
	r, n := utf8.DecodeRuneInString(topic)
	return string(unicode.ToUpper(r)) + topic[n:]
}

// cardID splits a CardRef's ID into its repository part and "!N" or "#N".
var cardID = regexp.MustCompile(`^(.*?)([!#]\d{1,9})$`)

// resolve turns the ids of one session's card into refs, in the card's
// order, each once.
//
// The session's own proven refs decide which project an id is in: the
// session's project first, else the only other one they name. With no
// proof, an id with no repository part is in the session's project, and
// one with it is in the project f.Repos has under that name. "#N" is read
// as "!N" when the session proves that merge request and no such issue.
//
// An id that nothing proves and that the forge says does not exist is
// dropped: the model made it up, or misread it. An issue that is the
// parent of another ref in the list is dropped too.
func (f Facts) resolve(row retroplumbing.SessionRow, card []CardRef) []sessionRef {
	home := f.Homes[row.Item.Key.DirName()]
	var out []sessionRef
	for _, c := range card {
		if r, ok := f.ref(row.Item.Session.Refs, home, c.ID); ok {
			r.note = c.Note
			out = append(out, r)
		}
	}

	seen := map[forge.Key]bool{}
	parents := map[forge.Key]bool{}
	for _, r := range out {
		if r.parent != nil {
			parents[r.parent.identity()] = true
		}
	}
	kept := out[:0]
	for _, r := range out {
		if id := r.identity(); !seen[id] && !parents[id] {
			seen[id] = true
			kept = append(kept, r)
		}
	}
	return kept
}

// ref turns one id into a ref with its issue, read as resolve says. ok is
// false for text that is no id, and for an id that nothing proves and
// that the forge says does not exist.
func (f Facts) ref(refs []journal.Ref, home, id string) (r sessionRef, ok bool) {
	m := cardID.FindStringSubmatch(id)
	if m == nil {
		return sessionRef{}, false
	}
	key, proof := f.locate(refs, home, strings.Trim(m[1], "/"), m[2])
	if key == (forge.Key{}) && proof == nil {
		return sessionRef{WorkRef: WorkRef{ID: id}}, true
	}
	r = sessionRef{WorkRef: WorkRef{ID: displayID(key, home, id), Key: key}}
	if proof != nil {
		r.Kind, r.URL = proof.Kind, proof.URL
	}
	it, found := f.Items[key]
	if !found {
		return r, proof != nil || !f.Missing[key]
	}
	r.Kind, r.URL = it.Kind, it.URL
	if it.Issue != nil && *it.Issue != key {
		if issue, ok := f.Items[*it.Issue]; ok {
			near := home
			if near == "" {
				near = key.Host + "/" + key.Path
			}
			r.parent = &WorkRef{ID: displayID(*it.Issue, near, it.Issue.Ref), Key: *it.Issue, Kind: issue.Kind, URL: issue.URL}
		}
	}
	return r, true
}

// locate finds the item an id names. proof is the session's own link to
// it, nil when it has none. The zero key means the project is unknown.
func (f Facts) locate(refs []journal.Ref, home, repo, short string) (key forge.Key, proof *journal.Ref) {
	if repo != "" && strings.EqualFold(repo, path.Base(home)) {
		repo = "" // the session's own project, named in full
	}
	homeHost, homePath, _ := strings.Cut(home, "/")
	if homeHost == forge.GitHubHost && repo == "" {
		short = "#" + short[1:] // GitHub has no "!N"
	}

	find := func(short string) (forge.Key, *journal.Ref, bool) {
		var k forge.Key
		var p *journal.Ref
		several := false
		for i, r := range refs {
			got, ok := forge.ParseURL(r.URL)
			if r.Ref != short || !ok || (repo != "" && !inRepo(got.Path, repo)) {
				continue
			}
			if repo == "" && got.Host == homeHost && strings.EqualFold(got.Path, homePath) {
				return got, &refs[i], true
			}
			several = several || (p != nil && got != k)
			k, p = got, &refs[i]
		}
		if p == nil || several {
			return forge.Key{}, nil, p != nil
		}
		return k, p, true
	}

	key, proof, seen := find(short)
	if proof != nil {
		return key, proof
	}
	if !seen && short[0] == '#' {
		if k, p, _ := find("!" + short[1:]); p != nil {
			return k, p
		}
	}
	project := home
	if repo != "" {
		project = f.Repos[strings.ToLower(repo)]
	}
	host, p, ok := strings.Cut(project, "/")
	if !ok {
		return forge.Key{}, nil
	}
	if host == forge.GitHubHost {
		short = "#" + short[1:]
	}
	return forge.Key{Host: host, Path: p, Ref: short}, nil
}

// inRepo reports whether project is the one a card names repo: its whole
// path or the last part of it.
func inRepo(project, repo string) bool {
	p, r := strings.ToLower(project), strings.ToLower(repo)
	return p == r || strings.HasSuffix(p, "/"+r)
}

// displayID writes key's short id, with its repository's name in front
// when it is not in near. asWritten stands in while either is unknown.
func displayID(key forge.Key, near, asWritten string) string {
	switch {
	case key == (forge.Key{}) || near == "":
		return asWritten
	case strings.EqualFold(key.Host+"/"+key.Path, near):
		return key.Ref
	default:
		return path.Base(key.Path) + key.Ref
	}
}

// rangeParts shortens many refs to a few parts, in the order their
// projects first appear. A project's refs are listed when they are few,
// with a run of three or more as "first to last". When a project's refs
// are many and have gaps, they become a count and their range.
func rangeParts(refs []WorkRef, link func(WorkRef) string) string {
	type numbered struct {
		WorkRef
		n int
	}
	groups := map[string][]numbered{}
	var order []string
	for _, r := range refs {
		m := cardID.FindStringSubmatch(r.ID)
		if m == nil {
			continue
		}
		n, _ := strconv.Atoi(m[2][1:])
		name := m[1] + m[2][:1]
		if _, ok := groups[name]; !ok {
			order = append(order, name)
		}
		groups[name] = append(groups[name], numbered{r, n})
	}

	var parts []string
	for _, name := range order {
		g := groups[name]
		slices.SortFunc(g, func(a, b numbered) int { return a.n - b.n })
		var runs []string
		for i := 0; i < len(g); {
			j := i
			for j+1 < len(g) && g[j+1].n == g[j].n+1 {
				j++
			}
			if j-i >= 2 {
				runs = append(runs, link(g[i].WorkRef)+" to "+link(g[j].WorkRef))
			} else {
				for ; i < j; i++ {
					runs = append(runs, link(g[i].WorkRef))
				}
				runs = append(runs, link(g[j].WorkRef))
			}
			i = j + 1
		}
		if len(g) > maxListedRefs && len(runs) > 1 {
			runs = []string{fmt.Sprintf("%d %s, %s to %s", len(g), refNoun(g[0].WorkRef), link(g[0].WorkRef), link(g[len(g)-1].WorkRef))}
		}
		parts = append(parts, runs...)
	}
	return strings.Join(parts, ", ")
}

func refNoun(r WorkRef) string {
	switch {
	case r.Kind == journal.RefPR:
		return "PRs"
	case r.isRequest():
		return "MRs"
	default:
		return "issues"
	}
}

// promptLines is it for the window pass: one line per note, each led by
// the ids and words that name its work. A ref reads as its label, like on
// the page. issue is the id of the issue it stands under, "" for none.
func (it *WorkItem) promptLines(labels map[forge.Key]Label, issue string) []string {
	lead, under := it.Topic, ""
	switch {
	case it.Text != "":
		lead = oneLine(it.Text)
	case it.Ref != nil:
		words := it.Topic
		if l, ok := labels[it.Ref.Key]; ok {
			words = l.Text
		}
		lead = strings.TrimSpace(it.Ref.ID + " " + words)
		if issue != "" {
			lead += " (issue " + issue + ")"
		}
		if !it.Ref.isRequest() {
			under = it.Ref.ID
		}
	case len(it.More) > 0:
		lead += " (" + rangeParts(it.More, func(r WorkRef) string { return r.ID }) + ")"
	}
	if w := reviewWord(it.Review, it.State); w != "" {
		lead += " (" + w + ")"
	}
	var out []string
	for _, n := range it.Notes {
		line := lead
		if text := oneLine(n.Text); text != "" {
			line += ": " + text
		}
		out = append(out, line)
	}
	for _, sub := range it.Items {
		out = append(out, sub.promptLines(labels, under)...)
	}
	return out
}
