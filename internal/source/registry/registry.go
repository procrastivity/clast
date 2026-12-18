// Package registry holds the one table of implemented sources that
// capture and the query verbs all read (M12; C4.2's one-list-many-readers
// shape) — --harness validation, long-help source lists, and the capture
// walk itself all dispatch through it, so no two verbs can disagree about
// what a source is. A source is in the table or it does not exist: no
// disabled rows, no feature flags; planned sources are prose in long help
// (V30). It is a leaf for the same cycle reason as
// internal/harness/registry: internal/source cannot hold a table whose
// rows it would have to import.
package registry

import (
	"fmt"

	"github.com/procrastivity/clast/internal/clasterr"
	"github.com/procrastivity/clast/internal/source"
	"github.com/procrastivity/clast/internal/source/amp"
	"github.com/procrastivity/clast/internal/source/claude"
	"github.com/procrastivity/clast/internal/source/devin"
	"github.com/procrastivity/clast/internal/source/pi"
)

// All lists every implemented source, in the order help text and the
// capture walk use. claude lands first (engineering/architecture/sources.md); amp joins it as the
// network-model row (source.Network — the declaration alone keeps it
// out of bare sweeps until capture.amp.auto opts in); devin joins as
// the sqlite-export row (M13) — a local model, so bare sweeps include
// it unless capture.exclude says otherwise, and it needs no auto key;
// pi joins as the local file-tail row (engineering/product/scope.md) on the same terms as
// devin — default-included, excludable, overridable by --harness, no
// auto key — and, like claude, answers from retained files with no pi
// executable involved.
var All = []source.Source{
	claude.New(),
	amp.New(),
	devin.New(),
	pi.New(),
}

// Names lists every source name in All's order — validation errors and
// long help read this rather than walking All themselves.
var Names = namesOf(All)

// namesOf panics on a duplicate Name, the same static-construction guard
// as internal/harness/registry: a row in All is program construction,
// not user input, and the panic surfaces at startup instead of letting
// two rows collapse into one name.
func namesOf(all []source.Source) []string {
	names := make([]string, len(all))
	seen := make(map[string]struct{}, len(all))
	for i, s := range all {
		if _, dup := seen[s.Name()]; dup {
			panic(fmt.Sprintf("registry: duplicate source name %q in All", s.Name()))
		}
		seen[s.Name()] = struct{}{}
		names[i] = s.Name()
	}
	return names
}

// Lookup finds the source registered under name. It reports false for an
// unknown name — the validation.unknown-harness case the verbs turn that
// into (V30).
func Lookup(name string) (source.Source, bool) {
	for _, s := range All {
		if s.Name() == name {
			return s, true
		}
	}
	return nil, false
}

// LookupTranscriptRenderer finds the renderer among All whose
// TranscriptFormats (source.TranscriptRenderer, an OPTIONAL interface —
// not every registered source implements it) declares format —
// session.json's own transcript.format (M10). It reports false when no
// registered source covers format, never when a source merely lacks a
// renderer at all.
func LookupTranscriptRenderer(format string) (source.TranscriptRenderer, bool) {
	for _, s := range All {
		r, ok := s.(source.TranscriptRenderer)
		if !ok {
			continue
		}
		for _, f := range r.TranscriptFormats() {
			if f == format {
				return r, true
			}
		}
	}
	return nil, false
}

// ValidateTranscriptFormat resolves format through
// LookupTranscriptRenderer, or returns validation.unknown-transcript-format
// (V18/V34) when no registered source renders it — the one place that
// error is raised, so `show --transcript` (and any later consumer) never
// has to re-derive its message.
func ValidateTranscriptFormat(format string) (source.TranscriptRenderer, error) {
	r, ok := LookupTranscriptRenderer(format)
	if !ok {
		return nil, clasterr.New("validation.unknown-transcript-format",
			fmt.Sprintf("no renderer for transcript format %q on this build", format))
	}
	return r, nil
}

// LookupTranscriptReader finds the structured reader among All whose
// TranscriptFormats (source.TranscriptReader, an OPTIONAL interface)
// declares format — the same rule as LookupTranscriptRenderer. It reports
// false when no registered source covers format.
func LookupTranscriptReader(format string) (source.TranscriptReader, bool) {
	for _, s := range All {
		r, ok := s.(source.TranscriptReader)
		if !ok {
			continue
		}
		for _, f := range r.TranscriptFormats() {
			if f == format {
				return r, true
			}
		}
	}
	return nil, false
}
