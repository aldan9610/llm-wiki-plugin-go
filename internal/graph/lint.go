package graph

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"
)

// Graph lint constants (wiki_graph_lint.py).
var (
	AllowedConfidence  = map[string]bool{"high": true, "medium": true, "low": true}
	AllowedStatus      = map[string]bool{"current": true, "historical": true, "proposed": true, "disputed": true, "superseded": true}
	ImplicitPredicates = map[string]bool{"mentions": true, "sourced_from": true, "summarizes_raw": true}
)

// RelFinding is the common "here" block of relationship findings. Predicate
// and object keep their raw (possibly null) values like upstream.
type RelFinding struct {
	Page      string `json:"page"`
	Predicate any    `json:"predicate"`
	Object    any    `json:"object"`
	Index     int    `json:"index"`
}

type NodeIDFinding struct {
	NodeID string   `json:"node_id"`
	Paths  []string `json:"paths"`
}

type SubjectMismatchFinding struct {
	RelFinding
	Subject     string   `json:"subject"`
	SubjectType any      `json:"subject_type"`
	Allowed     []string `json:"allowed"`
}

type ObjectMismatchFinding struct {
	RelFinding
	ObjectType any      `json:"object_type"`
	Allowed    []string `json:"allowed"`
}

type SourceRefFinding struct {
	RelFinding
	Source any `json:"source"`
}

type ValueFinding struct {
	RelFinding
	Confidence any `json:"confidence"`
}

type StatusFinding struct {
	RelFinding
	Status any `json:"status"`
}

type RefFinding struct {
	RelFinding
	Contradicts any `json:"contradicts"`
}

type SupersedesFinding struct {
	RelFinding
	Supersedes any `json:"supersedes"`
}

type AliasCollisionFinding struct {
	Alias  string   `json:"alias"`
	Owners []string `json:"owners"`
}

type OrphanTypedNodeFinding struct {
	NodeID string `json:"node_id"`
	Path   string `json:"path"`
}

type GraphLintSummary struct {
	PagesScanned        int `json:"pages_scanned"`
	Nodes               int `json:"nodes"`
	DuplicateNodeIDs    int `json:"duplicate_node_ids"`
	UnknownPredicates   int `json:"unknown_predicates"`
	BrokenObjectRefs    int `json:"broken_object_refs"`
	SubjectTypeMismatch int `json:"subject_type_mismatch"`
	ObjectTypeMismatch  int `json:"object_type_mismatch"`
	MissingEvidence     int `json:"missing_evidence"`
	MissingSourceField  int `json:"missing_source_field"`
	BrokenSourceRefs    int `json:"broken_source_refs"`
	InvalidConfidence   int `json:"invalid_confidence"`
	InvalidStatus       int `json:"invalid_status"`
	DuplicateCanonical  int `json:"duplicate_canonical"`
	AliasCollisions     int `json:"alias_collisions"`
	BrokenContradicts   int `json:"broken_contradicts"`
	BrokenSupersedes    int `json:"broken_supersedes"`
	OrphanTypedNodes    int `json:"orphan_typed_nodes"`
}

// GraphFindings keeps the upstream key order.
type GraphFindings struct {
	DuplicateNodeIDs    []NodeIDFinding          `json:"duplicate_node_ids"`
	UnknownPredicates   []RelFinding             `json:"unknown_predicates"`
	BrokenObjectRefs    []RelFinding             `json:"broken_object_refs"`
	SubjectTypeMismatch []SubjectMismatchFinding `json:"subject_type_mismatch"`
	ObjectTypeMismatch  []ObjectMismatchFinding  `json:"object_type_mismatch"`
	MissingEvidence     []RelFinding             `json:"missing_evidence"`
	MissingSourceField  []RelFinding             `json:"missing_source_field"`
	BrokenSourceRefs    []SourceRefFinding       `json:"broken_source_refs"`
	InvalidConfidence   []ValueFinding           `json:"invalid_confidence"`
	InvalidStatus       []StatusFinding          `json:"invalid_status"`
	DuplicateCanonical  []NodeIDFinding          `json:"duplicate_canonical"`
	AliasCollisions     []AliasCollisionFinding  `json:"alias_collisions"`
	BrokenContradicts   []RefFinding             `json:"broken_contradicts"`
	BrokenSupersedes    []SupersedesFinding      `json:"broken_supersedes"`
	OrphanTypedNodes    []OrphanTypedNodeFinding `json:"orphan_typed_nodes"`
	Summary             GraphLintSummary         `json:"summary"`
}

// NewGraphFindings initializes every list so JSON output uses [] not null.
func NewGraphFindings() GraphFindings {
	return GraphFindings{
		DuplicateNodeIDs:    []NodeIDFinding{},
		UnknownPredicates:   []RelFinding{},
		BrokenObjectRefs:    []RelFinding{},
		SubjectTypeMismatch: []SubjectMismatchFinding{},
		ObjectTypeMismatch:  []ObjectMismatchFinding{},
		MissingEvidence:     []RelFinding{},
		MissingSourceField:  []RelFinding{},
		BrokenSourceRefs:    []SourceRefFinding{},
		InvalidConfidence:   []ValueFinding{},
		InvalidStatus:       []StatusFinding{},
		DuplicateCanonical:  []NodeIDFinding{},
		AliasCollisions:     []AliasCollisionFinding{},
		BrokenContradicts:   []RefFinding{},
		BrokenSupersedes:    []SupersedesFinding{},
		OrphanTypedNodes:    []OrphanTypedNodeFinding{},
	}
}

// lintNode is the lint-time node index entry.
type lintNode struct {
	id        string
	nodeType  string
	relPath   string
	slug      string
	pageType  string
	canonical bool
	aliases   []string
	graph     *Map
}

// GraphLint validates typed graph metadata against the ontology. It
// reports only, never edits (lint in wiki_graph_lint.py).
func GraphLint(pages []*GraphPage, ontology *Ontology) GraphFindings {
	findings := NewGraphFindings()

	// Node index; first occurrence wins, collisions are recorded.
	nodeByID := map[string]*lintNode{}
	duplicates := map[string][]string{}
	var nodeOrder []string
	for _, p := range pages {
		nid := DeriveNodeID(p.Meta, p.Slug, ontology)
		if existing, ok := nodeByID[nid]; ok {
			duplicates[nid] = append(duplicates[nid], p.RelPath, existing.relPath)
			continue
		}
		nodeType := DeriveNodeType(p.Meta, ontology)
		if nodeType == "" {
			nodeType = "concept"
		}
		graphMeta := p.Meta.GetMap("graph")
		if graphMeta == nil {
			graphMeta = NewMap()
		}
		nodeByID[nid] = &lintNode{
			id:        nid,
			nodeType:  nodeType,
			relPath:   p.RelPath,
			slug:      p.Slug,
			pageType:  p.Meta.GetStr("type"),
			canonical: graphMeta.GetBool("canonical"),
			aliases:   StringList(graphMeta.Get("aliases")),
			graph:     graphMeta,
		}
		nodeOrder = append(nodeOrder, nid)
	}
	for nid, paths := range duplicates {
		findings.DuplicateNodeIDs = append(findings.DuplicateNodeIDs, NodeIDFinding{NodeID: nid, Paths: sortedUnique(paths)})
	}
	sort.Slice(findings.DuplicateNodeIDs, func(i, j int) bool { return findings.DuplicateNodeIDs[i].NodeID < findings.DuplicateNodeIDs[j].NodeID })

	// Source pages by slug — used to validate `source:` refs on edges.
	sourceSlugs := map[string]bool{}
	for _, p := range pages {
		if p.Meta.GetStr("type") == "source" {
			sourceSlugs[p.Slug] = true
		}
	}

	// Aliases and canonical duplicates.
	aliasToOwners := map[string]map[string]bool{}
	aliasOrder := []string{}
	canonicalByID := map[string][]string{}
	for _, nid := range nodeOrder {
		n := nodeByID[nid]
		if n.canonical {
			canonicalByID[nid] = append(canonicalByID[nid], n.relPath)
		}
		for _, alias := range n.aliases {
			if aliasToOwners[alias] == nil {
				aliasToOwners[alias] = map[string]bool{}
				aliasOrder = append(aliasOrder, alias)
			}
			aliasToOwners[alias][nid] = true
		}
	}
	for nid, paths := range canonicalByID {
		if len(paths) > 1 {
			findings.DuplicateCanonical = append(findings.DuplicateCanonical, NodeIDFinding{NodeID: nid, Paths: paths})
		}
	}
	sort.Slice(findings.DuplicateCanonical, func(i, j int) bool {
		return findings.DuplicateCanonical[i].NodeID < findings.DuplicateCanonical[j].NodeID
	})
	for _, alias := range aliasOrder {
		owners := aliasToOwners[alias]
		if len(owners) > 1 {
			list := make([]string, 0, len(owners))
			for owner := range owners {
				list = append(list, owner)
			}
			sort.Strings(list)
			findings.AliasCollisions = append(findings.AliasCollisions, AliasCollisionFinding{Alias: alias, Owners: list})
		}
	}
	sort.Slice(findings.AliasCollisions, func(i, j int) bool { return findings.AliasCollisions[i].Alias < findings.AliasCollisions[j].Alias })

	// Walk relationships.
	for _, p := range pages {
		graphMeta := p.Meta.GetMap("graph")
		if graphMeta == nil {
			continue
		}
		subjectID := DeriveNodeID(p.Meta, p.Slug, ontology)
		var subjectType any
		if n, ok := nodeByID[subjectID]; ok {
			subjectType = n.nodeType
		}
		for idx, item := range graphMeta.GetList("relationships") {
			rel, ok := item.(*Map)
			if !ok {
				continue
			}
			predicate := rel.Get("predicate")
			object := rel.Get("object")
			here := RelFinding{Page: p.RelPath, Predicate: predicate, Object: object, Index: idx}

			predicateStr := ToString(predicate)
			if predicate == nil || predicateStr == "" || !ontology.HasPredicate(predicateStr) {
				findings.UnknownPredicates = append(findings.UnknownPredicates, here)
				continue
			}
			pdef := ontology.PredicateDef(predicateStr)

			// Object resolution: string-literal objects only for wildcard
			// object types (e.g. summarizes_raw).
			objectTypes := AllowedTypes(pdef, "object_types")
			allowsWildcard := false
			for _, t := range objectTypes {
				if t == "*" {
					allowsWildcard = true
				}
			}
			objectStr := ToString(object)
			_, objectKnown := nodeByID[objectStr]
			if objectStr != "" && !objectKnown && !allowsWildcard {
				findings.BrokenObjectRefs = append(findings.BrokenObjectRefs, here)
			}

			subjectTypeStr := ""
			if s, ok := subjectType.(string); ok {
				subjectTypeStr = s
			}
			if !TypesMatch(AllowedTypes(pdef, "subject_types"), subjectTypeStr) {
				findings.SubjectTypeMismatch = append(findings.SubjectTypeMismatch, SubjectMismatchFinding{
					RelFinding: here, Subject: subjectID, SubjectType: subjectType, Allowed: AllowedTypes(pdef, "subject_types"),
				})
			}
			if objectKnown {
				objType := nodeByID[objectStr].nodeType
				if !TypesMatch(objectTypes, objType) {
					findings.ObjectTypeMismatch = append(findings.ObjectTypeMismatch, ObjectMismatchFinding{
						RelFinding: here, ObjectType: objType, Allowed: objectTypes,
					})
				}
			}

			if RequiresEvidence(pdef) {
				if isFalsy(rel.Get("evidence")) {
					findings.MissingEvidence = append(findings.MissingEvidence, here)
				}
				if isFalsy(rel.Get("source")) {
					findings.MissingSourceField = append(findings.MissingSourceField, here)
				}
			}

			if src := rel.Get("source"); !isFalsy(src) && !sourceSlugs[ToString(src)] {
				findings.BrokenSourceRefs = append(findings.BrokenSourceRefs, SourceRefFinding{RelFinding: here, Source: src})
			}
			if confidence := rel.Get("confidence"); !isFalsy(confidence) && !AllowedConfidence[ToString(confidence)] {
				findings.InvalidConfidence = append(findings.InvalidConfidence, ValueFinding{RelFinding: here, Confidence: confidence})
			}
			if status := rel.Get("status"); !isFalsy(status) && !AllowedStatus[ToString(status)] {
				findings.InvalidStatus = append(findings.InvalidStatus, StatusFinding{RelFinding: here, Status: status})
			}
			if ref := rel.Get("contradicts"); !isFalsy(ref) {
				refStr := ToString(ref)
				if _, isNode := nodeByID[refStr]; !isNode && !sourceSlugs[refStr] {
					findings.BrokenContradicts = append(findings.BrokenContradicts, RefFinding{RelFinding: here, Contradicts: ref})
				}
			}
			if ref := rel.Get("supersedes"); !isFalsy(ref) {
				refStr := ToString(ref)
				if _, isNode := nodeByID[refStr]; !isNode && !sourceSlugs[refStr] {
					findings.BrokenSupersedes = append(findings.BrokenSupersedes, SupersedesFinding{RelFinding: here, Supersedes: ref})
				}
			}
		}
	}

	// Orphan typed nodes: pages with graph: frontmatter but no typed edge
	// touching them after extraction. Source nodes are exempt.
	slugToID := map[string]string{}
	for _, n := range nodeByID {
		slugToID[n.slug] = n.id
	}
	extractedEdges := BuildEdges(pages, slugToID)
	typedRefs := map[string]bool{}
	for _, edge := range extractedEdges {
		if ImplicitPredicates[edge.Predicate] {
			continue
		}
		typedRefs[edge.Subject] = true
		if _, ok := nodeByID[edge.Object]; ok {
			typedRefs[edge.Object] = true
		}
	}
	for _, nid := range nodeOrder {
		n := nodeByID[nid]
		if n.nodeType == "source" {
			continue
		}
		if n.graph == nil || n.graph.Len() == 0 {
			continue
		}
		if typedRefs[nid] {
			continue
		}
		findings.OrphanTypedNodes = append(findings.OrphanTypedNodes, OrphanTypedNodeFinding{NodeID: nid, Path: n.relPath})
	}

	findings.Summary = GraphLintSummary{
		PagesScanned:        len(pages),
		Nodes:               len(nodeByID),
		DuplicateNodeIDs:    len(findings.DuplicateNodeIDs),
		UnknownPredicates:   len(findings.UnknownPredicates),
		BrokenObjectRefs:    len(findings.BrokenObjectRefs),
		SubjectTypeMismatch: len(findings.SubjectTypeMismatch),
		ObjectTypeMismatch:  len(findings.ObjectTypeMismatch),
		MissingEvidence:     len(findings.MissingEvidence),
		MissingSourceField:  len(findings.MissingSourceField),
		BrokenSourceRefs:    len(findings.BrokenSourceRefs),
		InvalidConfidence:   len(findings.InvalidConfidence),
		InvalidStatus:       len(findings.InvalidStatus),
		DuplicateCanonical:  len(findings.DuplicateCanonical),
		AliasCollisions:     len(findings.AliasCollisions),
		BrokenContradicts:   len(findings.BrokenContradicts),
		BrokenSupersedes:    len(findings.BrokenSupersedes),
		OrphanTypedNodes:    len(findings.OrphanTypedNodes),
	}
	return findings
}

func isFalsy(v any) bool {
	switch value := v.(type) {
	case nil:
		return true
	case string:
		return value == ""
	case bool:
		return !value
	case int64:
		return value == 0
	case float64:
		return value == 0
	case []any:
		return len(value) == 0
	}
	return false
}

func sortedUnique(paths []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range paths {
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// pythonRepr renders a value like Python's repr() for lint messages.
func pythonRepr(v any) string {
	switch value := v.(type) {
	case nil:
		return "None"
	case string:
		return "'" + value + "'"
	default:
		return ToString(v)
	}
}

// pythonList renders a string slice like Python's list repr.
func pythonList(items []string) string {
	quoted := make([]string, 0, len(items))
	for _, item := range items {
		quoted = append(quoted, "'"+item+"'")
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

// RenderGraphLintText renders the human-readable graph lint report.
func RenderGraphLintText(findings GraphFindings) string {
	var out strings.Builder
	s := findings.Summary
	out.WriteString(strings.Repeat("=", 60) + "\n")
	out.WriteString("Wiki Graph Lint Report\n")
	out.WriteString(strings.Repeat("=", 60) + "\n")
	fmt.Fprintf(&out, "Pages scanned: %d    Nodes: %d\n", s.PagesScanned, s.Nodes)
	out.WriteString("\n")

	type section struct {
		label string
		lines []string
	}
	rel := func(f RelFinding) string {
		return fmt.Sprintf("%s#rel[%d]", f.Page, f.Index)
	}
	sections := []section{
		{"Duplicate node ids", formatAll(findings.DuplicateNodeIDs, func(f NodeIDFinding) string {
			return fmt.Sprintf("  - %s: %s", f.NodeID, strings.Join(f.Paths, ", "))
		})},
		{"Unknown predicates (not in ontology)", formatAll(findings.UnknownPredicates, func(f RelFinding) string {
			return fmt.Sprintf("  - %s  predicate=%s", rel(f), pythonRepr(f.Predicate))
		})},
		{"Broken object references", formatAll(findings.BrokenObjectRefs, func(f RelFinding) string {
			return fmt.Sprintf("  - %s  %s → %s", rel(f), ToString(f.Predicate), pythonRepr(f.Object))
		})},
		{"Subject type does not match ontology", formatAll(findings.SubjectTypeMismatch, func(f SubjectMismatchFinding) string {
			return fmt.Sprintf("  - %s  %s: subject=%s (allowed: %s)", rel(f.RelFinding), ToString(f.Predicate), ToString(f.SubjectType), pythonList(f.Allowed))
		})},
		{"Object type does not match ontology", formatAll(findings.ObjectTypeMismatch, func(f ObjectMismatchFinding) string {
			return fmt.Sprintf("  - %s  %s: object=%s (allowed: %s)", rel(f.RelFinding), ToString(f.Predicate), ToString(f.ObjectType), pythonList(f.Allowed))
		})},
		{"Missing evidence on typed edge", formatAll(findings.MissingEvidence, func(f RelFinding) string {
			return fmt.Sprintf("  - %s  %s → %s", rel(f), ToString(f.Predicate), ToString(f.Object))
		})},
		{"Missing source on typed edge", formatAll(findings.MissingSourceField, func(f RelFinding) string {
			return fmt.Sprintf("  - %s  %s → %s", rel(f), ToString(f.Predicate), ToString(f.Object))
		})},
		{"source: does not match any source page", formatAll(findings.BrokenSourceRefs, func(f SourceRefFinding) string {
			return fmt.Sprintf("  - %s  source=%s", rel(f.RelFinding), pythonRepr(f.Source))
		})},
		{"Invalid confidence value", formatAll(findings.InvalidConfidence, func(f ValueFinding) string {
			return fmt.Sprintf("  - %s  confidence=%s", rel(f.RelFinding), pythonRepr(f.Confidence))
		})},
		{"Invalid status value", formatAll(findings.InvalidStatus, func(f StatusFinding) string {
			return fmt.Sprintf("  - %s  status=%s", rel(f.RelFinding), pythonRepr(f.Status))
		})},
		{"Duplicate canonical nodes", formatAll(findings.DuplicateCanonical, func(f NodeIDFinding) string {
			return fmt.Sprintf("  - %s: %s", f.NodeID, strings.Join(f.Paths, ", "))
		})},
		{"Alias used by multiple canonical nodes", formatAll(findings.AliasCollisions, func(f AliasCollisionFinding) string {
			return fmt.Sprintf("  - %s: %s", pythonRepr(f.Alias), strings.Join(f.Owners, ", "))
		})},
		{"Broken contradicts reference", formatAll(findings.BrokenContradicts, func(f RefFinding) string {
			return fmt.Sprintf("  - %s  contradicts=%s", rel(f.RelFinding), ToString(f.Contradicts))
		})},
		{"Broken supersedes reference", formatAll(findings.BrokenSupersedes, func(f SupersedesFinding) string {
			return fmt.Sprintf("  - %s  supersedes=%s", rel(f.RelFinding), ToString(f.Supersedes))
		})},
		{"Orphan typed nodes (no inbound or outbound typed edges)", formatAll(findings.OrphanTypedNodes, func(f OrphanTypedNodeFinding) string {
			return fmt.Sprintf("  - %s  (%s)", f.NodeID, f.Path)
		})},
	}

	healthy := true
	for _, section := range sections {
		if len(section.lines) == 0 {
			continue
		}
		healthy = false
		fmt.Fprintf(&out, "%s (%d):\n", section.label, len(section.lines))
		for i, line := range section.lines {
			if i >= 50 {
				fmt.Fprintf(&out, "  ... and %d more\n", len(section.lines)-50)
				break
			}
			out.WriteString(line + "\n")
		}
		out.WriteString("\n")
	}
	if healthy {
		out.WriteString("No graph issues found.\n")
	}
	return out.String()
}

func formatAll[T any](items []T, format func(T) string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, format(item))
	}
	return out
}

// GraphLintCommand runs the graph lint over a wiki directory.
func GraphLintCommand(wikiRoot, ontologyPath string, jsonOut bool, out io.Writer) error {
	if ontologyPath == "" {
		ontologyPath = filepath.Join(wikiRoot, "graph", "ontology.yaml")
	}
	ontology, err := LoadOntology(ontologyPath)
	if err != nil {
		return err
	}
	pages, err := CollectGraphPages(wikiRoot)
	if err != nil {
		return err
	}
	findings := GraphLint(pages, ontology)
	if jsonOut {
		data, err := json.MarshalIndent(findings, "", "  ")
		if err != nil {
			return err
		}
		out.Write(data)
		out.Write([]byte("\n"))
		return nil
	}
	fmt.Fprint(out, RenderGraphLintText(findings))
	return nil
}
