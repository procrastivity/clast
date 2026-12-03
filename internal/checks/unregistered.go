package checks

import (
	"fmt"
	"os"
	"sort"

	"github.com/procrastivity/clast/internal/journal"
	"github.com/procrastivity/clast/internal/query"
)

// UnregisteredSessionsCode is the report-only summary for this machine's
// recent sessions that capture could not resolve to a registered project.
// Retro shows such sessions as "(no project)"; registering their clones
// with `clast init` lets the next capture sweep backfill the project.
const UnregisteredSessionsCode = "advisory.unregistered-sessions"

// UnregisteredCwdCode is the per-directory hint that follows
// UnregisteredSessionsCode: one finding for each distinct session cwd that
// still exists on disk, naming `clast init` in that directory.
const UnregisteredCwdCode = "advisory.unregistered-cwd"

// UnregisteredCwdFindings is the report-only check for project-less
// sessions. It walks the journal at root and counts the sessions captured
// on machine whose day bucket (cutoff) is on or after since (nil means no
// lower bound) and that have no project. A non-zero count gives one
// UnregisteredSessionsCode finding with the total, then one
// UnregisteredCwdCode finding for each distinct cwd that is still a
// directory, sorted by path. A session with no cwd, or with a cwd that no
// longer exists, counts in the total but gets no hint, because no
// directory is left to run `clast init` in. Zero sessions give no finding.
func UnregisteredCwdFindings(root, machine string, since *journal.Day, cutoff journal.Cutoff) ([]Finding, error) {
	items, _, err := journal.Walk(root)
	if err != nil {
		return nil, err
	}
	windowed := query.Apply(items, query.Filter{Machine: machine, Since: since}, cutoff)

	total := 0
	perCwd := make(map[string]int)
	for _, it := range windowed {
		if it.Session.Project != nil {
			continue
		}
		total++
		if it.Session.Cwd != "" {
			perCwd[it.Session.Cwd]++
		}
	}
	if total == 0 {
		return nil, nil
	}

	window := "in any window"
	if since != nil {
		window = "since " + string(*since)
	}
	findings := []Finding{{
		Code: UnregisteredSessionsCode,
		Message: fmt.Sprintf("found: %d session(s) on %s %s have no project (retro groups them as \"<dir> (unregistered)\" or \"(no project)\"); register their clones with `clast init` and the next capture backfills the project",
			total, machine, window),
	}}

	dirs := make([]string, 0, len(perCwd))
	for d := range perCwd {
		info, err := os.Stat(d)
		if err != nil || !info.IsDir() {
			continue
		}
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	for _, d := range dirs {
		findings = append(findings, Finding{
			Code:    UnregisteredCwdCode,
			Message: fmt.Sprintf("found: %d session(s) in %s have no project; run `clast init` in %s", perCwd[d], d, d),
		})
	}
	return findings, nil
}
