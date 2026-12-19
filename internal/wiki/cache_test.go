package wiki

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseCacheRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "search-index.json")
	files := map[string]CacheEntry{
		"concepts/a.md": {
			Sha256: "abc",
			Meta:   Meta{"type": "concept", "tags": []string{"x", "y"}},
			Links:  []string{"b"},
			Sections: []CacheSection{
				{HeadingPath: []string{"Head"}, Level: 1, Text: "\nbody\n"},
			},
		},
	}
	if err := WriteParseCache(path, files); err != nil {
		t.Fatal(err)
	}
	loaded, warnings := LoadParseCache(path)
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", warnings)
	}
	entry, ok := loaded["concepts/a.md"]
	if !ok {
		t.Fatalf("entry missing")
	}
	if entry.Meta.Str("type") != "concept" {
		t.Errorf("type = %q", entry.Meta.Str("type"))
	}
	if len(entry.Meta.List("tags")) != 2 {
		t.Errorf("tags = %#v", entry.Meta["tags"])
	}
	if len(entry.Sections) != 1 || entry.Sections[0].HeadingPath[0] != "Head" {
		t.Errorf("sections = %#v", entry.Sections)
	}
}

func TestParseCacheRebuildWarnings(t *testing.T) {
	dir := t.TempDir()

	// Missing file.
	if _, warnings := LoadParseCache(filepath.Join(dir, "none.json")); len(warnings) == 0 {
		t.Errorf("missing file must warn")
	}

	// Broken JSON.
	broken := filepath.Join(dir, "broken.json")
	os.WriteFile(broken, []byte("{not json"), 0o644)
	if _, warnings := LoadParseCache(broken); len(warnings) == 0 {
		t.Errorf("broken JSON must warn")
	}

	// Unsupported schema.
	old := filepath.Join(dir, "old.json")
	os.WriteFile(old, []byte(`{"schema": 99, "files": {}}`), 0o644)
	if _, warnings := LoadParseCache(old); len(warnings) == 0 {
		t.Errorf("old schema must warn")
	}

	// Invalid entry (no meta object).
	bad := filepath.Join(dir, "bad.json")
	os.WriteFile(bad, []byte(`{"schema": 1, "files": {"a.md": {"sha256": "x", "links": [], "sections": []}}}`), 0o644)
	if _, warnings := LoadParseCache(bad); len(warnings) == 0 {
		t.Errorf("entry without meta must warn")
	}
}
