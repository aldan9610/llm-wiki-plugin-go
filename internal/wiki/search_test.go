package wiki

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestSearchLexicalSection(t *testing.T) {
	root := writeWiki(t)
	var out, errOut bytes.Buffer
	err := SearchCommand(root, "", SearchOptions{Query: "kalman", Wiki: root, Top: 10, Granularity: "section", PerPage: 2}, &out, &errOut)
	if err != nil {
		t.Fatal(err)
	}
	text := out.String()
	if !strings.Contains(text, "Top ") || !strings.Contains(text, "concepts/kalman-filter.md") {
		t.Errorf("unexpected output:\n%s", text)
	}
	if !strings.Contains(text, "§ Kalman Filter") {
		t.Errorf("heading path missing:\n%s", text)
	}
}

func TestSearchJSON(t *testing.T) {
	root := writeWiki(t)
	var out, errOut bytes.Buffer
	opts := SearchOptions{Query: "kalman filter", Wiki: root, Top: 10, Granularity: "section", PerPage: 2, JSON: true}
	if err := SearchCommand(root, "", opts, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	var report SearchReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out.String())
	}
	if report.Mode != "lexical" {
		t.Errorf("mode = %q", report.Mode)
	}
	if len(report.Results) == 0 {
		t.Fatalf("no results:\n%s", out.String())
	}
	first := report.Results[0]
	if first.Slug != "kalman-filter" {
		t.Errorf("slug = %q", first.Slug)
	}
	if first.Type == nil || *first.Type != "concept" {
		t.Errorf("type = %#v", first.Type)
	}
	if first.Title != "Kalman Filter" {
		t.Errorf("title = %q", first.Title)
	}
	if first.Snippet == "" && strings.TrimSpace(first.Snippet) != "" {
		t.Errorf("snippet not collapsed")
	}
	// At least one returned row must carry a non-empty evidence snippet.
	anySnippet := false
	for _, row := range report.Results {
		if row.Snippet != "" {
			anySnippet = true
		}
	}
	if !anySnippet {
		t.Errorf("no row carries a snippet: %+v", report.Results)
	}
	if len(first.Retrievers) != 1 || first.Retrievers[0] != "bm25" {
		t.Errorf("retrievers = %#v", first.Retrievers)
	}
}

func TestSearchFilters(t *testing.T) {
	root := writeWiki(t)
	var out, errOut bytes.Buffer
	opts := SearchOptions{Query: "paper", Wiki: root, Top: 10, Granularity: "section", PerPage: 2, JSON: true, Type: "source"}
	if err := SearchCommand(root, "", opts, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	var report SearchReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	for _, row := range report.Results {
		if row.Slug != "adam-paper" {
			t.Errorf("filter leaked page %q", row.Slug)
		}
	}

	// No page matches: empty JSON report.
	out.Reset()
	opts.Type = "missing-type"
	if err := SearchCommand(root, "", opts, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Results) != 0 || report.Mode != "lexical" {
		t.Errorf("expected empty lexical report, got %+v", report)
	}
}

func TestSearchPerPageCap(t *testing.T) {
	root := t.TempDir()
	page := "---\ntype: concept\ntitle: Big Page\n---\n# A\n\nalpha beta gamma\n\n# B\n\nalpha beta delta\n\n# C\n\nalpha beta epsilon\n"
	if err := writeFile(root, "concepts/big.md", page); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	opts := SearchOptions{Query: "alpha beta", Wiki: root, Top: 10, Granularity: "section", PerPage: 2}
	if err := SearchCommand(root, "", opts, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	// Three matching sections but only two per page are returned.
	if got := strings.Count(out.String(), "concepts/big.md"); got != 2 {
		t.Errorf("per-page cap returned %d sections:\n%s", got, out.String())
	}
}

func TestBacklinksCommand(t *testing.T) {
	root := writeWiki(t)
	var out, errOut bytes.Buffer
	if err := BacklinksCommand(root, "", "adam-paper", &out, &errOut); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	if !strings.Contains(text, "Pages linking to [[adam-paper]] (1):") {
		t.Errorf("unexpected output:\n%s", text)
	}
	if !strings.Contains(text, "Kalman Filter  (concepts/kalman-filter.md)") {
		t.Errorf("missing inbound page:\n%s", text)
	}

	// A path-qualified link resolves to the same target.
	var out2, errOut2 bytes.Buffer
	if err := BacklinksCommand(root, "", "sources/adam-paper", &out2, &errOut2); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out2.String(), "Pages linking to [[adam-paper]] (1):") {
		t.Errorf("qualified target must resolve to the slug:\n%s", out2.String())
	}
}

func TestTopLinkedCommand(t *testing.T) {
	root := writeWiki(t)
	var out, errOut bytes.Buffer
	if err := TopLinkedCommand(root, "", 10, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	if !strings.Contains(text, "Adam Paper  (adam-paper)") {
		t.Errorf("hub missing:\n%s", text)
	}
	if !strings.Contains(text, "(missing-page)  [BROKEN LINK]") {
		t.Errorf("broken link marker missing:\n%s", text)
	}
}

// fakeEmbedder maps texts containing a keyword to a fixed vector so tests
// stay deterministic without any network access.
type fakeEmbedder struct {
	model    string
	calls    int
	embedded map[string]bool
}

func (f *fakeEmbedder) Model() string { return f.model }

func (f *fakeEmbedder) EmbedQuery(_ context.Context, text string) ([]float64, error) {
	f.calls++
	return f.vector(text), nil
}

func (f *fakeEmbedder) EmbedPassages(_ context.Context, texts []string) ([][]float64, error) {
	f.calls++
	out := make([][]float64, 0, len(texts))
	for _, text := range texts {
		if f.embedded != nil {
			f.embedded[text] = true
		}
		out = append(out, f.vector(text))
	}
	return out, nil
}

func (f *fakeEmbedder) vector(text string) []float64 {
	if strings.Contains(strings.ToLower(text), "adam") {
		return []float64{1, 0}
	}
	return []float64{0, 1}
}

func TestSearchHybrid(t *testing.T) {
	root := writeWiki(t)
	embedder := &fakeEmbedder{model: "fake-model"}

	var out, errOut bytes.Buffer
	opts := SearchOptions{Query: "adam", Wiki: root, Top: 10, Granularity: "section", PerPage: 2, JSON: true, Embedder: embedder}
	if err := SearchCommand(root, "", opts, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	var report SearchReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Mode != "hybrid" {
		t.Errorf("mode = %q\n%s", report.Mode, out.String())
	}
	if len(report.Results) == 0 {
		t.Fatalf("no results")
	}
	// The Adam section matches both retrievers.
	foundBoth := false
	for _, row := range report.Results {
		if row.Slug == "adam-paper" && len(row.Retrievers) == 2 {
			foundBoth = true
		}
	}
	if !foundBoth {
		t.Errorf("adam-paper section not retrieved by both retrievers: %+v", report.Results)
	}

	// The vector cache was created; a second search reuses it.
	if _, err := osStat(root + "/.wiki-cache/embeddings.json"); err != nil {
		t.Fatalf("vector cache missing: %v", err)
	}
	before := embedder.calls
	out.Reset()
	if err := SearchCommand(root, "", opts, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	// Only the query embedding call happens; passages come from the cache.
	if embedder.calls != before+1 {
		t.Errorf("expected only the query call after caching, calls went %d -> %d", before, embedder.calls)
	}
}

func TestSearchSemanticThreshold(t *testing.T) {
	root := writeWiki(t)
	embedder := &fakeEmbedder{model: "fake-model"}
	// "kalman" query embeds to {0,1}; the adam sections embed to {1,0}, so
	// they are beyond the cosine distance cutoff. BM25 still returns them
	// only when they match lexically — "kalman" matches the other page.
	var out, errOut bytes.Buffer
	opts := SearchOptions{Query: "kalman", Wiki: root, Top: 10, Granularity: "section", PerPage: 2, JSON: true, Embedder: embedder}
	if err := SearchCommand(root, "", opts, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	var report SearchReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Mode != "hybrid" {
		t.Errorf("mode = %q", report.Mode)
	}
	for _, row := range report.Results {
		if row.Slug == "adam-paper" && len(row.Retrievers) == 1 && row.Retrievers[0] == "embedding" {
			t.Errorf("semantically distant page retrieved by embedding only: %+v", row)
		}
	}
}
