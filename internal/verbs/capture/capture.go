// Package capture implements `clast plumbing capture` (SURFACE V13):
// everything new or grown, silently. The verb walks every implemented
// source (M12), captures new sessions, re-captures grown or rewritten
// ones per the source's storage model (M13), resolves project, clone,
// and worktree facts (M17), writes session.json, and applies M3's
// auto-dismissal itself. An unchanged session whose prior capture
// resolved no project retries resolution and backfills session.json in
// place once the clone is registered (M13/M15); one recorded below the
// current source.FactsVersion gets its newer facts backfilled the same
// way. Unreadable sessions are stderr diagnostics, never a failed run.
package capture

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/procrastivity/clast/internal/clasterr"
	"github.com/procrastivity/clast/internal/journal"
	"github.com/procrastivity/clast/internal/progress"
	"github.com/procrastivity/clast/internal/registry"
	"github.com/procrastivity/clast/internal/source"
	sourceregistry "github.com/procrastivity/clast/internal/source/registry"
)

// autoNoopReason is M3's reserved dismissal reason. Reserved to capture:
// the dismiss verb refuses it (V15), and only the retraction below may
// remove a dismissal carrying it.
const autoNoopReason = "auto:no-op"

// Deps is Run's environment: everything the command layer resolves once.
type Deps struct {
	Root string
	// Sources is the walk set — the bare sweep's predicate-filtered
	// selection, or the one row --harness named (already validated and,
	// on the explicit path, presence-probed by the command layer).
	Sources []source.Source
	// Harness limits journal repairs on an explicit --harness run.
	Harness string
	// AutoDismissNoop is config capture.auto_dismiss_noop (M3).
	AutoDismissNoop bool
	// Now stamps captured_at and dismissal times; a C2.6-style seam so
	// tests get deterministic documents.
	Now func() time.Time
}

// Captured is one session Run captured or recaptured — the unit of V13's
// one-line-per-session output.
type Captured struct {
	Key           journal.SessionKey
	Shard         string
	Recaptured    bool
	AutoDismissed bool
	// ProjectBackfilled marks a project backfill: session.json rewritten
	// in place with newly resolved project/worktree facts, nothing
	// re-copied (Recaptured stays false).
	ProjectBackfilled bool
}

// SourceFailure is one source's failure to enumerate at all — a
// Discover-level error the sweep isolated and continued past. Run
// collects them for the command layer to disclose: a sweep reports
// each on stderr and in --json's "unavailable" rows while still
// exiting 0 (V13: a source outage is never a failed run, but no
// reported success may hide incomplete work); the explicit --harness
// path instead maps its single source's failure to
// capture.source-unavailable. Cancellation and store-write failures
// never land here — they abort the run outright.
type SourceFailure struct {
	// Source is the failed source's registry name.
	Source string
	// Err is Discover's error, verbatim.
	Err error
}

// Run performs one capture sweep. Diagnostics are accumulated, not
// fatal (V13): a session that cannot be read is reported and skipped,
// and a source that cannot enumerate at all is a collected
// SourceFailure, not an abort. The returned error is reserved for what
// cannot be routed around — store writes, the journal walk itself, and
// context cancellation — and is always classified internal.* (exit 4):
// a fatal capture failure is an internal error, never the chassis's
// catch-all usage exit.
func Run(ctx context.Context, deps Deps) ([]Captured, []source.Diagnostic, []SourceFailure, error) {
	captured, diags, failed, err := run(ctx, deps)
	// An error already carrying a clasterr classification passes through
	// untouched; anything else (journal/os errors, context teardown) is
	// internal.capture.
	var ce *clasterr.Error
	if err != nil && !errors.As(err, &ce) {
		err = clasterr.New("internal.capture", err.Error())
	}
	return captured, diags, failed, err
}

// run is the sweep body behind Run's classification boundary — it
// returns raw errors; Run owns wrapping them as internal.capture.
func run(ctx context.Context, deps Deps) ([]Captured, []source.Diagnostic, []SourceFailure, error) {
	machine, err := journal.Hostname()
	if err != nil {
		return nil, nil, nil, err
	}

	items, walkDiags, err := journal.Walk(deps.Root)
	if err != nil {
		return nil, nil, nil, err
	}
	existing := make(map[journal.SessionKey]journal.WalkItem, len(items))
	pending := make(map[journal.SessionKey]bool)
	for _, item := range items {
		existing[item.Key] = item
		if item.Session.FactsVersion < source.FactsVersion && (deps.Harness == "" || item.Key.Harness == deps.Harness) {
			pending[item.Key] = true
		}
	}

	var captured []Captured
	var diags []source.Diagnostic
	var failed []SourceFailure
	for _, wd := range walkDiags {
		diags = append(diags, source.Diagnostic{Path: wd.Path, Err: wd.Err})
	}
	// rep is the run's status line — nil (no-op) when the command layer
	// never installed one, so tests and non-terminal runs draw nothing.
	// Sources report their in-flight calls through the phase slot
	// (source.ReportPhase); the labels here mark the coarser shape of
	// the sweep: which source is enumerating, then which item of the
	// found set is being captured. A run that looks idle for minutes is
	// almost always inside one of those calls, not stuck.
	rep := progress.FromContext(ctx)
	for _, src := range deps.Sources {
		// A canceled context aborts even for a source that ignores it —
		// cancellation is fatal, never a per-source failure.
		if err := ctx.Err(); err != nil {
			return captured, diags, failed, err
		}
		// A source keeping journal-external scan progress keys it to
		// this run's target before enumerating — one run, one journal
		// root, so another target's checkpoint can never answer here.
		if js, ok := src.(source.JournalScope); ok {
			js.ScopeJournal(deps.Root)
		}
		rep.Status("capturing " + src.Name())
		found, srcDiags, err := src.Discover(ctx)
		diags = append(diags, srcDiags...)
		if err != nil {
			// The same check on the error itself: a canceled run
			// aborts rather than disclosing the remaining sources as
			// "unavailable".
			if isCancellation(err) {
				return captured, diags, failed, err
			}
			// Could not enumerate at all — the uniform rule is
			// Discover error = source-level failure, Diagnostic =
			// items skipped. Record and continue: one broken source
			// must not deny another source's valid capture.
			failed = append(failed, SourceFailure{Source: src.Name(), Err: err})
			continue
		}

		for i, d := range found {
			if err := ctx.Err(); err != nil {
				return captured, diags, failed, err
			}
			rep.Status(fmt.Sprintf("capturing %s · %d/%d", src.Name(), i+1, len(found)))
			// Discovery owns this key. Never replay the pre-sweep snapshot
			// over a recapture or a combined project and facts backfill.
			delete(pending, journal.SessionKey{Harness: src.Name(), NativeID: d.NativeID})
			one, oneDiags, err := captureOne(ctx, deps, src, d, existing, machine)
			diags = append(diags, oneDiags...)
			if err != nil {
				return captured, diags, failed, err
			}
			if one != nil {
				captured = append(captured, *one)
			}
		}
	}

	// Retained copies outlive discovery. Look up the offline parser even
	// for sources outside the live sweep, without probing their storage.
	if len(pending) == 0 {
		return captured, diags, failed, nil
	}
	rep.Status("backfilling journal facts")
	for _, item := range items {
		if !pending[item.Key] {
			continue
		}
		if err := ctx.Err(); err != nil {
			return captured, diags, failed, err
		}
		src, ok := sourceregistry.Lookup(item.Key.Harness)
		if !ok {
			continue
		}
		_, oneDiags, err := backfillUnchanged(ctx, deps, src, nil, item)
		diags = append(diags, oneDiags...)
		if err != nil {
			return captured, diags, failed, err
		}
	}
	return captured, diags, failed, nil
}

// isCancellation reports whether err is context teardown — checked
// before any source or session error is treated as continuable, so a
// canceled run aborts rather than being swallowed into a per-source
// failure or a per-item diagnostic.
func isCancellation(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// unchangedVerdict answers the recapture check — "is d still the
// revision prior's session.json recorded". A source implementing the
// OPTIONAL source.Unchanged seam answers from its own evidence (amp
// compares the enumerated updatedAt with the recorded last_active_at —
// fetch-free, which is the point); every other source re-reads the
// discovered file's fingerprint, M13's file-tail default.
func unchangedVerdict(ctx context.Context, src source.Source, d source.Discovered, prior journal.Session) (bool, error) {
	if u, ok := src.(source.Unchanged); ok {
		return u.Unchanged(ctx, d, prior)
	}
	lines, sum, err := source.FingerprintFile(d.Path)
	if err != nil {
		return false, err
	}
	return lines == prior.Transcript.Lines && sum == prior.Transcript.SHA256, nil
}

// captureOne handles one discovered session end to end. A nil Captured
// with nil error means "nothing to do" — unchanged since last capture,
// or unreadable (then with diagnostics).
func captureOne(ctx context.Context, deps Deps, src source.Source, d source.Discovered, existing map[journal.SessionKey]journal.WalkItem, machine string) (*Captured, []source.Diagnostic, error) {
	key := journal.SessionKey{Harness: src.Name(), NativeID: d.NativeID}

	prior, recapture := existing[key]
	if recapture {
		unchanged, err := unchangedVerdict(ctx, src, d, prior.Session)
		if err != nil {
			if isCancellation(err) {
				return nil, nil, err
			}
			return nil, []source.Diagnostic{{Path: d.Path, Err: err}}, nil
		}
		if unchanged {
			return backfillUnchanged(ctx, deps, src, &d, prior)
		}
	}

	var diags []source.Diagnostic
	dir, corrDiags, err := src.Correlate(ctx, d)
	diags = append(diags, corrDiags...)
	if err != nil {
		if isCancellation(err) {
			return nil, diags, err
		}
		diags = append(diags, source.Diagnostic{Path: d.Path, Err: err})
		return nil, diags, nil
	}

	stage, err := journal.StageSession(deps.Root)
	if err != nil {
		return nil, diags, err
	}
	facts, capDiags, err := src.Capture(ctx, d, stage.Write)
	diags = append(diags, capDiags...)
	if err != nil {
		// Deliberate discard: the capture already failed; the discard
		// error would only shadow the diagnostic that matters.
		_ = stage.Discard()
		if isCancellation(err) {
			return nil, diags, err
		}
		diags = append(diags, source.Diagnostic{Path: d.Path, Err: err})
		return nil, diags, nil
	}

	// A recapture must never replace committed truth with a worse read:
	// a source implementing the OPTIONAL Supersede seam vets the fresh
	// capture against the committed session — a partial or stale read
	// cannot overwrite a more complete committed capture merely because
	// the source's metadata advanced. A refusal discards the staged
	// artifacts (committed session.json and artifacts stand untouched),
	// discloses the refusal as the per-item diagnostic, and leaves the
	// id on the source's retry bookkeeping — amp's pending lane is
	// pending-is-emitted, so the vetoed id is already owed again.
	if recapture {
		if sp, ok := src.(source.Supersede); ok {
			if supersedes, why := sp.Supersedes(ctx, d, prior.Session, facts); !supersedes {
				_ = stage.Discard()
				diags = append(diags, source.Diagnostic{Path: d.Path, Err: errors.New(why)})
				return nil, diags, nil
			}
		}
	}

	now := deps.Now()
	shard := prior.Shard
	if !recapture {
		startedAt := facts.StartedAt
		if startedAt.IsZero() {
			startedAt = now
		}
		shard = startedAt.Local().Format("2006-01-02")
	}
	if err := stage.Commit(shard, key); err != nil {
		// Deliberate discard: the commit already failed, so a stray
		// .capture-* staging directory must not survive it — the discard
		// error would only shadow the commit error that matters.
		_ = stage.Discard()
		return nil, diags, err
	}

	// Refs are read from the copies just committed — the main
	// transcript and every subagent sidecar now in the session
	// directory — never from the live source, so a backfill of the same
	// session later reads the very same bytes. A failed read is a
	// diagnostic and stamps the version before refs, so the next sweep's
	// facts backfill retries it.
	factsVersion := source.FactsVersion
	refs, err := sessionRefs(ctx, deps.Root, shard, key, facts.Transcript.Artifact)
	if err != nil {
		if isCancellation(err) {
			return nil, diags, err
		}
		diags = append(diags, source.Diagnostic{Path: journal.SessionDir(deps.Root, shard, key), Err: err})
		refs, factsVersion = nil, refsFactsVersion-1
	}

	session := journal.Session{
		Machine:          machine,
		Cwd:              dir,
		Worktree:         "",
		Branch:           facts.Branch,
		StartedAt:        facts.StartedAt,
		LastActiveAt:     facts.LastActiveAt,
		CapturedAt:       now,
		SourcePath:       d.Path,
		Counts:           facts.Counts,
		Substantive:      facts.Substantive,
		Incomplete:       facts.Incomplete,
		EndedInterrupted: facts.EndedInterrupted,
		Refs:             refs,
		Transcript:       facts.Transcript,
		FactsVersion:     factsVersion,
	}
	if dir != "" {
		// Correlation gave a directory; the registry may still not know
		// it (unregistered project, vanished path, not a git repo) — all
		// of those leave the session projectless rather than uncaptured
		// (M17's empty-means-no-fact convention).
		if cc, err := registry.ResolveCurrentClone(ctx, deps.Root, dir); err == nil {
			session.Project = &journal.SessionProject{
				ID:    cc.Project.ID,
				Slug:  cc.Project.Slug,
				Clone: cc.Clone.ID,
				Label: cc.Clone.Label,
				Path:  dir,
			}
			session.Worktree = cc.Worktree
		}
	}
	if err := journal.WriteSession(deps.Root, shard, key, session); err != nil {
		return nil, diags, err
	}

	autoDismissed, err := applyAutoDismissal(deps, shard, key, facts.Substantive, machine, now)
	if err != nil {
		return nil, diags, err
	}

	return &Captured{Key: key, Shard: shard, Recaptured: recapture, AutoDismissed: autoDismissed}, diags, nil
}

// backfillUnchanged handles a session whose transcript is unchanged
// since its last capture. The common case is silent and writes nothing
// (V13). Two backfills may apply, both to the prior session.json in
// place and folded into at most one write:
//
//   - project: the prior capture resolved no project (captured before
//     `clast init`, M15) — retry resolution, see backfillProject;
//   - facts: the prior document predates source.FactsVersion — recompute
//     the newer facts, see backfillFacts.
//
// Everything else in the prior document — captured_at, the transcript
// fingerprint, counts — is preserved verbatim, so a curated session
// cannot become stale (M7) and the next sweep hits the silent path.
// Only session.json is written: the transcript copy and curation
// documents are never touched, so a standing dismissal or entry is
// unaffected. Only a resolved project is reported (a Captured row); a
// cwd or facts backfill is silent — nothing a user acts on changed.
func backfillUnchanged(ctx context.Context, deps Deps, src source.Source, d *source.Discovered, prior journal.WalkItem) (*Captured, []source.Diagnostic, error) {
	key := prior.Key
	session := prior.Session
	var diags []source.Diagnostic
	var dirty, resolved bool

	if d != nil && session.Project == nil {
		changed, ok, pDiags, err := backfillProject(ctx, deps, src, *d, &session)
		diags = append(diags, pDiags...)
		if err != nil {
			return nil, diags, err
		}
		dirty, resolved = changed, ok
	}
	if session.FactsVersion < source.FactsVersion {
		changed, fDiags, err := backfillFacts(ctx, deps, src, prior.Shard, key, &session)
		diags = append(diags, fDiags...)
		if err != nil {
			return nil, diags, err
		}
		dirty = dirty || changed
	}

	if !dirty {
		return nil, diags, nil // unchanged — the silent common case (V13).
	}
	if err := journal.WriteSession(deps.Root, prior.Shard, key, session); err != nil {
		return nil, diags, err
	}
	if resolved {
		return &Captured{Key: key, Shard: prior.Shard, ProjectBackfilled: true}, diags, nil
	}
	return nil, diags, nil
}

// backfillProject retries project resolution for an unchanged session
// whose prior capture resolved none, updating session in place: changed
// reports any edit, resolved a newly resolved project. A
// still-unresolvable session is retried on every sweep. Its cwd is
// still worth recording: a session captured before the field existed
// gets it once, and every later sweep finds it equal.
func backfillProject(ctx context.Context, deps Deps, src source.Source, d source.Discovered, session *journal.Session) (changed, resolved bool, diags []source.Diagnostic, err error) {
	dir, diags, err := src.Correlate(ctx, d)
	if err != nil {
		if isCancellation(err) {
			return false, false, diags, err
		}
		diags = append(diags, source.Diagnostic{Path: d.Path, Err: err})
		return false, false, diags, nil
	}
	if dir == "" {
		return false, false, diags, nil // still no cwd evidence — stays projectless.
	}
	cc, err := registry.ResolveCurrentClone(ctx, deps.Root, dir)
	if err != nil {
		// Still unregistered, vanished, or not a git repo — the same
		// projectless-not-uncaptured posture as the fresh-capture path.
		if session.Cwd == dir {
			return false, false, diags, nil
		}
		session.Cwd = dir
		return true, false, diags, nil
	}

	session.Cwd = dir
	session.Project = &journal.SessionProject{
		ID:    cc.Project.ID,
		Slug:  cc.Project.Slug,
		Clone: cc.Clone.ID,
		Label: cc.Clone.Label,
		Path:  dir,
	}
	session.Worktree = cc.Worktree
	return true, true, diags, nil
}

// backfillFacts brings an unchanged session recorded below
// source.FactsVersion up to it, updating session in place. Only the
// facts added since the session's own facts_version are computed —
// each one gated on the version that added it — so a document at
// version 1 keeps its recorded EndedInterrupted and only gains Refs:
//
//   - EndedInterrupted (version 1): a source implementing the OPTIONAL
//     source.Rescan seam re-derives it from the committed transcript
//     copy, whether or not the live source still has it. A
//     source without the seam reports no such fact, so the zero value
//     already is the answer.
//   - Refs (version 2): the verb scans the committed copies itself,
//     main and subagent (sessionRefs), for every source alike.
//
// A copy that cannot be read is a diagnostic and nothing is applied:
// the version stays, and the next sweep retries.
func backfillFacts(ctx context.Context, deps Deps, src source.Source, shard string, key journal.SessionKey, session *journal.Session) (bool, []source.Diagnostic, error) {
	from := session.FactsVersion
	updated := *session
	if rs, ok := src.(source.Rescan); ok && from < interruptFactsVersion {
		path, err := journal.TranscriptPath(deps.Root, shard, key, session.Transcript.Artifact)
		if err != nil {
			return false, []source.Diagnostic{{Path: journal.SessionDir(deps.Root, shard, key), Err: err}}, nil
		}
		facts, err := rescan(ctx, rs, path, *session)
		if err != nil {
			if isCancellation(err) {
				return false, nil, err
			}
			return false, []source.Diagnostic{{Path: path, Err: err}}, nil
		}
		updated.EndedInterrupted = facts.EndedInterrupted
	}
	if from < refsFactsVersion {
		refs, err := sessionRefs(ctx, deps.Root, shard, key, session.Transcript.Artifact)
		if err != nil {
			if isCancellation(err) {
				return false, nil, err
			}
			return false, []source.Diagnostic{{Path: journal.SessionDir(deps.Root, shard, key), Err: err}}, nil
		}
		updated.Refs = refs
	}
	updated.FactsVersion = source.FactsVersion
	*session = updated
	return true, nil, nil
}

// rescan opens the committed transcript copy at path and hands it to rs.
func rescan(ctx context.Context, rs source.Rescan, path string, prior journal.Session) (source.Facts, error) {
	f, err := os.Open(path)
	if err != nil {
		return source.Facts{}, err
	}
	// Deliberate discard: read-only file.
	defer func() { _ = f.Close() }()
	return rs.RescanFacts(ctx, f, prior)
}

// applyAutoDismissal is M3 at capture time, both directions:
//
//   - A non-substantive session with no curation state yet is dismissed
//     with the reserved reason, when config says so. An existing curation
//     document — any state — is never touched: a user's dismissal or
//     entry outranks the automatic call.
//   - A session that grew substantive while carrying capture's own
//     auto:no-op dismissal has that dismissal retracted (back to
//     captured). The reason is reserved to capture (V15), so the only
//     decision being reversed here is capture's own from an earlier
//     sweep; a user's dismissal, whatever its text, never matches.
func applyAutoDismissal(deps Deps, shard string, key journal.SessionKey, substantive bool, machine string, now time.Time) (bool, error) {
	cur, present, err := journal.ReadCuration(deps.Root, shard, key)
	if err != nil {
		return false, err
	}

	if !substantive && deps.AutoDismissNoop && !present {
		reason := autoNoopReason
		return true, journal.WriteCuration(deps.Root, shard, key, journal.Curation{
			State:   journal.StateDismissed,
			At:      now,
			Machine: machine,
			Reason:  &reason,
		})
	}

	if substantive && present && cur.State == journal.StateDismissed && cur.Reason != nil && *cur.Reason == autoNoopReason {
		if err := journal.RemoveCuration(deps.Root, shard, key); err != nil {
			return false, fmt.Errorf("retracting auto-dismissal: %w", err)
		}
	}
	return false, nil
}
