package graph

import (
	"fmt"
	"os"
)

// Ontology declares the node types and predicates the compiled graph layer
// recognises (wiki/graph/ontology.yaml).
type Ontology struct {
	NodeTypes  *Map
	Predicates *Map
}

// LoadOntology reads the ontology file. A missing file yields an empty
// ontology (the pre-graph state); a parse error is fatal, like upstream.
func LoadOntology(path string) (*Ontology, error) {
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return &Ontology{NodeTypes: NewMap(), Predicates: NewMap()}, nil
		}
		return nil, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	m, err := UnmarshalMap(string(raw))
	if err != nil {
		return nil, fmt.Errorf("ontology parse error (%s): %w", path, err)
	}
	ontology := &Ontology{NodeTypes: NewMap(), Predicates: NewMap()}
	if nodeTypes := m.GetMap("node_types"); nodeTypes != nil {
		ontology.NodeTypes = nodeTypes
	}
	if predicates := m.GetMap("predicates"); predicates != nil {
		ontology.Predicates = predicates
	}
	return ontology, nil
}

// PredicateDef returns the definition of a predicate, or nil.
func (o *Ontology) PredicateDef(predicate string) *Map {
	if o == nil {
		return nil
	}
	def := o.Predicates.GetMap(predicate)
	if def == nil {
		// A predicate declared as a bare key (null value) still exists.
		if o.Predicates.Has(predicate) {
			return NewMap()
		}
	}
	return def
}

// HasPredicate reports whether the ontology declares a predicate.
func (o *Ontology) HasPredicate(predicate string) bool {
	if o == nil {
		return false
	}
	return o.Predicates.Has(predicate)
}

// DeriveNodeType maps a page's frontmatter to a node type using
// node_types[*].maps_from: an (type, kind) match wins over a type-only
// match, in file order. An explicit graph.node_type always wins. Returns
// "" when nothing matches (derive_node_type in wiki_graph_extract.py).
func DeriveNodeType(meta *Map, ontology *Ontology) string {
	if meta == nil {
		return ""
	}
	pageType := meta.GetStr("type")
	pageKind := meta.GetStr("kind")
	if graphMeta := meta.GetMap("graph"); graphMeta != nil {
		if explicit := graphMeta.GetStr("node_type"); explicit != "" {
			return explicit
		}
	}
	typeKindMatch := ""
	typeOnlyMatch := ""
	for _, ntName := range ontology.NodeTypes.Keys() {
		maps := NewMap()
		if def := ontology.NodeTypes.GetMap(ntName); def != nil {
			if m := def.GetMap("maps_from"); m != nil {
				maps = m
			}
		}
		mType := maps.GetStr("type")
		mKind := maps.GetStr("kind")
		if mType != "" && mType == pageType {
			if mKind != "" && mKind == pageKind {
				typeKindMatch = ntName
				break
			}
			if mKind == "" && typeOnlyMatch == "" {
				typeOnlyMatch = ntName
			}
		}
	}
	if typeKindMatch != "" {
		return typeKindMatch
	}
	return typeOnlyMatch
}

// DeriveNodeID returns the node id for a page: an explicit graph.node_id
// or node_type:slug (derive_node_id in wiki_graph_lint.py).
func DeriveNodeID(meta *Map, slug string, ontology *Ontology) string {
	if meta != nil {
		if graphMeta := meta.GetMap("graph"); graphMeta != nil {
			if explicit := graphMeta.Get("node_id"); explicit != nil {
				return ToString(explicit)
			}
		}
	}
	nodeType := DeriveNodeType(meta, ontology)
	if nodeType == "" {
		nodeType = "concept"
	}
	return nodeType + ":" + slug
}

// TypesMatch reports whether actual is allowed by the ontology's type list.
func TypesMatch(allowed []string, actual string) bool {
	if len(allowed) == 0 {
		return true
	}
	for _, candidate := range allowed {
		if candidate == "*" || candidate == actual {
			return true
		}
	}
	return false
}

// AllowedTypes reads a subject_types/object_types list from a predicate
// definition.
func AllowedTypes(def *Map, key string) []string {
	if def == nil {
		return nil
	}
	return StringList(def.Get(key))
}

// RequiresEvidence reads requires_evidence (default true).
func RequiresEvidence(def *Map) bool {
	if def == nil || !def.Has("requires_evidence") {
		return true
	}
	return def.GetBool("requires_evidence")
}
