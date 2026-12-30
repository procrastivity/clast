package retroverb

// Short labels for refs: the few words that stand beside "!N" or "#N".
// A title that is short enough once cleaned is its own label. A longer
// one, and the title of a merge or pull request that stands under its
// issue, goes to the LLM.

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/procrastivity/clast/internal/clasterr"
	"github.com/procrastivity/clast/internal/forge"
	"github.com/procrastivity/clast/internal/journal"
	"github.com/procrastivity/clast/internal/llm"
	"github.com/procrastivity/clast/internal/progress"
	"github.com/procrastivity/clast/internal/prompt"
	"github.com/procrastivity/clast/internal/retrocache"
	retroplumbing "github.com/procrastivity/clast/internal/verbs/retro"
)

// labelSubdir keeps labels in their own subdirectory of retrocache.Dir().
const labelSubdir = "label"

// sameAnswer is what the prompt asks for when a title only repeats its
// issue's.
const sameAnswer = "same"

// Label is the words beside one ref.
type Label struct {
	Text string
	// Same reports that the title says what its issue's title says, so
	// under that issue the ref needs no words. Text still holds the title,
	// for a place where the ref stands alone.
	Same bool
}

// LabelStats counts where BuildLabels' labels came from.
type LabelStats struct {
	Kept     int // the cleaned title, with no LLM answer needed
	Hits     int // cached LLM answers
	Requests int
	Rejected int                 // answers refused by checkLabel; the title was used
	Failed   map[forge.Key]error // failed requests; the title was used
}

// titlePrefix is one piece of bookkeeping at the front of a title: a
// draft mark, a ticket number, a [tag], or a conventional-commit type.
var titlePrefix = regexp.MustCompile(`(?i)^(?:(?:draft|wip):\s*` +
	`|[#&]\d+\s*(?:[-:]\s*)?` +
	`|\d{1,7}\s+-\s+|\d{5,}\s*[-:]?\s+` +
	`|\[[^\]]*\]\s*` +
	`|(?:feat|fix|docs|chore|refactor|tests?|perf|ci|build|style|revert)(?:\([^)]*\))?!?:\s*)`)

// cleanTitle returns title on one line without its bookkeeping prefixes.
// A title made of nothing else keeps its last one.
func cleanTitle(title string) string {
	t := strings.Join(strings.Fields(title), " ")
	for {
		next := strings.TrimSpace(titlePrefix.ReplaceAllString(t, ""))
		if next == t || next == "" {
			return t
		}
		t = next
	}
}

// sameTitle compares two cleaned titles by their letters and digits.
func sameTitle(a, b string) bool {
	norm := func(s string) string {
		return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r)
		}), " ")
	}
	return norm(a) != "" && norm(a) == norm(b)
}

var digits = regexp.MustCompile(`\d+`)

// checkLabel reports whether answer can stand as title's label: one
// line of at most maxChars characters, with no number title lacks.
func checkLabel(answer, title string, maxChars int) bool {
	if answer == "" || strings.ContainsAny(answer, "\r\n") || utf8.RuneCountInString(answer) > maxChars {
		return false
	}
	have := digits.FindAllString(title, -1)
	for _, n := range digits.FindAllString(answer, -1) {
		if !slices.Contains(have, n) {
			return false
		}
	}
	return true
}

// cutTitle shortens s to at most maxChars characters, at a word, with an
// ellipsis. A first word that is too long is cut inside.
func cutTitle(s string, maxChars int) string {
	r := []rune(s)
	if len(r) <= maxChars {
		return s
	}
	cut := string(r[:maxChars-1])
	if !unicode.IsSpace(r[maxChars-1]) {
		if i := strings.LastIndexByte(cut, ' '); i > 0 {
			cut = cut[:i]
		}
	}
	return strings.TrimRight(cut, " ,;:-–—(") + "…"
}

// labelWords turns the character limit into the word counts the prompt
// asks for: a model counts words well and characters badly.
func labelWords(maxChars int) (about, most int) {
	most = max(2, maxChars/7)
	return max(1, most*4/5), most
}

// labelKind is a ref kind as the prompt names it.
func labelKind(kind string) string {
	switch kind {
	case journal.RefMR:
		return "merge request"
	case journal.RefPR:
		return "pull request"
	default:
		return "issue"
	}
}

// WithIssues returns res with the related issues of its items added, so
// BuildLabels can set each request's title against its issue's. An
// issue the lookup does not find is left out.
func WithIssues(ctx context.Context, res forge.Result, lookup ForgeLookup) (forge.Result, forge.FactStats, error) {
	var ask []forge.Key
	for _, it := range res.Items {
		if it.Issue == nil || res.Missing[*it.Issue] || slices.Contains(ask, *it.Issue) {
			continue
		}
		if _, ok := res.Items[*it.Issue]; !ok {
			ask = append(ask, *it.Issue)
		}
	}
	if len(ask) == 0 {
		return res, forge.FactStats{}, nil
	}
	got, stats, err := lookup(ctx, ask)
	if err != nil {
		return res, stats, err
	}
	out := forge.Result{
		Items:    make(map[forge.Key]forge.Item, len(res.Items)+len(got.Items)),
		Missing:  map[forge.Key]bool{},
		Failures: append(slices.Clone(res.Failures), got.Failures...),
	}
	for _, r := range []forge.Result{res, got} {
		for k, it := range r.Items {
			out.Items[k] = it
		}
		for k := range r.Missing {
			out.Missing[k] = true
		}
	}
	return out, stats, nil
}

// titles returns the forge items that w names on a line of its own, for
// BuildLabels. A ref in a count or range (WorkItem.More) has no words
// beside it, so it needs no label.
func (w Work) titles(items map[forge.Key]forge.Item) map[forge.Key]forge.Item {
	out := map[forge.Key]forge.Item{}
	for _, d := range w.Days {
		addTitles(out, d.Items, items)
	}
	for _, rows := range w.Reviews {
		for _, row := range rows {
			for _, ref := range slices.Concat(row.Issues, row.Requests) {
				if item, ok := items[ref.Key]; ok {
					out[ref.Key] = item
				}
			}
		}
	}
	return out
}

// addTitles adds to out the forge items that list and what nests under it
// name.
func addTitles(out map[forge.Key]forge.Item, list []*WorkItem, items map[forge.Key]forge.Item) {
	for _, it := range list {
		if it.Ref != nil {
			if item, ok := items[it.Ref.Key]; ok {
				out[it.Ref.Key] = item
			}
		}
		addTitles(out, it.Items, items)
	}
}

// carryTitles returns the forge items that carry names and have has no
// label for. An issue comes with its request, so that BuildLabels can
// compare their titles.
func carryTitles(carry []CarryItem, have map[forge.Key]Label, items map[forge.Key]forge.Item) map[forge.Key]forge.Item {
	named := map[forge.Key]forge.Item{}
	for _, c := range carry {
		addTitles(named, []*WorkItem{c.Item}, items)
	}
	out := map[forge.Key]forge.Item{}
	for k, it := range named {
		if _, ok := have[k]; ok {
			continue
		}
		out[k] = it
		if it.Issue != nil {
			if issue, ok := items[*it.Issue]; ok {
				out[*it.Issue] = issue
			}
		}
	}
	return out
}

// add counts more's labels into s.
func (s *LabelStats) add(more LabelStats) {
	s.Kept += more.Kept
	s.Hits += more.Hits
	s.Requests += more.Requests
	s.Rejected += more.Rejected
	for k, err := range more.Failed {
		s.Failed[k] = err
	}
}

// labelFailureLine is the one stderr line for a run's failed label
// requests, "" when there were none.
func labelFailureLine(failed map[forge.Key]error) string {
	if len(failed) == 0 {
		return ""
	}
	var first string
	for _, err := range failed {
		if first == "" || err.Error() < first {
			first = err.Error()
		}
	}
	more := ""
	if n := len(failed) - 1; n > 0 {
		more = fmt.Sprintf(" (and %d more)", n)
	}
	return first + more + "; the title is cut instead"
}

// BuildLabels gives every item a label. The cleaned title is the label
// when it is at most limits.Title characters and has no issue beside it
// in items (WithIssues). Every other title makes one RetroRefLabel
// request, or serves its cached answer. An answer checkLabel refuses, a
// failed request and a nil client all fall back to the cleaned title,
// cut at a word, so a label problem never costs the page an item.
//
// Cache key: retrocache.Fingerprint of the rendered pair and
// client.Model(), under filepath.Join(cacheDir, "label"). The cache holds
// the raw answer and checkLabel runs on every read, so a changed limit
// applies to cached answers too. refresh skips the read and rewrites.
//
// The error is ctx's, or an unavailable prompt pair.
func BuildLabels(ctx context.Context, items map[forge.Key]forge.Item, limits retroplumbing.LabelLimits, client *llm.Client, cacheDir string, refresh bool) (map[forge.Key]Label, LabelStats, error) {
	type job struct {
		key                forge.Key
		kind, title, issue string
	}
	out := make(map[forge.Key]Label, len(items))
	stats := LabelStats{Failed: map[forge.Key]error{}}
	fallback := func(title string) Label {
		return Label{Text: cutTitle(title, max(limits.Title, limits.Label))}
	}

	var jobs []job
	for k, it := range items {
		title, issue := cleanTitle(it.Title), ""
		if it.Issue != nil && *it.Issue != k {
			if rel, ok := items[*it.Issue]; ok {
				issue = cleanTitle(rel.Title)
			}
		}
		same := issue != "" && sameTitle(title, issue)
		if same || client == nil || (issue == "" && utf8.RuneCountInString(title) <= limits.Title) {
			l := fallback(title)
			l.Same = same
			out[k] = l
			stats.Kept++
			continue
		}
		jobs = append(jobs, job{key: k, kind: labelKind(it.Kind), title: title, issue: issue})
	}
	if len(jobs) == 0 {
		return out, stats, ctx.Err()
	}

	// The worker pool of Summarize, with its rule: a
	// failed request skips one item, any other error ends the run.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	rep := progress.FromContext(ctx)
	defer rep.Clear()
	rep.Status(fmt.Sprintf("shortening titles 0/%d", len(jobs)))
	var (
		mu       sync.Mutex
		done     int
		firstErr error
		wg       sync.WaitGroup
	)
	next := make(chan job)
	for range min(summarizeConcurrency, len(jobs)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range next {
				name := "label " + j.key.Path + j.key.Ref
				answer, hit, err := askLabel(withRetryLabel(ctx, name), name, j.kind, j.title, j.issue, limits.Label, client, cacheDir, refresh)
				mu.Lock()
				l := fallback(j.title)
				switch {
				case err != nil && isSkippable(ctx, err):
					stats.Failed[j.key] = err
				case err != nil:
					if firstErr == nil {
						firstErr = err
						cancel()
					}
				default:
					if hit {
						stats.Hits++
					} else {
						stats.Requests++
					}
					switch {
					case j.issue != "" && strings.EqualFold(strings.TrimSuffix(answer, "."), sameAnswer):
						l.Same = true
					case checkLabel(answer, j.title, limits.Label):
						l.Text = answer
					default:
						stats.Rejected++
					}
				}
				out[j.key] = l
				done++
				rep.Status(fmt.Sprintf("shortening titles %d/%d", done, len(jobs)))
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
		return nil, stats, firstErr
	}
	if err := ctx.Err(); err != nil {
		return nil, stats, err
	}
	return out, stats, nil
}

// askLabel returns the model's raw answer for one title, trimmed.
func askLabel(ctx context.Context, name, kind, title, issue string, maxChars int, client *llm.Client, cacheDir string, refresh bool) (answer string, cacheHit bool, err error) {
	if issue == "" {
		issue = "none"
	}
	about, most := labelWords(maxChars)
	rendered, err := prompt.Render(prompt.RetroRefLabel, map[string]string{
		"kind": kind, "title": title, "issue": issue,
		"words": strconv.Itoa(about), "max_words": strconv.Itoa(most),
	})
	if err != nil {
		return "", false, clasterr.New("retro.prompt-unavailable",
			fmt.Sprintf("retro: resolving the retro-ref-label prompt pair: %v", err))
	}
	dir := filepath.Join(cacheDir, labelSubdir)
	fingerprint := retrocache.Fingerprint(rendered, client.Model())
	if !refresh {
		if cached, ok := retrocache.Get(dir, fingerprint); ok {
			return strings.TrimSpace(cached), true, nil
		}
	}
	text, err := client.Complete(ctx, rendered.System, rendered.User)
	if err != nil {
		return "", false, clasterr.New(codeLLMRequestFailed, fmt.Sprintf("retro: %s: %v", name, err))
	}
	_ = retrocache.Put(dir, fingerprint, text) // best-effort, as for summaries
	return strings.TrimSpace(text), false, nil
}
