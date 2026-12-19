package wiki

import "strings"

// Section is one searchable chunk of a page: the text under one ATX
// heading, plus the heading path leading to it (split_sections in
// wiki_search.py).
type Section struct {
	HeadingPath  []string `json:"heading_path"`
	Level        int      `json:"level"`
	Text         string   `json:"text"`
	SectionIndex int      `json:"section_index"`
}

// SplitSections splits a page body into sections at ATX headings outside
// code fences. The content before the first heading becomes a section with
// an empty heading path. The title parameter is unused; it is kept for
// parity with the TypeScript implementation of the original plugin.
func SplitSections(title, body string) []Section {
	_ = title
	sections := []Section{}
	type frame struct {
		level int
		text  string
	}
	var stack []frame
	currentPath := []string{}
	currentLevel := 0
	var currentLines []string
	inFence := false

	appendSection := func() {
		hp := make([]string, len(currentPath))
		copy(hp, currentPath)
		sections = append(sections, Section{
			HeadingPath:  hp,
			Level:        currentLevel,
			Text:         strings.Join(currentLines, "\n"),
			SectionIndex: len(sections),
		})
	}

	for _, line := range strings.Split(body, "\n") {
		stripped := strings.TrimSpace(line)
		if strings.HasPrefix(stripped, "```") || strings.HasPrefix(stripped, "~~~") {
			inFence = !inFence
			currentLines = append(currentLines, line)
			continue
		}
		var heading []string
		if !inFence {
			heading = HeadingRe.FindStringSubmatch(line)
		}
		if heading == nil {
			currentLines = append(currentLines, line)
			continue
		}
		appendSection()
		currentLevel = len(heading[1])
		headingText := strings.TrimSpace(heading[2])
		for len(stack) > 0 && stack[len(stack)-1].level >= currentLevel {
			stack = stack[:len(stack)-1]
		}
		stack = append(stack, frame{currentLevel, headingText})
		currentPath = currentPath[:0]
		for _, f := range stack {
			currentPath = append(currentPath, f.text)
		}
		currentLines = nil
	}
	appendSection()
	return sections
}

// SectionRow is a searchable section together with its owning page
// (collect_sections in wiki_search.py).
type SectionRow struct {
	Page           *Page
	HeadingPath    []string
	Level          int
	Text           string
	SectionIndex   int
	SearchableText string
	Tokens         []string
}

// CollectSections expands pages into searchable section rows in
// deterministic page-then-section order.
func CollectSections(pages []*Page) []SectionRow {
	rows := []SectionRow{}
	for _, page := range pages {
		title := page.Meta.Str("title")
		if title == "" {
			title = page.Slug
		}
		for _, section := range page.Sections {
			searchable := title + " " + strings.Join(section.HeadingPath, " ") + " " + section.Text
			rows = append(rows, SectionRow{
				Page:           page,
				HeadingPath:    section.HeadingPath,
				Level:          section.Level,
				Text:           section.Text,
				SectionIndex:   section.SectionIndex,
				SearchableText: searchable,
				Tokens:         Tokenize(searchable),
			})
		}
	}
	return rows
}

// CachePageBody reconstructs searchable Markdown from cached section data
// (cache_page_body in wiki_search.py).
func CachePageBody(sections []Section) string {
	chunks := []string{}
	for _, section := range sections {
		if len(section.HeadingPath) > 0 {
			chunks = append(chunks, strings.Repeat("#", section.Level)+" "+section.HeadingPath[len(section.HeadingPath)-1])
		}
		chunks = append(chunks, section.Text)
	}
	return strings.Join(chunks, "\n")
}
