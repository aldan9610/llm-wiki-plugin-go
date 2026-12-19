package wiki

import "strings"

// ExtractWikilinks returns the raw targets of every [[wikilink]] in body,
// whitespace-trimmed like wiki_search.py's extract_wikilinks.
func ExtractWikilinks(body string) []string {
	out := []string{}
	for _, m := range WikilinkRe.FindAllStringSubmatch(body, -1) {
		out = append(out, strings.TrimSpace(m[1]))
	}
	return out
}

// CleanLinkTarget strips a wikilink down to its path, dropping any display
// alias, heading anchor, and .md suffix (wiki_lint.py's clean_link_target).
func CleanLinkTarget(link string) string {
	target := strings.SplitN(link, "|", 2)[0]  // drop a display alias, if any
	target = strings.SplitN(target, "#", 2)[0] // drop a heading anchor
	target = strings.ReplaceAll(target, `\`, "/")
	target = strings.TrimSpace(target)
	target = strings.Trim(target, "/")
	if strings.HasSuffix(strings.ToLower(target), ".md") {
		target = target[:len(target)-3]
	}
	return strings.TrimSpace(target)
}

// LinkStem reduces a wikilink to the page stem it names, for popularity
// counting in wiki_stats.py. Unlike CleanLinkTarget it also drops any
// directory prefix; it does not verify that the target resolves.
func LinkStem(link string) string {
	target := strings.SplitN(link, "|", 2)[0]
	target = strings.SplitN(target, "#", 2)[0]
	target = strings.ReplaceAll(target, `\`, "/")
	target = strings.TrimSpace(target)
	target = strings.Trim(target, "/")
	target = lastSegment(target)
	if strings.HasSuffix(strings.ToLower(target), ".md") {
		target = target[:len(target)-3]
	}
	return strings.TrimSpace(target)
}

func lastSegment(path string) string {
	if i := strings.LastIndex(path, "/"); i >= 0 {
		return path[i+1:]
	}
	return path
}

// ResolveLink resolves a wikilink to the page slug it names, or reports
// false when the link is broken (wiki_lint.py's resolve_link).
//
// Wikilinks appear both bare ([[kalman-filter]]) and path-qualified
// ([[entities/kalman-filter]]). A page's identity is its filename stem, so
// comparing raw link text misses every path-qualified form. A directory
// prefix is treated as a CONSTRAINT, not decoration: a qualified link
// resolves only if that exact path exists, so [[raw/foo]] cannot
// masquerade as sources/foo. Matching is case-sensitive in both forms.
func ResolveLink(link string, byPath map[string]string, bySlug map[string]bool) (string, bool) {
	target := CleanLinkTarget(link)
	if target == "" {
		return "", false
	}
	if strings.Contains(target, "/") {
		slug, ok := byPath[target]
		return slug, ok
	}
	if bySlug[target] {
		return target, true
	}
	return "", false
}

// LinkKey returns the canonical key for a link, preserving unresolved
// targets (wiki_search.py's link_key).
func LinkKey(link string, byPath map[string]string, bySlug map[string]bool) string {
	if slug, ok := ResolveLink(link, byPath, bySlug); ok {
		return slug
	}
	return CleanLinkTarget(link)
}
