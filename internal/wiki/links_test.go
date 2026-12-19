package wiki

import "testing"

func TestExtractWikilinks(t *testing.T) {
	body := "See [[kalman-filter]] and [[entities/gpt-4|GPT-4]] plus [[raw/foo.md#section]]."
	got := ExtractWikilinks(body)
	want := []string{"kalman-filter", "entities/gpt-4", "raw/foo.md#section"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("link %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestCleanLinkTarget(t *testing.T) {
	cases := map[string]string{
		"kalman-filter":          "kalman-filter",
		"entities/kalman-filter": "entities/kalman-filter",
		"kalman-filter|KF":       "kalman-filter",
		"kalman-filter#history":  "kalman-filter",
		"entities/kf.md":         "entities/kf",
		`entities\kf`:            "entities/kf",
		"/entities/kf/":          "entities/kf",
		"raw/foo.md":             "raw/foo",
	}
	for link, want := range cases {
		if got := CleanLinkTarget(link); got != want {
			t.Errorf("CleanLinkTarget(%q) = %q, want %q", link, got, want)
		}
	}
}

func TestLinkStem(t *testing.T) {
	cases := map[string]string{
		"kalman-filter":             "kalman-filter",
		"entities/kalman-filter":    "kalman-filter",
		"entities/kalman-filter|KF": "kalman-filter",
		"raw/foo.md":                "foo",
	}
	for link, want := range cases {
		if got := LinkStem(link); got != want {
			t.Errorf("LinkStem(%q) = %q, want %q", link, got, want)
		}
	}
}

func TestResolveLink(t *testing.T) {
	byPath := map[string]string{
		"entities/kalman-filter": "kalman-filter",
		"sources/adam-paper":     "adam-paper",
	}
	bySlug := map[string]bool{"kalman-filter": true, "adam-paper": true}

	// Bare form resolves through the slug index.
	if slug, ok := ResolveLink("kalman-filter", byPath, bySlug); !ok || slug != "kalman-filter" {
		t.Errorf("bare link resolved to (%q, %v)", slug, ok)
	}
	// Path-qualified form resolves through the path index.
	if slug, ok := ResolveLink("entities/kalman-filter", byPath, bySlug); !ok || slug != "kalman-filter" {
		t.Errorf("qualified link resolved to (%q, %v)", slug, ok)
	}
	// A directory prefix is a constraint: [[raw/foo]] must not bind to a
	// page whose stem is foo but which lives elsewhere.
	if _, ok := ResolveLink("raw/kalman-filter", byPath, bySlug); ok {
		t.Errorf("out-of-tree qualified link must not resolve")
	}
	// Unknown bare slug is broken.
	if _, ok := ResolveLink("missing", byPath, bySlug); ok {
		t.Errorf("unknown slug must not resolve")
	}
	// LinkKey preserves unresolved targets.
	if key := LinkKey("raw/missing", byPath, bySlug); key != "raw/missing" {
		t.Errorf("LinkKey = %q", key)
	}
	if key := LinkKey("entities/kalman-filter|alias", byPath, bySlug); key != "kalman-filter" {
		t.Errorf("LinkKey = %q", key)
	}
}
