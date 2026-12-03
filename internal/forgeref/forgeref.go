// Package forgeref finds forge links in raw transcript bytes: GitLab
// merge requests, issues and work items on any host, and GitHub pull
// requests and issues on github.com. It reads bytes, not a harness
// format, so one scan serves every source's transcript copy (Claude
// JSONL, pi, amp) with no per-source code. The capture verb records what
// it finds as session.json's refs (journal.Session.Refs).
//
// A link is reduced to its canonical URL: the scheme, the lowercased
// host, the project path and the number, with anything after the number
// (/diffs, #note_…, ?tab=…, trailing punctuation) cut. Matches are
// deduped by that URL in first-seen order.
//
// Filters: a host without a dot (localhost, an intranet short name) and
// the reserved example.com, example.org and example.net hosts (and their
// subdomains) are dropped. A GitHub-shaped path (/pull/N, /issues/N) is
// taken only on github.com: other hosts serve such pages without being a
// forge. A GitLab path is recognized on any host by its /-/ segment.
package forgeref

import (
	"bytes"
	"errors"
	"io"
	"regexp"
	"strings"

	"github.com/procrastivity/clast/internal/journal"
)

const (
	// chunkSize is how much new input each scan step reads.
	chunkSize = 256 << 10
	// overlap is how many bytes of the previous step's input each step
	// scans again, so a link cut at a chunk boundary is matched whole in
	// the next step. It bounds the longest link found (a longer one is
	// dropped, never truncated).
	overlap = 4 << 10
)

// linkRE matches one forge link. The first alternative is GitHub (host
// fixed, owner/repo, pull|issues, number); the second is GitLab (any
// host and optional port, a group path of two or more segments, the /-/
// segment, the kind, number). The trailing \b refuses a number that
// runs on into word characters (…/issues/12abc). A JSON escape after
// the number (\n, \", >) starts with a backslash, which no
// alternative consumes, so it never becomes part of a link.
var linkRE = regexp.MustCompile(
	`https://(?:` +
		`(?i:(?:www\.)?github\.com)/([\w.-]+)/([\w.-]+)/(pull|issues)/(\d+)` +
		`|` +
		`([A-Za-z0-9.-]+)((?::\d+)?)/([\w.-]+(?:/[\w.-]+)+)/-/(merge_requests|issues|work_items)/(\d+)` +
		`)\b`,
)

// escapedSlash is JSON's optional escape for "/". Encoders that use it
// (PHP's, some others) write https:\/\/host\/…; the scan reads it as a
// plain slash.
var escapedSlash = []byte(`\/`)

// Set collects refs across one or more scans, deduped by URL in
// first-seen order. The zero value is ready to use.
type Set struct {
	refs []journal.Ref
	seen map[string]bool
}

// Add records refs not already in the set, in order.
func (s *Set) Add(refs ...journal.Ref) {
	if s.seen == nil {
		s.seen = make(map[string]bool)
	}
	for _, r := range refs {
		if s.seen[r.URL] {
			continue
		}
		s.seen[r.URL] = true
		s.refs = append(s.refs, r)
	}
}

// Scan streams r and adds every link it holds to the set. On a read
// error the links found before it stay in the set.
func (s *Set) Scan(r io.Reader) error {
	buf := make([]byte, overlap+chunkSize)
	kept := 0
	for {
		n, err := io.ReadFull(r, buf[kept:])
		final := errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
		if err != nil && !final {
			return err
		}
		data := buf[:kept+n]
		s.match(data, final)
		if final {
			return nil
		}
		// A full buffer: carry its tail into the next step.
		kept = copy(buf, data[len(data)-overlap:])
	}
}

// Refs returns the collected refs in first-seen order (nil when none).
func (s *Set) Refs() []journal.Ref {
	return s.refs
}

// Len is the number of refs collected.
func (s *Set) Len() int {
	return len(s.refs)
}

// Scan reads r to its end and returns the forge links in it, deduped by
// canonical URL in first-seen order — nil when there are none.
func Scan(r io.Reader) ([]journal.Ref, error) {
	var s Set
	if err := s.Scan(r); err != nil {
		return nil, err
	}
	return s.Refs(), nil
}

// Merge combines ref lists, deduped by URL in first-seen order across
// all of them.
func Merge(lists ...[]journal.Ref) []journal.Ref {
	var s Set
	for _, l := range lists {
		s.Add(l...)
	}
	return s.Refs()
}

// match adds the links in data. When data is not the end of the input,
// a match that reaches the very end of data is skipped: its number may
// continue in the next read, and the overlap scans it again whole.
func (s *Set) match(data []byte, final bool) {
	if bytes.Contains(data, escapedSlash) {
		data = bytes.ReplaceAll(data, escapedSlash, []byte("/"))
	}
	for _, m := range linkRE.FindAllSubmatchIndex(data, -1) {
		if !final && m[1] == len(data) {
			continue
		}
		if ref, ok := build(data, m); ok {
			s.Add(ref)
		}
	}
}

// build turns one linkRE match into its canonical Ref. ok is false for
// a filtered host.
func build(data []byte, m []int) (journal.Ref, bool) {
	group := func(i int) string {
		if m[2*i] < 0 {
			return ""
		}
		return string(data[m[2*i]:m[2*i+1]])
	}
	if m[2] >= 0 { // GitHub
		owner, repo, kind, num := group(1), group(2), group(3), group(4)
		url := "https://github.com/" + owner + "/" + repo + "/" + kind + "/" + num
		if kind == "pull" {
			return journal.Ref{Ref: "#" + num, Kind: journal.RefPR, URL: url}, true
		}
		return journal.Ref{Ref: "#" + num, Kind: journal.RefIssue, URL: url}, true
	}

	host, port, path, kind, num := strings.ToLower(group(5)), group(6), group(7), group(8), group(9)
	if !allowedHost(host) {
		return journal.Ref{}, false
	}
	url := "https://" + host + port + "/" + path + "/-/" + kind + "/" + num
	switch kind {
	case "merge_requests":
		return journal.Ref{Ref: "!" + num, Kind: journal.RefMR, URL: url}, true
	case "work_items":
		return journal.Ref{Ref: "#" + num, Kind: journal.RefWorkItem, URL: url}, true
	default:
		return journal.Ref{Ref: "#" + num, Kind: journal.RefIssue, URL: url}, true
	}
}

// reservedHosts are the documentation domains (RFC 2606): links to them
// are examples, never real work.
var reservedHosts = []string{"example.com", "example.org", "example.net"}

// allowedHost reports whether a lowercased GitLab host names a real
// forge: it holds a dot, does not start or end with one, and is not a
// reserved example host or one of their subdomains.
func allowedHost(host string) bool {
	if !strings.Contains(host, ".") || strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") {
		return false
	}
	for _, r := range reservedHosts {
		if host == r || strings.HasSuffix(host, "."+r) {
			return false
		}
	}
	return true
}
