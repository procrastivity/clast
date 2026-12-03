package retroverb

import (
	"encoding/json"
	"fmt"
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
// brief) — retroplumbing.DefaultDayArg/ResolveWindowStart are plumbing
// retro's own exported default/composition (llm-verbs seal sweep nit: no
// longer hand-copied here — the wake.ConfiguredAutoMinChars precedent).
func Command(streams *iostreams.Streams) *cobra.Command {
	var since string
	var days int
	var refresh bool
	var agentSessions string

	cmd := &cobra.Command{
		Use:   "retro [<day>]",
		Short: "project→day retrospective, summarized (shape, flows/retro.md)",
		Long: "retro renders a project→day retrospective: for each project active on the target day " +
			"(or window), its sessions, its curated entries condensed into short summaries, and its " +
			"breadcrumbs. <day> is the V5 day grammar (YYYY-MM-DD, today, yesterday, -Nd); default: " +
			"yesterday. --since <duration> widens the single day into a window ending at <day> (-Nd or " +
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
			"(noise sessions with noise: true, each entry's card fields) whatever --agent-sessions says.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			flags := cliflags.FromContext(cmd.Context())
			ctx := cmd.Context()

			agentMode, err := ParseAgentSessions(agentSessions)
			if err != nil {
				return err
			}

			dayArg := retroplumbing.DefaultDayArg
			if len(args) == 1 {
				dayArg = args[0]
			}

			cfg, err := config.Load()
			if err != nil {
				return clasterr.New("validation.config", fmt.Sprintf("loading config: %v", err))
			}
			root, err := journal.Root(cfg)
			if err != nil {
				return clasterr.New("validation.config", fmt.Sprintf("resolving journal root: %v", err))
			}
			cutoff, err := journal.ConfiguredCutoff(cfg)
			if err != nil {
				return clasterr.New("validation.config", fmt.Sprintf("resolving day cutoff: %v", err))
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
			if HasEntries(result) {
				// §2 needs the LLM endpoint — constructed only now, never
				// before this check, so a zero-entry window never
				// requires llm configuration at all (mirrors briefverb's
				// own empty-before-client ordering).
				client, err := llm.NewClient(cfg)
				if err != nil {
					return err
				}
				cacheDir, err := retrocache.Dir()
				if err != nil {
					return clasterr.New("validation.config", fmt.Sprintf("resolving retro cache directory: %v", err))
				}

				// Counter on stderr while the summaries run; nil (a no-op)
				// when stderr is not a terminal or --json is set.
				rep := progress.New(streams, flags)
				defer rep.Stop()

				summaries, stats, err = Summarize(progress.WithReporter(ctx, rep), result, client, cacheDir, refresh)
				if err != nil {
					return err
				}
			}

			// §3 — fold summaries into the document.
			doc := Fold(result, summaries)

			if flags.Verbose {
				total := 0
				for _, g := range doc.Groups {
					total += len(g.Sessions)
				}
				if _, err := fmt.Fprintf(
					streams.Err,
					"retro: %s to %s, %d project(s), %d session(s), %d summary/summaries (%d cache hit(s), %d request(s))\n",
					doc.WindowStart, doc.Day, len(doc.Groups), total, len(summaries), stats.CacheHits, stats.Requests,
				); err != nil {
					return err
				}
			}

			// §4 — render the document.
			if flags.JSON {
				return writeJSON(streams, doc)
			}
			return writeHuman(streams, doc, agentMode)
		},
	}

	cmd.Flags().StringVar(&since, "since", "", "widen <day> into a window this many days back (-Nd or -Nw); default: no widening, exactly <day>")
	cmd.Flags().IntVar(&days, "days", 0, "a window of N days ending at <day> (N >= 1; --days 1 is exactly <day>, the same as --since -(N-1)d)")
	cmd.MarkFlagsMutuallyExclusive("since", "days")
	cmd.Flags().BoolVar(&refresh, "refresh", false, "bypass the summary cache and re-summarize every entry-bearing session")
	cmd.Flags().StringVar(&agentSessions, "agent-sessions", string(AgentSessionsLine),
		"how human output shows agent-driven sessions: line (one 🤖 line each), hide (left out, counted in a "+
			"\"Hidden:\" line), or full (the 🤖 line plus its Open lines; human and mixed sessions "+
			"never show Open lines); --json is unchanged")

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
	}
}

func breadcrumbPayload(c journal.BreadcrumbEntry) breadcrumbJSON {
	return breadcrumbJSON{At: c.At, Slug: c.Slug, Text: c.Text, Machine: c.Machine}
}

func writeJSON(streams *iostreams.Streams, doc Document) error {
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

	payload := struct {
		Day               string           `json:"day"`
		WindowStart       string           `json:"window_start"`
		Projects          []projectJSON    `json:"projects"`
		GlobalBreadcrumbs []breadcrumbJSON `json:"global_breadcrumbs"`
	}{
		Day:               string(doc.Day),
		WindowStart:       string(doc.WindowStart),
		Projects:          projects,
		GlobalBreadcrumbs: global,
	}
	b, err := json.Marshal(payload)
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
func writeHuman(streams *iostreams.Streams, doc Document, mode AgentSessions) error {
	return retroplumbing.WriteHuman(streams.Out, doc.HumanDoc(mode))
}
