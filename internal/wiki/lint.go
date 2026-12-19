package wiki

import (
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
)

// Structural lint defaults (wiki_lint.py).
const (
	DefaultSoftCap = 400
	DefaultHardCap = 800
	staleDays      = 90
	staleInbound   = 3
)

// DefaultRequiredFM is the default required frontmatter field list.
const DefaultRequiredFM = "type,title,tags,created,updated"

var capitalizedPhraseRe = regexp.MustCompile(`\b([A-Z][a-zA-Z0-9]+(?:\s+[A-Z][a-zA-Z0-9]+){0,3})\b`)

// Lint option and finding structures. Field order mirrors the Python
// findings dict so JSON output keeps the same shape.
type OrphanFinding struct {
	Slug string `json:"slug"`
	Path string `json:"path"`
}

type BrokenLinkFinding struct {
	From     string `json:"from"`
	FromPath string `json:"from_path"`
	To       string `json:"to"`
}

type OversizeFinding struct {
	Path  string `json:"path"`
	Lines int    `json:"lines"`
}

type MissingFMFinding struct {
	Path    string   `json:"path"`
	Missing []string `json:"missing"`
}

type PathFinding struct {
	Path string `json:"path"`
}

type DuplicateSlugFinding struct {
	Slug  string   `json:"slug"`
	Paths []string `json:"paths"`
}

type StaleFinding struct {
	Path         string `json:"path"`
	Updated      string `json:"updated"`
	AgeDays      int    `json:"age_days"`
	InboundCount int    `json:"inbound_count"`
}

type ReadErrorFinding struct {
	Path  string `json:"path"`
	Error string `json:"error"`
}

type SuggestedPageFinding struct {
	Phrase    string   `json:"phrase"`
	PageCount int      `json:"page_count"`
	Pages     []string `json:"pages"`
}

type LintSummary struct {
	TotalPages           int `json:"total_pages"`
	Orphans              int `json:"orphans"`
	BrokenLinks          int `json:"broken_links"`
	OversizedHard        int `json:"oversized_hard"`
	OversizedSoft        int `json:"oversized_soft"`
	MissingFrontmatter   int `json:"missing_frontmatter"`
	MalformedFrontmatter int `json:"malformed_frontmatter"`
	DuplicateSlugs       int `json:"duplicate_slugs"`
	StalePages           int `json:"stale_pages"`
	ReadErrors           int `json:"read_errors"`
	SuggestedPages       int `json:"suggested_pages"`
}

type LintFindings struct {
	Orphans              []OrphanFinding        `json:"orphans"`
	BrokenLinks          []BrokenLinkFinding    `json:"broken_links"`
	OversizedHard        []OversizeFinding      `json:"oversized_hard"`
	OversizedSoft        []OversizeFinding      `json:"oversized_soft"`
	MissingFrontmatter   []MissingFMFinding     `json:"missing_frontmatter"`
	MalformedFrontmatter []PathFinding          `json:"malformed_frontmatter"`
	DuplicateSlugs       []DuplicateSlugFinding `json:"duplicate_slugs"`
	StalePages           []StaleFinding         `json:"stale_pages"`
	ReadErrors           []ReadErrorFinding     `json:"read_errors"`
	SuggestedPages       []SuggestedPageFinding `json:"suggested_pages"`
	Summary              LintSummary            `json:"summary"`
}

// LintOptions mirrors the wiki_lint.py command-line options.
type LintOptions struct {
	SoftCap      int
	HardCap      int
	RequiredFM   []string
	SuggestPages bool
	SuggestMin   int
	JSON         bool
}

// NewLintFindings returns a findings structure with all lists initialized.
func NewLintFindings() LintFindings {
	return LintFindings{
		Orphans:              []OrphanFinding{},
		BrokenLinks:          []BrokenLinkFinding{},
		OversizedHard:        []OversizeFinding{},
		OversizedSoft:        []OversizeFinding{},
		MissingFrontmatter:   []MissingFMFinding{},
		MalformedFrontmatter: []PathFinding{},
		DuplicateSlugs:       []DuplicateSlugFinding{},
		StalePages:           []StaleFinding{},
		ReadErrors:           []ReadErrorFinding{},
		SuggestedPages:       []SuggestedPageFinding{},
	}
}

// Lint runs the structural health check over collected lint pages. It
// reports findings and never edits anything (lint in wiki_lint.py).
func Lint(pages []LintPage, opts LintOptions) LintFindings {
	findings := NewLintFindings()
	if opts.SoftCap == 0 {
		opts.SoftCap = DefaultSoftCap
	}
	if opts.HardCap == 0 {
		opts.HardCap = DefaultHardCap
	}
	if len(opts.RequiredFM) == 0 {
		opts.RequiredFM = strings.Split(DefaultRequiredFM, ",")
	}
	if opts.SuggestMin == 0 {
		opts.SuggestMin = 5
	}

	// Read errors.
	var readable []LintPage
	for _, p := range pages {
		if p.ReadError != "" {
			findings.ReadErrors = append(findings.ReadErrors, ReadErrorFinding{Path: p.RelPath, Error: p.ReadError})
			continue
		}
		readable = append(readable, p)
	}
	pages = readable

	// Duplicate slugs.
	slugToPaths := map[string][]string{}
	slugOrder := []string{}
	for _, p := range pages {
		if _, seen := slugToPaths[p.Slug]; !seen {
			slugOrder = append(slugOrder, p.Slug)
		}
		slugToPaths[p.Slug] = append(slugToPaths[p.Slug], p.RelPath)
	}
	for _, slug := range slugOrder {
		paths := slugToPaths[slug]
		if len(paths) > 1 {
			findings.DuplicateSlugs = append(findings.DuplicateSlugs, DuplicateSlugFinding{Slug: slug, Paths: paths})
		}
	}

	// Inbound link map with the Python resolution rules.
	bySlug := map[string]bool{}
	for slug := range slugToPaths {
		bySlug[slug] = true
	}
	byPath := map[string]string{}
	for _, p := range pages {
		rel := p.RelPath
		if strings.HasSuffix(strings.ToLower(rel), ".md") {
			rel = rel[:len(rel)-3]
		}
		byPath[rel] = p.Slug
	}
	inbound := map[string]map[string]bool{}
	for _, p := range pages {
		for _, link := range p.Links {
			if resolved, ok := ResolveLink(link, byPath, bySlug); ok {
				if inbound[resolved] == nil {
					inbound[resolved] = map[string]bool{}
				}
				inbound[resolved][p.Slug] = true
			}
		}
	}

	for _, p := range pages {
		// Orphans.
		if len(inbound[p.Slug]) == 0 {
			findings.Orphans = append(findings.Orphans, OrphanFinding{Slug: p.Slug, Path: p.RelPath})
		}
		// Broken links (reported with the raw link text).
		for _, link := range p.Links {
			if _, ok := ResolveLink(link, byPath, bySlug); !ok {
				findings.BrokenLinks = append(findings.BrokenLinks,
					BrokenLinkFinding{From: p.Slug, FromPath: p.RelPath, To: link})
			}
		}
		// Oversize.
		if p.LineCount > opts.HardCap {
			findings.OversizedHard = append(findings.OversizedHard, OversizeFinding{Path: p.RelPath, Lines: p.LineCount})
		} else if p.LineCount > opts.SoftCap {
			findings.OversizedSoft = append(findings.OversizedSoft, OversizeFinding{Path: p.RelPath, Lines: p.LineCount})
		}
		// Frontmatter.
		if p.MalformedFM {
			findings.MalformedFrontmatter = append(findings.MalformedFrontmatter, PathFinding{Path: p.RelPath})
		} else {
			var missing []string
			for _, field := range opts.RequiredFM {
				if metaValueMissing(p.Meta, field) {
					missing = append(missing, field)
				}
			}
			if len(missing) > 0 {
				findings.MissingFrontmatter = append(findings.MissingFrontmatter,
					MissingFMFinding{Path: p.RelPath, Missing: missing})
			}
		}
		// Staleness heuristic: not updated in 90+ days AND well-linked.
		if updated, ok := ParseDate(p.Meta.Str("updated")); ok {
			ageDays := DaysSince(updated)
			if ageDays > staleDays && len(inbound[p.Slug]) >= staleInbound {
				findings.StalePages = append(findings.StalePages, StaleFinding{
					Path:         p.RelPath,
					Updated:      p.Meta.Str("updated"),
					AgeDays:      ageDays,
					InboundCount: len(inbound[p.Slug]),
				})
			}
		}
	}

	// Suggested pages: capitalized multi-word phrases appearing in many
	// pages without a dedicated page.
	if opts.SuggestPages {
		phrasePages := map[string]map[string]bool{}
		phraseOrder := []string{}
		for _, p := range pages {
			seen := map[string]bool{}
			for _, m := range capitalizedPhraseRe.FindAllStringSubmatch(p.Body, -1) {
				seen[m[1]] = true
			}
			for phrase := range seen {
				if _, ok := phrasePages[phrase]; !ok {
					phraseOrder = append(phraseOrder, phrase)
					phrasePages[phrase] = map[string]bool{}
				}
				phrasePages[phrase][p.Slug] = true
			}
		}
		existingTitles := map[string]bool{}
		existingSlugs := map[string]bool{}
		for _, p := range pages {
			existingTitles[strings.ToLower(p.Meta.Str("title"))] = true
		}
		for slug := range slugToPaths {
			existingSlugs[strings.ToLower(strings.ReplaceAll(slug, "-", " "))] = true
		}
		headerGarbage := map[string]bool{"Section": true, "Where": true, "Sources": true, "Tags": true, "Type": true, "Title": true}
		type candidate struct {
			finding SuggestedPageFinding
		}
		var candidates []candidate
		for _, phrase := range phraseOrder {
			pageSet := phrasePages[phrase]
			if len(pageSet) < opts.SuggestMin {
				continue
			}
			lower := strings.ToLower(phrase)
			if existingTitles[lower] || existingSlugs[lower] {
				continue
			}
			firstWord := strings.Fields(phrase)[0]
			if headerGarbage[firstWord] {
				continue
			}
			slugs := make([]string, 0, len(pageSet))
			for slug := range pageSet {
				slugs = append(slugs, slug)
			}
			sort.Strings(slugs)
			if len(slugs) > 5 {
				slugs = slugs[:5]
			}
			candidates = append(candidates, candidate{SuggestedPageFinding{Phrase: phrase, PageCount: len(pageSet), Pages: slugs}})
		}
		sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].finding.PageCount > candidates[j].finding.PageCount })
		for i := range candidates {
			if i >= 30 {
				break
			}
			findings.SuggestedPages = append(findings.SuggestedPages, candidates[i].finding)
		}
	}

	findings.Summary = LintSummary{
		TotalPages:           len(pages),
		Orphans:              len(findings.Orphans),
		BrokenLinks:          len(findings.BrokenLinks),
		OversizedHard:        len(findings.OversizedHard),
		OversizedSoft:        len(findings.OversizedSoft),
		MissingFrontmatter:   len(findings.MissingFrontmatter),
		MalformedFrontmatter: len(findings.MalformedFrontmatter),
		DuplicateSlugs:       len(findings.DuplicateSlugs),
		StalePages:           len(findings.StalePages),
		ReadErrors:           len(findings.ReadErrors),
		SuggestedPages:       len(findings.SuggestedPages),
	}
	return findings
}

// metaValueMissing reports a required frontmatter field whose value is
// absent, empty, or an empty list (Python's `in ("", None, [])` check).
func metaValueMissing(meta Meta, field string) bool {
	value, ok := meta[field]
	if !ok || value == nil {
		return true
	}
	switch v := value.(type) {
	case string:
		return v == ""
	case []string:
		return len(v) == 0
	}
	return false
}

// RenderLintText renders the human-readable lint report (render_text).
func RenderLintText(findings LintFindings) string {
	var out strings.Builder
	s := findings.Summary
	out.WriteString(strings.Repeat("=", 60) + "\n")
	out.WriteString("Wiki Lint Report\n")
	out.WriteString(strings.Repeat("=", 60) + "\n")
	fmt.Fprintf(&out, "Total pages scanned: %d\n", s.TotalPages)
	out.WriteString("\n")

	type itemFormatter struct {
		items []string
		label string
	}
	sections := []struct {
		label string
		lines []string
	}{
		{"Orphan pages (no inbound links)", formatAll(findings.Orphans, func(f OrphanFinding) string {
			return fmt.Sprintf("  - %s  (%s)", f.Slug, f.Path)
		})},
		{"Broken wikilinks", formatAll(findings.BrokenLinks, func(f BrokenLinkFinding) string {
			return fmt.Sprintf("  - [[%s]] referenced from %s", f.To, f.FromPath)
		})},
		{"OVERSIZE (over hard cap — must split)", formatAll(findings.OversizedHard, func(f OversizeFinding) string {
			return fmt.Sprintf("  - %s  (%d lines)", f.Path, f.Lines)
		})},
		{"Oversize (over soft cap — consider splitting)", formatAll(findings.OversizedSoft, func(f OversizeFinding) string {
			return fmt.Sprintf("  - %s  (%d lines)", f.Path, f.Lines)
		})},
		{"Missing frontmatter fields", formatAll(findings.MissingFrontmatter, func(f MissingFMFinding) string {
			return fmt.Sprintf("  - %s  missing: %s", f.Path, strings.Join(f.Missing, ", "))
		})},
		{"Malformed frontmatter", formatAll(findings.MalformedFrontmatter, func(f PathFinding) string {
			return "  - " + f.Path
		})},
		{"Duplicate slugs", formatAll(findings.DuplicateSlugs, func(f DuplicateSlugFinding) string {
			return fmt.Sprintf("  - %s: %s", f.Slug, strings.Join(f.Paths, ", "))
		})},
		{"Stale pages (well-linked but not updated in 90+ days)", formatAll(findings.StalePages, func(f StaleFinding) string {
			return fmt.Sprintf("  - %s  (updated %s, %dd ago, %d inbound)", f.Path, f.Updated, f.AgeDays, f.InboundCount)
		})},
		{"Read errors", formatAll(findings.ReadErrors, func(f ReadErrorFinding) string {
			return fmt.Sprintf("  - %s: %s", f.Path, f.Error)
		})},
	}

	healthy := true
	for _, section := range sections {
		if len(section.lines) == 0 {
			continue
		}
		healthy = false
		fmt.Fprintf(&out, "%s (%d):\n", section.label, len(section.lines))
		for i, line := range section.lines {
			if i >= 50 {
				fmt.Fprintf(&out, "  ... and %d more\n", len(section.lines)-50)
				break
			}
			out.WriteString(line + "\n")
		}
		out.WriteString("\n")
	}

	if len(findings.SuggestedPages) > 0 {
		fmt.Fprintf(&out, "Suggested page candidates (%d):\n", len(findings.SuggestedPages))
		out.WriteString("  Phrases appearing in many pages without a dedicated page:\n")
		for _, item := range findings.SuggestedPages {
			fmt.Fprintf(&out, "  - %q  (%d pages)\n", item.Phrase, item.PageCount)
		}
		out.WriteString("\n")
	}

	if healthy && len(findings.SuggestedPages) == 0 {
		out.WriteString("No issues found. Wiki is healthy.\n")
	}
	return out.String()
}

func formatAll[T any](items []T, format func(T) string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, format(item))
	}
	return out
}

// LintCommand runs the structural lint over a wiki directory.
func LintCommand(wikiRoot string, opts LintOptions, out io.Writer) error {
	pages := CollectPagesLint(wikiRoot)
	findings := Lint(pages, opts)
	if opts.JSON {
		data, err := json.MarshalIndent(findings, "", "  ")
		if err != nil {
			return err
		}
		out.Write(data)
		out.Write([]byte("\n"))
		return nil
	}
	fmt.Fprint(out, RenderLintText(findings))
	return nil
}
