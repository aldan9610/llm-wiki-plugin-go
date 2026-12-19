package graph

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/aldan9610/llm-wiki-plugin-go/internal/wiki"
)

// GraphPage is one page collected for the graph tools, with typed
// (yamlite) frontmatter like the PyYAML-based upstream scripts.
type GraphPage struct {
	Path    string
	RelPath string
	Slug    string
	Meta    *Map
	Body    string
	Links   []string
}

// ParseGraphFrontmatter extracts typed frontmatter with the upstream
// rules: a missing or non-mapping (or unparseable) block yields an empty
// map, never an error.
func ParseGraphFrontmatter(text string) (*Map, string) {
	loc := wiki.FrontmatterRe.FindStringSubmatchIndex(text)
	if loc == nil {
		return NewMap(), text
	}
	fmText := text[loc[2]:loc[3]]
	body := text[loc[1]:]
	meta, err := UnmarshalMap(fmText)
	if err != nil {
		return NewMap(), body
	}
	return meta, body
}

// CollectGraphPages walks the wiki for the graph tools, using the same
// skip rules as wiki_lint.py (collect_pages in wiki_graph_extract.py).
func CollectGraphPages(wikiRoot string) ([]*GraphPage, error) {
	rels, err := wiki.WalkMarkdown(wikiRoot)
	if err != nil {
		return nil, err
	}
	pages := []*GraphPage{}
	for _, rel := range rels {
		if !wiki.KeepStructuralPage(rel) {
			continue
		}
		raw, rerr := os.ReadFile(filepath.Join(wikiRoot, filepath.FromSlash(rel)))
		if rerr != nil {
			continue
		}
		text := string(raw)
		meta, body := ParseGraphFrontmatter(text)
		pages = append(pages, &GraphPage{
			Path:    filepath.Join(wikiRoot, filepath.FromSlash(rel)),
			RelPath: rel,
			Slug:    wiki.SlugFromRel(rel),
			Meta:    meta,
			Body:    body,
			Links:   wiki.ExtractWikilinks(body),
		})
	}
	sort.SliceStable(pages, func(i, j int) bool { return pages[i].RelPath < pages[j].RelPath })
	return pages, nil
}

// Node is one graph node. Field order is alphabetical so JSON output keeps
// the sort_keys=True layout of the upstream JSONL writer.
type Node struct {
	Aliases   []string `json:"aliases"`
	Canonical bool     `json:"canonical"`
	Created   string   `json:"created"`
	ID        string   `json:"id"`
	Kind      string   `json:"kind"`
	NodeType  string   `json:"node_type"`
	PageType  string   `json:"page_type"`
	Path      string   `json:"path"`
	Slug      string   `json:"slug"`
	Tags      []string `json:"tags"`
	Title     string   `json:"title"`
	Updated   string   `json:"updated"`
}

// Edge is one typed or derived graph edge. Field order is alphabetical,
// matching the upstream sort_keys=True JSONL writer.
type Edge struct {
	Confidence       string         `json:"confidence"`
	Evidence         string         `json:"evidence"`
	Extras           map[string]any `json:"extras"`
	ExtractionMethod string         `json:"extraction_method"`
	ID               string         `json:"id"`
	Object           string         `json:"object"`
	Page             string         `json:"page"`
	Predicate        string         `json:"predicate"`
	Source           string         `json:"source"`
	Status           string         `json:"status"`
	Subject          string         `json:"subject"`
}

// EdgeID hashes the edge identity to 96 bits (24 hex chars), matching the
// upstream truncation choice.
func EdgeID(subject, predicate, object, source, evidence string) string {
	parts := []string{subject, predicate, object, source, evidence}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x1f")))
	return hex.EncodeToString(sum[:])[:24]
}

func makeEdge(subject, predicate, object, source, evidence, confidence, status, method, page string, extras map[string]any) *Edge {
	if extras == nil {
		extras = map[string]any{}
	}
	return &Edge{
		Confidence:       confidence,
		Evidence:         evidence,
		Extras:           extras,
		ExtractionMethod: method,
		ID:               EdgeID(subject, predicate, object, source, evidence),
		Object:           object,
		Page:             page,
		Predicate:        predicate,
		Source:           source,
		Status:           status,
		Subject:          subject,
	}
}

// BuildNodes builds the node list and the slug-to-node-id index. On a
// duplicate node id the first page wins; lint flags the collision.
func BuildNodes(pages []*GraphPage, ontology *Ontology) ([]*Node, map[string]string) {
	nodes := []*Node{}
	slugToID := map[string]string{}
	seen := map[string]bool{}
	for _, p := range pages {
		graphMeta := p.Meta.GetMap("graph")
		if graphMeta == nil {
			graphMeta = NewMap()
		}
		nodeType := DeriveNodeType(p.Meta, ontology)
		if nodeType == "" {
			nodeType = "concept"
		}
		nodeID := DeriveNodeID(p.Meta, p.Slug, ontology)
		if seen[nodeID] {
			continue
		}
		seen[nodeID] = true
		title := p.Slug
		if v := p.Meta.Get("title"); v != nil && ToString(v) != "" {
			title = ToString(v)
		}
		node := &Node{
			ID:        nodeID,
			Slug:      p.Slug,
			Title:     title,
			PageType:  p.Meta.GetStr("type"),
			NodeType:  nodeType,
			Kind:      p.Meta.GetStr("kind"),
			Tags:      StringList(p.Meta.Get("tags")),
			Aliases:   StringList(graphMeta.Get("aliases")),
			Path:      p.RelPath,
			Created:   ToString(p.Meta.Get("created")),
			Updated:   ToString(p.Meta.Get("updated")),
			Canonical: graphMeta.GetBool("canonical"),
		}
		nodes = append(nodes, node)
		slugToID[p.Slug] = nodeID
	}
	return nodes, slugToID
}

var edgeExtraKeys = []string{"valid_from", "valid_to", "notes", "raw_ref", "contradicts", "supersedes"}

// BuildEdges derives the edge list: typed semantic edges from
// graph.relationships, mentions edges from body wikilinks, sourced_from
// from frontmatter sources:, and summarizes_raw from a source page's raw:
// field (build_edges in wiki_graph_extract.py).
func BuildEdges(pages []*GraphPage, slugToID map[string]string) []*Edge {
	edges := []*Edge{}
	seenIDs := map[string]bool{}
	push := func(edge *Edge) {
		if seenIDs[edge.ID] {
			return
		}
		seenIDs[edge.ID] = true
		edges = append(edges, edge)
	}

	// Path index for resolving path-qualified wikilinks (case-sensitive).
	pathToSlug := map[string]string{}
	for _, p := range pages {
		rel := p.RelPath
		if strings.HasSuffix(strings.ToLower(rel), ".md") {
			rel = rel[:len(rel)-3]
		}
		pathToSlug[rel] = p.Slug
	}
	knownSlugs := map[string]bool{}
	for slug := range slugToID {
		knownSlugs[slug] = true
	}

	for _, p := range pages {
		subjectID := slugToID[p.Slug]
		if subjectID == "" {
			continue
		}
		graphMeta := p.Meta.GetMap("graph")
		if graphMeta == nil {
			graphMeta = NewMap()
		}

		// 1. Typed semantic edges from graph.relationships[].
		for _, item := range graphMeta.GetList("relationships") {
			rel, ok := item.(*Map)
			if !ok {
				continue
			}
			object := ToString(rel.Get("object"))
			predicate := ToString(rel.Get("predicate"))
			if object == "" || predicate == "" {
				continue
			}
			extras := map[string]any{}
			for _, key := range edgeExtraKeys {
				if v := rel.Get(key); v != nil {
					extras[key] = v
				}
			}
			push(makeEdge(
				subjectID,
				predicate,
				object,
				ToString(rel.Get("source")),
				ToString(rel.Get("evidence")),
				ToString(rel.Get("confidence")),
				ToString(rel.Get("status")),
				"explicit_graph_frontmatter",
				p.RelPath,
				extras,
			))
		}

		// 2. Mentions edges from body wikilinks.
		seenTargets := map[string]bool{}
		for _, link := range p.Links {
			targetSlug, ok := wiki.ResolveLink(link, pathToSlug, knownSlugs)
			if !ok || targetSlug == p.Slug {
				continue
			}
			targetID := slugToID[targetSlug]
			if targetID == "" || seenTargets[targetID] {
				continue
			}
			seenTargets[targetID] = true
			push(makeEdge(subjectID, "mentions", targetID, "", "", "low", "current", "body_wikilink", p.RelPath, nil))
		}

		// 3. sourced_from edges from frontmatter sources: (skipped on
		// source pages themselves).
		if p.Meta.GetStr("type") != "source" {
			for _, src := range p.Meta.GetList("sources") {
				source := ToString(src)
				sourceID := slugToID[source]
				if sourceID == "" {
					continue
				}
				push(makeEdge(subjectID, "sourced_from", sourceID, source, "", "high", "current", "frontmatter_sources", p.RelPath, nil))
			}
		}

		// 4. summarizes_raw edges from a source page's raw: field. The
		// object is the raw file path string, not a wiki node id.
		if p.Meta.GetStr("type") == "source" {
			if raw := ToString(p.Meta.Get("raw")); raw != "" {
				push(makeEdge(subjectID, "summarizes_raw", "raw:"+raw, "", "", "high", "current", "frontmatter_raw", p.RelPath, nil))
			}
		}
	}
	return edges
}
