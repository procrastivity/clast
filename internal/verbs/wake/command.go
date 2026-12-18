package wake

import (
	"encoding/json"
	"fmt"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/procrastivity/clast/internal/cliflags"
	"github.com/procrastivity/clast/internal/config"
	"github.com/procrastivity/clast/internal/iostreams"
	"github.com/procrastivity/clast/internal/journal"
	"github.com/procrastivity/clast/internal/manifest"
	"github.com/procrastivity/clast/internal/query"
	"github.com/procrastivity/clast/internal/surface"
)

// outputSchema is wake's --json payload shape (V8/V35: filled — the wake
// flow's step 1 is `clast plumbing wake --json`). Each row is exactly
// `sessions --json`'s own shape (V17): the full session.json fact set
// plus state/stale/title — V8 says to follow that embedding posture
// rather than invent a second one, so the schema below is sessions' own,
// carried here verbatim. `auto_min_chars` is the V8 amendment
// (2026-09-12): the merged `wake.auto_min_chars` config value, so the
// wake flow's auto section has a plumbing route to it (skill form has
// no other one — `plumbing asset config.default.yaml` only ever serves
// the shipped default, never a config.yaml override).
const outputSchema = `{
	"type": "object",
	"properties": {
		"auto_min_chars": {"type": "integer"},
		"sessions": {
			"type": "array",
			"items": {
				"type": "object",
				"properties": {
					"schema_version": {"type": "integer"},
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
					},
					"state": {"type": "string"},
					"stale": {"type": "boolean"},
					"title": {"type": "string"}
				},
				"required": [
					"schema_version", "harness", "session_id", "machine", "worktree",
					"branch", "started_at", "last_active_at", "captured_at",
					"source_path", "counts", "substantive", "transcript",
					"state", "stale", "title"
				]
			}
		}
	},
	"required": ["auto_min_chars", "sessions"]
}`

// defaultAutoMinChars mirrors config.default.yaml's shipped
// wake.auto_min_chars (60) — the fallback used only when the merged
// config carries no wake section or no auto_min_chars key at all, which
// never happens via a normal config.Load() (the shipped default always
// carries the key); defensive, the same posture as
// query.ConfiguredSince and capture.autoDismissNoop's own defaults.
const defaultAutoMinChars = 60

// autoMinCharsConfigKey is the tool-config section wake.auto_min_chars
// lives under (SURFACE V8's 2026-09-12 amendment).
const autoMinCharsConfigKey = "wake"

// ConfiguredAutoMinChars reads cfg's merged wake.auto_min_chars (V8
// amendment): config.yaml's value wins over config.default.yaml's
// wherever config.Load already merged them, this function only reads
// the result. A present-but-mistyped section or key is a plain error
// naming the key, never a silent fallback on a config typo — mirrors
// capture.autoDismissNoop (internal/verbs/capture/command.go) and
// internal/llm's llmConfigValues for a nested tool-config section.
//
// Exported (llm-verbs/step-06): the top-level `wake` verb form's auto
// mode needs this exact value (flows/wake.md's Auto mode section reads
// `auto_min_chars` from the same merged config `plumbing wake --json`
// already carries), and wakeverb composes directly on plumbing wake's own
// package for it rather than re-deriving the read — the same "same-named
// plumbing document verb" reuse briefverb/retroverb already established
// for their own plumbing packages' Run.
func ConfiguredAutoMinChars(cfg config.Config) (int, error) {
	raw, present := cfg[autoMinCharsConfigKey]
	if !present || raw == nil {
		return defaultAutoMinChars, nil
	}

	// yaml.v3 decodes a nested mapping into its parent map's own type, so
	// the section arrives as config.Config (not map[string]any) from
	// config.Load — accept both spellings of the same underlying map.
	var section map[string]any
	switch m := raw.(type) {
	case map[string]any:
		section = m
	case config.Config:
		section = m
	default:
		return 0, fmt.Errorf("wake: config key %q must be a mapping, got %T", autoMinCharsConfigKey, raw)
	}

	v, present := section["auto_min_chars"]
	if !present || v == nil {
		return defaultAutoMinChars, nil
	}
	n, ok := v.(int)
	if !ok {
		return 0, fmt.Errorf("wake: config key %q must be an integer, got %T", autoMinCharsConfigKey+".auto_min_chars", v)
	}
	return n, nil
}

// Command constructs the `clast plumbing wake` verb (SURFACE V8/V20).
func Command(streams *iostreams.Streams) *cobra.Command {
	var since string

	cmd := &cobra.Command{
		Use:   "wake",
		Short: "the wake shape's deterministic working set (V8/V20)",
		Long: "wake emits the wake shape's working set: every session in state captured, plus every " +
			"curated session that is stale (MODEL M7 — its transcript grew since curation); a " +
			"curated-but-fresh or dismissed session never appears. --since <duration|all> restricts " +
			"to sessions on or after that recent window (default: the since config key, V31 — the " +
			"same resolution `sessions` uses, not a second path). Order is project-grouped, the " +
			"most-recently-active project first, chronological within each group (SURFACE V7/V8) — a " +
			"plumbing fact, not presentation. Human output is a readable markdown document; --json " +
			"emits the working set in the shape `sessions --json` already embeds (session facts plus " +
			"state/stale/title). Pure query: no writes, no LLM calls.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			flags := cliflags.FromContext(cmd.Context())

			cfg, err := config.Load()
			if err != nil {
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
			defaultSince, err := query.ConfiguredSince(cfg)
			if err != nil {
				return err
			}
			sinceBound, err := query.ResolveSince(since, defaultSince, cutoff, time.Now())
			if err != nil {
				return err
			}

			rows, err := Run(root, sinceBound, cutoff)
			if err != nil {
				return err
			}

			if flags.Verbose {
				if _, err := fmt.Fprintf(streams.Err, "wake: %d session(s) in the working set\n", len(rows)); err != nil {
					return err
				}
			}

			if flags.JSON {
				autoMinChars, err := ConfiguredAutoMinChars(cfg)
				if err != nil {
					return err
				}
				return writeJSON(streams, rows, autoMinChars)
			}
			return writeHuman(streams, rows)
		},
	}

	cmd.Flags().StringVar(&since, "since", "", "restrict to sessions on or after this recent window (-Nd, -Nw, or all; default: the since config key)")

	manifest.SetOutputSchema(cmd, json.RawMessage(outputSchema))
	surface.Annotate(cmd, surface.Plumbing)
	return cmd
}

// rowJSON is one working-set session's --json shape: sessions' own
// rowJSON (V17), reused verbatim rather than forked (unexported there, so
// duplicated here rather than imported).
type rowJSON struct {
	journal.Session
	State string `json:"state"`
	Stale bool   `json:"stale"`
	Title string `json:"title"`
}

func writeJSON(streams *iostreams.Streams, rows []Row, autoMinChars int) error {
	out := make([]rowJSON, len(rows))
	for i, r := range rows {
		out[i] = rowJSON{
			Session: r.Item.Session,
			State:   string(r.Item.State()),
			Stale:   r.Item.Stale(),
			Title:   r.Title,
		}
	}
	payload := struct {
		AutoMinChars int       `json:"auto_min_chars"`
		Sessions     []rowJSON `json:"sessions"`
	}{AutoMinChars: autoMinChars, Sessions: out}
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(streams.Out, string(b))
	return err
}

// displayGroup is one project's contiguous run of rows, as Run's own
// ordering already produced it — writeHuman re-detects the run boundaries
// (by projectKey) rather than re-deriving the grouping itself.
type displayGroup struct {
	heading string
	rows    []Row
}

func groupRowsForDisplay(rows []Row) []displayGroup {
	var groups []displayGroup
	var currentKey string
	for _, r := range rows {
		key := projectKey(r.Item)
		if len(groups) == 0 || key != currentKey {
			groups = append(groups, displayGroup{heading: projectHeading(r.Item)})
			currentKey = key
		}
		last := &groups[len(groups)-1]
		last.rows = append(last.rows, r)
	}
	return groups
}

// projectHeading renders a group's markdown heading: "<slug>/<label>" for
// a frozen project (mirrors sessions' own human projectLabel column), or
// "(no project)" for the unprojected bucket.
func projectHeading(it journal.WalkItem) string {
	if it.Session.Project == nil {
		return "(no project)"
	}
	return it.Session.Project.Slug + "/" + it.Session.Project.Label
}

// stateColumn renders a session's state column, appending " (stale)" per
// M7 when it applies — sessions' own stateColumn (V17), duplicated here
// for the same unexported-elsewhere reason as rowJSON.
func stateColumn(item journal.WalkItem) string {
	s := string(item.State())
	if item.Stale() {
		s += " (stale)"
	}
	return s
}

// writeHuman renders the working set as a readable markdown document
// (V8: this is a document verb, not a one-line-per-row listing like
// `sessions`) — a title, a total, then one `##` section per project in
// Run's own order, each a short list of its sessions in chronological
// order. No byte promise for human output; layout is this build's own call.
func writeHuman(streams *iostreams.Streams, rows []Row) error {
	if len(rows) == 0 {
		_, err := fmt.Fprintln(streams.Out, "# Wake\n\nNothing in the working set.")
		return err
	}

	if _, err := fmt.Fprintf(streams.Out, "# Wake\n\n%d session(s) in the working set.\n", len(rows)); err != nil {
		return err
	}

	for _, g := range groupRowsForDisplay(rows) {
		if _, err := fmt.Fprintf(streams.Out, "\n## %s\n\n", g.heading); err != nil {
			return err
		}
		w := tabwriter.NewWriter(streams.Out, 0, 4, 2, ' ', 0)
		for _, r := range g.rows {
			line := fmt.Sprintf("- %s\t%s\t%s", r.Item.Key.DirName(), r.Day, stateColumn(r.Item))
			if r.Item.State() == journal.StateCurated && r.Title != "" {
				line += "\t" + r.Title
			}
			if _, err := fmt.Fprintln(w, line); err != nil {
				return err
			}
		}
		if err := w.Flush(); err != nil {
			return err
		}
	}
	return nil
}
