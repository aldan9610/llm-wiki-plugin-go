package graph

import (
	"reflect"
	"testing"
)

func TestYamliteNestedMapsAndOrder(t *testing.T) {
	doc := `# comment
node_types:
  person:
    maps_from:
      type: entity
      kind: person
  concept:
    maps_from:
      type: concept
predicates:
  founded:
    subject_types: [person]
    object_types: [company, organization]
    requires_evidence: true
  mentions:
    subject_types: ["*"]
    requires_evidence: false
`
	m, err := UnmarshalMap(doc)
	if err != nil {
		t.Fatal(err)
	}
	nodeTypes := m.GetMap("node_types")
	if !reflect.DeepEqual(nodeTypes.Keys(), []string{"person", "concept"}) {
		t.Errorf("node_types order = %v", nodeTypes.Keys())
	}
	if got := nodeTypes.GetMap("person").GetMap("maps_from").GetStr("kind"); got != "person" {
		t.Errorf("nested value = %q", got)
	}
	founded := m.GetMap("predicates").GetMap("founded")
	if !reflect.DeepEqual(StringList(founded.Get("object_types")), []string{"company", "organization"}) {
		t.Errorf("object_types = %#v", founded.Get("object_types"))
	}
	if founded.GetBool("requires_evidence") != true {
		t.Errorf("requires_evidence not a bool: %#v", founded.Get("requires_evidence"))
	}
	if m.GetMap("predicates").GetMap("mentions").GetBool("requires_evidence") != false {
		t.Errorf("false bool failed")
	}
}

func TestYamliteBlockScalars(t *testing.T) {
	doc := "description: |\n  Line one.\n  Line two.\nother: >-\n  folded one\n  folded two\n"
	m, err := UnmarshalMap(doc)
	if err != nil {
		t.Fatal(err)
	}
	if got := m.GetStr("description"); got != "Line one.\nLine two.\n" {
		t.Errorf("literal block = %q", got)
	}
	if got := m.GetStr("other"); got != "folded one folded two" {
		t.Errorf("folded block = %q", got)
	}
}

func TestYamliteListItems(t *testing.T) {
	doc := "tags:\n  - a\n  - b\nnumbers: [1, 2, 3]\nempty:\n"
	m, err := UnmarshalMap(doc)
	if err != nil {
		t.Fatal(err)
	}
	if got := StringList(m.Get("tags")); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("tags = %#v", got)
	}
	numbers := m.Get("numbers").([]any)
	if numbers[0] != int64(1) || numbers[2] != int64(3) {
		t.Errorf("numbers = %#v", numbers)
	}
	if m.Get("empty") != nil {
		t.Errorf("empty key = %#v", m.Get("empty"))
	}
}

func TestYamliteFrontmatterGraph(t *testing.T) {
	doc := `type: entity
kind: person
title: Diederik Kingma
tags: [optimization]
sources:
  - adam-paper
graph:
  node_id: person:kingma
  canonical: true
  aliases:
    - Kingma
  relationships:
    - predicate: authored
      object: paper:adam
      source: adam-paper
      evidence: "Kingma and Ba (2014) proposed Adam."
      confidence: high
      status: current
`
	m, err := UnmarshalMap(doc)
	if err != nil {
		t.Fatal(err)
	}
	graph := m.GetMap("graph")
	if graph.GetStr("node_id") != "person:kingma" {
		t.Errorf("node_id = %q", graph.GetStr("node_id"))
	}
	if graph.GetBool("canonical") != true {
		t.Errorf("canonical not parsed as bool")
	}
	if !reflect.DeepEqual(StringList(graph.Get("aliases")), []string{"Kingma"}) {
		t.Errorf("aliases = %#v", graph.Get("aliases"))
	}
	rels := graph.GetList("relationships")
	if len(rels) != 1 {
		t.Fatalf("relationships = %#v", rels)
	}
	rel := rels[0].(*Map)
	if rel.GetStr("predicate") != "authored" {
		t.Errorf("predicate = %q", rel.GetStr("predicate"))
	}
	if rel.GetStr("evidence") != "Kingma and Ba (2014) proposed Adam." {
		t.Errorf("quoted evidence = %q", rel.GetStr("evidence"))
	}
	if !reflect.DeepEqual(StringList(m.Get("sources")), []string{"adam-paper"}) {
		t.Errorf("sources = %#v", m.Get("sources"))
	}
}

func TestYamliteCommentsAndTrailingValues(t *testing.T) {
	doc := "type: entity # inline comment\nquoted: \"has # inside\"\n"
	m, err := UnmarshalMap(doc)
	if err != nil {
		t.Fatal(err)
	}
	if m.GetStr("type") != "entity" {
		t.Errorf("type = %q", m.GetStr("type"))
	}
	if m.GetStr("quoted") != "has # inside" {
		t.Errorf("quoted = %q", m.GetStr("quoted"))
	}
}

func TestYamliteRootNotMap(t *testing.T) {
	if _, err := UnmarshalMap("- a\n- b\n"); err == nil {
		t.Errorf("list root must error")
	}
}

func TestYamliteEmpty(t *testing.T) {
	m, err := UnmarshalMap("\n# only comments\n")
	if err != nil {
		t.Fatal(err)
	}
	if m.Len() != 0 {
		t.Errorf("expected empty map")
	}
}

// Len returns the number of keys.
func (m *Map) Len() int {
	if m == nil {
		return 0
	}
	return len(m.keys)
}
