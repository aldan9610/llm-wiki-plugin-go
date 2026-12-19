package graph

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// DefaultFormats lists the extract output formats. "sqlite" is accepted
// for command compatibility but the Go port does not embed a SQLite
// writer; `llm-wiki graph query` reads the JSONL artifacts directly.
var DefaultFormats = []string{"jsonl", "sqlite", "graphml"}

// Extract compiles the wiki into graph artifacts and returns the node and
// edge counts plus a per-predicate edge breakdown sorted by (-count,
// predicate), mirroring the summary output of wiki_graph_extract.py.
func Extract(wikiRoot, outDir, ontologyPath string, formats []string) (int, int, [][2]string, error) {
	if outDir == "" {
		outDir = filepath.Join(wikiRoot, "graph")
	}
	if ontologyPath == "" {
		ontologyPath = filepath.Join(wikiRoot, "graph", "ontology.yaml")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return 0, 0, nil, err
	}
	ontology, err := LoadOntology(ontologyPath)
	if err != nil {
		return 0, 0, nil, err
	}
	pages, err := CollectGraphPages(wikiRoot)
	if err != nil {
		return 0, 0, nil, err
	}
	nodes, slugToID := BuildNodes(pages, ontology)
	edges := BuildEdges(pages, slugToID)

	breakdown := map[string]int{}
	for _, edge := range edges {
		breakdown[edge.Predicate]++
	}
	var rows [][2]string
	for predicate, count := range breakdown {
		rows = append(rows, [2]string{predicate, fmt.Sprint(count)})
	}
	sort.Slice(rows, func(i, j int) bool {
		ci, cj := 0, 0
		fmt.Sscanf(rows[i][1], "%d", &ci)
		fmt.Sscanf(rows[j][1], "%d", &cj)
		if ci != cj {
			return ci > cj
		}
		return rows[i][0] < rows[j][0]
	})

	for _, format := range formats {
		switch format {
		case "jsonl":
			if err := WriteJSONL(outDir, nodes, edges); err != nil {
				return 0, 0, nil, err
			}
		case "graphml":
			if err := WriteGraphML(outDir, nodes, edges); err != nil {
				return 0, 0, nil, err
			}
		case "sqlite":
			fmt.Fprintln(os.Stderr, "note: graph.sqlite is not written by the Go port; `llm-wiki graph query` reads nodes.jsonl and edges.jsonl directly")
		default:
			return 0, 0, nil, fmt.Errorf("unknown format %q. Allowed: %v", format, DefaultFormats)
		}
	}
	return len(nodes), len(edges), rows, nil
}

// WriteJSONL writes nodes.jsonl and edges.jsonl, sorted by id.
func WriteJSONL(outDir string, nodes []*Node, edges []*Edge) error {
	sortedNodes := append([]*Node{}, nodes...)
	sortedEdges := append([]*Edge{}, edges...)
	sort.SliceStable(sortedNodes, func(i, j int) bool { return sortedNodes[i].ID < sortedNodes[j].ID })
	sort.SliceStable(sortedEdges, func(i, j int) bool { return sortedEdges[i].ID < sortedEdges[j].ID })

	var b strings.Builder
	for _, node := range sortedNodes {
		data, err := json.Marshal(node)
		if err != nil {
			return err
		}
		b.Write(data)
		b.WriteByte('\n')
	}
	if err := atomicWrite(filepath.Join(outDir, "nodes.jsonl"), b.String()); err != nil {
		return err
	}

	b.Reset()
	for _, edge := range sortedEdges {
		data, err := json.Marshal(edge)
		if err != nil {
			return err
		}
		b.Write(data)
		b.WriteByte('\n')
	}
	return atomicWrite(filepath.Join(outDir, "edges.jsonl"), b.String())
}

// graphmlKeys is the ordered attribute list of the GraphML export.
var graphmlKeys = []struct {
	id, forv, name, typ string
}{
	{"d_title", "node", "title", "string"},
	{"d_node_type", "node", "node_type", "string"},
	{"d_page_type", "node", "page_type", "string"},
	{"d_path", "node", "path", "string"},
	{"d_predicate", "edge", "predicate", "string"},
	{"d_confidence", "edge", "confidence", "string"},
	{"d_status", "edge", "status", "string"},
	{"d_source", "edge", "source", "string"},
}

// WriteGraphML writes graph.graphml, hand-rendered to match the upstream
// ElementTree output (attribute order, indentation, quoting).
func WriteGraphML(outDir string, nodes []*Node, edges []*Edge) error {
	sortedNodes := append([]*Node{}, nodes...)
	sortedEdges := append([]*Edge{}, edges...)
	sort.SliceStable(sortedNodes, func(i, j int) bool { return sortedNodes[i].ID < sortedNodes[j].ID })
	sort.SliceStable(sortedEdges, func(i, j int) bool { return sortedEdges[i].ID < sortedEdges[j].ID })

	var b strings.Builder
	b.WriteString("<?xml version='1.0' encoding='utf-8'?>\n")
	b.WriteString("<graphml xmlns=\"http://graphml.graphdrawing.org/xmlns\">\n")
	for _, key := range graphmlKeys {
		fmt.Fprintf(&b, "  <key id=%q for=%q attr.name=%q attr.type=%q />\n", key.id, key.forv, key.name, key.typ)
	}
	b.WriteString("  <graph id=\"wiki\" edgedefault=\"directed\">\n")
	for _, node := range sortedNodes {
		fmt.Fprintf(&b, "    <node id=%q>\n", xmlEscape(node.ID))
		values := map[string]string{
			"d_title":     node.Title,
			"d_node_type": node.NodeType,
			"d_page_type": node.PageType,
			"d_path":      node.Path,
		}
		for _, key := range graphmlKeys {
			if key.forv != "node" {
				continue
			}
			writeGraphmlData(&b, key.id, values[key.id])
		}
		b.WriteString("    </node>\n")
	}
	for _, edge := range sortedEdges {
		fmt.Fprintf(&b, "    <edge id=%q source=%q target=%q>\n", xmlEscape(edge.ID), xmlEscape(edge.Subject), xmlEscape(edge.Object))
		values := map[string]string{
			"d_predicate":  edge.Predicate,
			"d_confidence": edge.Confidence,
			"d_status":     edge.Status,
			"d_source":     edge.Source,
		}
		for _, key := range graphmlKeys {
			if key.forv != "edge" {
				continue
			}
			writeGraphmlData(&b, key.id, values[key.id])
		}
		b.WriteString("    </edge>\n")
	}
	b.WriteString("  </graph>\n")
	b.WriteString("</graphml>\n")
	return atomicWrite(filepath.Join(outDir, "graph.graphml"), b.String())
}

func writeGraphmlData(b *strings.Builder, key, value string) {
	if value == "" {
		fmt.Fprintf(b, "      <data key=%q />\n", key)
		return
	}
	fmt.Fprintf(b, "      <data key=%q>%s</data>\n", key, xmlEscape(value))
}

// xmlEscape escapes text for XML (attributes are quoted with %q, which
// handles double quotes; the remaining metacharacters are escaped here).
func xmlEscape(s string) string {
	replacer := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
	)
	return replacer.Replace(s)
}

func atomicWrite(path, content string) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
