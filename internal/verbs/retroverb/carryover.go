package retroverb

// Carry-over: the window pass names each piece of open work by its project
// and id, and Go adds the title and the issue. At a glance is prose, so Go
// only links the ids in it.

import (
	"path"
	"regexp"
	"strings"

	"github.com/procrastivity/clast/internal/forge"
	"github.com/procrastivity/clast/internal/journal"
)

// leadingID is an id at the start of text, with its repository part, and
// what follows it.
var leadingID = regexp.MustCompile(`^((?:[\w.-]+(?:/[\w.-]+)*)?[!#]\d{1,9})(?:[\s:,.-]+(.*))?$`)

// textID finds the ids in text, each with its repository part.
var textID = regexp.MustCompile(`(?:^|[\s(,;:*])((?:[\w.-]+(?:/[\w.-]+)*)?[!#]\d{1,9})\b`)

// parseCarryLine splits "<project> | <id> <words> | <text>". Emphasis
// around the first two fields is dropped. A second field with several ids
// stays whole in Topic. A line without three filled fields is kept whole,
// as Text.
func parseCarryLine(line string) CarryLine {
	parts := strings.SplitN(line, "|", 3)
	if len(parts) != 3 {
		return CarryLine{Text: line}
	}
	field := func(s string) string { return strings.TrimSpace(strings.Trim(strings.TrimSpace(s), "*")) }
	c := CarryLine{Project: field(parts[0]), Topic: field(parts[1]), Text: strings.TrimSpace(parts[2])}
	if c.Project == "" || c.Topic == "" || c.Text == "" {
		return CarryLine{Text: line}
	}
	if m := leadingID.FindStringSubmatch(c.Topic); m != nil && !textID.MatchString(m[2]) {
		c.Ref, c.Topic = m[1], strings.TrimSpace(m[2])
	}
	return c
}

// CarryItem is one Carry-over bullet: open work, and the display name of
// its project ("" when the line did not name one).
type CarryItem struct {
	Project string
	Item    *WorkItem
}

// BuildCarryOver turns the window pass's lines into items, in their
// order. An id is read in its line's project, as Facts.ref does, and a
// request stands under its issue. Lines about one ref share its item. An
// id that does not exist is dropped, and the line's words name the work.
// Ids among the words stand after them, in parentheses.
func BuildCarryOver(doc Document, f Facts, lines []CarryLine) []CarryItem {
	var out []CarryItem
	day := &dayBuilder{byRef: map[forge.Key]*WorkItem{}}
	names := doc.names()
	for _, c := range lines {
		g, known := doc.groupNamed(c.Project)
		note := WorkNote{Text: c.Text}
		project := c.Project
		if known {
			note.refs = f.projectRefs(g)
			project = shownName(g)
		}
		if c.Project == "" {
			day.work.Items = append(day.work.Items, &WorkItem{Text: c.Text, Notes: []WorkNote{{refs: doc.refs()}}})
		} else if r, ok := f.ref(note.refs, f.homeOf(g), c.Ref); ok {
			if r.Key == (forge.Key{}) {
				r.Key.Path = g.GroupKey // unknown: the same id elsewhere is other work
				r.Key.Ref = r.ID
			}
			it := day.at(r)
			if it.Topic == "" {
				it.Topic = c.Topic
			}
			it.Notes = append(it.Notes, note)
		} else {
			it := &WorkItem{Notes: []WorkNote{note}}
			for _, m := range textID.FindAllStringSubmatch(c.Topic, -1) {
				if r, ok := f.ref(note.refs, f.homeOf(g), m[1]); ok {
					it.More = append(it.More, r.WorkRef)
				}
			}
			it.Topic = headingCase(withoutIDs(c.Topic), names)
			if it.Topic == "" {
				it.Topic = "Open work"
			}
			day.work.Items = append(day.work.Items, it)
		}
		for len(out) < len(day.work.Items) {
			out = append(out, CarryItem{Project: project, Item: day.work.Items[len(out)]})
		}
	}
	return out
}

// joiners are the words and marks that stand between ids.
var joiners = regexp.MustCompile(`(?i)^(?:(?:and|to|MRs?|PRs?)\b|[\s,&()–-])+|(?:\b(?:and|to|MRs?|PRs?)|[\s,&()–-])+$`)

// withoutIDs returns words with no ids, and without what joined them.
func withoutIDs(words string) string {
	if !textID.MatchString(words) {
		return words
	}
	return joiners.ReplaceAllString(oneLine(textID.ReplaceAllString(words, " ")), "")
}

// shownName is a group's name as the page's heading has it.
func shownName(g FoldedGroup) string {
	if name := displaySlug(g.Slug); name != "" {
		return name
	}
	return unprojectedLabel
}

// groupNamed finds the group that the window pass calls name.
func (d Document) groupNamed(name string) (FoldedGroup, bool) {
	for _, g := range d.Groups {
		if strings.EqualFold(projectName(g.GroupKey), name) || strings.EqualFold(g.Slug, name) {
			return g, true
		}
	}
	// The model can shorten the path that names an unregistered group.
	base, _, _ := strings.Cut(name, " (")
	var found []FoldedGroup
	for _, g := range d.Groups {
		if strings.Contains(g.GroupKey, "/") && strings.EqualFold(path.Base(g.GroupKey), path.Base(base)) {
			found = append(found, g)
		}
	}
	if len(found) == 1 {
		return found[0], true
	}
	return FoldedGroup{}, false
}

// refs returns every session's refs.
func (d Document) refs() []journal.Ref {
	var out []journal.Ref
	for _, g := range d.Groups {
		out = append(out, g.refs()...)
	}
	return out
}

func (g FoldedGroup) refs() []journal.Ref {
	var out []journal.Ref
	for _, row := range g.Sessions {
		out = append(out, row.Item.Session.Refs...)
	}
	return out
}

// homeOf is g's own project, "" when no session of it says.
func (f Facts) homeOf(g FoldedGroup) string {
	for _, row := range g.Sessions {
		if home := f.Homes[row.Item.Key.DirName()]; home != "" {
			return home
		}
	}
	return ""
}

// projectRefs are the refs that an id in text about g can mean: g's own
// project first, and another project's only for an id its own does not
// have. So one id has one meaning, although the sessions name several
// projects.
func (f Facts) projectRefs(g FoldedGroup) []journal.Ref {
	home := f.homeOf(g)
	own := map[string]journal.Ref{}
	var others []journal.Ref
	for _, r := range g.refs() {
		k, ok := forge.ParseURL(r.URL)
		if ok && strings.EqualFold(k.Host+"/"+k.Path, home) {
			own[r.Ref] = r
		} else {
			others = append(others, r)
		}
	}
	for k, it := range f.Items {
		if strings.EqualFold(k.Host+"/"+k.Path, home) {
			own[k.Ref] = it.Ref(k)
		}
	}
	out := make([]journal.Ref, 0, len(own)+len(others))
	for _, r := range own {
		out = append(out, r)
	}
	for _, r := range others {
		if _, ok := own[r.Ref]; !ok {
			out = append(out, r)
		}
	}
	return out
}

// glanceLead is the bold project name that starts an At a glance bullet.
var glanceLead = regexp.MustCompile(`^\*\*([^*]+?):?\*\*:?\s*`)

// glanceProject splits an At a glance bullet into its project's shown name
// and refs, and the text after the name. ok is false when the bullet
// starts with no known project.
func (f Facts) glanceProject(doc Document, bullet string) (name, text string, refs []journal.Ref, ok bool) {
	m := glanceLead.FindStringSubmatch(bullet)
	if m == nil {
		return "", "", nil, false
	}
	g, ok := doc.groupNamed(m[1])
	if !ok {
		return "", "", nil, false
	}
	return shownName(g), bullet[len(m[0]):], f.projectRefs(g), true
}
