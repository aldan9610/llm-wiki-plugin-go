package graph

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeGraphTestFile writes content under root at rel, creating parents.
func writeGraphTestFile(root, rel, content string) error {
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

func TestGraphLintClean(t *testing.T) {
	root := writeGraphWiki(t)
	ontology, err := LoadOntology(filepath.Join(root, "graph", "ontology.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	pages, _ := CollectGraphPages(root)
	findings := GraphLint(pages, ontology)
	if findings.Summary.DuplicateNodeIDs != 0 ||
		findings.Summary.UnknownPredicates != 0 ||
		findings.Summary.BrokenObjectRefs != 0 ||
		findings.Summary.MissingEvidence != 0 ||
		findings.Summary.AliasCollisions != 0 ||
		findings.Summary.OrphanTypedNodes != 0 {
		t.Errorf("clean wiki has findings: %+v", findings.Summary)
	}
}

func TestGraphLintProblems(t *testing.T) {
	root := t.TempDir()
	if err := writeGraphTestFile(root, "graph/ontology.yaml", "node_types:\n  person:\n    maps_from:\n      type: entity\npredicates:\n  founded:\n    subject_types: [person]\n    object_types: [company]\n    requires_evidence: true\n"); err != nil {
		t.Fatal(err)
	}
	pages := map[string]string{
		"entities/a.md": `---
type: entity
graph:
  node_id: person:a
  relationships:
    - predicate: founded
      object: company:missing
      confidence: super-high
      status: maybe
---
Body.
`,
		"entities/b.md": `---
type: entity
graph:
  node_id: person:a
---
Duplicate node id.
`,
		// A page with graph metadata but no typed edges: an orphan typed node.
		"entities/c.md": `---
type: entity
graph:
  aliases:
    - Sea
---
No typed relationships at all.
`,
	}
	for rel, content := range pages {
		if err := writeGraphTestFile(root, rel, content); err != nil {
			t.Fatal(err)
		}
	}
	ontology, _ := LoadOntology(filepath.Join(root, "graph", "ontology.yaml"))
	collected, _ := CollectGraphPages(root)
	findings := GraphLint(collected, ontology)

	if findings.Summary.DuplicateNodeIDs != 1 {
		t.Errorf("duplicate node ids = %d", findings.Summary.DuplicateNodeIDs)
	}
	if findings.Summary.BrokenObjectRefs != 1 {
		t.Errorf("broken object refs = %d", findings.Summary.BrokenObjectRefs)
	}
	if findings.Summary.MissingEvidence != 1 || findings.Summary.MissingSourceField != 1 {
		t.Errorf("missing evidence/source = %d/%d", findings.Summary.MissingEvidence, findings.Summary.MissingSourceField)
	}
	if findings.Summary.InvalidConfidence != 1 || findings.Summary.InvalidStatus != 1 {
		t.Errorf("invalid confidence/status = %d/%d", findings.Summary.InvalidConfidence, findings.Summary.InvalidStatus)
	}
	// a.md declares a typed relationship (emitted even with a broken
	// object), so it is not an orphan; c.md only has aliases → orphan.
	if findings.Summary.OrphanTypedNodes != 1 {
		t.Errorf("orphan typed nodes = %d", findings.Summary.OrphanTypedNodes)
	}
	if findings.Summary.Nodes != 2 {
		t.Errorf("nodes = %d (duplicate ids collapse to one)", findings.Summary.Nodes)
	}
}

func TestGraphLintText(t *testing.T) {
	root := writeGraphWiki(t)
	var out bytes.Buffer
	if err := GraphLintCommand(root, "", false, &out); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{
		"Wiki Graph Lint Report",
		"Pages scanned: 4    Nodes: 4",
		"No graph issues found.",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("report missing %q:\n%s", want, text)
		}
	}
}

func TestGraphQuery(t *testing.T) {
	root := writeGraphWiki(t)
	if _, _, _, err := Extract(root, filepath.Join(root, "graph"), "", []string{"jsonl"}); err != nil {
		t.Fatal(err)
	}
	g, err := LoadGraph(filepath.Join(root, "graph"))
	if err != nil {
		t.Fatal(err)
	}

	neighbors, err := g.Neighbors("person:diederik-kingma")
	if err != nil {
		t.Fatal(err)
	}
	foundSource := false
	for _, neighbor := range neighbors.Neighbors {
		if neighbor.NodeID == "source:adam-paper" {
			foundSource = true
			// The authored edge is outbound from diederik's perspective,
			// so it lands in the neighbor's "out" list.
			authored := false
			for _, edge := range neighbor.Out {
				if edge.Predicate == "authored" {
					authored = true
				}
			}
			if !authored {
				t.Errorf("authored edge missing from neighbor out: %+v", neighbor.Out)
			}
		}
	}
	if !foundSource {
		t.Errorf("source neighbor missing: %+v", neighbors.Neighbors)
	}

	facts, err := g.Facts("source:adam-paper")
	if err != nil {
		t.Fatal(err)
	}
	// Outbound: summarizes_raw plus mentions of adam-optimizer and dropout.
	if len(facts.Outbound) != 3 {
		t.Errorf("outbound facts = %d edges", len(facts.Outbound))
	}
	summarizes := 0
	for _, edge := range facts.Outbound {
		if edge.Predicate == "summarizes_raw" {
			summarizes++
		}
	}
	if summarizes != 1 {
		t.Errorf("summarizes_raw not outbound: %+v", facts.Outbound)
	}
	// Inbound: authored + sourced_from x3 + mentions from diederik's page.
	authoredIn := false
	for _, edge := range facts.Inbound {
		if edge.Predicate == "authored" {
			authoredIn = true
		}
	}
	if len(facts.Inbound) != 5 || !authoredIn {
		t.Errorf("inbound facts = %d edges, authored=%v", len(facts.Inbound), authoredIn)
	}

	// adam-paper mentions adam-optimizer and dropout.
	factsPaper, err := g.Facts("concept:adam-optimizer")
	if err != nil {
		t.Fatal(err)
	}
	hasDiederik := false
	for _, edge := range factsPaper.Outbound {
		if edge.Predicate == "mentions" && edge.Object == "person:diederik-kingma" {
			hasDiederik = true
		}
	}
	if !hasDiederik {
		t.Errorf("mentions edge to kingma missing: %+v", factsPaper.Outbound)
	}

	// Path from adam-optimizer to the raw file node is impossible; a path
	// to dropout goes over the source paper.
	path, err := g.Path("concept:adam-optimizer", "concept:dropout", 6)
	if err != nil {
		t.Fatal(err)
	}
	if len(path.PathNodes) != 3 {
		t.Errorf("path = %v", path.PathNodes)
	}
	if path.PathNodes[1] != "source:adam-paper" {
		t.Errorf("path via = %v", path.PathNodes)
	}

	if _, err := g.Path("concept:adam-optimizer", "no-such-node", 6); err == nil {
		t.Errorf("missing to-node must error")
	}

	// Text rendering.
	text := RenderQuery("facts", mustRun(t, g, "facts", QueryParams{Node: "source:adam-paper"}))
	for _, want := range []string{
		"Facts about source:adam-paper",
		"summarizes_raw",
		"--[authored]-->",
		"(page: entities/diederik-kingma.md)",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("rendered facts missing %q:\n%s", want, text)
		}
	}
}

func mustRun(t *testing.T, g *Graph, op string, params QueryParams) any {
	t.Helper()
	result, err := RunQuery(g, op, params)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestTruncateEvidence(t *testing.T) {
	short := "short quote"
	if got := truncateEvidence(short); got != short {
		t.Errorf("short evidence altered: %q", got)
	}
	long := strings.Repeat("x", 200)
	got := truncateEvidence(long)
	if len([]rune(got)) != EvidenceSnippetLen || !strings.HasSuffix(got, "…") {
		t.Errorf("long evidence = %d runes", len([]rune(got)))
	}
}
