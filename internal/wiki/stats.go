package wiki

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var fmTypeRe = regexp.MustCompile(`^type:\s*(.*)$`)

// parseType extracts the frontmatter type with wiki_stats.py's parser
// (plain "type:" line, quote-stripped).
func parseType(text string) string {
	loc := FrontmatterRe.FindStringSubmatchIndex(text)
	if loc == nil {
		return ""
	}
	fm := text[loc[2]:loc[3]]
	for _, line := range strings.Split(fm, "\n") {
		if m := fmTypeRe.FindStringSubmatch(line); m != nil {
			return trimQuotes(strings.TrimSpace(m[1]))
		}
	}
	return ""
}

// statsLargest is one (lines, path) pair of the largest-pages list.
type statsLargest struct {
	lines int
	path  string
}

// StatsCommand prints a summary of wiki size, shape, and link density
// (wiki_stats.py), useful for deciding when to shard the index.
func StatsCommand(wikiRoot string, out io.Writer) error {
	totalPages := 0
	totalLines := 0
	totalWords := 0
	totalLinks := 0
	pagesByType := NewCounter()
	pagesByDir := NewCounter()
	var largest []statsLargest
	mostLinkedIn := NewCounter()
	indexLines := 0

	rels, err := WalkMarkdown(wikiRoot)
	if err != nil {
		return err
	}
	for _, rel := range rels {
		if top := topComponent(rel); top == "index.md" && !strings.Contains(rel, "/") {
			text, rerr := os.ReadFile(filepath.Join(wikiRoot, filepath.FromSlash(rel)))
			if rerr != nil {
				continue
			}
			indexLines = strings.Count(string(text), "\n") + 1
			continue
		}
		if statsSkipFiles[topComponent(rel)] || structuralSkipDirs[topComponent(rel)] {
			continue
		}
		if strings.HasPrefix(lastSegment(rel), ".") {
			continue
		}
		text, rerr := os.ReadFile(filepath.Join(wikiRoot, filepath.FromSlash(rel)))
		if rerr != nil {
			continue
		}
		s := string(text)
		totalPages++
		lineCount := strings.Count(s, "\n") + 1
		wordCount := len(strings.Fields(s))
		totalLines += lineCount
		totalWords += wordCount
		// Strip frontmatter before counting wikilinks; frontmatter uses
		// bare slugs.
		body := s
		if strings.HasPrefix(s, "---") {
			body = FrontmatterRe.ReplaceAllString(s, "")
		}
		links := ExtractWikilinks(body)
		totalLinks += len(links)
		for _, link := range links {
			mostLinkedIn.Add(LinkStem(link))
		}
		pageType := parseType(s)
		if pageType == "" {
			pageType = "(none)"
		}
		pagesByType.Add(pageType)
		if dir := topComponent(rel); strings.Contains(rel, "/") {
			pagesByDir.Add(dir)
		} else {
			pagesByDir.Add("(root)")
		}
		largest = append(largest, statsLargest{lineCount, rel})
	}

	// Python's largest.sort(reverse=True) orders by lines desc, then path
	// desc for ties.
	sort.SliceStable(largest, func(i, j int) bool {
		if largest[i].lines != largest[j].lines {
			return largest[i].lines > largest[j].lines
		}
		return largest[i].path > largest[j].path
	})

	var b strings.Builder
	b.WriteString(strings.Repeat("=", 60) + "\n")
	fmt.Fprintf(&b, "Wiki Stats: %s\n", wikiRoot)
	b.WriteString(strings.Repeat("=", 60) + "\n")
	fmt.Fprintf(&b, "Pages:         %d\n", totalPages)
	fmt.Fprintf(&b, "Total lines:   %s\n", withCommas(totalLines))
	fmt.Fprintf(&b, "Total words:   %s\n", withCommas(totalWords))
	fmt.Fprintf(&b, "Total links:   %s\n", withCommas(totalLinks))
	if totalPages > 0 {
		fmt.Fprintf(&b, "Avg page:      %d lines / %d words\n", totalLines/totalPages, totalWords/totalPages)
		fmt.Fprintf(&b, "Link density:  %.1f links per page\n", float64(totalLinks)/float64(totalPages))
	}
	shardNote := ""
	if indexLines > 300 {
		shardNote = "  ← shard recommended (>300)"
	}
	fmt.Fprintf(&b, "index.md:      %d lines%s\n", indexLines, shardNote)
	b.WriteString("\n")

	b.WriteString("Pages by type:\n")
	for _, item := range pagesByType.MostCommon(0) {
		fmt.Fprintf(&b, "  %-15s %d\n", item.Key, item.Count)
	}
	b.WriteString("\n")

	b.WriteString("Pages by directory:\n")
	for _, item := range pagesByDir.MostCommon(0) {
		fmt.Fprintf(&b, "  %-15s %d\n", item.Key, item.Count)
	}
	b.WriteString("\n")

	if len(largest) > 0 {
		b.WriteString("Largest pages:\n")
		for i, item := range largest {
			if i >= 10 {
				break
			}
			warn := ""
			if item.lines > 800 {
				warn = "  ← OVER HARD CAP"
			} else if item.lines > 400 {
				warn = "  ← over soft cap"
			}
			fmt.Fprintf(&b, "  %5d  %s%s\n", item.lines, item.path, warn)
		}
		b.WriteString("\n")
	}

	if mostLinkedIn.Len() > 0 {
		b.WriteString("Most-linked-to pages (hubs):\n")
		for _, item := range mostLinkedIn.MostCommon(10) {
			fmt.Fprintf(&b, "  %4d  [[%s]]\n", item.Count, item.Key)
		}
		b.WriteString("\n")
	}

	b.WriteString("Scaling thresholds:\n")
	switch {
	case totalPages < 50:
		b.WriteString("  → Below first threshold. Flat structure is fine.\n")
	case totalPages < 150 && indexLines < 300:
		b.WriteString("  → Below shard threshold. Continue with single index.md.\n")
	case !dirExists(filepath.Join(wikiRoot, "indexes")):
		b.WriteString("  → AT SHARD THRESHOLD. Consider sharding index.md into wiki/indexes/<type>.md.\n")
		b.WriteString("    See the scaling playbook: https://praneybehl.github.io/llm-wiki-plugin/\n")
	case totalPages >= 300:
		b.WriteString("  → Past 300 pages. Use `llm-wiki search` as a routine fallback.\n")
	}
	if totalPages >= 500 {
		b.WriteString("  → Past 500 pages. Run lint weekly or per-N-ingests.\n")
	}

	_, err = io.WriteString(out, b.String())
	return err
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// withCommas formats n with thousands separators (Python's {:,}).
func withCommas(n int) string {
	s := strconv.Itoa(n)
	negative := strings.HasPrefix(s, "-")
	if negative {
		s = s[1:]
	}
	var parts []string
	for len(s) > 3 {
		parts = append([]string{s[len(s)-3:]}, parts...)
		s = s[:len(s)-3]
	}
	out := s
	for _, part := range parts {
		out += "," + part
	}
	if negative {
		out = "-" + out
	}
	return out
}
