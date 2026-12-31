package retroverb

import (
	"encoding/json"
	"fmt"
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
			"not curate. Human output is markdown, project → day → session: a \"## <project>\" " +
			"heading, a bold day label per day with sessions (none for a single-day window), one " +
			"bullet per session ending in its short id in an HTML comment, the project's breadcrumbs " +
			"after its days, and a line that counts the noise sessions it does not list. A summary is " +
			"a card (Driver human|agent|mixed, Kind work|review|research|noise, a headline, Open " +
			"lines): a human or mixed session's bullet is its headline (later headline lines nested " +
			"under it); an agent-run session's bullet is \"🤖 <headline>\", with a legend line under " +
			"the title when one is shown; Open lines are not shown. A session whose card says Kind " +
			"noise (the model judged it no real work) is not listed and is counted in the footer as " +
			"\"judged noise\". An old summary with no Driver/Kind header keeps the session title as " +
			"the bullet with the summary nested under it. --agent-sessions hide leaves agent-run " +
			"sessions out and counts them in a \"Hidden:\" line after the footer; --agent-sessions " +
			"full shows them like human sessions, plus their Open lines. --json keeps everything " +
			"(noise sessions with noise: true, each entry's card fields) whatever --agent-sessions says. " +
			"--rollup (opt-in) renders the roll-up page instead: each project's work merged into day " +
			"digests, its reviews in a table, and for a window of several days an \"At a glance\" " +
			"section and a \"Carry-over\" section; with --json it adds rollup, digests and reviews. " +
			"MR, PR and issue references (!N, #N) become Markdown links when the session's transcript " +
			"holds exactly one matching forge URL (session.json refs). A reference with no such URL is looked up in the " +
			"session's own project with the glab or gh CLI and its login (read-only; only github.com and the hosts " +
			"of registered projects; cached under $XDG_CACHE_HOME/clast/forge/) and linked when it exists there. " +
			"Any other reference stays plain text. A failed lookup is one stderr line and never fails the run; " +
			"retro.forge: off in config.yaml turns lookups off, and --json makes none. " +
			"One failed LLM request does not end the run. The endpoint is retried first; when it still fails, " +
			"that session shows its title and \"(summary failed)\", a failed day digest shows its cards, and " +
			"a failed window pass leaves out \"At a glance\" and \"Carry-over\". Everything else renders, a " +
			"last line counts the failures and says to rerun, and the exit code is 1 (retro.llm-partial). " +
			"Failures are never cached, so a rerun asks only for the failed items. --json adds " +
			"\"summary_failed\": true to a failed entry and a \"failures\" array (kind, id, project, day, " +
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

			// --rollup: level 1 (day digests), then level 2 (the window
			// pass) unless the window is a single day. No card, no
			// client: nothing to digest and no call.
			var ro *rollupOutput
			if rollup {
				ro = &rollupOutput{}
				if client != nil {
					ro.digests, ro.stats, err = BuildDigests(llmCtx, doc, agentMode, client, cacheDir, refresh)
					if err != nil {
						return err
					}
					if doc.WindowStart != doc.Day {
						ro.rollup, ro.stats, err = BuildRollup(llmCtx, ro.digests, client, cacheDir, refresh, ro.stats)
						if err != nil {
							return err
						}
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
					if _, err := fmt.Fprintln(streams.Err, rollupStatsLine(len(ro.digests.Days), doc.WindowStart == doc.Day, ro.stats)); err != nil {
						return err
					}
				}
			}

			// The human page links refs. --json carries the captured refs
			// only, so it makes no forge call.
			page := doc
			if useForge && !flags.JSON {
				var note string
				page, note, err = confirmRefs(ctx, root, doc, refresh, flags.Verbose)
				if err != nil {
					return err
				}
				if note != "" {
					if _, err := fmt.Fprintln(streams.Err, note); err != nil {
						return err
					}
				}
			}

			// §4 — render the document. Failed items are skipped, so the
			// whole document is written first; then a run with failures
			// returns retro.llm-partial.
			var werr error
			switch {
			case flags.JSON:
				werr = writeJSON(streams, doc, ro, failures)
			case ro != nil:
				werr = WriteRollupHuman(streams.Out, page, ro.digests, ro.rollup, agentMode, FailureFooter(failures))
			default:
				werr = writeHuman(streams, page, agentMode, FailureFooter(failures))
			}
			if werr != nil {
				return werr
			}
			// Human mode names each failed item and its error on stderr.
			// --json keeps stderr to the error envelope: its failures
			// array carries the errors.
			if !flags.JSON {
				if err := WriteFailureLines(streams.Err, failures); err != nil {
					return err
				}
			}
			return PartialError(failures)
		},
	}

	cmd.Flags().StringVar(&since, "since", "", "widen <day> into a window this many days back (-Nd or -Nw); default: no widening, exactly <day>")
	cmd.Flags().IntVar(&days, "days", 0, "a window of N days ending at <day> (N >= 1; --days 1 is exactly <day>, the same as --since -(N-1)d)")
	cmd.MarkFlagsMutuallyExclusive("since", "days")
	cmd.Flags().BoolVar(&refresh, "refresh", false, "bypass the summary and forge caches: re-summarize every entry-bearing session and look refs up again")
	cmd.Flags().StringVar(&agentSessions, "agent-sessions", string(AgentSessionsLine),
		"how human output shows agent-driven sessions: line (one 🤖 line each), hide (left out, counted in a "+
			"\"Hidden:\" line), or full (the 🤖 line plus its Open lines; human and mixed sessions "+
			"never show Open lines); --json is unchanged")
	cmd.Flags().BoolVar(&rollup, "rollup", false,
		"render the roll-up page: day digests per project, a review table, and (for a window of several days) "+
			"\"At a glance\" and \"Carry-over\" sections, through two more cached LLM passes; with --json, add "+
			"rollup, digests and reviews")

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
// "headline" and "open" (Open lines; omitted when none). The card fields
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

type entryRowJSON struct {
	journal.Session
	Title       string   `json:"title"`
	Tags        []string `json:"tags"`
	Body        string   `json:"body"`
	Summary     string   `json:"summary"`
	Driver      string   `json:"driver,omitempty"`
	Kind        string   `json:"kind,omitempty"`
	Headline    string   `json:"headline,omitempty"`
	Open        []string `json:"open,omitempty"`
	DurationS   int64    `json:"duration_s"`
	Subagents   int      `json:"subagents"`
	Noise       bool     `json:"noise"`
	NoiseReason string   `json:"noise_reason,omitempty"`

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

// failureJSON is one item whose LLM request failed. kind is
// "summary" (id: the session's short id), "digest" (project, day) or
// "rollup" (the window pass). The "failures" array is present only when
// at least one item failed.
type failureJSON struct {
	Kind    string `json:"kind"`
	ID      string `json:"id,omitempty"`
	Project string `json:"project,omitempty"`
	Day     string `json:"day,omitempty"`
	Error   string `json:"error"`
}

func failuresPayload(f []Failure) []failureJSON {
	out := make([]failureJSON, len(f))
	for i, x := range f {
		out[i] = failureJSON{Kind: x.Kind, ID: x.ID, Project: x.Project, Day: string(x.Day), Error: x.Err.Error()}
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
	return entryRowJSON{
		Session:     e.Item.Session,
		Title:       e.Entry.Title,
		Tags:        tags,
		Body:        e.Entry.Body,
		Summary:     e.Summary,
		Driver:      e.Card.Driver,
		Kind:        e.Card.Kind,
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

// writeHuman renders the folded document as readable markdown through
// plumbing retro's own renderer (retroplumbing.WriteHuman), so both verbs
// share one layout — project → day → session — with each session's
// summary card in place of the full entry body (Document.HumanDoc,
// flows/retro.md §4); mode is --agent-sessions.
func writeHuman(streams *iostreams.Streams, doc Document, mode AgentSessions, footer string) error {
	h := doc.HumanDoc(mode)
	if footer != "" {
		h.Notices = append(h.Notices, footer)
	}
	return retroplumbing.WriteHuman(streams.Out, h)
}

// rollupOutput is what --rollup adds to a run: level 1's digests, level
// 2's sections (zero for a single-day window), and their call counts.
type rollupOutput struct {
	digests Digests
	rollup  Rollup
	stats   RollupStats
}

// rollupStatsOf returns ro's call counts, zero without --rollup.
func rollupStatsOf(ro *rollupOutput) RollupStats {
	if ro == nil {
		return RollupStats{}
	}
	return ro.stats
}

// rollupStatsLine is --verbose's roll-up line: the day digests and how
// they were served, then the window pass's hit or request ("skipped" for
// a single-day window, which has no window pass).
func rollupStatsLine(digests int, singleDay bool, s RollupStats) string {
	failed := ""
	if n := len(s.DigestFailed); n > 0 {
		failed = fmt.Sprintf(", %d failed", n)
	}
	line := fmt.Sprintf("retro: roll-up: %d day digest(s) (%d cache hit(s), %d request(s), %d skipped%s)",
		digests, s.DigestHits, s.DigestRequests, s.DigestSkipped, failed)
	if singleDay {
		return line + ", window pass skipped (single day)"
	}
	line += fmt.Sprintf(", window pass %d cache hit(s), %d request(s)", s.RollupHits, s.RollupRequests)
	if s.RollupFailed != nil {
		line += ", 1 failed"
	}
	return line
}

// --- --rollup --json additions, after the document's own fields:
// "rollup" ({glance, carry_over}: Markdown list-item texts, both [] for a
// single-day window), "digests" (one object per (project, day) digest,
// in document order: project (display slug, "" for no project),
// group_key, day, items [{text, agent, sessions}], open) and "reviews"
// (review rows by group_key: [{day, headline, agent, session}]). ---

type rollupJSON struct {
	Glance    []string `json:"glance"`
	CarryOver []string `json:"carry_over"`
}

type digestItemJSON struct {
	Text     string   `json:"text"`
	Agent    bool     `json:"agent"`
	Sessions []string `json:"sessions"`
}

type dayDigestJSON struct {
	Project  string           `json:"project"`
	GroupKey string           `json:"group_key"`
	Day      string           `json:"day"`
	Items    []digestItemJSON `json:"items"`
	Open     []string         `json:"open"`
}

type reviewRowJSON struct {
	Day      string `json:"day"`
	Headline string `json:"headline"`
	Agent    bool   `json:"agent"`
	Session  string `json:"session"`
}

type rollupDocumentJSON struct {
	documentJSON
	Rollup  rollupJSON                 `json:"rollup"`
	Digests []dayDigestJSON            `json:"digests"`
	Reviews map[string][]reviewRowJSON `json:"reviews"`
}

func rollupPayload(doc documentJSON, ro *rollupOutput) rollupDocumentJSON {
	orEmpty := func(s []string) []string {
		if s == nil {
			return []string{}
		}
		return s
	}
	digests := make([]dayDigestJSON, len(ro.digests.Days))
	for i, d := range ro.digests.Days {
		items := make([]digestItemJSON, len(d.Items))
		for j, it := range d.Items {
			items[j] = digestItemJSON{Text: it.Text, Agent: it.Agent, Sessions: orEmpty(it.Sessions)}
		}
		digests[i] = dayDigestJSON{
			Project: displaySlug(d.Slug), GroupKey: d.GroupKey, Day: string(d.Day),
			Items: items, Open: orEmpty(d.Open),
		}
	}
	reviews := make(map[string][]reviewRowJSON, len(ro.digests.Reviews))
	for key, rows := range ro.digests.Reviews {
		out := make([]reviewRowJSON, len(rows))
		for i, r := range rows {
			out[i] = reviewRowJSON{Day: string(r.Day), Headline: r.Headline, Agent: r.Agent, Session: r.Session}
		}
		reviews[key] = out
	}
	return rollupDocumentJSON{
		documentJSON: doc,
		Rollup:       rollupJSON{Glance: orEmpty(ro.rollup.Glance), CarryOver: orEmpty(ro.rollup.CarryOver)},
		Digests:      digests,
		Reviews:      reviews,
	}
}
