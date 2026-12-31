package forge

import (
	"regexp"
	"strings"
)

var (
	// titleIssueRE matches a "#N" that starts a title, after "Draft:" or
	// "WIP:".
	titleIssueRE = regexp.MustCompile(`^\s*(?i:(?:draft|wip):\s*)?(#\d+)\b`)

	// closesRE matches a closing keyword and its first issue: a link, or
	// "#N" with an optional project path before it ("group/project#N").
	closesRE = regexp.MustCompile(
		`(?i)\b(?:clos(?:e[sd]?|ing)|fix(?:e[sd]|ing)?|resolv(?:e[sd]?|ing)|implement(?:s|ed|ing)?):?\s+` +
			`(?:issues?\s+)?(?:(https://\S+?/\d+)\b|((?:[\w.-]+/)+[\w.-]+)?(#\d+)\b)`,
	)

	fencedRE   = regexp.MustCompile("(?ms)^[ \t]*(```|~~~).*?(?:^[ \t]*(?:```|~~~)[ \t]*$|\\z)")
	codeSpanRE = regexp.MustCompile("(?s)``.+?``|`[^`]+`")
	commentRE  = regexp.MustCompile(`(?s)<!--.*?-->`)
)

// relatedIssue returns the issue a merge or pull request works on: the
// "#N" that starts its title, else the first of closing (the forge's own
// closing references, as links), else the first issue a closing keyword
// names in the description. Code and HTML comments in the description do
// not count: a template or a page about closing keywords is no claim.
// The branch name is never used, because it can name another issue.
func relatedIssue(host, path, title string, closing []string, description string) *Key {
	here := func(ref string) *Key { return validIssue(Key{Host: host, Path: path, Ref: ref}) }
	if m := titleIssueRE.FindStringSubmatch(title); m != nil {
		return here(m[1])
	}
	for _, u := range closing {
		if k, ok := ParseURL(u); ok {
			return validIssue(k)
		}
	}
	text := strings.ReplaceAll(description, "\r\n", "\n")
	text = commentRE.ReplaceAllString(text, " ")
	text = fencedRE.ReplaceAllString(text, " ")
	text = codeSpanRE.ReplaceAllString(text, " ` ")
	for _, m := range closesRE.FindAllStringSubmatch(text, -1) {
		if m[1] != "" {
			if k, ok := ParseURL(m[1]); ok {
				if issue := validIssue(k); issue != nil {
					return issue
				}
			}
			continue
		}
		k := Key{Host: host, Path: path, Ref: m[3]}
		if m[2] != "" {
			k.Path = m[2]
		}
		if issue := validIssue(k); issue != nil {
			return issue
		}
	}
	return nil
}

// validIssue returns k when it can name an issue.
func validIssue(k Key) *Key {
	if !k.Valid() || k.Ref[0] != '#' {
		return nil
	}
	return &k
}
