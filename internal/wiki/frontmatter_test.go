package wiki

import (
	"reflect"
	"testing"
)

func TestParseFrontmatterInlineList(t *testing.T) {
	text := "---\ntype: concept\ntitle: \"Attention Mechanism\"\ntags: [transformers, nlp]\ncreated: 2026-01-02\n---\n\n# Body\n"
	meta, body, malformed := ParseFrontmatter(text)
	if malformed {
		t.Fatalf("frontmatter reported as malformed")
	}
	if meta.Str("type") != "concept" {
		t.Errorf("type = %q", meta.Str("type"))
	}
	if meta.Str("title") != "Attention Mechanism" {
		t.Errorf("title = %q", meta.Str("title"))
	}
	if !reflect.DeepEqual(meta.List("tags"), []string{"transformers", "nlp"}) {
		t.Errorf("tags = %#v", meta.List("tags"))
	}
	if meta.Str("created") != "2026-01-02" {
		t.Errorf("created = %q", meta.Str("created"))
	}
	if body != "# Body\n" {
		t.Errorf("body = %q", body)
	}
}

func TestParseFrontmatterBlockList(t *testing.T) {
	text := "---\ntype: source\ntitle: Paper\nsources:\n  - adam-paper\n  - \"dropout-paper\"\nraw: papers/adam.md\n---\nBody here.\n"
	meta, body, _ := ParseFrontmatter(text)
	if got := meta.List("sources"); !reflect.DeepEqual(got, []string{"adam-paper", "dropout-paper"}) {
		t.Errorf("sources = %#v", got)
	}
	if meta.Str("raw") != "papers/adam.md" {
		t.Errorf("raw = %q", meta.Str("raw"))
	}
	if body != "Body here.\n" {
		t.Errorf("body = %q", body)
	}
}

func TestParseFrontmatterEmptyValueStartsBlockList(t *testing.T) {
	text := "---\ntags:\n  - a\nlinks:\n  - b\n---\nx\n"
	meta, _, _ := ParseFrontmatter(text)
	if got := meta.List("tags"); !reflect.DeepEqual(got, []string{"a"}) {
		t.Errorf("tags = %#v", got)
	}
	if got := meta.List("links"); !reflect.DeepEqual(got, []string{"b"}) {
		t.Errorf("links = %#v", got)
	}
}

func TestParseFrontmatterMissing(t *testing.T) {
	meta, body, malformed := ParseFrontmatter("No frontmatter here.\n")
	if len(meta) != 0 || body != "No frontmatter here.\n" || malformed {
		t.Errorf("unexpected results: %#v %q %v", meta, body, malformed)
	}
}

func TestParseFrontmatterMalformed(t *testing.T) {
	// The text starts with --- but never closes the block.
	_, body, malformed := ParseFrontmatter("---\ntype: broken\n")
	if !malformed {
		t.Errorf("expected malformed frontmatter")
	}
	if body != "---\ntype: broken\n" {
		t.Errorf("malformed frontmatter must return the original text as body, got %q", body)
	}
	// An empty block (--- immediately followed by ---) does not match the
	// delimiter pattern either, matching the Python regex.
	_, _, malformed = ParseFrontmatter("---\n---\n")
	if !malformed {
		t.Errorf("empty frontmatter block must be malformed")
	}
}

func TestTokenize(t *testing.T) {
	got := Tokenize("The Kalman-Filter, 2nd edition!")
	want := []string{"the", "kalman", "filter", "2nd", "edition"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Tokenize = %#v, want %#v", got, want)
	}
}
