package retro

import (
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/procrastivity/clast/internal/journal"
)

// Forge ref linking: retro's rendered text names MRs, PRs and issues by
// their short refs ("MR !2960", "PR #4", "!2960", "#1570"). A session's
// Refs (journal.Session.Refs) are the forge links its transcript proved.
// The linker turns a short ref into a Markdown reference-style link when
// exactly one of the given refs proves its URL, after the LLM text
// exists: no URL ever enters a prompt, and a ref with no proven URL, or
// with two, stays plain text.

// LinkDef is one Markdown link reference definition: "[Label]: URL".
type LinkDef struct {
	Label string
	URL   string
}

// String renders d as one definition line.
func (d LinkDef) String() string {
	dest := d.URL
	if strings.ContainsAny(dest, " \t<>()") {
		dest = "<" + dest + ">"
	}
	return "[" + d.Label + "]: " + dest
}

// LinkRefs links the short refs in text that refs prove, as a document
// of its own: the linked text and the definitions it needs, in first-use
// order. RefLinker.Link documents the rules.
func LinkRefs(text string, refs []journal.Ref) (string, []LinkDef) {
	l := NewRefLinker()
	out := l.Link(text, refs)
	return out, l.Flush()
}

// RefLinker links short refs across one Markdown document and collects
// the reference definitions the linked text needs. CommonMark
// definitions are document-global and their labels case-insensitive, so
// the linker remembers every label it defined: a label already defined
// with the same URL is reused (defined once per document), and a label
// already defined with a different URL is qualified (see Link).
//
// A nil *RefLinker links nothing: Link returns its text unchanged and
// Block returns "".
type RefLinker struct {
	urls    map[string]string // folded label -> URL defined for it
	pending []LinkDef
}

// NewRefLinker returns an empty linker for one document.
func NewRefLinker() *RefLinker {
	return &RefLinker{urls: map[string]string{}}
}

// Link returns text with each short ref that refs prove made a
// reference-style link, and queues the definitions it needs for the
// next Flush or Block.
//
// Tokens: "MR !N", "PR #N", and a bare "!N" or "#N", also inside bold
// ("**MR !2960:**" becomes "**[MR !2960]:**"). A token must stand alone:
// the character before it is not a letter, digit, "_", "!", "#", "&",
// "/", "\" or "@", and the one after it not a letter, digit or "_" (so
// "abc#12", "#12a" and "&#12;" stay plain). "MR #N" and "PR !N" stay
// plain.
//
// Matching: "!N" and "MR !N" match a ref of Kind mr, "PR #N" one of
// Kind pr, and a bare "#N" one of Kind pr, issue or work_item, with
// Ref equal to the "!N"/"#N" part. The token is linked only when the
// matching refs name exactly one URL; otherwise it stays plain.
//
// Never linked: text in a code span or fenced code block, in an HTML
// comment or tag, in an autolink or bare URL, or inside square brackets
// (an existing link, image or reference — so linking is idempotent).
//
// Output: the link text is the token as written, and so is the label —
// "[MR !2960]", defined as "[MR !2960]: <url>". When the label is
// already defined in this document with another URL, the link takes a
// qualified label: "[#22][clast #22]", where "clast" is the last segment
// of the URL's project path (GitLab's path before "/-/", GitHub's
// owner/repo); if that is taken too, the full project path, then the
// URL itself. A link the next character would misread ("(" or "[" after
// it, or ":" after a link at the start of a line, which would read as a
// definition) takes the collapsed form "[#12][]".
func (l *RefLinker) Link(text string, refs []journal.Ref) string {
	if l == nil || len(refs) == 0 {
		return text
	}
	return eachToken(text, func(t refToken) string { return l.render(text, t, refs) })
}

// LinkAs returns word as a reference-style link to url, for a ref whose
// URL the caller knows, and queues its definition as Link does. word is
// written as is when url is "" (or l is nil).
func (l *RefLinker) LinkAs(word, url string) string {
	if l == nil || url == "" {
		return word
	}
	if label, qualified := l.label(word, url); qualified {
		return "[" + word + "][" + label + "]"
	}
	return "[" + word + "]"
}

// UnprovenRefs returns the short refs ("!N", "#N") that text names and
// no ref in refs proves, each once, in first-use order. It reads the
// tokens Link reads. A ref that refs prove with several URLs is not
// returned: the text is ambiguous then, not unproven.
func UnprovenRefs(text string, refs []journal.Ref) []string {
	var out []string
	seen := map[string]bool{}
	eachToken(text, func(t refToken) string {
		short := text[t.sigil:t.end]
		if t.kinds == nil || seen[short] {
			return text[t.start:t.end]
		}
		seen[short] = true
		for _, r := range refs {
			if r.Ref == short && r.URL != "" && contains(t.kinds, r.Kind) {
				return text[t.start:t.end]
			}
		}
		out = append(out, short)
		return text[t.start:t.end]
	})
	return out
}

// eachToken returns text with each short ref token replaced by what
// render returns for it. Protected text (see Link) is copied unchanged.
func eachToken(text string, render func(refToken) string) string {
	if !strings.ContainsAny(text, "!#") {
		return text
	}
	var b strings.Builder
	b.Grow(len(text) + 16)
	fence := "" // the open fence's marker run; "" outside a fenced block
	i := 0
	for i < len(text) {
		if i == 0 || text[i-1] == '\n' {
			end := strings.IndexByte(text[i:], '\n')
			if end < 0 {
				end = len(text)
			} else {
				end += i + 1
			}
			marker, info := fenceMarker(text[i:end])
			switch {
			case fence != "":
				if marker != "" && marker[0] == fence[0] && len(marker) >= len(fence) && info == "" {
					fence = ""
				}
				b.WriteString(text[i:end])
				i = end
				continue
			case marker != "":
				fence = marker
				b.WriteString(text[i:end])
				i = end
				continue
			}
		}

		if j := protectedEnd(text, i); j > i {
			b.WriteString(text[i:j])
			i = j
			continue
		}
		if t, ok := tokenAt(text, i); ok {
			b.WriteString(render(t))
			i = t.end
			continue
		}
		b.WriteByte(text[i])
		i++
	}
	return b.String()
}

// Flush returns the definitions queued since the last Flush, in
// first-use order, and clears them.
func (l *RefLinker) Flush() []LinkDef {
	if l == nil {
		return nil
	}
	defs := l.pending
	l.pending = nil
	return defs
}

// Block returns Flush's definitions as one Markdown block, a line each,
// or "" when there are none.
func (l *RefLinker) Block() string {
	defs := l.Flush()
	lines := make([]string, len(defs))
	for i, d := range defs {
		lines[i] = d.String()
	}
	return strings.Join(lines, "\n")
}

// fenceMarker returns the backtick or tilde run that opens line as a
// fenced code block's fence (any indent, so a fence nested in a list
// counts), and the info string after it; "" when line is not a fence.
func fenceMarker(line string) (marker, info string) {
	s := strings.TrimLeft(line, " \t")
	if s == "" || (s[0] != '`' && s[0] != '~') {
		return "", ""
	}
	n := 0
	for n < len(s) && s[n] == s[0] {
		n++
	}
	if n < 3 {
		return "", ""
	}
	return s[:n], strings.TrimSpace(s[n:])
}

// protectedEnd returns the end of the span at text[i] that must never be
// linked — a code span, an HTML comment or tag, an autolink, a bare URL,
// a bracketed span with its "(dest)" or "[label]" (an existing link), or
// a backslash escape — or i when no such span starts there.
func protectedEnd(text string, i int) int {
	rest := text[i:]
	switch c := text[i]; {
	case c == '\\':
		return min(i+2, len(text))
	case c == '`':
		n := runLen(text, i, '`')
		if j := closingRun(text, i+n, n); j >= 0 {
			return j + n
		}
		return i + n // an unmatched run is literal backticks
	case strings.HasPrefix(rest, "<!--"):
		if j := strings.Index(rest[4:], "-->"); j >= 0 {
			return i + 4 + j + 3
		}
		return len(text)
	case c == '<':
		if len(rest) > 1 && (isASCIILetter(rest[1]) || rest[1] == '/') {
			if j := strings.IndexAny(rest, ">\n"); j >= 0 && rest[j] == '>' {
				return i + j + 1
			}
		}
	case c == '[':
		return bracketEnd(text, i)
	case c == 'h' || c == 'H':
		lower := strings.ToLower(rest[:min(len(rest), 8)])
		if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
			j := strings.IndexFunc(rest, func(r rune) bool { return unicode.IsSpace(r) || r == '<' })
			if j < 0 {
				return len(text)
			}
			return i + j
		}
	}
	return i
}

// runLen counts the c bytes starting at text[i].
func runLen(text string, i int, c byte) int {
	n := 0
	for i+n < len(text) && text[i+n] == c {
		n++
	}
	return n
}

// closingRun returns the index of the next run of exactly n backticks at
// or after from, or -1.
func closingRun(text string, from, n int) int {
	for i := from; i < len(text); {
		if text[i] != '`' {
			i++
			continue
		}
		m := runLen(text, i, '`')
		if m == n {
			return i
		}
		i += m
	}
	return -1
}

// bracketEnd returns the end of the bracketed span at text[i] ("[" …
// "]", nested brackets and escapes allowed, no blank line inside), with
// a "(…)" or "[…]" right after it; i when the "[" is unmatched.
func bracketEnd(text string, i int) int {
	j := matching(text, i, '[', ']')
	if j < 0 {
		return i
	}
	j++
	if j < len(text) {
		switch text[j] {
		case '(':
			if k := matching(text, j, '(', ')'); k >= 0 {
				return k + 1
			}
		case '[':
			if k := matching(text, j, '[', ']'); k >= 0 {
				return k + 1
			}
		}
	}
	return j
}

// matching returns the index of the closer byte that balances the
// opener byte at text[i], skipping backslash escapes, or -1 when a blank
// line or the end of text comes first.
func matching(text string, i int, opener, closer byte) int {
	depth := 0
	for k := i; k < len(text); k++ {
		switch text[k] {
		case '\\':
			k++
		case opener:
			depth++
		case closer:
			depth--
			if depth == 0 {
				return k
			}
		case '\n':
			if strings.HasPrefix(strings.TrimLeft(text[k+1:], " \t"), "\n") {
				return -1
			}
		}
	}
	return -1
}

func isASCIILetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

// Ref kinds each token form matches.
var (
	mrKinds   = []string{journal.RefMR}
	prKinds   = []string{journal.RefPR}
	hashKinds = []string{journal.RefPR, journal.RefIssue, journal.RefWorkItem}
)

// refToken is one short ref token: text[start:end], with its "!N" or
// "#N" part at sigil. kinds are the ref kinds it can name, nil for a
// kind mismatch ("MR #N", "PR !N").
type refToken struct {
	start, sigil, end int
	kinds             []string
}

// tokenAt reads a short ref token at text[i]; ok is false when no token
// starts there.
func tokenAt(text string, i int) (t refToken, ok bool) {
	start, sigil := i, i
	var kinds []string
	switch {
	case strings.HasPrefix(text[i:], "MR ") || strings.HasPrefix(text[i:], "PR "):
		sigil = i + 3
		if sigil >= len(text) || (text[sigil] != '!' && text[sigil] != '#') {
			return refToken{}, false
		}
		switch {
		case text[i] == 'M' && text[sigil] == '!':
			kinds = mrKinds
		case text[i] == 'P' && text[sigil] == '#':
			kinds = prKinds
		}
	case text[i] == '!':
		kinds = mrKinds
	case text[i] == '#':
		kinds = hashKinds
	default:
		return refToken{}, false
	}
	end := sigil + 1
	for end < len(text) && text[end] >= '0' && text[end] <= '9' {
		end++
	}
	if end == sigil+1 || !standsAlone(text, start, end) {
		return refToken{}, false
	}
	return refToken{start: start, sigil: sigil, end: end, kinds: kinds}, true
}

// render returns t linked, or as written when no single URL proves it.
func (l *RefLinker) render(text string, t refToken, refs []journal.Ref) string {
	word := text[t.start:t.end]
	if t.kinds == nil {
		return word // "MR #N" or "PR !N": a kind mismatch stays plain
	}
	url := provenURL(text[t.sigil:t.end], t.kinds, refs)
	if url == "" {
		return word
	}
	label, qualified := l.label(word, url)
	switch {
	case qualified:
		return "[" + word + "][" + label + "]"
	case misread(text, t.start, t.end):
		return "[" + word + "][]"
	default:
		return "[" + word + "]"
	}
}

// standsAlone reports whether text[start:end] is a whole token: no word
// character, "!", "#", "&", "/", "\" or "@" right before it, and no word
// character right after it.
func standsAlone(text string, start, end int) bool {
	if start > 0 {
		r, _ := utf8.DecodeLastRuneInString(text[:start])
		if isWordRune(r) || strings.ContainsRune(`!#&/\@`, r) {
			return false
		}
	}
	if end < len(text) {
		r, _ := utf8.DecodeRuneInString(text[end:])
		if isWordRune(r) {
			return false
		}
	}
	return true
}

func isWordRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

// provenURL returns the one URL the refs of the given kinds prove for
// short ("!N" or "#N"), or "" when they prove none or several.
func provenURL(short string, kinds []string, refs []journal.Ref) string {
	found := ""
	for _, r := range refs {
		if r.Ref != short || r.URL == "" || !contains(kinds, r.Kind) {
			continue
		}
		if found != "" && found != r.URL {
			return ""
		}
		found = r.URL
	}
	return found
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// lineLead matches what may come before a token at the start of a line:
// indentation, list markers and block-quote markers.
var lineLead = regexp.MustCompile(`^[ \t]*(?:(?:[-*+>]|\d{1,9}[.)])[ \t]+)*$`)

// misread reports whether "[word]" at text[start:end] would not read as
// a shortcut reference link: "(" or "[" right after it would make it an
// inline or full link, and ":" right after it at the start of a line a
// definition.
func misread(text string, start, end int) bool {
	if end >= len(text) {
		return false
	}
	switch text[end] {
	case '(', '[':
		return true
	case ':':
		lead := text[strings.LastIndexByte(text[:start], '\n')+1 : start]
		return lineLead.MatchString(lead)
	}
	return false
}

// label returns the reference label for word linked to url, defining it
// (queued for Flush) when the document has not defined it yet.
// qualified is true when word itself was taken by another URL.
func (l *RefLinker) label(word, url string) (label string, qualified bool) {
	if l.claim(word, url) {
		return word, false
	}
	path := projectPath(url)
	var candidates []string
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		candidates = append(candidates, path[i+1:]+" "+word)
	}
	if path != "" {
		candidates = append(candidates, path+" "+word)
	}
	for _, c := range candidates {
		if l.claim(c, url) {
			return c, true
		}
	}
	l.claim(url, url) // a URL label is never taken by another URL
	return url, true
}

// claim reports whether label can name url in this document: it is
// already defined for url, or free (then it is defined now).
func (l *RefLinker) claim(label, url string) bool {
	key := strings.ToLower(strings.Join(strings.Fields(label), " "))
	if have, ok := l.urls[key]; ok {
		return have == url
	}
	l.urls[key] = url
	l.pending = append(l.pending, LinkDef{Label: label, URL: url})
	return true
}

// projectPath returns the project path a forge URL names: the path
// before GitLab's "/-/" ("group/sub/project"), or else the path without
// its last two segments (GitHub's "owner/repo" from
// "/owner/repo/pull/22"); "" when there is none.
func projectPath(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	p := u.Path
	if i := strings.Index(p, "/-/"); i >= 0 {
		return strings.Trim(p[:i], "/")
	}
	segs := strings.Split(strings.Trim(p, "/"), "/")
	if len(segs) <= 2 {
		return ""
	}
	return strings.Join(segs[:len(segs)-2], "/")
}
