package retro

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/procrastivity/clast/internal/cliflags"
	"github.com/procrastivity/clast/internal/config"
	"github.com/procrastivity/clast/internal/iostreams"
	"github.com/procrastivity/clast/internal/journal"
	"github.com/procrastivity/clast/internal/manifest"
	"github.com/procrastivity/clast/internal/surface"
)

// DefaultDayArg is the shipped value of the retro.default_day config key
// — the day retro ends its window on when no positional is given. V8
// fixed it at "default day: yesterday"; the owner decision of 2026-12-17
// (Matter window-overrides) made it a config key, and V8's fixed day is
// now only that key's shipped value (config.default.yaml carries the same
// literal). journal.ParseDay's own "yesterday" case resolves it against
// the current instant and cutoff (MODEL M8), the same seam breadcrumbs'
// --day "today" default already leans on.
//
// Exported (llm-verbs seal sweep nit): retroverb's own top-level `retro`
// command shares this exact default (its own Long text names it), so it
// reads this one constant rather than hand-copying the literal — the
// same "wake.ConfiguredAutoMinChars precedent" wakeverb already
// established for the equivalent auto_min_chars value.
const DefaultDayArg = "yesterday"

// configSection is the tool-config section the retro keys live under.
const configSection = "retro"

// ConfiguredDefaultDay reads cfg's merged retro.default_day and returns
// the day argument a bare retro passes to journal.ParseDay. An absent
// section, an absent key, nil or "" all mean DefaultDayArg: config.Load
// merges config.yaml over config.default.yaml one top-level key at a
// time, so a user `retro:` section without default_day replaces the
// shipped section whole and must still mean yesterday.
//
// Only the relative forms are accepted — "today", "yesterday", "-Nd".
// A YYYY-MM-DD date is refused even though ParseDay takes it: a fixed
// date in a config file goes stale the day after it is written, and a
// retro of that one day forever is never what a default means. Any other
// value, and a present-but-mistyped section or key, is an error naming
// the key, never a silent fallback on a config typo — the
// wake.ConfiguredAutoMinChars posture.
//
// Callers read the key only when no positional <day> is given: the
// positional always wins, and a run that does not use the key does not
// fail on it either (the same "read only when used" posture retroverb
// takes for its llm config).
func ConfiguredDefaultDay(cfg config.Config) (string, error) {
	section, err := retroSection(cfg)
	if err != nil {
		return "", err
	}

	const key = configSection + ".default_day"
	v, present := section["default_day"]
	if !present || v == nil {
		return DefaultDayArg, nil
	}
	refused := func(value string) error {
		return fmt.Errorf(`retro: config key %q value %q is not accepted: want "today", "yesterday", or "-Nd" (a fixed YYYY-MM-DD date goes stale)`, key, value)
	}
	// yaml.v3 decodes an unquoted 2026-01-01 as a time.Time, not a
	// string: refuse it as the date it is, in the form it was written,
	// not as a type error that hides why.
	if tm, ok := v.(time.Time); ok {
		if tm.Equal(time.Date(tm.Year(), tm.Month(), tm.Day(), 0, 0, 0, 0, time.UTC)) {
			return "", refused(tm.Format(time.DateOnly))
		}
		return "", refused(tm.Format(time.RFC3339Nano))
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("retro: config key %q must be a string, got %T", key, v)
	}
	switch {
	case s == "":
		return DefaultDayArg, nil
	case s == "today", s == "yesterday":
		return s, nil
	case strings.HasSuffix(s, "d"):
		// journal.ParseDuration owns the -Nd digit grammar ParseDay's
		// own -Nd case uses; the "d" suffix check keeps -Nw out.
		if _, err := journal.ParseDuration(s); err == nil {
			return s, nil
		}
	}
	return "", refused(s)
}

// retroSection returns cfg's "retro" mapping, nil when absent. yaml.v3
// decodes a nested mapping into its parent map's own type, so the
// section arrives as config.Config (not map[string]any) from
// config.Load: accept both spellings of the same underlying map.
func retroSection(cfg config.Config) (map[string]any, error) {
	switch m := cfg[configSection].(type) {
	case nil:
		return nil, nil
	case map[string]any:
		return m, nil
	case config.Config:
		return m, nil
	default:
		return nil, fmt.Errorf("retro: config key %q must be a mapping, got %T", configSection, m)
	}
}

// ConfiguredForge reads retro.forge: whether the retro verb may look up
// refs on their forge through gh and glab. "auto", nil, "" and an absent
// key mean yes, "off" means no; anything else is an error naming the key.
func ConfiguredForge(cfg config.Config) (bool, error) {
	section, err := retroSection(cfg)
	if err != nil {
		return false, err
	}
	switch v := section["forge"]; v {
	case nil, "", "auto":
		return true, nil
	case "off":
		return false, nil
	default:
		return false, fmt.Errorf(`retro: config key "retro.forge" value "%v" is not accepted: want "auto" or "off"`, v)
	}
}

// LabelLimits bound, in characters, the words retro puts beside a ref.
type LabelLimits struct {
	// Title: a cleaned title this long or shorter is used as it is.
	Title int
	// Label: an LLM label longer than this is refused.
	Label int
}

// The shipped limits, and the least each key accepts. A Title of 0
// shortens every title; under minLabelMax no phrase fits.
const (
	defaultTitleMax = 60
	defaultLabelMax = 70
	minLabelMax     = 30
)

// ConfiguredLabelLimits reads retro.title_max_chars and
// retro.label_max_chars. An absent or null key means its default.
func ConfiguredLabelLimits(cfg config.Config) (LabelLimits, error) {
	section, err := retroSection(cfg)
	if err != nil {
		return LabelLimits{}, err
	}
	read := func(name string, def, least int) (int, error) {
		v := section[name]
		if v == nil {
			return def, nil
		}
		n, ok := v.(int)
		if !ok {
			return 0, fmt.Errorf("retro: config key %q must be an integer, got %T", configSection+"."+name, v)
		}
		if n < least {
			return 0, fmt.Errorf("retro: config key %q value %d is not accepted: want %d or more", configSection+"."+name, n, least)
		}
		return n, nil
	}
	var l LabelLimits
	if l.Title, err = read("title_max_chars", defaultTitleMax, 0); err != nil {
		return LabelLimits{}, err
	}
	if l.Label, err = read("label_max_chars", defaultLabelMax, minLabelMax); err != nil {
		return LabelLimits{}, err
	}
	return l, nil
}

// sessionSchema/sessionRequired are the session.json fact set every row's
// --json shape embeds verbatim — brief's/wake's own schema fragment,
// repeated here since no schema-fragment package exists to import from
// (every other document verb duplicates this the same way).
const sessionSchema = `"schema_version": {"type": "integer"},
	"harness": {"type": "string"},
	"session_id": {"type": "string"},
	"machine": {"type": "string"},
	"project": {
		"type": "object",
		"properties": {
			"id": {"type": "string"},
			"slug": {"type": "string"},
			"clone": {"type": "string"},
			"label": {"type": "string"},
			"path": {"type": "string"}
		},
		"required": ["id", "slug", "clone", "label", "path"]
	},
	"worktree": {"type": "string"},
	"branch": {"type": "string"},
	"started_at": {"type": "string"},
	"last_active_at": {"type": "string"},
	"captured_at": {"type": "string"},
	"source_path": {"type": "string"},
	"counts": {
		"type": "object",
		"properties": {
			"user": {"type": "integer"},
			"assistant": {"type": "integer"}
		},
		"required": ["user", "assistant"]
	},
	"substantive": {"type": "boolean"},
	"refs": {
		"type": "array",
		"items": {
			"type": "object",
			"properties": {
				"ref": {"type": "string"},
				"kind": {"type": "string", "enum": ["mr", "pr", "issue", "work_item"]},
				"url": {"type": "string"}
			},
			"required": ["ref", "kind", "url"]
		}
	},
	"transcript": {
		"type": "object",
		"properties": {
			"format": {"type": "string"},
			"lines": {"type": "integer"},
			"sha256": {"type": "string"}
		},
		"required": ["format", "lines", "sha256"]
	}`

const sessionRequired = `"schema_version", "harness", "session_id", "machine", "worktree",
		"branch", "started_at", "last_active_at", "captured_at",
		"source_path", "counts", "substantive", "transcript"`

// breadcrumbSchema is one breadcrumb's shape, embedded both per-project
// and at the top level (global) — breadcrumbs'/brief's own crumbJSON
// shape.
const breadcrumbSchema = `{
	"type": "object",
	"properties": {
		"at": {"type": "string"},
		"slug": {"type": ["string", "null"]},
		"text": {"type": "string"},
		"machine": {"type": "string"}
	},
	"required": ["at", "slug", "text", "machine"]
}`

// outputSchema is retro's --json payload shape (V8/V35: filled — the
// retro flow's step 1 is `clast plumbing retro --json`). Each project
// group carries the session fact set (state/stale/title) for its
// sessions, the session fact set plus title/tags/body for its entries
// (brief's own embedding — V8 says to follow that posture rather than
// invent a second one), and its own breadcrumbs; global_breadcrumbs sits
// outside every group (finding: a slug-null crumb names no project).
var outputSchema = fmt.Sprintf(`{
	"type": "object",
	"properties": {
		"day": {"type": "string"},
		"window_start": {"type": "string"},
		"projects": {
			"type": "array",
			"items": {
				"type": "object",
				"properties": {
					"project": {"type": "string"},
					"sessions": {
						"type": "array",
						"items": {
							"type": "object",
							"properties": {
								%[1]s,
								"state": {"type": "string"},
								"stale": {"type": "boolean"},
								"title": {"type": "string"},
								"duration_s": {"type": "integer"},
								"subagents": {"type": "integer"},
								"noise": {"type": "boolean"},
								"noise_reason": {"type": "string"}
							},
							"required": [%[2]s, "state", "stale", "title", "duration_s", "subagents", "noise"]
						}
					},
					"entries": {
						"type": "array",
						"items": {
							"type": "object",
							"properties": {
								%[1]s,
								"title": {"type": "string"},
								"tags": {"type": "array", "items": {"type": "string"}},
								"body": {"type": "string"},
								"duration_s": {"type": "integer"},
								"subagents": {"type": "integer"},
								"noise": {"type": "boolean"},
								"noise_reason": {"type": "string"}
							},
							"required": [%[2]s, "title", "tags", "body", "duration_s", "subagents", "noise"]
						}
					},
					"breadcrumbs": {"type": "array", "items": %[3]s}
				},
				"required": ["project", "sessions", "entries", "breadcrumbs"]
			}
		},
		"global_breadcrumbs": {"type": "array", "items": %[3]s}
	},
	"required": ["day", "window_start", "projects", "global_breadcrumbs"]
}`, sessionSchema, sessionRequired, breadcrumbSchema)

// Command constructs the `clast plumbing retro [<day>]` verb (SURFACE
// V8/V20). The Use line records the positional verbatim, exactly as V8's
// own spec bullet writes it (C3.8) — brief's/show's own convention.
func Command(streams *iostreams.Streams) *cobra.Command {
	var since string
	var days int

	cmd := &cobra.Command{
		Use:   "retro [<day>]",
		Short: "the retro shape's project→day document (V8/V20)",
		Long: "retro emits the retro shape's project→day document: per project, the window's sessions " +
			"with state and titles, the entry body for sessions that have one, and the window's " +
			"breadcrumbs. <day> is the V5 day grammar (YYYY-MM-DD, today, yesterday, -Nd — the same " +
			"journal.ParseDay every --day flag on this surface already accepts); default: the " +
			"retro.default_day config key (today, yesterday, or -Nd; shipped default yesterday). " +
			"--since <duration> widens the single day into a window ending at <day> and starting " +
			"<duration> earlier (-Nd or -Nw; day - duration through day, inclusive) — absent, the " +
			"window is exactly the one day. --days N is the same window counted in days: N days " +
			"ending at <day> (--days 15 is --since -14d; --days 1 is exactly <day>; N >= 1; not " +
			"with --since). Each session row carries derived facts: duration_s, subagents, and " +
			"noise/noise_reason (dismissed, not substantive, or interrupted — no real work). Session " +
			"and entry rows also carry session.json's refs when capture found any: the forge links " +
			"(GitLab MRs, issues and work items; GitHub PRs and issues) in the session's transcripts, " +
			"each {ref, kind, url}. Unlike sessions'/wake's/brief's own --since, \"all\" is not " +
			"accepted here: retro's window is anchored to a fixed day, never to \"now\", and " +
			"breadcrumbs have no unbounded reader to widen against (finding). A project named only by " +
			"a breadcrumb in the window (no session) still gets its own group; a slug-null breadcrumb " +
			"is reported separately, outside every project group. Groups sort alphabetically by " +
			"project slug: registered projects, then unregistered clones, then the no-project bucket " +
			"last. Noise sessions stay in --json (noise: true). Human output is a readable markdown document, " +
			"project → day → session: a \"## <project>\" heading, a bold day label per day with sessions " +
			"(none for a single-day window), one bullet per session (title, short id in an HTML " +
			"comment, entry body nested under it), the project's breadcrumbs after its days, and a " +
			"last line that counts the noise sessions it does not list. " +
			"--json is the structure, schema filled. Pure query: no writes, no LLM calls — the " +
			"fingerprinted summary cache (V7/V11) is the llm retro verb's own private state, never " +
			"this verb's.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			flags := cliflags.FromContext(cmd.Context())

			cfg, err := config.Load()
			if err != nil {
				return err
			}
			// The positional wins; retro.default_day is read (and
			// validated) only when it is the day actually used.
			var dayArg string
			if len(args) == 1 {
				dayArg = args[0]
			} else if dayArg, err = ConfiguredDefaultDay(cfg); err != nil {
				return err
			}
			root, err := journal.Root(cfg)
			if err != nil {
				return err
			}
			cutoff, err := journal.ConfiguredCutoff(cfg)
			if err != nil {
				return err
			}
			day, err := journal.ParseDay(dayArg, cutoff)
			if err != nil {
				return err
			}
			windowStart, err := ResolveWindowStart(day, since, DaysFlag(cmd, days))
			if err != nil {
				return err
			}

			result, err := Run(root, day, windowStart, cutoff)
			if err != nil {
				return err
			}

			if flags.Verbose {
				total := 0
				for _, g := range result.Groups {
					total += len(g.Sessions)
				}
				if _, err := fmt.Fprintf(streams.Err, "retro: %s to %s, %d project(s), %d session(s)\n",
					result.WindowStart, result.Day, len(result.Groups), total); err != nil {
					return err
				}
			}

			if flags.JSON {
				return writeJSON(streams, result)
			}
			return WriteHuman(streams.Out, result.HumanDoc())
		},
	}

	cmd.Flags().StringVar(&since, "since", "", "widen <day> into a window this many days back (-Nd or -Nw); default: no widening, exactly <day>")
	cmd.Flags().IntVar(&days, "days", 0, "a window of N days ending at <day> (N >= 1; --days 1 is exactly <day>, the same as --since -(N-1)d)")
	cmd.MarkFlagsMutuallyExclusive("since", "days")

	manifest.SetOutputSchema(cmd, json.RawMessage(outputSchema))
	surface.Annotate(cmd, surface.Plumbing)
	return cmd
}

// ResolveWindowStart is retro's own day+--since composition (finding,
// documented on Command's Long and on Result.WindowStart): absent
// --since, the window is exactly day; given it, journal.ParseDuration
// parses the same "-Nd"/"-Nw" grammar sessions'/wake's own --since
// accepts (but never "all" — see Command's doc for why), and the window's
// lower bound is day shifted back that many calendar days. day is always
// the window's fixed upper bound; --since only ever widens backward from
// it, never forward.
//
// Exported (llm-verbs seal sweep nit): retroverb's own top-level `retro`
// command shares this exact composition, so it calls this one function
// rather than hand-copying it — the wake.ConfiguredAutoMinChars
// precedent.
//
// days is --days N (nil when the flag was not given; DaysFlag): a window
// of N days ending at day, so the lower bound is day - (N-1) — "--days
// 15" is "--since -14d", and "--days 1" is exactly day. N must be at
// least 1, and --days and --since cannot both be given (each verb also
// marks the two flags mutually exclusive, so Cobra refuses that first).
func ResolveWindowStart(day journal.Day, since string, days *int) (journal.Day, error) {
	if days != nil {
		if since != "" {
			return "", fmt.Errorf("retro: --days and --since cannot be used together")
		}
		if *days < 1 {
			return "", fmt.Errorf("retro: invalid --days %d: want a whole number of days, at least 1", *days)
		}
		return day.AddDays(-(*days - 1))
	}
	if since == "" {
		return day, nil
	}
	n, err := journal.ParseDuration(since)
	if err != nil {
		return "", err
	}
	return day.AddDays(-n)
}

// DaysFlag returns ResolveWindowStart's days argument for cmd's --days
// flag: nil when the flag was not given, so an explicit "--days 0" is
// refused rather than read as "absent". Exported for retroverb, which
// declares the same flag (the ResolveWindowStart precedent).
func DaysFlag(cmd *cobra.Command, days int) *int {
	if !cmd.Flags().Changed("days") {
		return nil
	}
	return &days
}

// displaySlug renders a group's slug for --json/human output: "" for the
// no-project bucket (unprojectedKey) — the same "" convention brief's own
// CurrentWorkspace already uses for "no value" — rather than leaking the
// internal sentinel.
func displaySlug(slug string) string {
	if slug == unprojectedKey {
		return ""
	}
	return slug
}

// sessionRowJSON is one session's --json shape — sessions'/wake's/
// brief's own rowJSON, repeated here for the same unexported-elsewhere
// reason those three duplicate it from each other.
//
// duration_s, subagents, noise, and noise_reason are SessionFacts:
// derived by retro, not read off session.json. noise_reason is omitted
// when noise is false.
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

// entryRowJSON is one gathered entry's --json shape — brief's own
// entryJSON, repeated here, plus the same SessionFacts fields
// sessionRowJSON carries.
type entryRowJSON struct {
	journal.Session
	Title       string   `json:"title"`
	Tags        []string `json:"tags"`
	Body        string   `json:"body"`
	DurationS   int64    `json:"duration_s"`
	Subagents   int      `json:"subagents"`
	Noise       bool     `json:"noise"`
	NoiseReason string   `json:"noise_reason,omitempty"`
}

// breadcrumbJSON is one breadcrumb's --json shape — breadcrumbs'/brief's
// own crumbJSON, repeated here.
type breadcrumbJSON struct {
	At      time.Time `json:"at"`
	Slug    *string   `json:"slug"`
	Text    string    `json:"text"`
	Machine string    `json:"machine"`
}

// projectJSON is one project group's --json shape.
type projectJSON struct {
	Project     string           `json:"project"`
	Sessions    []sessionRowJSON `json:"sessions"`
	Entries     []entryRowJSON   `json:"entries"`
	Breadcrumbs []breadcrumbJSON `json:"breadcrumbs"`
}

func sessionRowPayload(r SessionRow) sessionRowJSON {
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

func entryRowPayload(r EntryRow) entryRowJSON {
	tags := r.Entry.Tags
	if tags == nil {
		tags = []string{}
	}
	return entryRowJSON{
		Session:     r.Item.Session,
		Title:       r.Entry.Title,
		Tags:        tags,
		Body:        r.Entry.Body,
		DurationS:   int64(r.Duration / time.Second),
		Subagents:   r.Subagents,
		Noise:       r.Noise(),
		NoiseReason: r.NoiseReason,
	}
}

func breadcrumbPayload(c journal.BreadcrumbEntry) breadcrumbJSON {
	return breadcrumbJSON{At: c.At, Slug: c.Slug, Text: c.Text, Machine: c.Machine}
}

func writeJSON(streams *iostreams.Streams, result Result) error {
	projects := make([]projectJSON, len(result.Groups))
	for i, g := range result.Groups {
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

	global := make([]breadcrumbJSON, len(result.GlobalBreadcrumbs))
	for i, c := range result.GlobalBreadcrumbs {
		global[i] = breadcrumbPayload(c)
	}

	payload := struct {
		Day               string           `json:"day"`
		WindowStart       string           `json:"window_start"`
		Projects          []projectJSON    `json:"projects"`
		GlobalBreadcrumbs []breadcrumbJSON `json:"global_breadcrumbs"`
	}{
		Day:               string(result.Day),
		WindowStart:       string(result.WindowStart),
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
