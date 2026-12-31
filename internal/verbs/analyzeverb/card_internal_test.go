package analyzeverb

import "testing"

// TestSummaryHTML_CardLinesStayApart: each line of a retro card is an
// item of its own; any other summary renders as its own Markdown.
func TestSummaryHTML_CardLinesStayApart(t *testing.T) {
	for in, want := range map[string]string{
		"Driver: human\nKind: work\nTopic: cap\nRef: !1 | Raised it\nNote: Done.": "<ul><li><strong>Driver:</strong> human</li><li><strong>Kind:</strong> work</li>" +
			"<li><strong>Topic:</strong> cap</li><li><strong>Ref:</strong> !1 | Raised it</li><li><strong>Note:</strong> Done.</li></ul>",
		"Shipped it.\nNote: slow": "<p>Shipped it. Note: slow</p>",
	} {
		if got := string(Session{Summary: in}.SummaryHTML()); got != want {
			t.Errorf("SummaryHTML(%q) =\n%s\nwant\n%s", in, got, want)
		}
	}
}
