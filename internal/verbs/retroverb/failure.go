package retroverb

// A failed LLM request skips one item instead of ending the run. This
// file holds the pieces the three LLM loops (Summarize, BuildDigests,
// BuildRollup) and command.go share: which errors skip, the --verbose
// retry line, and the failure list the footer and --json report.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/procrastivity/clast/internal/clasterr"
	"github.com/procrastivity/clast/internal/journal"
	"github.com/procrastivity/clast/internal/llm"
	"github.com/procrastivity/clast/internal/progress"
	retroplumbing "github.com/procrastivity/clast/internal/verbs/retro"
)

// codeLLMRequestFailed is the code a failed LLM request carries.
const codeLLMRequestFailed = "retro.llm-request-failed"

// isSkippable reports whether err is a failed LLM request that retro
// skips: the error has the retro.llm-request-failed code and ctx is not
// cancelled. A cancel and every other error (for example
// retro.prompt-unavailable) abort the run.
func isSkippable(ctx context.Context, err error) bool {
	var terr *clasterr.Error
	return errors.As(err, &terr) && terr.Code == codeLLMRequestFailed && ctx.Err() == nil
}

type retryLogKey struct{}

// WithRetryLog returns ctx carrying logf. Each LLM call that retries
// then reports one line per retry to logf. logf must be safe for
// concurrent use. A nil logf returns ctx unchanged.
func WithRetryLog(ctx context.Context, logf func(line string)) context.Context {
	if logf == nil {
		return ctx
	}
	return context.WithValue(ctx, retryLogKey{}, logf)
}

// withRetryLabel returns ctx with an observer for one job. The observer
// reports a retry of that job, named by label, to the logf that
// WithRetryLog set, and passes every event to each non-nil extra
// observer. With no logf and no extra observer, ctx is unchanged.
func withRetryLabel(ctx context.Context, label string, extra ...llm.Observer) context.Context {
	var obs []llm.Observer
	if logf, _ := ctx.Value(retryLogKey{}).(func(string)); logf != nil {
		obs = append(obs, retryObserver(logf, label))
	}
	for _, o := range extra {
		if o != nil {
			obs = append(obs, o)
		}
	}
	switch len(obs) {
	case 0:
		return ctx
	case 1:
		return llm.WithObserver(ctx, obs[0])
	}
	return llm.WithObserver(ctx, func(e llm.Event) {
		for _, o := range obs {
			o(e)
		}
	})
}

// retryObserver reacts to llm.PhaseRetry only. The line names the job,
// the attempt about to start, the wait and the error.
func retryObserver(logf func(string), label string) llm.Observer {
	return func(e llm.Event) {
		if e.Phase != llm.PhaseRetry {
			return
		}
		logf(fmt.Sprintf("retro: retrying %s, attempt %d/%d in %s: %v", label, e.Attempt, e.Attempts, progress.RetryDelay(e.Delay), e.Err))
	}
}

// Failure kinds, as --json names them.
const (
	FailureSummary = "summary"
	FailureDigest  = "digest"
	FailureRollup  = "rollup"
)

// Failure is one item whose LLM request failed.
type Failure struct {
	Kind    string // FailureSummary, FailureDigest or FailureRollup
	ID      string // the session's short id, for a summary
	Project string // the display slug, for a digest ("" for no project)
	Day     journal.Day
	Err     error
}

// Failures lists the failed items of one run, in document order: the
// session summaries, then the day digests, then the window pass. stats
// and rs (zero without --rollup) are the run's own tallies.
func Failures(doc Document, stats Stats, rs RollupStats) []Failure {
	var out []Failure
	for _, g := range doc.Groups {
		for _, e := range g.Entries {
			if e.SummaryFailed {
				out = append(out, Failure{
					Kind: FailureSummary, ID: retroplumbing.ShortID(e.Item.Key),
					Err: stats.Failed[e.Item.Key.DirName()],
				})
			}
		}
	}
	for _, f := range rs.DigestFailed {
		out = append(out, Failure{Kind: FailureDigest, Project: displaySlug(f.Slug), Day: f.Day, Err: f.Err})
	}
	if rs.RollupFailed != nil {
		out = append(out, Failure{Kind: FailureRollup, Err: rs.RollupFailed})
	}
	return out
}

// FailureFooter is the one line that ends human output when f is not
// empty: the count, the kinds, and the advice to rerun. "" for none.
func FailureFooter(f []Failure) string {
	if len(f) == 0 {
		return ""
	}
	var summaries, digests, passes int
	for _, x := range f {
		switch x.Kind {
		case FailureSummary:
			summaries++
		case FailureDigest:
			digests++
		default:
			passes++
		}
	}
	var kinds []string
	if summaries > 0 {
		kinds = append(kinds, plural(summaries, "session summary", "session summaries"))
	}
	if digests > 0 {
		kinds = append(kinds, plural(digests, "day digest", "day digests"))
	}
	if passes > 0 {
		kinds = append(kinds, "window pass")
	}
	if len(f) == 1 {
		return fmt.Sprintf("_1 LLM request failed (%s). Rerun to fill it in._", kinds[0])
	}
	return fmt.Sprintf("_%d LLM requests failed (%s). Rerun to fill them in._", len(f), strings.Join(kinds, ", "))
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// WriteFailureLines writes one stderr line per failed item: the item and
// the error that ended it, so a run without --verbose still says why.
func WriteFailureLines(w io.Writer, f []Failure) error {
	for _, x := range f {
		if x.Err == nil {
			continue
		}
		if _, err := fmt.Fprintf(w, "%s\n", x.Err); err != nil {
			return err
		}
	}
	return nil
}

// PartialError is the error a run returns after it wrote its whole
// output with some items failed: code retro.llm-partial, exit code 1.
func PartialError(f []Failure) error {
	if len(f) == 0 {
		return nil
	}
	noun := "requests"
	if len(f) == 1 {
		noun = "request"
	}
	return clasterr.New("retro.llm-partial",
		fmt.Sprintf("%d LLM %s failed; the output on stdout is partial. Rerun to fill it in.", len(f), noun))
}
