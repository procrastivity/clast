package claude

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"
)

// maxLineSize bounds the JSONL scanner's line buffer, ported from duo's
// claude runtime: Claude Code writes large single-line entries
// (skill_listing and similar attachments run past bufio.Scanner's 64KB
// default), and 16MiB covers the largest entries the prior art's notes
// describe.
const maxLineSize = 16 << 20

// entry covers the envelope fields fact extraction needs from any JSONL
// line — the claudeEntry shape ported from duo's claude runtime, minus
// the message-content fields (facts never materialize text, M10) and
// plus the capture facts that adapter didn't need: cwd (correlation
// evidence, M12) and gitBranch.
type entry struct {
	UUID        string `json:"uuid"`
	Type        string `json:"type"`
	Timestamp   string `json:"timestamp"`
	IsMeta      bool   `json:"isMeta"`
	IsSidechain bool   `json:"isSidechain"`
	CWD         string `json:"cwd"`
	GitBranch   string `json:"gitBranch"`
	Origin      *struct {
		Kind string `json:"kind"`
	} `json:"origin"`
	Message json.RawMessage `json:"message"`
}

// message is the half of an entry's message field counting needs: the
// content's JSON shape (string = human prompt; array = blocks) is the
// discriminator, exactly as in the ported adapter.
type message struct {
	Content json.RawMessage `json:"content"`
}

// facts is one transcript's scan result: every M10 fact this source can
// extract, plus the count of lines that would not parse (tolerant
// posture — counted, skipped, never fatal).
type facts struct {
	CWD              string
	Branch           string
	StartedAt        time.Time
	LastActiveAt     time.Time
	UserCount        int
	AssistantCount   int
	EndedInterrupted bool
	BadLines         int
}

// scanTranscript extracts facts from one session transcript in a single
// tolerant pass — captureScan over the file, without a copy destination.
// Kept as the direct seam for fact-rule tests; Capture runs the same
// scan inline with the copy.
func scanTranscript(path string) (facts, error) {
	f, err := os.Open(path)
	if err != nil {
		return facts{}, fmt.Errorf("claude: opening %s: %w", path, err)
	}
	// Deliberate discard: read-only file.
	defer func() { _ = f.Close() }()

	cs := newCaptureScan()
	if _, err := io.Copy(cs, f); err != nil {
		return facts{}, fmt.Errorf("claude: reading %s: %w", path, err)
	}
	cs.finish()
	return cs.facts, nil
}

// scanLine folds one complete JSONL line into out. Rules,
// ported-and-diverged from duo's parseLine:
//
//   - Sidechain entries never occur in a main transcript (subagents are
//     separate files), but are dropped if met — defense in depth.
//   - CWD is the first one seen (the directory the session started in);
//     Branch is the last one seen (the snapshot at capture, M10).
//   - StartedAt is the first parseable timestamp, LastActiveAt the
//     latest — bookkeeping entries (queue-operation and friends)
//     count for liveness even though they are not conversation.
//   - EndedInterrupted is true when the main transcript ends at the
//     harness's interrupt record — no assistant reply after the last
//     one. The record is a type "user" entry whose content is exactly
//     "[Request interrupted by user]" or "[Request interrupted by user
//     for tool use]", written as one text block in an array, or
//     (defensively) as a plain string. An interrupt the session went on
//     past (a rejected tool call mid-session) does not count: on real
//     data that shape carried a full session of work. The record is
//     harness-written, not the user speaking, so it never counts in
//     UserCount in either shape.
//   - UserCount counts human prompts only: type "user", content a plain
//     string, not isMeta, origin absent or kind "human". Peer-injected
//     turns, task notifications, and tool_result carriers (content an
//     array) are not the user speaking.
//   - AssistantCount counts type "assistant" entries, deduped by uuid
//     (M14: identity is the entry id — a fork's copied history keeps
//     its parent's uuids, and counting keys on them, never on lines).
//     User entries dedupe the same way.
//   - Any other type contributes nothing; an unknown entry type is safe
//     by construction, not by allowlist.
//
// A line that is not JSON at all increments BadLines and nothing else —
// a live transcript can have a half-written trailing line.
func scanLine(raw []byte, out *facts, seen map[string]struct{}) {
	var e entry
	if json.Unmarshal(raw, &e) != nil {
		out.BadLines++
		return
	}
	if e.IsSidechain {
		return
	}

	if at, err := time.Parse(time.RFC3339Nano, e.Timestamp); err == nil {
		if out.StartedAt.IsZero() {
			out.StartedAt = at
		}
		if at.After(out.LastActiveAt) {
			out.LastActiveAt = at
		}
	}
	if out.CWD == "" {
		out.CWD = e.CWD
	}
	if e.GitBranch != "" {
		out.Branch = e.GitBranch
	}

	switch e.Type {
	case "user":
		if isInterruptMarker(e) {
			out.EndedInterrupted = true
			return
		}
		if !isHumanPrompt(e) {
			return
		}
	case "assistant":
	default:
		return
	}
	if e.UUID != "" {
		if _, dup := seen[e.UUID]; dup {
			return
		}
		seen[e.UUID] = struct{}{}
	}
	if e.Type == "user" {
		out.UserCount++
	} else {
		out.AssistantCount++
		// A reply after an interrupt means the session went on: only a
		// transcript that ends at the interrupt was abandoned there.
		out.EndedInterrupted = false
	}
}

// isHumanPrompt reports whether a type-"user" entry is the user actually
// speaking — see scanTranscript's counting rule.
func isHumanPrompt(e entry) bool {
	if e.IsMeta {
		return false
	}
	var m message
	if json.Unmarshal(e.Message, &m) != nil {
		return false
	}
	var text string
	if json.Unmarshal(m.Content, &text) != nil {
		return false // block-array content: a tool_result carrier, not a prompt.
	}
	return e.Origin == nil || e.Origin.Kind == "human"
}

// interruptMarkers are the texts Claude Code writes as a type-"user"
// record when the user interrupts a reply or a tool call.
var interruptMarkers = map[string]bool{
	"[Request interrupted by user]":              true,
	"[Request interrupted by user for tool use]": true,
}

// isInterruptMarker reports whether a type-"user" entry is the harness's
// interrupt record. Real transcripts carry it as an array holding one
// text block; a plain-string content is accepted too. Only an exact
// match counts: a prompt or tool result that quotes the marker inside
// longer text is not an interrupt.
func isInterruptMarker(e entry) bool {
	var m message
	if json.Unmarshal(e.Message, &m) != nil {
		return false
	}
	var text string
	if json.Unmarshal(m.Content, &text) == nil {
		return interruptMarkers[text]
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(m.Content, &blocks) != nil {
		return false
	}
	for _, b := range blocks {
		if b.Type == "text" && interruptMarkers[b.Text] {
			return true
		}
	}
	return false
}
