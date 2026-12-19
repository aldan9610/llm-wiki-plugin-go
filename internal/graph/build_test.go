package graph

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeGraphWiki creates a small graph-enabled wiki modeled on the
// upstream eval fixtures (graph_wiki).
func writeGraphWiki(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "graph"), 0o755); err != nil {
		t.Fatal(err)
	}
	template, err := os.ReadFile(filepath.Join("testdata", "ontology.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "graph", "ontology.yaml"), template, 0o644); err != nil {
		t.Fatal(err)
	}
	pages := map[string]string{
		"entities/diederik-kingma.md": `---
type: entity
kind: person
title: Diederik Kingma
sources:
  - adam-paper
graph:
  aliases:
    - Kingma
  relationships:
    - predicate: authored
      object: source:adam-paper
      source: adam-paper
      evidence: "Kingma and Ba proposed Adam."
      confidence: high
      status: current
---
Diederik Kingma co-authored [[adam-paper]].
`,
		"sources/adam-paper.md": `---
type: source
title: Adam Paper
raw: papers/adam.pdf
---
The Adam paper introduced the [[adam-optimizer]] and relates to [[dropout]].
`,
		"concepts/adam-optimizer.md": `---
type: concept
title: Adam Optimizer
sources:
  - adam-paper
---
# Adam Optimizer

An adaptive optimizer. See [[diederik-kingma]].
`,
		"concepts/dropout.md": `---
type: concept
title: Dropout
sources: [adam-paper]
---
A regularization method.
`,
	}
	for rel, content := range pages {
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

func TestBuildNodes(t *testing.T) {
	root := writeGraphWiki(t)
	ontology, err := LoadOntology(filepath.Join(root, "graph", "ontology.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	pages, err := CollectGraphPages(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 4 {
		t.Fatalf("collected %d pages", len(pages))
	}
	nodes, slugToID := BuildNodes(pages, ontology)
	byID := map[string]*Node{}
	for _, node := range nodes {
		byID[node.ID] = node
	}
	// (entity, person) maps to the person node type.
	if _, ok := byID["person:diederik-kingma"]; !ok {
		t.Errorf("person node missing: %v", byID)
	}
	if _, ok := byID["source:adam-paper"]; !ok {
		t.Errorf("source node missing: %v", byID)
	}
	if _, ok := byID["concept:adam-optimizer"]; !ok {
		t.Errorf("concept node missing: %v", byID)
	}
	if node := byID["person:diederik-kingma"]; node != nil {
		if !node.Canonical {
			// canonical defaults to false
		}
		if len(node.Aliases) != 1 || node.Aliases[0] != "Kingma" {
			t.Errorf("aliases = %#v", node.Aliases)
		}
		if node.PageType != "entity" || node.Kind != "person" {
			t.Errorf("page metadata = %q %q", node.PageType, node.Kind)
		}
	}
	if slugToID["adam-optimizer"] != "concept:adam-optimizer" {
		t.Errorf("slug map = %#v", slugToID)
	}
}

func TestBuildEdges(t *testing.T) {
	root := writeGraphWiki(t)
	ontology, _ := LoadOntology(filepath.Join(root, "graph", "ontology.yaml"))
	pages, _ := CollectGraphPages(root)
	_, slugToID := BuildNodes(pages, ontology)
	edges := BuildEdges(pages, slugToID)

	byPredicate := map[string][]*Edge{}
	for _, edge := range edges {
		byPredicate[edge.Predicate] = append(byPredicate[edge.Predicate], edge)
	}
	if len(byPredicate["authored"]) != 1 {
		t.Errorf("authored edges = %#v", byPredicate["authored"])
	} else {
		edge := byPredicate["authored"][0]
		if edge.Subject != "person:diederik-kingma" || edge.Object != "source:adam-paper" {
			t.Errorf("authored edge = %s -> %s", edge.Subject, edge.Object)
		}
		if edge.Evidence != "Kingma and Ba proposed Adam." || edge.Source != "adam-paper" {
			t.Errorf("authored evidence/source = %q %q", edge.Evidence, edge.Source)
		}
		if edge.ExtractionMethod != "explicit_graph_frontmatter" {
			t.Errorf("method = %q", edge.ExtractionMethod)
		}
		if len(edge.ID) != 24 {
			t.Errorf("edge id = %q", edge.ID)
		}
	}
	if len(byPredicate["mentions"]) == 0 {
		t.Errorf("no mentions edges")
	}
	if len(byPredicate["sourced_from"]) == 0 {
		t.Errorf("no sourced_from edges")
	}
	summarizes := byPredicate["summarizes_raw"]
	if len(summarizes) != 1 || summarizes[0].Object != "raw:papers/adam.pdf" {
		t.Errorf("summarizes_raw = %#v", summarizes)
	}
}

func TestExtract(t *testing.T) {
	root := writeGraphWiki(t)
	nodeCount, edgeCount, breakdown, err := Extract(root, filepath.Join(root, "graph"), "", []string{"jsonl", "graphml"})
	if err != nil {
		t.Fatal(err)
	}
	if nodeCount != 4 || edgeCount == 0 {
		t.Fatalf("counts = %d nodes, %d edges", nodeCount, edgeCount)
	}
	if len(breakdown) == 0 || breakdown[0][1] != "4" {
		// mentions: adam-optimizer->diederik, adam-optimizer->adam-paper,
		// adam-paper->adam-optimizer, adam-paper->dropout (4 mentions).
		t.Errorf("breakdown = %v", breakdown)
	}

	// nodes.jsonl parses and is sorted by id.
	raw, err := os.ReadFile(filepath.Join(root, "graph", "nodes.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 4 {
		t.Fatalf("nodes.jsonl lines = %d", len(lines))
	}
	ids := []string{}
	for _, line := range lines {
		var node Node
		if err := json.Unmarshal([]byte(line), &node); err != nil {
			t.Fatalf("bad node json: %v", err)
		}
		ids = append(ids, node.ID)
	}
	for i := 1; i < len(ids); i++ {
		if ids[i-1] > ids[i] {
			t.Errorf("nodes.jsonl not sorted: %v", ids)
		}
	}

	// graph.graphml contains the graph element and predicate data.
	graphml, err := os.ReadFile(filepath.Join(root, "graph", "graph.graphml"))
	if err != nil {
		t.Fatal(err)
	}
	xml := string(graphml)
	for _, want := range []string{
		"<graphml xmlns=\"http://graphml.graphdrawing.org/xmlns\">",
		"<graph id=\"wiki\" edgedefault=\"directed\">",
		"person:diederik-kingma",
		"<data key=\"d_predicate\">authored</data>",
		"<?xml version='1.0' encoding='utf-8'?>",
	} {
		if !strings.Contains(xml, want) {
			t.Errorf("graphml missing %q", want)
		}
	}
}

func TestEdgeIDDeterminism(t *testing.T) {
	a := EdgeID("s", "p", "o", "src", "ev")
	b := EdgeID("s", "p", "o", "src", "ev")
	c := EdgeID("s", "p", "o", "src", "other")
	if a != b {
		t.Errorf("edge ids not deterministic")
	}
	if a == c {
		t.Errorf("edge id collision across different evidence")
	}
	if len(a) != 24 {
		t.Errorf("edge id length = %d", len(a))
	}
}
