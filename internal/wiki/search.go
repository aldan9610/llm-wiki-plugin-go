package wiki

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Search tuning constants (wiki_search.py).
const (
	// MaxCosineDistance is the sqlite-vec cosine distance cutoff for the
	// semantic retriever.
	MaxCosineDistance = 0.35
	// SemanticTopK is the limit on semantic retriever candidates.
	SemanticTopK = 50
	// RRFConstant is the reciprocal-rank-fusion constant.
	RRFConstant = 60.0
	// SnippetLength is the collapsed snippet length in runes.
	SnippetLength = 400
)

// SearchOptions mirrors the wiki_search.py command-line options.
type SearchOptions struct {
	Query       string
	Top         int // --top (default 10)
	Type        string
	Tags        []string
	Since       string // YYYY-MM-DD
	Granularity string // "section" (default) or "page"
	PerPage     int    // default 2
	JSON        bool
	NoEmbed     bool
	Wiki        string // wiki path as typed, for the JSON payload
	Embedder    Embedder
}

// JSONResult is one structured evidence row (--json).
type JSONResult struct {
	Slug         string   `json:"slug"`
	RelPath      string   `json:"rel_path"`
	Type         *string  `json:"type"`
	Title        string   `json:"title"`
	HeadingPath  []string `json:"heading_path"`
	SectionIndex *int     `json:"section_index"`
	Score        float64  `json:"score"`
	Retrievers   []string `json:"retrievers"`
	Snippet      string   `json:"snippet"`
	Updated      *string  `json:"updated"`
	Tags         []string `json:"tags"`
	Sources      []string `json:"sources"`
	Neighbors    struct {
		Prev *string `json:"prev"`
		Next *string `json:"next"`
	} `json:"neighbors"`
}

// SearchReport is the --json payload of a search.
type SearchReport struct {
	Query       string       `json:"query"`
	Wiki        string       `json:"wiki"`
	Granularity string       `json:"granularity"`
	Mode        string       `json:"mode"`
	Results     []JSONResult `json:"results"`
}

// SectionLocator is the stable identity of one section: its page's
// wiki-relative path, a unit separator, and the section index.
func SectionLocator(page *Page, sectionIndex int) string {
	return page.RelPath + "\x1f" + strconv.Itoa(sectionIndex)
}

var whitespaceRun = regexp.MustCompile(`\s+`)

// collapseSnippet trims and rewrites whitespace runs as single spaces,
// then truncates to SnippetLength runes (collapse_snippet in wiki_search.py).
func collapseSnippet(text string) string {
	collapsed := whitespaceRun.ReplaceAllString(strings.TrimSpace(text), " ")
	runes := []rune(collapsed)
	if len(runes) > SnippetLength {
		runes = runes[:SnippetLength]
	}
	return string(runes)
}

func round4(x float64) float64 {
	return math.Round(x*10000) / 10000
}

// passesFilters applies --type, --tag, and --since (passes_filters in
// wiki_search.py).
func passesFilters(page *Page, opts *SearchOptions) bool {
	if opts.Type != "" && page.Meta.Str("type") != opts.Type {
		return false
	}
	if len(opts.Tags) > 0 {
		pageTags := map[string]bool{}
		for _, tag := range page.Meta.List("tags") {
			pageTags[tag] = true
		}
		for _, wanted := range opts.Tags {
			if !pageTags[wanted] {
				return false
			}
		}
	}
	if opts.Since != "" {
		since, sinceOk := ParseDate(opts.Since)
		if sinceOk {
			updated, updatedOk := ParseDate(page.Meta.Str("updated"))
			if !updatedOk || updated.Before(since) {
				return false
			}
		}
	}
	return true
}

func jsonResultFromPage(score float64, page *Page) JSONResult {
	row := JSONResult{}
	row.Slug = page.Slug
	row.RelPath = page.RelPath
	if t := page.Meta.Str("type"); t != "" || page.Meta["type"] != nil {
		v := t
		row.Type = &v
	}
	row.Title = page.Meta.Str("title")
	if row.Title == "" {
		row.Title = page.Slug
	}
	row.HeadingPath = []string{}
	row.SectionIndex = nil
	row.Score = round4(score)
	row.Retrievers = []string{"bm25"}
	row.Snippet = collapseSnippet(CachePageBody(page.Sections))
	if u := page.Meta.Str("updated"); u != "" || page.Meta["updated"] != nil {
		v := u
		row.Updated = &v
	}
	row.Tags = orEmpty(page.Meta.List("tags"))
	row.Sources = orEmpty(page.Meta.List("sources"))
	return row
}

func jsonResultFromSection(score float64, row *SectionRow, retrievers []string) JSONResult {
	out := JSONResult{}
	out.Slug = row.Page.Slug
	out.RelPath = row.Page.RelPath
	if t := row.Page.Meta.Str("type"); t != "" || row.Page.Meta["type"] != nil {
		v := t
		out.Type = &v
	}
	out.Title = row.Page.Meta.Str("title")
	if out.Title == "" {
		out.Title = row.Page.Slug
	}
	out.HeadingPath = row.HeadingPath
	if out.HeadingPath == nil {
		out.HeadingPath = []string{}
	}
	idx := row.SectionIndex
	out.SectionIndex = &idx
	out.Score = round4(score)
	if retrievers == nil {
		retrievers = []string{"bm25"}
	}
	out.Retrievers = retrievers
	out.Snippet = collapseSnippet(row.Text)
	if u := row.Page.Meta.Str("updated"); u != "" || row.Page.Meta["updated"] != nil {
		v := u
		out.Updated = &v
	}
	out.Tags = orEmpty(row.Page.Meta.List("tags"))
	out.Sources = orEmpty(row.Page.Meta.List("sources"))
	sections := row.Page.Sections
	if sections != nil && idx > 0 && idx-1 < len(sections) {
		if prev := sections[idx-1].HeadingPath; len(prev) > 0 {
			v := prev[len(prev)-1]
			out.Neighbors.Prev = &v
		}
	}
	if sections != nil && idx+1 < len(sections) {
		if next := sections[idx+1].HeadingPath; len(next) > 0 {
			v := next[len(next)-1]
			out.Neighbors.Next = &v
		}
	}
	return out
}

func orEmpty(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

func (o *SearchOptions) normalize() {
	if o.Top <= 0 {
		o.Top = 10
	}
	if o.Granularity == "" {
		o.Granularity = "section"
	}
	if o.PerPage <= 0 {
		o.PerPage = 2
	}
}

func emitJSON(out io.Writer, report SearchReport) {
	data, err := json.Marshal(report)
	if err != nil {
		return
	}
	out.Write(data)
	out.Write([]byte("\n"))
}

// SearchCommand runs the query pipeline: filters, BM25 ranking, optional
// hybrid fusion with the semantic retriever, per-page capping, and text or
// JSON output (cmd_search in wiki_search.py).
func SearchCommand(wikiRoot, cachePath string, opts SearchOptions, out, errOut io.Writer) error {
	opts.normalize()
	pages, err := CollectPagesSearch(wikiRoot, cachePath)
	if err != nil {
		return err
	}
	filtered := []*Page{}
	for _, page := range pages {
		if passesFilters(page, &opts) {
			filtered = append(filtered, page)
		}
	}
	if len(filtered) == 0 {
		if opts.JSON {
			emitJSON(out, SearchReport{Query: opts.Query, Wiki: opts.Wiki, Granularity: opts.Granularity, Mode: "lexical", Results: []JSONResult{}})
		} else {
			fmt.Fprintln(errOut, "No pages matched the filters.")
		}
		return nil
	}
	queryTokens := Tokenize(opts.Query)
	if len(queryTokens) == 0 {
		fmt.Fprintln(errOut, "Empty query.")
		return nil
	}
	if opts.Granularity == "page" {
		return searchPages(filtered, queryTokens, &opts, out, errOut)
	}
	return searchSections(pages, filtered, queryTokens, wikiRoot, &opts, out, errOut)
}

type pageScore struct {
	score float64
	page  *Page
}

func searchPages(filtered []*Page, queryTokens []string, opts *SearchOptions, out, errOut io.Writer) error {
	docs := make([][]string, 0, len(filtered))
	for _, page := range filtered {
		docs = append(docs, page.Tokens)
	}
	idx := BuildBM25(docs)
	scored := make([]pageScore, 0, len(filtered))
	for i := range filtered {
		scored = append(scored, pageScore{idx.Score(queryTokens, i), filtered[i]})
	}
	sort.SliceStable(scored, func(a, b int) bool { return scored[a].score > scored[b].score })
	var top []pageScore
	for i := 0; i < len(scored) && i < opts.Top; i++ {
		if scored[i].score > 0 {
			top = append(top, scored[i])
		}
	}
	if len(top) == 0 {
		emitEmpty(out, opts, "lexical", errOut)
		return nil
	}
	if opts.JSON {
		rows := []JSONResult{}
		for _, item := range top {
			rows = append(rows, jsonResultFromPage(item.score, item.page))
		}
		emitJSON(out, SearchReport{Query: opts.Query, Wiki: opts.Wiki, Granularity: opts.Granularity, Mode: "lexical", Results: rows})
		return nil
	}
	fmt.Fprintf(out, "Top %d results for: '%s'\n\n", len(top), opts.Query)
	for _, item := range top {
		title := item.page.Meta.Str("title")
		if title == "" {
			title = item.page.Slug
		}
		pageType := item.page.Meta.Str("type")
		if pageType == "" {
			pageType = "?"
		}
		fmt.Fprintf(out, "  [%6.2f] [%-9s] %s\n", item.score, pageType, title)
		fmt.Fprintf(out, "             %s\n", item.page.RelPath)
	}
	return nil
}

type rankedSection struct {
	score      float64
	index      int
	retrievers []string
}

type topSection struct {
	score      float64
	row        *SectionRow
	retrievers []string
}

func searchSections(pages, filtered []*Page, queryTokens []string, wikiRoot string, opts *SearchOptions, out, errOut io.Writer) error {
	sections := CollectSections(filtered)
	docs := make([][]string, 0, len(sections))
	for i := range sections {
		docs = append(docs, sections[i].Tokens)
	}
	idx := BuildBM25(docs)
	type scoreIndex struct {
		score float64
		index int
	}
	bm25Ranked := make([]scoreIndex, 0, len(sections))
	for i := range sections {
		bm25Ranked = append(bm25Ranked, scoreIndex{idx.Score(queryTokens, i), i})
	}
	sort.SliceStable(bm25Ranked, func(a, b int) bool { return bm25Ranked[a].score > bm25Ranked[b].score })
	positive := bm25Ranked[:0]
	for _, item := range bm25Ranked {
		if item.score > 0 {
			positive = append(positive, item)
		}
	}
	bm25Ranked = positive

	ranked := make([]rankedSection, 0, len(bm25Ranked))
	for _, item := range bm25Ranked {
		ranked = append(ranked, rankedSection{item.score, item.index, []string{"bm25"}})
	}
	mode := "lexical"
	if !opts.NoEmbed {
		if opts.Embedder == nil {
			fmt.Fprintln(errOut, "warning: local semantic search unavailable (no embedding provider configured; set LLM_WIKI_EMBED_URL); falling back to lexical")
		} else {
			allSections := CollectSections(pages)
			sectionIndices := make(map[string]int, len(sections))
			for i := range sections {
				sectionIndices[SectionLocator(sections[i].Page, sections[i].SectionIndex)] = i
			}
			allowed := make(map[string]bool, len(sectionIndices))
			for locator := range sectionIndices {
				allowed[locator] = true
			}
			order, err := SemanticOrder(opts.Query, allSections, allowed, wikiRoot, opts.Embedder, errOut)
			if err != nil {
				fmt.Fprintf(errOut, "warning: local semantic search unavailable (%s); falling back to lexical\n", embeddingFailureLabel(err))
			} else {
				var embeddingTop []int
				for _, locator := range order {
					if index, ok := sectionIndices[locator]; ok {
						embeddingTop = append(embeddingTop, index)
					}
				}
				lexicalTop := bm25Ranked
				if len(lexicalTop) > SemanticTopK {
					lexicalTop = lexicalTop[:SemanticTopK]
				}
				candidateOrder := []int{}
				seen := map[int]bool{}
				for _, item := range lexicalTop {
					candidateOrder = append(candidateOrder, item.index)
					seen[item.index] = true
				}
				for _, index := range embeddingTop {
					if !seen[index] {
						candidateOrder = append(candidateOrder, index)
						seen[index] = true
					}
				}
				lexicalRanks := make(map[int]int, len(lexicalTop))
				for rank, item := range lexicalTop {
					lexicalRanks[item.index] = rank + 1
				}
				embeddingRanks := make(map[int]int, len(embeddingTop))
				for rank, index := range embeddingTop {
					embeddingRanks[index] = rank + 1
				}
				ranked = ranked[:0]
				for _, index := range candidateOrder {
					score := 0.0
					var retrievers []string
					if rank, ok := lexicalRanks[index]; ok {
						score += 1.0 / (RRFConstant + float64(rank))
						retrievers = append(retrievers, "bm25")
					}
					if rank, ok := embeddingRanks[index]; ok {
						score += 1.0 / (RRFConstant + float64(rank))
						retrievers = append(retrievers, "embedding")
					}
					ranked = append(ranked, rankedSection{score, index, retrievers})
				}
				sort.SliceStable(ranked, func(a, b int) bool { return ranked[a].score > ranked[b].score })
				mode = "hybrid"
			}
		}
	}

	pageCounts := map[string]int{}
	var topSections []topSection
	for _, item := range ranked {
		section := &sections[item.index]
		relPath := section.Page.RelPath
		if pageCounts[relPath] >= opts.PerPage {
			continue
		}
		pageCounts[relPath]++
		topSections = append(topSections, topSection{item.score, section, item.retrievers})
		if len(topSections) >= opts.Top {
			break
		}
	}
	if len(topSections) == 0 {
		emitEmpty(out, opts, mode, errOut)
		return nil
	}
	if opts.JSON {
		rows := []JSONResult{}
		for _, item := range topSections {
			rows = append(rows, jsonResultFromSection(item.score, item.row, item.retrievers))
		}
		emitJSON(out, SearchReport{Query: opts.Query, Wiki: opts.Wiki, Granularity: opts.Granularity, Mode: mode, Results: rows})
		return nil
	}
	fmt.Fprintf(out, "Top %d results for: '%s'\n\n", len(topSections), opts.Query)
	for _, item := range topSections {
		page := item.row.Page
		title := page.Meta.Str("title")
		if title == "" {
			title = page.Slug
		}
		pageType := page.Meta.Str("type")
		if pageType == "" {
			pageType = "?"
		}
		fmt.Fprintf(out, "  [%6.2f] [%-9s] %s\n", item.score, pageType, title)
		fmt.Fprintf(out, "             %s\n", page.RelPath)
		if len(item.row.HeadingPath) > 0 {
			fmt.Fprintf(out, "             § %s\n", strings.Join(item.row.HeadingPath, " > "))
		}
	}
	return nil
}

func emitEmpty(out io.Writer, opts *SearchOptions, mode string, errOut io.Writer) {
	if opts.JSON {
		emitJSON(out, SearchReport{Query: opts.Query, Wiki: opts.Wiki, Granularity: opts.Granularity, Mode: mode, Results: []JSONResult{}})
	} else {
		fmt.Fprintln(errOut, "No matches.")
	}
}

// BuildLinkIndex returns the two resolution indexes used by the link tools:
// wiki-relative path (sans .md) to slug, and the set of page slugs.
func BuildLinkIndex(pages []*Page) (map[string]string, map[string]bool) {
	byPath := map[string]string{}
	bySlug := map[string]bool{}
	for _, page := range pages {
		rel := page.RelPath
		if strings.HasSuffix(strings.ToLower(rel), ".md") {
			rel = rel[:len(rel)-3]
		}
		byPath[rel] = page.Slug
		bySlug[page.Slug] = true
	}
	return byPath, bySlug
}

// BacklinksCommand lists the pages that link to a slug (cmd_backlinks).
func BacklinksCommand(wikiRoot, cachePath, slug string, out, errOut io.Writer) error {
	pages, err := CollectPagesSearch(wikiRoot, cachePath)
	if err != nil {
		return err
	}
	byPath, bySlug := BuildLinkIndex(pages)
	target := LinkKey(slug, byPath, bySlug)
	var inbound []*Page
	for _, page := range pages {
		for _, link := range page.Links {
			if LinkKey(link, byPath, bySlug) == target {
				inbound = append(inbound, page)
				break
			}
		}
	}
	if len(inbound) == 0 {
		fmt.Fprintf(errOut, "No pages link to [[%s]].\n", target)
		return nil
	}
	fmt.Fprintf(out, "Pages linking to [[%s]] (%d):\n", target, len(inbound))
	for _, page := range inbound {
		title := page.Meta.Str("title")
		if title == "" {
			title = page.Slug
		}
		fmt.Fprintf(out, "  - %s  (%s)\n", title, page.RelPath)
	}
	return nil
}

// TopLinkedCommand lists the N most-linked-to pages (cmd_top_linked).
func TopLinkedCommand(wikiRoot, cachePath string, n int, out, errOut io.Writer) error {
	pages, err := CollectPagesSearch(wikiRoot, cachePath)
	if err != nil {
		return err
	}
	byPath, bySlug := BuildLinkIndex(pages)
	inbound := NewCounter()
	for _, page := range pages {
		for _, link := range page.Links {
			target := LinkKey(link, byPath, bySlug)
			if target != "" {
				inbound.Add(target)
			}
		}
	}
	if inbound.Len() == 0 {
		fmt.Fprintln(errOut, "No links found in the wiki.")
		return nil
	}
	top := inbound.MostCommon(n)
	bySlugIndex := map[string]*Page{}
	for _, page := range pages {
		bySlugIndex[page.Slug] = page
	}
	fmt.Fprintf(out, "Top %d most-linked-to pages (hubs):\n", len(top))
	for _, item := range top {
		match := bySlugIndex[item.Key]
		title := item.Key
		marker := ""
		if match != nil {
			if t := match.Meta.Str("title"); t != "" {
				title = t
			}
		} else {
			marker = "  [BROKEN LINK]"
		}
		fmt.Fprintf(out, "  %4d  %s  (%s)%s\n", item.Count, title, item.Key, marker)
	}
	return nil
}

// embeddingFailureLabel returns a safe error label without paths or
// payloads, mirroring embedding_failure_label.
func embeddingFailureLabel(err error) string {
	label := fmt.Sprintf("%T", err)
	return strings.TrimPrefix(label, "*")
}
