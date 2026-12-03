package capture

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/procrastivity/clast/internal/forgeref"
	"github.com/procrastivity/clast/internal/journal"
)

// The source.FactsVersion revisions the facts backfill gates on: each
// fact is recomputed only for a document recorded below the version
// that added it, so a backfill never redoes work an earlier one did.
const (
	// interruptFactsVersion added EndedInterrupted (a source fact, via
	// source.Rescan).
	interruptFactsVersion = 1
	// refsFactsVersion added Refs (a verb fact, via sessionRefs).
	refsFactsVersion = 2
)

// maxRefs caps session.json's refs: the first maxRefs links in scan
// order are kept. A session that touched more forges than that is a
// sweep or a bulk tool run, and a retro has no use for the long tail.
const maxRefs = 50

// metaSuffix marks a subagent's sidecar document beside its transcript
// copy (journal.CountSubagents counts them). It is metadata, not a
// transcript, so the refs scan skips it.
const metaSuffix = ".meta.json"

// sessionRefs scans a session's committed transcript copies for forge
// links (journal.Session.Refs): the main copy named by artifact, then
// every subagent copy under journal.SubagentsDir in name order. The
// scan reads raw bytes (forgeref), so it serves every source's format
// alike. A missing copy or subagents directory holds no links; any
// other read failure is returned. The result is deduped by URL in that
// first-seen order and capped at maxRefs; nil when there are none.
func sessionRefs(ctx context.Context, root, shard string, key journal.SessionKey, artifact string) ([]journal.Ref, error) {
	var set forgeref.Set
	main, err := journal.TranscriptPath(root, shard, key, artifact)
	if err != nil {
		return nil, err
	}
	if err := scanCopy(&set, main); err != nil {
		return nil, err
	}

	dir := journal.SubagentsDir(root, shard, key)
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	for _, e := range entries {
		if set.Len() >= maxRefs {
			break
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !e.Type().IsRegular() || strings.HasSuffix(e.Name(), metaSuffix) {
			continue
		}
		if err := scanCopy(&set, filepath.Join(dir, e.Name())); err != nil {
			return nil, err
		}
	}

	refs := set.Refs()
	if len(refs) > maxRefs {
		refs = refs[:maxRefs:maxRefs]
	}
	return refs, nil
}

// scanCopy adds the links in the file at path to set; a missing file
// adds none.
func scanCopy(set *forgeref.Set, path string) error {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	// Deliberate discard: read-only file.
	defer func() { _ = f.Close() }()
	return set.Scan(f)
}
