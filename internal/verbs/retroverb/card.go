package retroverb

import (
	"regexp"
	"slices"
	"strings"
)

// Driver values: who drove the session's work.
const (
	DriverHuman = "human"
	DriverAgent = "agent"
	DriverMixed = "mixed"
)

// Kind values: what sort of session it was.
const (
	KindWork     = "work"
	KindReview   = "review"
	KindResearch = "research"
	KindNoise    = "noise"
)

// State values: the verdict a review session posted.
const (
	StateNone     = "none"
	StateComment  = "comment"
	StateChanges  = "changes"
	StateApproved = "approved"
)

var (
	drivers = []string{DriverHuman, DriverAgent, DriverMixed}
	kinds   = []string{KindWork, KindReview, KindResearch, KindNoise}
	states  = []string{StateNone, StateComment, StateChanges, StateApproved}
)

// Card is one summary parsed into the retro-summary prompt's card
// contract:
//
//	Driver: human|agent|mixed
//	Kind: work|review|research|noise
//	State: none|comment|changes|approved   (a review only)
//	Topic: <2 to 6 words>
//	Ref: <id> | <note>     (one line per issue, MR or PR worked on)
//	Note: <the whole session>
//	Open: <item>           (0–2 lines, omitted when none)
//
// Driver and Kind are always one of their enum values (DriverHuman /
// KindWork when missing or unknown). Open keeps every Open line found;
// the renderer decides how many to show. Structured is true for a card
// whose header held a Driver or Kind line, and false for an old-format
// summary, whose whole text is the Headline.
//
// ByRef is true for a card in the contract above. A Structured card
// without ByRef is the format before it, or a user's own prompt: its
// free text is the Headline, and State, Topic, Refs and Note are empty.
type Card struct {
	Driver     string
	Kind       string
	State      string // "" when missing, unknown, or not a review
	Topic      string
	Refs       []CardRef
	Note       string
	Headline   string
	Open       []string
	Structured bool
	ByRef      bool
}

// CardRef is one Ref line: an id as the card writes it, without "MR " or
// "PR " ("!12", "#12", "widget!12"), and what the session did to it ("" when
// the line has none).
type CardRef struct {
	ID   string
	Note string
}

// ParseCard parses a summary into a Card, tolerantly:
//
//   - Line endings are normalized (CRLF and lone CR become LF) and the
//     text is trimmed.
//   - Header: the leading lines, before the first line that is neither
//     blank nor a "Driver:"/"Kind:" line, are scanned for those two
//     labels, in either order. Labels match case-insensitively, with
//     surrounding whitespace, an optional "- "/"* " bullet and optional
//     bold markers ("**Kind:**", "**Kind**:"). Values are lower-cased
//     and checked against the enums; a missing or unknown value falls
//     back to DriverHuman / KindWork. A repeated label: the last wins.
//   - New vs. old format: a summary is a new-format card only when its
//     header holds at least one Driver or Kind line. A summary with
//     neither (an old cached bullet list such as "- **Shipped:** …\n-
//     **Open:** …") is returned whole, trimmed, as the Headline with the
//     defaults and no Open items — its "**Open:**" bullets are part of
//     the old text and are deliberately not pulled out. Structured
//     reports which of the two formats the summary was.
//   - Body (new format only): every later line labelled "Open:" (same
//     tolerance as the header labels) becomes an Open item, the text
//     after the label, trimmed (an empty one is dropped).
//   - The card is ByRef when the body has a "Topic:" line, or both a
//     "Ref:" and a "Note:" line (parseByRef). Otherwise every other
//     non-blank line, trimmed, is a headline line, in order; the lines
//     are joined with a single newline.
func ParseCard(text string) Card {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = strings.TrimSpace(text)

	card := Card{Driver: DriverHuman, Kind: KindWork}
	lines := strings.Split(text, "\n")

	var driver, kind string
	var sawHeader bool
	i := 0
	for ; i < len(lines); i++ {
		line := lines[i]
		if strings.TrimSpace(line) == "" {
			continue
		}
		if v, ok := labelValue(line, "driver"); ok {
			driver, sawHeader = v, true
			continue
		}
		if v, ok := labelValue(line, "kind"); ok {
			kind, sawHeader = v, true
			continue
		}
		break
	}

	if !sawHeader {
		card.Headline = text
		return card
	}

	card.Structured = true
	if driver = normalizeEnum(driver); slices.Contains(drivers, driver) {
		card.Driver = driver
	}
	if kind = normalizeEnum(kind); slices.Contains(kinds, kind) {
		card.Kind = kind
	}

	if parseByRef(&card, lines[i:]) {
		return card
	}

	var headline []string
	for _, line := range lines[i:] {
		if v, ok := labelValue(line, "open"); ok {
			if v != "" {
				card.Open = append(card.Open, v)
			}
			continue
		}
		if s := strings.TrimSpace(line); s != "" {
			headline = append(headline, s)
		}
	}
	card.Headline = strings.Join(headline, "\n")
	return card
}

// parseByRef reads body, the lines after the header, into card's State,
// Topic, Refs, Note and Open, and reports whether they are in that
// format. When they are not, card is unchanged. A line with no label
// continues the Note.
func parseByRef(card *Card, body []string) bool {
	c := *card
	var state string
	var note []string
	var sawTopic, sawRef, sawNote bool
	for _, line := range body {
		if v, ok := labelValue(line, "state"); ok {
			state = v
		} else if v, ok := labelValue(line, "topic"); ok {
			c.Topic = strings.TrimSuffix(strings.Trim(v, "*` "), ".")
			sawTopic = sawTopic || c.Topic != ""
		} else if v, ok := labelValue(line, "ref"); ok {
			refs := parseRefLine(v)
			c.Refs = append(c.Refs, refs...)
			sawRef = sawRef || len(refs) > 0
		} else if v, ok := labelValue(line, "note"); ok {
			note = append(note, v)
			sawNote = true
		} else if v, ok := labelValue(line, "open"); ok {
			if v != "" {
				c.Open = append(c.Open, v)
			}
		} else {
			note = append(note, line)
		}
	}
	if !sawTopic && (!sawRef || !sawNote) {
		return false
	}
	c.ByRef = true
	c.Note = oneLine(strings.Join(note, " "))
	if state = normalizeEnum(state); c.Kind == KindReview && slices.Contains(states, state) {
		c.State = state
	}
	*card = c
	return true
}

// refID matches one id at the start of a Ref line's value.
var refID = regexp.MustCompile(`^(?:(?i:MR|PR|issue)\s+)?((?:[\w.-]+(?:/[\w.-]+)*)?[!#]\d{1,9})\b`)

// parseRefLine reads "<id> | <note>". The bar may be missing or another
// separator, and one line may hold several ids: the note then goes to
// none of them, since it cannot say which one it is about.
func parseRefLine(v string) []CardRef {
	var refs []CardRef
	rest := strings.TrimSpace(v)
	for {
		s := strings.TrimLeft(rest, "*`[ \t")
		m := refID.FindStringSubmatch(s)
		if m == nil {
			break
		}
		refs = append(refs, CardRef{ID: m[1]})
		rest = strings.TrimLeft(s[len(m[0]):], "*`] \t")
		next := strings.TrimSpace(strings.TrimPrefix(strings.TrimLeft(rest, ",; \t"), "and "))
		if !refID.MatchString(strings.TrimLeft(next, "*`[ \t")) {
			break
		}
		rest = next
	}
	if len(refs) == 1 {
		refs[0].Note = oneLine(strings.TrimLeft(rest, "|:,;-–— \t"))
	}
	return refs
}

// labelValue reports whether line is a "<label>: value" line (label
// matched case-insensitively; whitespace, a leading "- "/"* " bullet
// and bold markers around the label tolerated) and returns the value,
// trimmed but otherwise as written.
func labelValue(line, label string) (string, bool) {
	s := strings.TrimSpace(line)
	if strings.HasPrefix(s, "- ") || strings.HasPrefix(s, "* ") {
		s = strings.TrimSpace(s[2:])
	}
	s = strings.TrimPrefix(s, "**")
	if len(s) < len(label) || !strings.EqualFold(s[:len(label)], label) {
		return "", false
	}
	s = s[len(label):]
	s = strings.TrimPrefix(s, "**") // "**Open**:"
	s = strings.TrimLeft(s, " \t")  // "Open :"
	if !strings.HasPrefix(s, ":") {
		return "", false
	}
	s = strings.TrimPrefix(s[1:], "**") // "**Open:**"
	return strings.TrimSpace(s), true
}

// normalizeEnum lower-cases an enum value, trimmed of whitespace,
// bold/code markers and a trailing period ("**Agent**." reads "agent").
func normalizeEnum(v string) string {
	return strings.ToLower(strings.Trim(strings.TrimSpace(v), "*`. "))
}
