package wiki

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

const completeFM = "type: concept\ntitle: T\ntags: [x]\ncreated: 2026-01-01\nupdated: %s\n"

func writeLintWiki(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	fm := fmt.Sprintf(completeFM, "2026-12-01")
	pages := map[string]string{
		"concepts/a.md":      "---\n" + fm + "---\n\nA links to [[b]] and [[hub]].\n",
		"concepts/b.md":      "---\n" + fm + "---\n\nB links to [[a]], [[hub]] and [[no-such-page]].\n",
		"concepts/orphan.md": "---\n" + fm + "---\n\nNobody links here. Mentions [[hub]].\n",
		"concepts/hub.md":    "---\n" + fm + "---\n\nA well-linked hub page.\n",
		"concepts/nofm.md":   "# No frontmatter\n\nBody.\n",
		"concepts/badfm.md":  "---\ntype: broken\n",
		"concepts/big.md":    "---\n" + fm + "---\n\n" + strings.Repeat("filler line\n", 450),
		"concepts/dup.md":    "---\n" + fm + "---\n\nFirst dup.\n",
		"sources/dup.md":     "---\ntype: source\ntitle: Dup\ntags: [x]\ncreated: 2026-01-01\nupdated: 2026-12-01\n---\n\nSecond dup.\n",
	}
	for rel, content := range pages {
		if err := writeFile(root, rel, content); err != nil {
			t.Fatal(err)
		}
	}
	// hub is old and has three inbound links.
	if err := writeFile(root, "concepts/hub.md", "---\ntype: concept\ntitle: Hub\ntags: [x]\ncreated: 2025-01-01\nupdated: 2025-01-01\n---\n\nA well-linked hub page.\n"); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestLint(t *testing.T) {
	root := writeLintWiki(t)
	pages := CollectPagesLint(root)
	findings := Lint(pages, LintOptions{})

	slugs := map[string]bool{}
	for _, o := range findings.Orphans {
		slugs[o.Slug] = true
	}
	if !slugs["orphan"] {
		t.Errorf("orphan page not reported: %+v", findings.Orphans)
	}
	if slugs["a"] || slugs["b"] || slugs["hub"] {
		t.Errorf("linked pages wrongly reported as orphans: %+v", findings.Orphans)
	}

	broken := false
	for _, link := range findings.BrokenLinks {
		if link.To == "no-such-page" && link.From == "b" {
			broken = true
		}
	}
	if !broken {
		t.Errorf("broken link not reported: %+v", findings.BrokenLinks)
	}

	if len(findings.DuplicateSlugs) != 1 || findings.DuplicateSlugs[0].Slug != "dup" || len(findings.DuplicateSlugs[0].Paths) != 2 {
		t.Errorf("duplicate slugs: %+v", findings.DuplicateSlugs)
	}

	missing := map[string][]string{}
	for _, m := range findings.MissingFrontmatter {
		missing[m.Path] = m.Missing
	}
	if m := missing["concepts/nofm.md"]; len(m) != 5 {
		t.Errorf("nofm missing fields = %v", m)
	}
	if _, ok := missing["concepts/a.md"]; ok {
		t.Errorf("complete frontmatter wrongly flagged")
	}

	foundMalformed := false
	for _, m := range findings.MalformedFrontmatter {
		if m.Path == "concepts/badfm.md" {
			foundMalformed = true
		}
	}
	if !foundMalformed {
		t.Errorf("malformed frontmatter not reported: %+v", findings.MalformedFrontmatter)
	}

	oversized := false
	for _, o := range findings.OversizedSoft {
		if o.Path == "concepts/big.md" {
			oversized = true
		}
	}
	if !oversized {
		t.Errorf("oversized page not reported: %+v", findings.OversizedSoft)
	}

	stale := false
	for _, s := range findings.StalePages {
		if s.Path == "concepts/hub.md" && s.InboundCount == 3 {
			stale = true
		}
	}
	if !stale {
		t.Errorf("stale hub not reported: %+v", findings.StalePages)
	}
}

func TestLintSuggestPages(t *testing.T) {
	root := t.TempDir()
	body := strings.Repeat("The Mixture of Experts trick keeps working. ", 3)
	for i := 0; i < 3; i++ {
		page := "---\n" + fmt.Sprintf(completeFM, "2026-12-01") + "---\n\n" + body + "\n"
		if err := writeFile(root, "concepts/p"+string(rune('a'+i))+".md", page); err != nil {
			t.Fatal(err)
		}
	}
	findings := Lint(CollectPagesLint(root), LintOptions{SuggestPages: true, SuggestMin: 2})
	found := false
	for _, s := range findings.SuggestedPages {
		// The phrase regex only joins capitalized words, so "Mixture of
		// Experts" surfaces as "Experts" (and "The Mixture").
		if s.Phrase == "Experts" && s.PageCount == 3 {
			found = true
		}
	}
	if !found {
		t.Errorf("phrase suggestion missing: %+v", findings.SuggestedPages)
	}
}

func TestLintCommandJSON(t *testing.T) {
	root := writeLintWiki(t)
	var out bytes.Buffer
	if err := LintCommand(root, LintOptions{JSON: true}, &out); err != nil {
		t.Fatal(err)
	}
	var findings LintFindings
	if err := json.Unmarshal(out.Bytes(), &findings); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if findings.Summary.TotalPages != 9 {
		t.Errorf("total pages = %d", findings.Summary.TotalPages)
	}
	if findings.Summary.BrokenLinks == 0 {
		t.Errorf("broken links missing from summary")
	}
}

func TestLintCommandText(t *testing.T) {
	root := writeLintWiki(t)
	var out bytes.Buffer
	if err := LintCommand(root, LintOptions{}, &out); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{
		"Wiki Lint Report",
		"Total pages scanned: 9",
		"Orphan pages (no inbound links)",
		"[[no-such-page]] referenced from concepts/b.md",
		"missing: type, title, tags, created, updated",
		"Oversize (over soft cap — consider splitting)",
		"Stale pages",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("report missing %q:\n%s", want, text)
		}
	}
}

func TestStatsCommand(t *testing.T) {
	root := writeWiki(t)
	var out bytes.Buffer
	if err := StatsCommand(root, &out); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	// writeWiki yields three stats pages (README is skipped, the top-level
	// index.md only counts as index lines).
	for _, want := range []string{
		"Pages:         3",
		"index.md:      2 lines",
		"Pages by type:",
		"(none)",
		"concepts",
		"sources",
		"[[adam-paper]]",
		"Scaling thresholds:",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("stats missing %q:\n%s", want, text)
		}
	}
}

func TestWithCommas(t *testing.T) {
	cases := map[int]string{
		0: "0", 999: "999", 1000: "1,000", 1234567: "1,234,567",
	}
	for n, want := range cases {
		if got := withCommas(n); got != want {
			t.Errorf("withCommas(%d) = %q, want %q", n, got, want)
		}
	}
}
