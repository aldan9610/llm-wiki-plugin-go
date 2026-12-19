package wiki

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitWikiCreatesLayout(t *testing.T) {
	project := t.TempDir()
	var out, errOut bytes.Buffer
	if err := InitWiki(project, "wiki", "raw", false, nil, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{"Initializing LLM Wiki in:", "Created:", "+ wiki/SCHEMA.md", "+ wiki/graph/ontology.yaml", "+ raw/assets/"} {
		if !strings.Contains(text, want) {
			t.Errorf("init output missing %q:\n%s", want, text)
		}
	}
	if !strings.Contains(text, `"status": "ready"`) {
		t.Errorf("readiness report missing:\n%s", text)
	}
	paths := []string{
		"wiki/SCHEMA.md", "wiki/index.md", "wiki/log.md", "wiki/.page-template.md",
		"wiki/.experience-template.json", "wiki/.pattern-template.md", "wiki/.evolution/README.md",
		"wiki/graph/ontology.yaml", "wiki/graph/README.md", "wiki/graph/.gitignore",
		"wiki/.wiki-cache/.gitignore", "raw/assets", "wiki/sources", "wiki/entities",
		"wiki/concepts", "wiki/synthesis", "wiki/graph",
	}
	for _, rel := range paths {
		if _, err := os.Stat(filepath.Join(project, rel)); err != nil {
			t.Errorf("missing %s: %v", rel, err)
		}
	}
}

func TestInitWikiIdempotent(t *testing.T) {
	project := t.TempDir()
	var out, errOut bytes.Buffer
	if err := InitWiki(project, "wiki", "raw", false, nil, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	// Customize the schema like a user would.
	schema := filepath.Join(project, "wiki", "SCHEMA.md")
	if err := os.WriteFile(schema, []byte("# My custom schema\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := InitWiki(project, "wiki", "raw", false, nil, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Already existed (skipped):") {
		t.Errorf("second run must skip:\n%s", out.String())
	}
	data, err := os.ReadFile(schema)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "# My custom schema\n" {
		t.Errorf("SCHEMA.md was clobbered: %q", data)
	}
}

func TestInitWikiUpgradeGaps(t *testing.T) {
	project := t.TempDir()
	var out, errOut bytes.Buffer
	if err := InitWiki(project, "wiki", "raw", false, nil, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	// Replace SCHEMA.md with a pre-retrieval-era schema.
	schema := filepath.Join(project, "wiki", "SCHEMA.md")
	if err := os.WriteFile(schema, []byte("# Old wiki schema\n\nNothing modern here.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := InitWiki(project, "wiki", "raw", true, nil, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{
		"Upgrading LLM Wiki in:",
		"Upgrade required:",
		"[2.0.0] Retrieval (section search and cache)",
		"[3.2.0] Optional experience capture and tested skill evolution",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("upgrade guidance missing %q:\n%s", want, text)
		}
	}

	// With the current template in place, upgrade reports no gaps.
	template, err := templateFS.ReadFile("assets/SCHEMA.md.template")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(schema, template, 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := InitWiki(project, "wiki", "raw", true, nil, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "SCHEMA.md is up to date with the current template") {
		t.Errorf("expected up-to-date message:\n%s", out.String())
	}
}

func TestPrepareWikiWithEmbedder(t *testing.T) {
	wikiRoot := t.TempDir()
	if err := writeFile(wikiRoot, "concepts/a.md", "---\ntype: concept\ntitle: A\n---\n\nText.\n"); err != nil {
		t.Fatal(err)
	}
	embedder := &fakeEmbedder{model: "fake"}
	var errOut bytes.Buffer
	report, err := PrepareWiki(wikiRoot, embedder, &errOut)
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != "ready" {
		t.Errorf("status = %q", report.Status)
	}
	if report.Pages != 1 {
		t.Errorf("pages = %d", report.Pages)
	}
	if report.Sections != report.Vectors || report.Vectors == 0 {
		t.Errorf("sections = %d, vectors = %d", report.Sections, report.Vectors)
	}
	if report.Model == nil || *report.Model != "fake" {
		t.Errorf("model = %#v", report.Model)
	}
	if report.Dimension == nil || *report.Dimension != 2 {
		t.Errorf("dimension = %#v", report.Dimension)
	}
	if report.VectorIndex == "" {
		t.Errorf("vector index path missing")
	}
	if _, err := os.Stat(report.VectorIndex); err != nil {
		t.Errorf("vector cache not written: %v", err)
	}
	var _ io.Writer = &errOut
}
