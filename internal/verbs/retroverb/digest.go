package retroverb

// Level 1 of the roll-up (retro-rollup step-07): one digest per
// (project, day), made from that day's cards and cached by them, so a
// closed day is never sent to the LLM again whatever window asks for it.

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode"

	"github.com/procrastivity/clast/internal/clasterr"
	"github.com/procrastivity/clast/internal/journal"
	"github.com/procrastivity/clast/internal/llm"
	"github.com/procrastivity/clast/internal/progress"
	"github.com/procrastivity/clast/internal/prompt"
	"github.com/procrastivity/clast/internal/retrocache"
	retroplumbing "github.com/procrastivity/clast/internal/verbs/retro"
)

// digestSubdir keeps day digests in their own subdirectory of
// retrocache.Dir(), apart from the card summaries, so either can be
// cleared alone.
const digestSubdir = "digest"

// digestCard is one work card as the day-digest prompt reads it.
type digestCard struct {
	id       string // retroplumbing.ShortID
	driver   string
	kind     string
	headline string
	open     []string
	// structured is false for an old-format summary, whose whole text
	// is the headline.
	structured bool
}

// itemText is the text of a digest item made from c alone (a one-card
// day, or the fallback): a structured card's headline lines joined by a
// space; an old-format summary's whole text, verbatim, which can hold
// several lines.
func (c digestCard) itemText() string {
	if !c.structured {
		return c.headline
	}
	return strings.Join(strings.Fields(strings.ReplaceAll(c.headline, "\n", " ")), " ")
}

// BuildDigests is level 1 of the roll-up. For each group of doc, in
// group order, and each journal day of it, ascending, it takes the day's
// entries with a summary that are not noise (deterministic noise has no
// summary; a card of Kind noise is judged noise), in started_at order:
//
//   - mode AgentSessionsHide drops agent cards (work and review) first;
//   - a review card becomes a ReviewRow under the group's GroupKey;
//   - a work or research card is digest input (an old-format summary
//     counts as human work, its whole text the headline).
//
// A day with no work cards has no DayDigest. A day with one work card
// gets a DayDigest of one item made from that card, with no request
// (DigestSkipped). A day with two or more makes one RetroDayDigest
// request (DigestRequests), or serves the cached answer (DigestHits).
//
// Cache key: retrocache.Fingerprint of the rendered RetroDayDigest pair
// and client.Model(), stored under filepath.Join(cacheDir, "digest").
// The rendered pair holds only window-independent facts: the group's
// GroupKey (registered slug, or the full cwd of an unregistered group;
// "(no project)" for the no-project bucket, never the display Slug,
// which widens with the window), the day, and each card's short id,
// driver, kind, headline and Open lines. So the same day digests to the
// same key in any window, and any card change misses. refresh skips the
// cache read and rewrites the entry. The cache holds the model's raw
// answer; parseDigest runs on every read.
//
// Requests run concurrently, at most summarizeConcurrency at a time;
// Digests.Days keeps document order whatever order they finish in.
// client is used only when some day has two or more work cards.
func BuildDigests(ctx context.Context, doc Document, mode AgentSessions, client *llm.Client, cacheDir string, refresh bool) (Digests, RollupStats, error) {
	var stats RollupStats
	out := Digests{Reviews: map[string][]ReviewRow{}}

	type job struct {
		day   int // index into out.Days
		name  string
		cards []digestCard
	}
	var jobs []job

	for _, g := range doc.Groups {
		entries := make([]FoldedEntry, 0, len(g.Entries))
		for _, e := range g.Entries {
			if e.Noise() || (e.Summary == "" && !e.SummaryFailed) || judgedNoise(e.Card) {
				continue
			}
			if mode == AgentSessionsHide && e.Card.Driver == DriverAgent {
				continue
			}
			entries = append(entries, e)
		}
		sort.SliceStable(entries, func(i, j int) bool {
			if entries[i].Day != entries[j].Day {
				return entries[i].Day < entries[j].Day
			}
			return entries[i].Item.Session.StartedAt.Before(entries[j].Item.Session.StartedAt)
		})

		var days []journal.Day
		byDay := map[journal.Day][]digestCard{}
		for _, e := range entries {
			c := cardOf(e)
			if c.structured && c.kind == KindReview {
				out.Reviews[g.GroupKey] = append(out.Reviews[g.GroupKey], ReviewRow{
					Day: e.Day, Headline: c.itemText(), Agent: c.driver == DriverAgent, Session: c.id,
				})
				continue
			}
			if _, ok := byDay[e.Day]; !ok {
				days = append(days, e.Day)
			}
			byDay[e.Day] = append(byDay[e.Day], c)
		}

		name := digestProject(g.GroupKey)
		for _, day := range days {
			cards := byDay[day]
			d := DayDigest{GroupKey: g.GroupKey, Slug: g.Slug, Day: day}
			for _, c := range cards {
				d.Open = append(d.Open, c.open...)
			}
			if len(cards) == 1 {
				d.Items = cardItems(cards)
				stats.DigestSkipped++
			} else {
				jobs = append(jobs, job{day: len(out.Days), name: name, cards: cards})
			}
			out.Days = append(out.Days, d)
		}
	}

	if len(jobs) == 0 {
		return out, stats, nil
	}

	// The same bounded worker pool Summarize uses. A failed LLM request
	// gives that day its card items (cardItems) and goes in
	// stats.DigestFailed; the first other error, or a cancel of the parent
	// context, cancels the rest and is the one reported. Each job writes
	// only its own out.Days slot, so the order is the document's.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	rep := progress.FromContext(ctx)
	defer rep.Clear()
	total := len(jobs)
	rep.Status(digestStatusLabel(0, total, 0))

	var (
		mu       sync.Mutex
		firstErr error
		done     int
		wg       sync.WaitGroup
	)
	next := make(chan job)
	for range min(summarizeConcurrency, len(jobs)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range next {
				d := out.Days[j.day]
				jobCtx := withRetryLabel(ctx, j.name+" "+string(d.Day))
				items, hit, err := digestDay(jobCtx, j.name, d.Day, j.cards, client, cacheDir, refresh)
				mu.Lock()
				switch {
				case err != nil && isSkippable(ctx, err):
					out.Days[j.day].Items = cardItems(j.cards)
					stats.DigestFailed = append(stats.DigestFailed, DigestFailure{
						GroupKey: d.GroupKey, Slug: d.Slug, Day: d.Day, Err: err, index: j.day,
					})
				case err != nil:
					if firstErr == nil {
						firstErr = err
						cancel()
					}
				case hit:
					out.Days[j.day].Items = items
					stats.DigestHits++
				default:
					out.Days[j.day].Items = items
					stats.DigestRequests++
				}
				if err == nil || isSkippable(ctx, err) {
					done++
					rep.Status(digestStatusLabel(done, total, len(stats.DigestFailed)))
				}
				mu.Unlock()
			}
		}()
	}
dispatch:
	for _, j := range jobs {
		select {
		case next <- j:
		case <-ctx.Done():
			break dispatch
		}
	}
	close(next)
	wg.Wait()

	if firstErr != nil {
		return Digests{}, stats, firstErr
	}
	if err := ctx.Err(); err != nil {
		return Digests{}, stats, err
	}
	sort.Slice(stats.DigestFailed, func(i, j int) bool { return stats.DigestFailed[i].index < stats.DigestFailed[j].index })
	return out, stats, nil
}

// digestStatusLabel renders BuildDigests' status line text.
func digestStatusLabel(done, total, failed int) string {
	label := fmt.Sprintf("digesting days %d/%d", done, total)
	if failed > 0 {
		label += fmt.Sprintf(" · %d failed", failed)
	}
	return label
}

// cardOf maps a folded entry onto its digest card. An empty structured
// headline falls back to the entry's title, as HumanDoc does.
func cardOf(e FoldedEntry) digestCard {
	c := digestCard{
		id:         retroplumbing.ShortID(e.Item.Key),
		driver:     e.Card.Driver,
		kind:       e.Card.Kind,
		headline:   e.Card.Headline,
		open:       e.Card.Open,
		structured: e.Card.Structured,
	}
	if c.headline == "" {
		c.headline = e.Entry.Title
	}
	return c
}

// digestProject is the project as the day-digest prompt names it: the
// window-independent GroupKey, with the no-project bucket read as
// "(no project)".
func digestProject(groupKey string) string {
	if groupKey == unprojectedSlug {
		return unprojectedLabel
	}
	return groupKey
}

// digestPromptData fills prompt.RetroDayDigest's placeholders:
// {{project}}, {{day}}, {{cards}}. Each card is a block: a
// "[<id>] driver: <d>, kind: <k>" line, the headline, then one
// "Open: <item>" line per Open item; blocks are separated by a blank
// line.
func digestPromptData(project string, day journal.Day, cards []digestCard) map[string]string {
	blocks := make([]string, len(cards))
	for i, c := range cards {
		var b strings.Builder
		fmt.Fprintf(&b, "[%s] driver: %s, kind: %s\n%s", c.id, c.driver, c.kind, c.headline)
		for _, o := range c.open {
			b.WriteString("\nOpen: " + o)
		}
		blocks[i] = b.String()
	}
	return map[string]string{
		"project": project,
		"day":     string(day),
		"cards":   strings.Join(blocks, "\n\n"),
	}
}

// digestDay renders one day's digest pair, serves the cache (unless
// refresh) or calls the endpoint and stores the answer, then parses it.
func digestDay(ctx context.Context, project string, day journal.Day, cards []digestCard, client *llm.Client, cacheDir string, refresh bool) (items []DigestItem, cacheHit bool, err error) {
	rendered, err := prompt.Render(prompt.RetroDayDigest, digestPromptData(project, day, cards))
	if err != nil {
		return nil, false, clasterr.New("retro.prompt-unavailable",
			fmt.Sprintf("retro: resolving the retro-day-digest prompt pair: %v", err))
	}
	dir := filepath.Join(cacheDir, digestSubdir)
	fingerprint := retrocache.Fingerprint(rendered, client.Model())
	if !refresh {
		if cached, ok := retrocache.Get(dir, fingerprint); ok {
			items, _ := parseDigest(cached, cards)
			return items, true, nil
		}
	}

	text, err := client.Complete(ctx, rendered.System, rendered.User)
	if err != nil {
		return nil, false, clasterr.New("retro.llm-request-failed",
			fmt.Sprintf("retro: digesting %s on %s: %v", project, day, err))
	}
	// Best-effort, as for card summaries: a lost write costs a repeat
	// request on a later run, never this run's answer.
	_ = retrocache.Put(dir, fingerprint, text)

	items, _ = parseDigest(text, cards)
	return items, false, nil
}

// cardItems is one DigestItem per card, in card order: the one-card
// day's digest, and parseDigest's fallback.
func cardItems(cards []digestCard) []DigestItem {
	items := make([]DigestItem, len(cards))
	for i, c := range cards {
		items[i] = DigestItem{Text: c.itemText(), Agent: c.driver == DriverAgent, Sessions: []string{c.id}}
	}
	return items
}

// parseDigest parses a day-digest answer into items, tolerantly, and
// reports whether the answer was used (false: the fallback).
//
// An item line is "- [<id>[,<id>...]] [🤖 ]<text>": surrounding
// whitespace, a "-", "*" or "•" bullet (or none), ids split on commas
// and spaces, and the 🤖 marker before or after the brackets are all
// tolerated. Every other line (preamble, a heading, a code fence) is
// ignored. Within an item, an id no card has is dropped, as is an id an
// earlier item already used; an item left with no ids, or with no text,
// is dropped. Sessions lists the item's ids in card (started_at) order.
//
// The 🤖 rule is enforced here, not trusted: Agent is true only when the
// model wrote 🤖 and every card in the item is agent-driven.
//
// Fallback: when no item survives, or some card's id appears in no
// surviving item, the whole answer is discarded and the day gets one
// item per card, made from the cards themselves (cardItems). A garbled
// or partial answer therefore never makes work disappear; it only loses
// the merge.
func parseDigest(text string, cards []digestCard) ([]DigestItem, bool) {
	index := map[string][]int{}
	for i, c := range cards {
		index[c.id] = append(index[c.id], i)
	}
	claimed := make([]bool, len(cards))

	var items []DigestItem
	text = strings.ReplaceAll(text, "\r\n", "\n")
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r", "\n"), "\n") {
		ids, robot, body, ok := parseDigestLine(line)
		if !ok || body == "" {
			continue
		}
		var members []int
		for _, id := range ids {
			for _, i := range index[id] {
				if !claimed[i] && !slices.Contains(members, i) {
					members = append(members, i)
				}
			}
		}
		if len(members) == 0 {
			continue
		}
		slices.Sort(members)
		item := DigestItem{Text: body, Agent: robot}
		for _, i := range members {
			claimed[i] = true
			item.Sessions = append(item.Sessions, cards[i].id)
			if cards[i].driver != DriverAgent {
				item.Agent = false
			}
		}
		items = append(items, item)
	}

	if len(items) == 0 || slices.Contains(claimed, false) {
		return cardItems(cards), false
	}
	return items, true
}

// robotMarker is the 🤖 the day-digest prompt asks for; a trailing
// variation selector (U+FE0F) is tolerated.
const robotMarker = "🤖"

// parseDigestLine splits one answer line into its bracketed ids, the 🤖
// flag and the item text. ok is false for a line that is not an item.
func parseDigestLine(line string) (ids []string, robot bool, text string, ok bool) {
	s := strings.TrimSpace(line)
	for _, bullet := range []string{"- ", "* ", "• "} {
		if strings.HasPrefix(s, bullet) {
			s = strings.TrimSpace(s[len(bullet):])
			break
		}
	}
	s, robot = trimRobot(s)
	if !strings.HasPrefix(s, "[") {
		return nil, false, "", false
	}
	end := strings.Index(s, "]")
	if end < 0 {
		return nil, false, "", false
	}
	ids = strings.FieldsFunc(s[1:end], func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
	rest, after := trimRobot(strings.TrimSpace(s[end+1:]))
	return ids, robot || after, strings.TrimSpace(rest), len(ids) > 0
}

// trimRobot strips a leading 🤖 marker from s and reports whether there
// was one.
func trimRobot(s string) (string, bool) {
	if !strings.HasPrefix(s, robotMarker) {
		return s, false
	}
	s = strings.TrimPrefix(s[len(robotMarker):], "️")
	return strings.TrimSpace(s), true
}
