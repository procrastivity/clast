package retroverb_test

import (
	"reflect"
	"testing"

	"github.com/procrastivity/clast/internal/journal"
	"github.com/procrastivity/clast/internal/verbs/retroverb"
)

func TestParseCard(t *testing.T) {
	oldFormat := "- **Shipped:** the retro cache (#42)\n- **Result:** tests green\n- **Open:** docs for the cache dir"

	tests := []struct {
		name string
		text string
		want retroverb.Card
	}{
		{
			name: "new format, full",
			text: "Driver: agent\nKind: review\n**!61:** reviewed the retro skeleton, then approved it.\nOpen: docs pass\nOpen: second reviewer",
			want: retroverb.Card{
				Structured: true,
				Driver:     "agent", Kind: "review",
				Headline: "**!61:** reviewed the retro skeleton, then approved it.",
				Open:     []string{"docs pass", "second reviewer"},
			},
		},
		{
			name: "no Open lines",
			text: "Driver: mixed\nKind: work\n**#12:** fixed the cutoff bug; tests green.",
			want: retroverb.Card{Structured: true, Driver: "mixed", Kind: "work", Headline: "**#12:** fixed the cutoff bug; tests green."},
		},
		{
			name: "one Open line",
			text: "Driver: human\nKind: research\n**#7:** compared cache layouts, then picked XDG.\nOpen: benchmark it",
			want: retroverb.Card{Structured: true, Driver: "human", Kind: "research", Headline: "**#7:** compared cache layouts, then picked XDG.", Open: []string{"benchmark it"}},
		},
		{
			name: "Kind before Driver",
			text: "Kind: research\nDriver: agent\nheadline",
			want: retroverb.Card{Structured: true, Driver: "agent", Kind: "research", Headline: "headline"},
		},
		{
			name: "case and whitespace variants",
			text: "\n\n  DRIVER :x\n  driver:   Agent  \n\n kInD:REVIEW \n\n  the headline  \n  open:  first  \n",
			want: retroverb.Card{Structured: true, Driver: "agent", Kind: "review", Headline: "the headline", Open: []string{"first"}},
		},
		{
			name: "bold and bullet labels",
			text: "**Driver:** **mixed**\n- **Kind**: work.\n**#3:** did it\n- **Open:** follow up\n* Open: another",
			want: retroverb.Card{Structured: true, Driver: "mixed", Kind: "work", Headline: "**#3:** did it", Open: []string{"follow up", "another"}},
		},
		{
			name: "unknown enum values fall back",
			text: "Driver: robot\nKind: chores\nheadline",
			want: retroverb.Card{Structured: true, Driver: "human", Kind: "work", Headline: "headline"},
		},
		{
			name: "Kind only, Driver missing",
			text: "Kind: noise\nwarm-up only",
			want: retroverb.Card{Structured: true, Driver: "human", Kind: "noise", Headline: "warm-up only"},
		},
		{
			name: "Driver only, Kind missing",
			text: "Driver: agent\nheadline",
			want: retroverb.Card{Structured: true, Driver: "agent", Kind: "work", Headline: "headline"},
		},
		{
			name: "old format stays whole with defaults, not Structured",
			text: "\n" + oldFormat + "\n\n",
			want: retroverb.Card{Driver: "human", Kind: "work", Headline: oldFormat},
		},
		{
			name: "empty text",
			text: "  \n\t",
			want: retroverb.Card{Driver: "human", Kind: "work"},
		},
		{
			name: "CRLF line endings",
			text: "Driver: agent\r\nKind: work\r\n**#9:** fixed it\r\nOpen: ship\r\n",
			want: retroverb.Card{Structured: true, Driver: "agent", Kind: "work", Headline: "**#9:** fixed it", Open: []string{"ship"}},
		},
		{
			name: "headline spanning two lines",
			text: "Driver: human\nKind: work\n**#5:** reworked the fold,\n\nthen the renderer followed.\nOpen: perf check",
			want: retroverb.Card{Structured: true, Driver: "human", Kind: "work", Headline: "**#5:** reworked the fold,\nthen the renderer followed.", Open: []string{"perf check"}},
		},
		{
			name: "Driver line after the headline is headline text",
			text: "Kind: work\nheadline\nDriver: agent",
			want: retroverb.Card{Structured: true, Driver: "human", Kind: "work", Headline: "headline\nDriver: agent"},
		},
		{
			name: "label-like prefix is not a label",
			text: "Kind: work\nOpenings: none\nDrivers: none",
			want: retroverb.Card{Structured: true, Driver: "human", Kind: "work", Headline: "Openings: none\nDrivers: none"},
		},
		{
			name: "empty Open dropped",
			text: "Driver: agent\nheadline\nOpen:",
			want: retroverb.Card{Structured: true, Driver: "agent", Kind: "work", Headline: "headline"},
		},
		{
			name: "by ref, full",
			text: "Driver: human\nKind: review\nState: Approved.\nTopic: wake ordering.\nRef: !12 | Reviewed it, approved\nRef: widget#7 | Closed\nNote: Read the fix,\nthen approved it.\nOpen: !12: merge it",
			want: retroverb.Card{
				Structured: true, ByRef: true, Driver: "human", Kind: "review", State: "approved", Topic: "wake ordering",
				Refs: []retroverb.CardRef{{ID: "!12", Note: "Reviewed it, approved"}, {ID: "widget#7", Note: "Closed"}},
				Note: "Read the fix, then approved it.", Open: []string{"!12: merge it"},
			},
		},
		{
			name: "by ref, loose Ref lines",
			text: "Kind: work\nState: approved\nTopic: **release**\nRef: `!1`, !2 and #3\nRef: MR !4 - Merged it\nRef: none\nNote: Did it.",
			want: retroverb.Card{
				Structured: true, ByRef: true, Driver: "human", Kind: "work", Topic: "release",
				Refs: []retroverb.CardRef{{ID: "!1"}, {ID: "!2"}, {ID: "#3"}, {ID: "!4", Note: "Merged it"}},
				Note: "Did it.",
			},
		},
		{
			name: "by ref, no Topic",
			text: "Kind: work\nRef: !1\nNote: Did it.",
			want: retroverb.Card{Structured: true, ByRef: true, Driver: "human", Kind: "work", Refs: []retroverb.CardRef{{ID: "!1"}}, Note: "Did it."},
		},
		{
			name: "a Note line alone is headline text",
			text: "Kind: work\n**#3:** did it\nNote: slow",
			want: retroverb.Card{Structured: true, Driver: "human", Kind: "work", Headline: "**#3:** did it\nNote: slow"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := retroverb.ParseCard(tt.text)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ParseCard(%q) =\n%#v\nwant\n%#v", tt.text, got, tt.want)
			}
		})
	}
}

// TestFold_ParsesCard confirms Fold parses each summary into its Card
// once, and leaves the zero Card on an entry with no summary.
func TestFold_ParsesCard(t *testing.T) {
	day := journal.Day("2026-09-11")
	result := oneEntryResult(day, "body")
	summary := "Driver: agent\nKind: work\n**#61:** rendered project pages.\nOpen: docs"

	doc := retroverb.Fold(result, map[string]string{"claude-sess-01": summary})
	e := doc.Groups[0].Entries[0]
	if e.Summary != summary {
		t.Errorf("Summary = %q, want the raw summary %q", e.Summary, summary)
	}
	want := retroverb.Card{Driver: "agent", Kind: "work", Headline: "**#61:** rendered project pages.", Open: []string{"docs"}, Structured: true}
	if !reflect.DeepEqual(e.Card, want) {
		t.Errorf("Card = %#v, want %#v", e.Card, want)
	}

	empty := retroverb.Fold(result, nil)
	if c := empty.Groups[0].Entries[0].Card; !reflect.DeepEqual(c, retroverb.Card{}) {
		t.Errorf("Card with no summary = %#v, want the zero Card", c)
	}
}
