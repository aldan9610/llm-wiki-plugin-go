package wiki

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// CacheSection is the cached form of a section: heading path, level, and
// text. The section index is recomputed on load.
type CacheSection struct {
	HeadingPath []string `json:"heading_path"`
	Level       int      `json:"level"`
	Text        string   `json:"text"`
}

// CacheEntry is the incremental parse cache record for one page.
type CacheEntry struct {
	Sha256   string         `json:"sha256"`
	Meta     Meta           `json:"meta"`
	Links    []string       `json:"links"`
	Sections []CacheSection `json:"sections"`
}

type parseCacheFile struct {
	Schema int                   `json:"schema"`
	Files  map[string]CacheEntry `json:"files"`
}

// LoadParseCache reads the incremental parse cache. Any problem (missing
// file, broken JSON, unsupported schema, invalid entry) returns an empty
// cache plus a warning that the caller prints to stderr, mirroring
// wiki_search.py's cache rebuild messages.
func LoadParseCache(path string) (map[string]CacheEntry, []string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return map[string]CacheEntry{}, []string{"cache: rebuilding (missing)"}
		}
		return map[string]CacheEntry{}, []string{"cache: rebuilding (" + err.Error() + ")"}
	}
	var payload parseCacheFile
	if err := json.Unmarshal(raw, &payload); err != nil {
		return map[string]CacheEntry{}, []string{"cache: rebuilding (" + err.Error() + ")"}
	}
	if payload.Schema != 1 {
		return map[string]CacheEntry{}, []string{"cache: rebuilding (unsupported schema)"}
	}
	if payload.Files == nil {
		return map[string]CacheEntry{}, []string{"cache: rebuilding (invalid files)"}
	}
	for rel, entry := range payload.Files {
		if entry.Sha256 == "" || entry.Meta == nil || entry.Links == nil || entry.Sections == nil {
			return map[string]CacheEntry{}, []string{"cache: rebuilding (invalid entry: " + rel + ")"}
		}
		entry.Meta.Normalize()
		payload.Files[rel] = entry
	}
	return payload.Files, nil
}

// WriteParseCache atomically writes the parse cache with sorted keys.
func WriteParseCache(path string, files map[string]CacheEntry) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(parseCacheFile{Schema: 1, Files: files})
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func sectionsFromCache(sections []CacheSection) []Section {
	out := make([]Section, 0, len(sections))
	for _, section := range sections {
		out = append(out, Section{
			HeadingPath:  section.HeadingPath,
			Level:        section.Level,
			Text:         section.Text,
			SectionIndex: len(out),
		})
	}
	return out
}

func sectionsToCache(sections []Section) []CacheSection {
	out := make([]CacheSection, 0, len(sections))
	for _, section := range sections {
		out = append(out, CacheSection{
			HeadingPath: section.HeadingPath,
			Level:       section.Level,
			Text:        section.Text,
		})
	}
	return out
}
