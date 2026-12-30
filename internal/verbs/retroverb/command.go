package retroverb

import (
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/procrastivity/clast/internal/clasterr"
	"github.com/procrastivity/clast/internal/cliflags"
	"github.com/procrastivity/clast/internal/config"
	"github.com/procrastivity/clast/internal/iostreams"
	"github.com/procrastivity/clast/internal/journal"
	"github.com/procrastivity/clast/internal/llm"
	"github.com/procrastivity/clast/internal/progress"
	"github.com/procrastivity/clast/internal/retrocache"
	"github.com/procrastivity/clast/internal/surface"
	retroplumbing "github.com/procrastivity/clast/internal/verbs/retro"
)

// Command constructs the top-level `clast retro [<day>]` verb (SURFACE
// V11): the retro shape's verb form. <day> and --since mirror `plumbing
// retro`'s own surface exactly (day/--since resolution posture, task
// brief) — retroplumbing.ConfiguredDefaultDay/ResolveWindowStart are
// plumbing retro's own exported default/composition (llm-verbs seal
// sweep nit: no longer hand-copied here — the
// wake.ConfiguredAutoMinChars precedent).
func Command(streams *iostreams.Streams) *cobra.Command {
	var since string
	var days int
	var refresh bool
	var agentSessions string
	var rollup bool

	cmd := &cobra.Command{
		Use:   "retro [<day>]",
		Short: "project→day retrospective, summarized (shape, flows/retro.md)",
		Long: "retro renders a project→day retrospective: for each project active on the target day " +
			"(or window), its sessions, its curated entries condensed into short summaries, and its " +
			"breadcrumbs. <day> is the V5 day grammar (YYYY-MM-DD, today, yesterday, -Nd); default: " +
			"the retro.default_day config key (today, yesterday, or -Nd; shipped default yesterday). " +
			"--since <duration> widens the single day into a window ending at <day> (-Nd or " +
			"-Nw; never \"all\" — the window is always anchored to a fixed day, the same posture " +
			"`plumbing retro` takes). --days N is the same window counted in days (N days ending at " +
			"<day>; --days 15 is --since -14d; not with --since). Every session with a curated entry " +
			"is summarized through the " +
			"configured LLM endpoint (SURFACE V12) using the retro-summary prompt pair; a session with " +
			"no entry body still lists (state, title), with no summary. A noise session (dismissed, " +
			"not substantive, or interrupted: at most one user message in under a minute) is never " +
			"summarized. Summaries are served from a " +
			"content-fingerprinted cache under $XDG_CACHE_HOME/clast/retro/ so an unchanged session is " +
			"not re-summarized on a later run; --refresh bypasses the cache and rewrites every summary " +
			"it produces. A window with no entry-bearing session at all needs no llm configuration — " +
			"no endpoint call is made for it. This flow writes nothing — it renders a document, it does " +
			"not curate. Human output is markdown: a \"## <project>\" heading, a bold day label per day " +
			"with sessions (none for a single-day window), and that day's work grouped by issue, then " +
			"by MR or PR. A line that names work holds only its id and title; under it stands one note " +
			"per session, which ends in the session's short id in an HTML comment. An MR with no known " +
			"issue stands alone. A session with several such MRs lists them under its topic, up to six; " +
			"above six the topic's line counts them. A session with no MR or issue shows its topic. " +
			"The project's breadcrumbs follow its days, and a line counts the noise sessions it does not " +
			"list. Each summary is a card (Driver human|agent|mixed, Kind work|review|research|noise, a " +
			"State for a review, a Topic, a Ref line per MR or issue worked on, a Note, Open lines). " +
			"A review shows its state in parentheses; Open lines are not shown. A session whose card says Kind " +
			"noise (the model judged it no real work) is not listed and is counted in the footer as " +
			"\"judged noise\". A summary in another format (a custom prompt) shows its own text for the " +
			"session. --agent-sessions hide leaves agent-run " +
			"sessions out and counts them in a \"Hidden:\" line after the footer; --agent-sessions " +
			"full adds their Open lines. --json keeps everything " +
			"(noise sessions with noise: true, each entry's card fields) whatever --agent-sessions says. " +
			"--rollup (opt-in) moves reviews to a table per project (Day, Issue, MR, State, Notes) and, " +
			"for a window of several days, adds an \"At a glance\" section and a \"Carry-over\" section, whose " +
			"open work stands under its issue with its project in parentheses; with --json it adds rollup, " +
			"days and reviews. " +
			"Titles and an MR's issue come from the forge, through the glab or gh CLI and its login " +
			"(read-only; only github.com and the hosts of registered projects; cached under " +
			"$XDG_CACHE_HOME/clast/forge/). A long title is shortened by the LLM (cached). MR, PR and issue " +
			"references (!N, #N) in a note become Markdown links when the session's transcript holds " +
			"exactly one matching forge URL (session.json refs), or when the lookup finds the reference in " +
			"the session's own project. " +
			"Any other reference stays plain text. A failed lookup is one stderr line and never fails the run; " +
			"retro.forge: off in config.yaml turns lookups off (the page then shows topics in place of " +
			"titles, and groups no MR by issue), and --json makes none. " +
			"One failed LLM request does not end the run. The endpoint is retried first; when it still fails, " +
			"that session shows its title and \"(summary failed)\", and " +
			"a failed window pass leaves out \"At a glance\" and \"Carry-over\". Everything else renders, a " +
			"last line counts the failures and says to rerun, and the exit code is 1 (retro.llm-partial). " +
			"A title whose request failed is cut instead, with one stderr line and no exit code. " +
			"Failures are never cached, so a rerun asks only for the failed items. --json adds " +
			"\"summary_failed\": true to a failed entry and a \"failures\" array (kind, id, " +
			"error). --verbose prints one stderr line per retry.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			flags := cliflags.FromContext(cmd.Context())
			ctx := cmd.Context()

			agentMode, err := ParseAgentSessions(agentSessions)
			if err != nil {
				return err
			}

			cfg, err := config.Load()
			if err != nil {
				return clasterr.New("validation.config", fmt.Sprintf("loading config: %v", err))
			}
			// The positional wins; retro.default_day is read (and
			// validated) only when it is the day actually used — plumbing
			// retro's own posture, via its own exported reader.
			var dayArg string
			if len(args) == 1 {
				dayArg = args[0]
			} else if dayArg, err = retroplumbing.ConfiguredDefaultDay(cfg); err != nil {
				return clasterr.New("validation.config", fmt.Sprintf("resolving retro.default_day: %v", err))
			}
			root, err := journal.Root(cfg)
			if err != nil {
				return clasterr.New("validation.config", fmt.Sprintf("resolving journal root: %v", err))
			}
			cutoff, err := journal.ConfiguredCutoff(cfg)
			if err != nil {
				return clasterr.New("validation.config", fmt.Sprintf("resolving day cutoff: %v", err))
			}
			useForge, err := retroplumbing.ConfiguredForge(cfg)
			if err != nil {
				return clasterr.New("validation.config", fmt.Sprintf("resolving retro.forge: %v", err))
			}
			limits, err := retroplumbing.ConfiguredLabelLimits(cfg)
			if err != nil {
				return clasterr.New("validation.config", fmt.Sprintf("resolving retro title limits: %v", err))
			}
			day, err := journal.ParseDay(dayArg, cutoff)
			if err != nil {
				return err
			}
			windowStart, err := retroplumbing.ResolveWindowStart(day, since, retroplumbing.DaysFlag(cmd, days))
			if err != nil {
				return err
			}

			// flows/retro.md §1 — gather the window, via plumbing retro's
			// own Run: same grouping/windowing, no second implementation.
			result, err := retroplumbing.Run(root, day, windowStart, cutoff)
			if err != nil {
				return err
			}

			var summaries map[string]string
			var stats Stats
			var client *llm.Client
			var cacheDir string
			llmCtx := ctx
			if HasEntries(result) {
				// §2 needs the LLM endpoint — constructed only now, never
				// before this check, so a zero-entry window never
				// requires llm configuration at all (mirrors briefverb's
				// own empty-before-client ordering).
				client, err = llm.NewClient(cfg)
				if err != nil {
					return err
				}
				cacheDir, err = retrocache.Dir()
				if err != nil {
					return clasterr.New("validation.config", fmt.Sprintf("resolving retro cache directory: %v", err))
				}

				// Counter on stderr while the summaries run; nil (a no-op)
				// when stderr is not a terminal or --json is set.
				rep := progress.New(streams, flags)
				defer rep.Stop()

				llmCtx = progress.WithReporter(ctx, rep)
				if flags.Verbose {
					// A live status line shares stderr, so the reporter
					// writes the line. Without one, write it directly.
					var logMu sync.Mutex
					llmCtx = WithRetryLog(llmCtx, func(line string) {
						if rep != nil {
							rep.Println(line)
							return
						}
						logMu.Lock()
						defer logMu.Unlock()
						_, _ = fmt.Fprintln(streams.Err, line)
					})
				}
				summaries, stats, err = Summarize(llmCtx, result, client, cacheDir, refresh)
				if err != nil {
					return err
				}
			}

			// §3 — fold summaries into the document.
			doc := FoldWithFailures(result, summaries, stats.Failed)

			// What the journal alone says about the cards' refs. A plain
			// --json document does not use it.
			var facts Facts
			var remotes Remotes
			if rollup || !flags.JSON {
				remotes, err = LoadRemotes(root)
				if err != nil {
					return err
				}
				facts = remotes.Facts(ctx, doc)
			}

			// Titles and issues from the forge, before the window pass:
			// it names work as the page does. --json makes no forge call.
			windowPass := rollup && client != nil && doc.WindowStart != doc.Day
			shown := doc
			forgeNote := ""
			if useForge && !flags.JSON {
				shown, facts, forgeNote, err = confirmRefs(ctx, doc, remotes, facts, windowPass, refresh, flags.Verbose)
				if err != nil {
					return err
				}
			}
			page := Page{Facts: facts}
			var labelStats LabelStats
			if rollup || !flags.JSON {
				page.Work = BuildWork(shown, agentMode, facts, rollup)
				page.Labels, labelStats, err = BuildLabels(llmCtx, page.Work.titles(facts.Items), limits, client, cacheDir, refresh)
				if err != nil {
					return err
				}
			}

			// --rollup: the window pass, unless the window is a single
			// day. No card, no client, no call.
			var ro *rollupOutput
			if rollup {
				ro = &rollupOutput{work: page.Work}
				if windowPass {
					ro.rollup, ro.stats, err = BuildRollup(llmCtx, ro.work, page.Labels, client, cacheDir, refresh)
					if err != nil {
						return err
					}
				}
			}

			failures := Failures(doc, stats, rollupStatsOf(ro))
			if flags.Verbose {
				total := 0
				for _, g := range doc.Groups {
					total += len(g.Sessions)
				}
				failed := ""
				if n := len(stats.Failed); n > 0 {
					failed = fmt.Sprintf(", %d failed", n)
				}
				if _, err := fmt.Fprintf(
					streams.Err,
					"retro: %s to %s, %d project(s), %d session(s), %d summary/summaries (%d cache hit(s), %d request(s)%s)\n",
					doc.WindowStart, doc.Day, len(doc.Groups), total, len(summaries), stats.CacheHits, stats.Requests, failed,
				); err != nil {
					return err
				}
				if ro != nil {
					if _, err := fmt.Fprintln(streams.Err, rollupStatsLine(doc.WindowStart == doc.Day, ro.stats)); err != nil {
						return err
					}
				}
			}

			// §4 — render the document. Failed items are skipped, so the
			// whole document is written first; then a run with failures
			// returns retro.llm-partial.
			if flags.JSON {
				// The captured refs only: --json makes no forge call.
				if err := writeJSON(streams, doc, ro, failures); err != nil {
					return err
				}
				return PartialError(failures)
			}

			if forgeNote != "" {
				if _, err := fmt.Fprintln(streams.Err, forgeNote); err != nil {
					return err
				}
			}
			page.Notices = []string{FailureFooter(failures)}
			if ro != nil {
				page.Glance = ro.rollup.Glance
				page.Carry = BuildCarryOver(shown, facts, ro.rollup.CarryOver)
				more, moreStats, err := BuildLabels(llmCtx, carryTitles(page.Carry, page.Labels, facts.Items), limits, client, cacheDir, refresh)
				if err != nil {
					return err
				}
				labelStats.add(moreStats)
				for k, l := range more {
					if _, ok := page.Labels[k]; !ok {
						page.Labels[k] = l
					}
				}
			}
			if flags.Verbose && useForge {
				if _, err := fmt.Fprintf(streams.Err, "retro: titles: %d as written, %d shortened (%d cache hit(s), %d request(s)), %d rejected\n",
					labelStats.Kept, labelStats.Hits+labelStats.Requests-labelStats.Rejected, labelStats.Hits, labelStats.Requests, labelStats.Rejected); err != nil {
					return err
				}
			}
			if l := labelFailureLine(labelStats.Failed); l != "" {
				if _, err := fmt.Fprintln(streams.Err, l); err != nil {
					return err
				}
			}
			if err := WritePage(streams.Out, shown, page); err != nil {
				return err
			}
			// Name each failed item and its error on stderr. --json keeps
			// stderr to the error envelope: its failures array has them.
			if err := WriteFailureLines(streams.Err, failures); err != nil {
				return err
			}
			return PartialError(failures)
		},
	}

	cmd.Flags().StringVar(&since, "since", "", "widen <day> into a window this many days back (-Nd or -Nw); default: no widening, exactly <day>")
	cmd.Flags().IntVar(&days, "days", 0, "a window of N days ending at <day> (N >= 1; --days 1 is exactly <day>, the same as --since -(N-1)d)")
	cmd.MarkFlagsMutuallyExclusive("since", "days")
	cmd.Flags().BoolVar(&refresh, "refresh", false, "bypass the summary and forge caches: re-summarize every entry-bearing session, and look refs up and shorten their titles again")
	cmd.Flags().StringVar(&agentSessions, "agent-sessions", string(AgentSessionsLine),
		"how human output shows agent-driven sessions: line (like any other), hide (left out, counted in a "+
			"\"Hidden:\" line), or full (with their Open lines; human and mixed sessions "+
			"never show Open lines); --json is unchanged")
	cmd.Flags().BoolVar(&rollup, "rollup", false,
		"render the roll-up page: reviews in a table per project, and (for a window of several days) "+
			"\"At a glance\" and \"Carry-over\" sections, through one more cached LLM pass; with --json, add "+
			"rollup, days and reviews")

	surface.Annotate(cmd, surface.LLM)
	return cmd
}

// displaySlug renders a group's slug for --json/human output: "" for the
// no-project bucket — plumbing retro's own displaySlug, repeated here —
// rather than leaking the internal "-" sentinel.
func displaySlug(slug string) string {
	if slug == unprojectedSlug {
		return ""
	}
	return slug
}

// --- --json payload (schema UNFILLED — C3.7, the same "no speculative
// schema" posture briefverb's own jsonPayload takes: no consumer yet, so
// manifest.SetOutputSchema is deliberately not called here). Shape:
// plumbing retro's own document shape (day/window_start/projects/
// global_breadcrumbs, and each session/entry/breadcrumb fact set) plus
// one additive field, "summary", on each entry-bearing session — task
// brief's own suggested shape, chosen over inventing a divergent one.
// The summary's parsed Card rides alongside it: "driver", "kind",
// "review_state", "topic", "card_refs" (the Ref lines), "note" and "open", each
// omitted when empty; or "headline" for a card in another format. The card fields
// are omitted on an entry with no summary (a noise entry), so it carries
// no made-up defaults. ---

type sessionRowJSON struct {
	journal.Session
	State       string `json:"state"`
	Stale       bool   `json:"stale"`
	Title       string `json:"title"`
	DurationS   int64  `json:"duration_s"`
	Subagents   int    `json:"subagents"`
	Noise       bool   `json:"noise"`
	NoiseReason string `json:"noise_reason,omitempty"`
}

// cardRefJSON is one Ref line of a card. The entry's own "refs" are the
// forge links its transcript holds (journal.Session.Refs).
type cardRefJSON struct {
	Ref  string `json:"ref"`
	Note string `json:"note,omitempty"`
}

type entryRowJSON struct {
	journal.Session
	Title       string        `json:"title"`
	Tags        []string      `json:"tags"`
	Body        string        `json:"body"`
	Summary     string        `json:"summary"`
	Driver      string        `json:"driver,omitempty"`
	Kind        string        `json:"kind,omitempty"`
	State       string        `json:"review_state,omitempty"`
	Topic       string        `json:"topic,omitempty"`
	CardRefs    []cardRefJSON `json:"card_refs,omitempty"`
	Note        string        `json:"note,omitempty"`
	Headline    string        `json:"headline,omitempty"`
	Open        []string      `json:"open,omitempty"`
	DurationS   int64         `json:"duration_s"`
	Subagents   int           `json:"subagents"`
	Noise       bool          `json:"noise"`
	NoiseReason string        `json:"noise_reason,omitempty"`

	SummaryFailed bool `json:"summary_failed,omitempty"`
}

type breadcrumbJSON struct {
	At      time.Time `json:"at"`
	Slug    *string   `json:"slug"`
	Text    string    `json:"text"`
	Machine string    `json:"machine"`
}

type projectJSON struct {
	Project     string           `json:"project"`
	Sessions    []sessionRowJSON `json:"sessions"`
	Entries     []entryRowJSON   `json:"entries"`
	Breadcrumbs []breadcrumbJSON `json:"breadcrumbs"`
}

type documentJSON struct {
	Day               string           `json:"day"`
	WindowStart       string           `json:"window_start"`
	Projects          []projectJSON    `json:"projects"`
	GlobalBreadcrumbs []breadcrumbJSON `json:"global_breadcrumbs"`
	Failures          []failureJSON    `json:"failures,omitempty"`
}

// failureJSON is one item whose LLM request failed. kind is "summary"
// (id: the session's short id) or "rollup" (the window pass). The
// "failures" array is present only when at least one item failed.
type failureJSON struct {
	Kind  string `json:"kind"`
	ID    string `json:"id,omitempty"`
	Error string `json:"error"`
}

func failuresPayload(f []Failure) []failureJSON {
	out := make([]failureJSON, len(f))
	for i, x := range f {
		out[i] = failureJSON{Kind: x.Kind, ID: x.ID, Error: x.Err.Error()}
	}
	return out
}

func sessionRowPayload(r retroplumbing.SessionRow) sessionRowJSON {
	return sessionRowJSON{
		Session:     r.Item.Session,
		State:       string(r.Item.State()),
		Stale:       r.Item.Stale(),
		Title:       r.Title,
		DurationS:   int64(r.Duration / time.Second),
		Subagents:   r.Subagents,
		Noise:       r.Noise(),
		NoiseReason: r.NoiseReason,
	}
}

func entryRowPayload(e FoldedEntry) entryRowJSON {
	tags := e.Entry.Tags
	if tags == nil {
		tags = []string{}
	}
	var refs []cardRefJSON
	for _, r := range e.Card.Refs {
		refs = append(refs, cardRefJSON{Ref: r.ID, Note: r.Note})
	}
	return entryRowJSON{
		Session:     e.Item.Session,
		Title:       e.Entry.Title,
		Tags:        tags,
		Body:        e.Entry.Body,
		Summary:     e.Summary,
		Driver:      e.Card.Driver,
		Kind:        e.Card.Kind,
		State:       e.Card.State,
		Topic:       e.Card.Topic,
		CardRefs:    refs,
		Note:        e.Card.Note,
		Headline:    e.Card.Headline,
		Open:        e.Card.Open,
		DurationS:   int64(e.Duration / time.Second),
		Subagents:   e.Subagents,
		Noise:       e.Noise(),
		NoiseReason: e.NoiseReason,

		SummaryFailed: e.SummaryFailed,
	}
}

func breadcrumbPayload(c journal.BreadcrumbEntry) breadcrumbJSON {
	return breadcrumbJSON{At: c.At, Slug: c.Slug, Text: c.Text, Machine: c.Machine}
}

// writeJSON writes doc as one JSON value. ro, when not nil (--rollup),
// adds the roll-up after the document's own fields (rollupPayload); the
// document's fields do not change.
func writeJSON(streams *iostreams.Streams, doc Document, ro *rollupOutput, failures []Failure) error {
	projects := make([]projectJSON, len(doc.Groups))
	for i, g := range doc.Groups {
		sessions := make([]sessionRowJSON, len(g.Sessions))
		for j, r := range g.Sessions {
			sessions[j] = sessionRowPayload(r)
		}
		entries := make([]entryRowJSON, len(g.Entries))
		for j, e := range g.Entries {
			entries[j] = entryRowPayload(e)
		}
		crumbs := make([]breadcrumbJSON, len(g.Breadcrumbs))
		for j, c := range g.Breadcrumbs {
			crumbs[j] = breadcrumbPayload(c)
		}
		projects[i] = projectJSON{Project: displaySlug(g.Slug), Sessions: sessions, Entries: entries, Breadcrumbs: crumbs}
	}

	global := make([]breadcrumbJSON, len(doc.GlobalBreadcrumbs))
	for i, c := range doc.GlobalBreadcrumbs {
		global[i] = breadcrumbPayload(c)
	}

	payload := documentJSON{
		Day:               string(doc.Day),
		WindowStart:       string(doc.WindowStart),
		Projects:          projects,
		GlobalBreadcrumbs: global,
	}
	if len(failures) > 0 {
		payload.Failures = failuresPayload(failures)
	}
	var b []byte
	var err error
	if ro != nil {
		b, err = json.Marshal(rollupPayload(payload, ro))
	} else {
		b, err = json.Marshal(payload)
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(streams.Out, string(b))
	return err
}

// rollupOutput is what --rollup adds to a run: the window's work grouped
// without the forge, and the window pass's sections (zero for a
// single-day window) with its call counts.
type rollupOutput struct {
	work   Work
	rollup Rollup
	stats  RollupStats
}

// rollupStatsOf returns ro's call counts, zero without --rollup.
func rollupStatsOf(ro *rollupOutput) RollupStats {
	if ro == nil {
		return RollupStats{}
	}
	return ro.stats
}

// rollupStatsLine is --verbose's roll-up line: the window pass's hit or
// request ("skipped" for a single-day window, which has none).
func rollupStatsLine(singleDay bool, s RollupStats) string {
	if singleDay {
		return "retro: roll-up: window pass skipped (single day)"
	}
	line := fmt.Sprintf("retro: roll-up: window pass %d cache hit(s), %d request(s)", s.Hits, s.Requests)
	if s.Failed != nil {
		line += ", 1 failed"
	}
	return line
}

// --- --rollup --json additions, after the document's own fields:
// "rollup" (both [] for a single-day window: glance, Markdown list-item
// texts, and carry_over, [{project, ref, topic, text}], a line in another
// form having only its text), "days" (one object per project and day with work,
// in document order: project (display slug, "" for no project),
// group_key, day, items, open) and "reviews" (review rows by group_key:
// [{day, session, agent, topic, refs, state, note}]).
//
// An item is a WorkItem: a "ref" (with "kind" and "url" when proven), a
// "topic", or a "text"; its "notes" [{session, agent, text}]; the "items"
// under it; and "more", the ids it only counts. --json makes no forge
// call, so there is no title and no request stands under its issue. ---

type rollupJSON struct {
	Glance    []string        `json:"glance"`
	CarryOver []carryLineJSON `json:"carry_over"`
}

type carryLineJSON struct {
	Project string `json:"project,omitempty"`
	Ref     string `json:"ref,omitempty"`
	Topic   string `json:"topic,omitempty"`
	Text    string `json:"text"`
}

type workNoteJSON struct {
	Session string `json:"session"`
	Agent   bool   `json:"agent"`
	Text    string `json:"text"`
}

type workItemJSON struct {
	Ref   string         `json:"ref,omitempty"`
	Kind  string         `json:"kind,omitempty"`
	URL   string         `json:"url,omitempty"`
	Topic string         `json:"topic,omitempty"`
	Text  string         `json:"text,omitempty"`
	Notes []workNoteJSON `json:"notes"`
	Items []workItemJSON `json:"items,omitempty"`
	More  []string       `json:"more,omitempty"`
}

type dayWorkJSON struct {
	Project  string         `json:"project"`
	GroupKey string         `json:"group_key"`
	Day      string         `json:"day"`
	Items    []workItemJSON `json:"items"`
	Open     []string       `json:"open"`
}

type reviewRowJSON struct {
	Day     string   `json:"day"`
	Session string   `json:"session"`
	Agent   bool     `json:"agent"`
	Topic   string   `json:"topic"`
	Refs    []string `json:"refs"`
	State   string   `json:"state"`
	Note    string   `json:"note"`
}

type rollupDocumentJSON struct {
	documentJSON
	Rollup  rollupJSON                 `json:"rollup"`
	Days    []dayWorkJSON              `json:"days"`
	Reviews map[string][]reviewRowJSON `json:"reviews"`
}

func workItemsPayload(items []*WorkItem) []workItemJSON {
	out := make([]workItemJSON, len(items))
	for i, it := range items {
		j := workItemJSON{Topic: it.Topic, Text: it.Text, Notes: make([]workNoteJSON, len(it.Notes))}
		if it.Ref != nil {
			j.Ref, j.Kind, j.URL = it.Ref.ID, it.Ref.Kind, it.Ref.URL
		}
		for k, n := range it.Notes {
			j.Notes[k] = workNoteJSON{Session: n.Session, Agent: n.Agent, Text: n.Text}
		}
		if len(it.Items) > 0 {
			j.Items = workItemsPayload(it.Items)
		}
		for _, r := range it.More {
			j.More = append(j.More, r.ID)
		}
		out[i] = j
	}
	return out
}

func rollupPayload(doc documentJSON, ro *rollupOutput) rollupDocumentJSON {
	orEmpty := func(s []string) []string {
		if s == nil {
			return []string{}
		}
		return s
	}
	days := make([]dayWorkJSON, len(ro.work.Days))
	for i, d := range ro.work.Days {
		days[i] = dayWorkJSON{
			Project: displaySlug(d.Slug), GroupKey: d.GroupKey, Day: string(d.Day),
			Items: workItemsPayload(d.Items), Open: orEmpty(d.Open),
		}
	}
	reviews := make(map[string][]reviewRowJSON, len(ro.work.Reviews))
	for key, rows := range ro.work.Reviews {
		out := make([]reviewRowJSON, len(rows))
		for i, r := range rows {
			out[i] = reviewRowJSON{Day: string(r.Day), Session: r.Session, Agent: r.Agent, Topic: r.Topic, Refs: []string{}, State: r.State, Note: r.Note}
			for _, ref := range slices.Concat(r.Requests, r.Issues, r.Others) {
				out[i].Refs = append(out[i].Refs, ref.ID)
			}
		}
		reviews[key] = out
	}
	carry := make([]carryLineJSON, len(ro.rollup.CarryOver))
	for i, c := range ro.rollup.CarryOver {
		carry[i] = carryLineJSON(c)
	}
	return rollupDocumentJSON{
		documentJSON: doc,
		Rollup:       rollupJSON{Glance: orEmpty(ro.rollup.Glance), CarryOver: carry},
		Days:         days,
		Reviews:      reviews,
	}
}
