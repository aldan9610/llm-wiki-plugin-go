package wiki

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

// Page is one collected wiki page in the search profile
// (collect_pages in wiki_search.py).
type Page struct {
	Path     string // absolute path
	RelPath  string // wiki-relative, slash-separated
	Slug     string // filename stem
	Meta     Meta
	Body     string
	Tokens   []string // tokenize(body + " " + frontmatter title)
	Links    []string // raw wikilink targets from the body
	Sections []Section
}

// Top-level files that the search tool skips (wiki_search.py).
var searchSkipFiles = map[string]bool{"SCHEMA.md": true, "index.md": true, "log.md": true}

// Top-level directories that the search tool skips.
var searchSkipDirs = map[string]bool{
	"indexes": true, "graph": true, "raw": true, ".wiki-cache": true, ".evolution": true,
}

// Top-level files that the structural tools (lint, graph) skip
// (wiki_lint.py, wiki_graph_*.py).
var structuralSkipFiles = map[string]bool{
	"SCHEMA.md": true, "index.md": true, "log.md": true, "README.md": true,
}

// Top-level directories that the structural tools skip.
var structuralSkipDirs = map[string]bool{"indexes": true, "graph": true, "raw": true, ".evolution": true}

// Top-level files that stats skips (wiki_stats.py); the top-level index.md
// is handled separately and never reaches the page count.
var statsSkipFiles = map[string]bool{"SCHEMA.md": true, "log.md": true, "README.md": true}

// KeepSearchPage reports whether a walked .md relative path participates in
// the search tool. The skip rules deliberately match wiki_search.py: only
// the first path component is compared against the file set, and any
// dot-prefixed filename is skipped.
func KeepSearchPage(rel string) bool {
	top := topComponent(rel)
	if searchSkipFiles[top] {
		return false
	}
	if searchSkipDirs[top] {
		return false
	}
	return !strings.HasPrefix(lastSegment(rel), ".")
}

// KeepStructuralPage reports whether a walked .md relative path
// participates in the lint and graph tools (wiki_lint.py's skip rules).
func KeepStructuralPage(rel string) bool {
	top := topComponent(rel)
	if structuralSkipFiles[top] {
		return false
	}
	if structuralSkipDirs[top] {
		return false
	}
	return !strings.HasPrefix(lastSegment(rel), ".")
}

// KeepStatsPage reports whether a walked .md relative path participates in
// the stats page count.
func KeepStatsPage(rel string) bool {
	top := topComponent(rel)
	if statsSkipFiles[top] {
		return false
	}
	if structuralSkipDirs[top] {
		return false
	}
	return !strings.HasPrefix(lastSegment(rel), ".")
}

func topComponent(rel string) string {
	if i := strings.IndexByte(rel, '/'); i >= 0 {
		return rel[:i]
	}
	return rel
}

// SlugFromRel returns the page identity: the filename stem without .md.
func SlugFromRel(rel string) string {
	return strings.TrimSuffix(lastSegment(rel), ".md")
}

// WalkMarkdown returns the wiki-relative (slash-separated) paths of every
// *.md file under root, sorted. Unreadable entries are skipped, mirroring
// pathlib's rglob behaviour over a normal directory tree.
func WalkMarkdown(root string) ([]string, error) {
	var rels []string
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".md") {
			return nil
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return nil
		}
		rels = append(rels, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(rels)
	return rels, nil
}

// CollectPagesSearch walks the wiki and returns the search-profile pages,
// using and maintaining the incremental parse cache when cachePath is not
// empty (collect_pages in wiki_search.py).
func CollectPagesSearch(wikiRoot string, cachePath string) ([]*Page, error) {
	pages := []*Page{}
	cached := map[string]CacheEntry{}
	if cachePath != "" {
		files, warnings := LoadParseCache(cachePath)
		cached = files
		for _, warning := range warnings {
			os.Stderr.WriteString(warning + "\n")
		}
	}
	next := map[string]CacheEntry{}
	rels, err := WalkMarkdown(wikiRoot)
	if err != nil {
		return nil, err
	}
	for _, rel := range rels {
		if !KeepSearchPage(rel) {
			continue
		}
		raw, rerr := os.ReadFile(filepath.Join(wikiRoot, filepath.FromSlash(rel)))
		if rerr != nil {
			continue
		}
		digest := sha256Hex(raw)
		var meta Meta
		var body string
		var links []string
		var sections []Section
		if entry, ok := cached[rel]; ok && entry.Sha256 == digest {
			meta = entry.Meta
			links = entry.Links
			if links == nil {
				links = []string{}
			}
			sections = sectionsFromCache(entry.Sections)
			body = CachePageBody(sections)
		} else {
			if !utf8.Valid(raw) {
				continue
			}
			text := string(raw)
			meta, body, _ = ParseFrontmatter(text)
			links = ExtractWikilinks(body)
			title := meta.Str("title")
			if title == "" {
				title = SlugFromRel(rel)
			}
			sections = SplitSections(title, body)
		}
		next[rel] = CacheEntry{
			Sha256:   digest,
			Meta:     meta,
			Links:    links,
			Sections: sectionsToCache(sections),
		}
		pages = append(pages, &Page{
			Path:     filepath.Join(wikiRoot, filepath.FromSlash(rel)),
			RelPath:  rel,
			Slug:     SlugFromRel(rel),
			Meta:     meta,
			Body:     body,
			Tokens:   Tokenize(body + " " + meta.Str("title")),
			Links:    links,
			Sections: sections,
		})
	}
	sort.SliceStable(pages, func(i, j int) bool { return pages[i].RelPath < pages[j].RelPath })
	if cachePath != "" {
		if err := WriteParseCache(cachePath, next); err != nil {
			return nil, err
		}
	}
	return pages, nil
}

// LintPage is one collected page in the lint profile (wiki_lint.py). Pages
// that could not be read keep their slug and carry ReadError.
type LintPage struct {
	Path        string
	RelPath     string
	Slug        string
	Meta        Meta
	Body        string
	LineCount   int
	Links       []string
	MalformedFM bool
	ReadError   string
}

// CollectPagesLint walks the wiki for the lint tool, keeping read errors as
// findings instead of skipping the file.
func CollectPagesLint(wikiRoot string) []LintPage {
	pages := []LintPage{}
	rels, err := WalkMarkdown(wikiRoot)
	if err != nil {
		return pages
	}
	for _, rel := range rels {
		if !KeepStructuralPage(rel) {
			continue
		}
		path := filepath.Join(wikiRoot, filepath.FromSlash(rel))
		raw, rerr := os.ReadFile(path)
		if rerr != nil {
			pages = append(pages, LintPage{Path: path, RelPath: rel, Slug: SlugFromRel(rel), ReadError: rerr.Error()})
			continue
		}
		if !utf8.Valid(raw) {
			pages = append(pages, LintPage{Path: path, RelPath: rel, Slug: SlugFromRel(rel),
				ReadError: "not valid UTF-8"})
			continue
		}
		text := string(raw)
		meta, body, malformed := ParseFrontmatter(text)
		pages = append(pages, LintPage{
			Path:        path,
			RelPath:     rel,
			Slug:        SlugFromRel(rel),
			Meta:        meta,
			Body:        body,
			LineCount:   strings.Count(text, "\n") + 1,
			Links:       ExtractWikilinks(body),
			MalformedFM: malformed,
		})
	}
	return pages
}

// sha256Hex returns the hex SHA-256 digest of data.
func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
