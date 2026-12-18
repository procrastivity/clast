package journal

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Every type below is one engineering/specs/breadcrumbs.md document (or, for Breadcrumb, one
// JSONL line within breadcrumbs/…). Field names and nullability match the
// engineering/specs/breadcrumbs.md JSON examples exactly — they are the schemas. Whole-document
// writes go through writeDocument (temp-file-and-rename, engineering/architecture/journal-store.md/M5);
// reads go through readDocument, which returns (zero, false, nil) for a
// missing file, never an error (the step-01 posture, carried through
// here).

// SessionProject is session.json's "project" field: the project this
// session ran in, resolved and frozen at capture time. A later slug
// rename does not rewrite history — Slug and Label are the names in
// effect when this session was captured, not a live lookup (engineering/architecture/journal-store.md,
// M15).
type SessionProject struct {
	ID    string `json:"id"`
	Slug  string `json:"slug"`
	Clone string `json:"clone"`
	Label string `json:"label"`
	Path  string `json:"path"`
}

// SessionCounts is session.json's "counts" field: turn counts by role.
type SessionCounts struct {
	User      int `json:"user"`
	Assistant int `json:"assistant"`
}

// TranscriptFingerprint is session.json's "transcript" field: the
// transcript's format plus enough of its shape (line count, content hash)
// to detect growth after capture (M7).
type TranscriptFingerprint struct {
	Format string `json:"format"`
	Lines  int    `json:"lines"`
	SHA256 string `json:"sha256"`
	// Artifact is the transcript copy's slash-separated path relative to
	// the session directory, recorded when it differs from the default
	// name paths.go owns — amp stores a single JSON document (MODEL
	// amendment: transcript.artifact metadata). Readers resolve it
	// through ArtifactName, never re-derive it.
	Artifact string `json:"artifact,omitempty"`
}

// ArtifactName resolves the transcript copy's name inside the session
// directory — the recorded artifact, or the default name paths.go owns
// when the field is empty (pre-amendment documents and file-tail
// sources both leave it unset).
func (t TranscriptFingerprint) ArtifactName() string {
	if t.Artifact != "" {
		return t.Artifact
	}
	return defaultTranscriptArtifact
}

// Session is session.json, capture-owned (engineering/specs/capture.md). Project is a pointer
// because a captured session need not belong to a registered project (a
// judgment call: engineering/specs/capture.md's example always shows one, but nothing in the record specs
// requires it — capture, a later Matter, decides when it is nil).
type Session struct {
	SchemaVersion int             `json:"schema_version"`
	Harness       string          `json:"harness"`
	SessionID     string          `json:"session_id"`
	Machine       string          `json:"machine"`
	Project       *SessionProject `json:"project,omitempty"`
	// Cwd is the working directory correlation found for the session,
	// recorded whether or not the registry resolved it to a project. It
	// is what lets retro group, and doctor name, a project-less session
	// whose clone was never registered on this machine. Additive
	// (omitempty): absent means no cwd evidence, or pre-dates the field.
	Cwd          string        `json:"cwd,omitempty"`
	Worktree     string        `json:"worktree"`
	Branch       string        `json:"branch"`
	StartedAt    time.Time     `json:"started_at"`
	LastActiveAt time.Time     `json:"last_active_at"`
	CapturedAt   time.Time     `json:"captured_at"`
	SourcePath   string        `json:"source_path"`
	Counts       SessionCounts `json:"counts"`
	Substantive  bool          `json:"substantive"`
	// Incomplete records that the committed transcript was flagged by
	// the source's own completeness check at capture time — a faithful
	// but provably partial read of the recorded revision (a mid-turn
	// prefix, a raced read past the retry bound). Disclosure, not
	// error: the snapshot is real and stays committed, and the flag
	// keeps the shortfall in the record itself instead of a one-time
	// capture diagnostic. Additive (omitempty): absent means clean or
	// pre-dates the field.
	Incomplete bool `json:"incomplete,omitempty"`
	// EndedInterrupted records that the session ended at a user
	// interrupt: the user stopped a reply or a tool call, and no reply
	// came after it. An interrupt the session went on past does not
	// count. Retro's noise rule reads it: a one-prompt session abandoned
	// at an interrupt is noise. Additive (omitempty): absent means it did
	// not end interrupted, or a document whose FactsVersion predates the
	// fact.
	EndedInterrupted bool `json:"ended_interrupted,omitempty"`
	// Refs are the forge links (GitLab MRs, issues and work items,
	// GitHub PRs and issues) found in the session's committed transcript
	// copies, main and subagent, deduped by URL in first-seen order.
	// Retro links the matching short refs (!N, #N) in its rendered text;
	// refs never enter an LLM prompt. Additive (omitempty): absent means
	// no link found, or a document whose FactsVersion predates the fact.
	Refs       []Ref                 `json:"refs,omitempty"`
	Transcript TranscriptFingerprint `json:"transcript"`
	// FactsVersion is the revision of the source fact rules this
	// document reflects (source.FactsVersion). Absent (0) marks a
	// document captured before facts were versioned; capture backfills
	// the newer facts of such a session in place, once, and stamps the
	// current version.
	FactsVersion int `json:"facts_version,omitempty"`
}

// WriteSession writes session.json for key under shard, creating the
// journal root and the session directory as needed. It stamps
// s.Harness/s.SessionID from key, the same way it stamps SchemaVersion —
// session.json's own identity fields can never disagree with the key
// (and so the directory name, SessionKey.DirName) it was written under,
// which is what lets Walk treat session.json as identity's only
// authority (M11) instead of re-deriving it from the directory name.
func WriteSession(root, shard string, key SessionKey, s Session) error {
	s.SchemaVersion = recordSchemaVersion
	s.Harness = key.Harness
	s.SessionID = key.NativeID
	return writeDocument(root, SessionJSONPath(root, shard, key), s)
}

// ReadSession reads session.json for key under shard. A missing file
// returns (Session{}, false, nil) — never an error.
func ReadSession(root, shard string, key SessionKey) (Session, bool, error) {
	return readDocument[Session](SessionJSONPath(root, shard, key))
}

// CurationState is curation.json's "state" field (engineering/specs/curation.md), plus
// StateCaptured — the one value never written to a curation.json (its
// absence means captured, by construction), only ever produced by
// walk.go's derivation from "does curation.json exist at all".
type CurationState string

const (
	// StateCaptured marks a session with no curation.json at all —
	// derived, never stored (walk.go).
	StateCaptured CurationState = "captured"
	// StateCurated marks a session with an entry (entry.md present).
	StateCurated CurationState = "curated"
	// StateDismissed marks a session deliberately excluded, with a reason.
	StateDismissed CurationState = "dismissed"
)

// TranscriptStamp is curation.json's "transcript_at_curation" field: the
// transcript fingerprint recorded at curation time, compared against the
// current session.json Transcript to derive `stale` (M7). It carries only
// Lines and SHA256, narrower than TranscriptFingerprint — a session's
// harness/format never changes after capture, so Format does not enter
// the comparison (matches the engineering/architecture/journal-store.md example exactly: no "format" key).
type TranscriptStamp struct {
	Lines  int    `json:"lines"`
	SHA256 string `json:"sha256"`
}

// Curation is curation.json, curation-owned (engineering/specs/curation.md); its absence means
// `captured` (engineering/specs/curation.md). Reason is a pointer (not omitempty) because the
// curated case writes it explicitly as JSON null, per the MODEL example —
// only the dismissed case gives it a value. TranscriptAtCuration is
// omitempty because the dismissed case omits it entirely.
type Curation struct {
	SchemaVersion        int              `json:"schema_version"`
	State                CurationState    `json:"state"`
	At                   time.Time        `json:"at"`
	Machine              string           `json:"machine"`
	Reason               *string          `json:"reason"`
	TranscriptAtCuration *TranscriptStamp `json:"transcript_at_curation,omitempty"`
}

// WriteCuration writes curation.json for key under shard. c.State must be
// StateCurated or StateDismissed: engineering/specs/curation.md makes `captured` the state a
// MISSING curation.json means, by construction, so a curation.json whose
// own state field says "captured" (or is empty) would be a second,
// contradictory way to say the same thing — WriteCuration refuses it
// rather than writing a document the rest of this package would never
// produce itself. Use RemoveCuration to put a session back to captured.
func WriteCuration(root, shard string, key SessionKey, c Curation) error {
	if c.State != StateCurated && c.State != StateDismissed {
		return fmt.Errorf("journal: WriteCuration: state must be %q or %q, not %q", StateCurated, StateDismissed, c.State)
	}
	c.SchemaVersion = recordSchemaVersion
	return writeDocument(root, CurationJSONPath(root, shard, key), c)
}

// ReadCuration reads curation.json for key under shard. A missing file
// returns (Curation{}, false, nil) — never an error; callers read that as
// `captured` (engineering/specs/curation.md), the derivation itself belongs to a later step.
func ReadCuration(root, shard string, key SessionKey) (Curation, bool, error) {
	return readDocument[Curation](CurationJSONPath(root, shard, key))
}

// RemoveCuration deletes curation.json for key under shard, returning the
// session to `captured` (engineering/specs/curation.md) — the primitive undismiss (SURFACE
// V15) builds on. A missing curation.json is not an error: removing
// something already gone is a no-op, the write-side mirror of
// ReadCuration's missing-file posture.
func RemoveCuration(root, shard string, key SessionKey) error {
	path := CurationJSONPath(root, shard, key)
	if err := os.Remove(path); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("journal: removing %s: %w", path, err)
	}
	return nil
}

// WriteEntry atomically writes data as key's entry.md under shard — the
// one engineering/specs/curation.md document this package named a path for (EntryPath) but
// never learned to write, because nothing wrote one until curate
// (SURFACE V14; state-verbs step 01). data is opaque bytes: this
// function never marshals, parses, or validates it — a caller-supplied
// document is the entry package's job to validate (M9 boundary) before
// it ever reaches here. Mirrors WriteSession/WriteCuration's own
// ensure-root-then-write-atomically shape, but skips writeDocument's JSON
// encoding step in favor of writeBytesAtomic directly.
func WriteEntry(root, shard string, key SessionKey, data []byte) error {
	path := EntryPath(root, shard, key)
	if err := EnsureRoot(root); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("journal: creating %s: %w", filepath.Dir(path), err)
	}
	return writeBytesAtomic(path, data)
}

// Project is project.json, shared across every machine with a clone of
// this project (engineering/specs/registry.md, M15). Identity is ID; Slug is a mutable name,
// never a key. Remote and IdentityRemote are both "" for a remoteless,
// keyless project (M15) — legal, not an error.
type Project struct {
	SchemaVersion  int    `json:"schema_version"`
	ID             string `json:"id"`
	Slug           string `json:"slug"`
	Remote         string `json:"remote"`
	IdentityRemote string `json:"identity_remote"`
}

// WriteProject writes projects/<slug>/project.json.
func WriteProject(root, slug string, p Project) error {
	p.SchemaVersion = recordSchemaVersion
	return writeDocument(root, ProjectJSONPath(root, slug), p)
}

// ReadProject reads projects/<slug>/project.json. A missing file returns
// (Project{}, false, nil) — never an error.
func ReadProject(root, slug string) (Project, bool, error) {
	return readDocument[Project](ProjectJSONPath(root, slug))
}

// Clone is one entry in a ClonesFile: a registered working copy of a
// project on the machine that file belongs to (engineering/specs/registry.md, M15). Identity
// is ID; GitCommonDir is the lookup key (worktree-invariant); Label is a
// mutable name, never a key (M16).
type Clone struct {
	ID           string `json:"id"`
	GitCommonDir string `json:"git_common_dir"`
	Label        string `json:"label"`
}

// ClonesFile is clones.<machine>.json, per-machine (engineering/specs/registry.md, M5): only
// the named Machine ever writes this file.
type ClonesFile struct {
	SchemaVersion int     `json:"schema_version"`
	Machine       string  `json:"machine"`
	Clones        []Clone `json:"clones"`
}

// WriteClones writes projects/<slug>/clones.<machine>.json, keyed by
// c.Machine.
func WriteClones(root, slug string, c ClonesFile) error {
	c.SchemaVersion = recordSchemaVersion
	return writeDocument(root, ClonesJSONPath(root, slug, c.Machine), c)
}

// ReadClones reads projects/<slug>/clones.<machine>.json. A missing file
// returns (ClonesFile{}, false, nil) — never an error.
func ReadClones(root, slug, machine string) (ClonesFile, bool, error) {
	return readDocument[ClonesFile](ClonesJSONPath(root, slug, machine))
}

// Breadcrumb is one line of breadcrumbs/YYYY-MM-DD.<machine>.jsonl
// (engineering/specs/breadcrumbs.md). It carries no schema_version: engineering/specs/breadcrumbs.md reserves that key for whole
// documents, and a breadcrumb line is not one — JSONL here is genuinely
// line-appended data. Slug is a pointer because `slug: null` marks a
// global crumb (not scoped to any project); day-bucket attribution from At
// happens at read time (M8), not here. Append mechanics and the
// cross-machine glob read are a later step; this type only fixes the line
// shape so it can round-trip.
type Breadcrumb struct {
	At   time.Time `json:"at"`
	Slug *string   `json:"slug"`
	Text string    `json:"text"`
}

// Ref kinds: what a forge link names. RefMR is a GitLab merge request,
// RefPR a GitHub pull request; RefIssue is an issue on either forge, and
// RefWorkItem a GitLab work item.
const (
	RefMR       = "mr"
	RefPR       = "pr"
	RefIssue    = "issue"
	RefWorkItem = "work_item"
)

// Ref is one forge link found in a session's transcript (Session.Refs).
// Ref is the short form the text uses for it: "!N" for an MR, "#N" for
// a PR, issue or work item. Kind is one of the Ref* constants. URL is
// the canonical link (no trailing /diffs, #note_…, query and the like).
type Ref struct {
	Ref  string `json:"ref"`
	Kind string `json:"kind"`
	URL  string `json:"url"`
}
