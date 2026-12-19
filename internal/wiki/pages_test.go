package wiki

import (
	"os"
	"path/filepath"
	"testing"
)

// writeWiki creates a small wiki on disk and returns its root.
func writeWiki(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"SCHEMA.md":                 "# Schema\n",
		"index.md":                  "# Index\n",
		"log.md":                    "# Log\n",
		"README.md":                 "# Readme\n",
		".page-template.md":         "---\ntype: x\n---\nhidden\n",
		"indexes/entities.md":       "# Shard\n",
		"concepts/kalman-filter.md": "---\ntype: concept\ntitle: Kalman Filter\ntags:\n  - estimation\nsources:\n  - adam-paper\nupdated: 2026-02-01\n---\n\n# Kalman Filter\n\nSee [[adam-paper]] and [[missing-page]].\n",
		"sources/adam-paper.md":     "---\ntype: source\ntitle: Adam Paper\n---\n\n# Adam\n\nThe paper.\n",
		"concepts/index.md":         "# Nested index is a normal page\n",
		"raw/paper.md":              "raw source text\n",
	}
	for rel, content := range files {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestCollectPagesSearch(t *testing.T) {
	root := writeWiki(t)
	pages, err := CollectPagesSearch(root, "")
	if err != nil {
		t.Fatal(err)
	}
	// The search tool skips SCHEMA.md, index.md, log.md (top level),
	// indexes/, raw/, dot files — but keeps README.md and nested
	// concepts/index.md.
	rels := []string{}
	for _, p := range pages {
		rels = append(rels, p.RelPath)
	}
	want := []string{"README.md", "concepts/index.md", "concepts/kalman-filter.md", "sources/adam-paper.md"}
	if len(rels) != len(want) {
		t.Fatalf("collected %v, want %v", rels, want)
	}
	for i := range want {
		if rels[i] != want[i] {
			t.Fatalf("collected %v, want %v", rels, want)
		}
	}
	kalman := pages[2]
	if kalman.Slug != "kalman-filter" {
		t.Errorf("slug = %q", kalman.Slug)
	}
	if kalman.Meta.Str("type") != "concept" {
		t.Errorf("type = %q", kalman.Meta.Str("type"))
	}
	if len(kalman.Links) != 2 || kalman.Links[0] != "adam-paper" {
		t.Errorf("links = %#v", kalman.Links)
	}
	if len(kalman.Sections) == 0 {
		t.Errorf("no sections parsed")
	}
}

func TestCollectPagesSearchCacheRoundTrip(t *testing.T) {
	root := writeWiki(t)
	cache := filepath.Join(root, ".wiki-cache", "search-index.json")
	if _, err := CollectPagesSearch(root, cache); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(cache); err != nil {
		t.Fatalf("cache not written: %v", err)
	}
	// A second collection with the same cache must produce identical pages.
	first, err := CollectPagesSearch(root, cache)
	if err != nil {
		t.Fatal(err)
	}
	second, err := CollectPagesSearch(root, cache)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != len(second) {
		t.Fatalf("page count changed: %d vs %d", len(first), len(second))
	}
	for i := range first {
		if first[i].Body != second[i].Body {
			t.Errorf("body mismatch for %s: %q vs %q", first[i].RelPath, first[i].Body, second[i].Body)
		}
		if first[i].Meta.Str("title") != second[i].Meta.Str("title") {
			t.Errorf("meta mismatch for %s", first[i].RelPath)
		}
		if len(first[i].Links) != len(second[i].Links) {
			t.Errorf("links mismatch for %s", first[i].RelPath)
		}
	}
}

func TestCollectPagesLintSkips(t *testing.T) {
	root := writeWiki(t)
	pages := CollectPagesLint(root)
	rels := map[string]bool{}
	for _, p := range pages {
		rels[p.RelPath] = true
	}
	// Lint skips README.md too, unlike search.
	if rels["README.md"] {
		t.Errorf("README.md should be skipped by lint")
	}
	if !rels["concepts/kalman-filter.md"] {
		t.Errorf("concepts page missing")
	}
	for _, p := range pages {
		if p.RelPath == "concepts/kalman-filter.md" {
			if p.LineCount == 0 {
				t.Errorf("line count not computed")
			}
			if p.MalformedFM {
				t.Errorf("frontmatter wrongly flagged malformed")
			}
		}
	}
}
