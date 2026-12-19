package wiki

import (
	"reflect"
	"strings"
	"testing"
)

func TestSplitSections(t *testing.T) {
	body := "Intro text.\n\n# One\n\nA one.\n\n## One deep\n\nDeep text.\n\n# Two\n\nB two.\n"
	sections := SplitSections("title", body)
	if len(sections) != 4 {
		t.Fatalf("got %d sections, want 4", len(sections))
	}
	// The blank line that follows a heading belongs to the section below
	// it, so every heading section's text starts with "\n".
	want := []struct {
		path  []string
		level int
		text  string
	}{
		{[]string{}, 0, "Intro text.\n"},
		{[]string{"One"}, 1, "\nA one.\n"},
		{[]string{"One", "One deep"}, 2, "\nDeep text.\n"},
		{[]string{"Two"}, 1, "\nB two.\n"},
	}
	for i, w := range want {
		s := sections[i]
		if !reflect.DeepEqual(s.HeadingPath, w.path) {
			t.Errorf("section %d path = %#v, want %#v", i, s.HeadingPath, w.path)
		}
		if s.Level != w.level {
			t.Errorf("section %d level = %d, want %d", i, s.Level, w.level)
		}
		if s.Text != w.text {
			t.Errorf("section %d text = %q, want %q", i, s.Text, w.text)
		}
		if s.SectionIndex != i {
			t.Errorf("section %d index = %d", i, s.SectionIndex)
		}
	}
}

func TestSplitSectionsFences(t *testing.T) {
	body := "# Head\n\n```python\n# not a heading\n```\n\nText.\n"
	sections := SplitSections("", body)
	if len(sections) != 2 {
		t.Fatalf("got %d sections, want 2", len(sections))
	}
	if !strings.Contains(sections[1].Text, "# not a heading") {
		t.Errorf("fenced line ended up as a heading: %#v", sections)
	}
}

func TestCachePageBody(t *testing.T) {
	body := "# One\n\nA one.\n\n## Deep\n\nDeep.\n"
	sections := SplitSections("", body)
	reconstructed := CachePageBody(sections)
	// The empty preamble section contributes one leading newline.
	if reconstructed != "\n"+body {
		t.Errorf("round trip mismatch:\n%q\n%q", "\n"+body, reconstructed)
	}
}

func TestCollectSections(t *testing.T) {
	page := &Page{
		Slug:     "attention",
		Meta:     Meta{"title": "Attention Mechanism"},
		Sections: SplitSections("", "# How\n\nIt works.\n"),
	}
	rows := CollectSections([]*Page{page})
	if len(rows) != 2 {
		t.Fatalf("got %d rows, want 2", len(rows))
	}
	// Section text keeps the blank line that follows the heading.
	if rows[1].SearchableText != "Attention Mechanism How \nIt works.\n" {
		t.Errorf("searchable = %q", rows[1].SearchableText)
	}
}
