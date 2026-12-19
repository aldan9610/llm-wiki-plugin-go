package wiki

import (
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// The wiki templates ship embedded in the binary; no external files are
// needed at runtime (the upstream plugin copies them from assets/).
//
//go:embed assets
var templateFS embed.FS

// Subdirs are the wiki subdirectories created at bootstrap.
var subdirs = []string{"sources", "entities", "concepts", "synthesis", "graph"}

// templateMap maps an embedded asset to its destination under the wiki
// root (init_wiki.py's template_map).
var templateMap = []struct {
	asset string
	dest  string
}{
	{"SCHEMA.md.template", "SCHEMA.md"},
	{"index.md.template", "index.md"},
	{"log.md.template", "log.md"},
	{"page.md.template", ".page-template.md"},
	{"experience.json.template", ".experience-template.json"},
	{"pattern.md.template", ".pattern-template.md"},
	{"evolution_README.md.template", ".evolution/README.md"},
	{"ontology.yaml.template", "graph/ontology.yaml"},
	{"graph_README.md.template", "graph/README.md"},
	{"graph_gitignore.template", "graph/.gitignore"},
	{"wiki-cache_gitignore.template", ".wiki-cache/.gitignore"},
}

// schemaSectionMarker detects SCHEMA.md sections introduced by specific
// plugin versions; --upgrade lists the missing ones for a manual merge
// (SCHEMA_SECTION_MARKERS in init_wiki.py).
type schemaSectionMarker struct {
	marker  string
	version string
	label   string
}

var schemaSectionMarkers = []schemaSectionMarker{
	{"## Skill evolution", "3.2.0", "Optional experience capture and tested skill evolution"},
	{"## Optional graph metadata", "0.3.0", "Optional graph metadata (Frontmatter section)"},
	{"## Graph layer", "0.3.0", "Graph layer (canonical-vs-generated artifact policy)"},
	{"Graph lint + extract", "0.3.0", "Graph lint + extract cadence (Lint cadence section)"},
	{"## Retrieval", "2.0.0", "Retrieval (section search and cache)"},
	// The upstream marker names the FastEmbed backend verbatim; this port
	// matches on the shared prefix so both schema variants pass.
	{"- Semantic backend:", "3.0.0", "Semantic retrieval backend (Retrieval section)"},
}

// SetupReport is the readiness report emitted by init and upgrade
// (setup_wiki.py's prepare payload).
type SetupReport struct {
	Status       string            `json:"status"`
	Wiki         string            `json:"wiki"`
	Dependencies map[string]string `json:"dependencies"`
	Model        *string           `json:"model"`
	Dimension    *int              `json:"dimension"`
	Pages        int               `json:"pages"`
	Sections     int               `json:"sections"`
	Vectors      int               `json:"vectors"`
	VectorIndex  string            `json:"vector_index"`
}

// PrepareWiki builds the parse cache (and the vector cache when an
// embedding provider is configured) and reports readiness.
func PrepareWiki(wikiRoot string, embedder Embedder, errOut io.Writer) (*SetupReport, error) {
	cachePath := filepath.Join(wikiRoot, ".wiki-cache", "search-index.json")
	pages, err := CollectPagesSearch(wikiRoot, cachePath)
	if err != nil {
		return nil, err
	}
	sections := CollectSections(pages)
	report := &SetupReport{
		Status:       "ready",
		Wiki:         wikiRoot,
		Dependencies: map[string]string{},
		Pages:        len(pages),
		Sections:     len(sections),
	}
	if embedder != nil {
		cache, err := SyncVectorIndex(wikiRoot, sections, embedder, errOut)
		if err != nil {
			return nil, err
		}
		model := embedder.Model()
		report.Model = &model
		report.Vectors = len(cache.Sections)
		report.VectorIndex = filepath.Join(wikiRoot, ".wiki-cache", vectorCacheName)
		for _, section := range cache.Sections {
			dimension := len(section.Embedding)
			report.Dimension = &dimension
			break
		}
	}
	return report, nil
}

// InitWiki bootstraps or upgrades an LLM Wiki at a chosen location. It is
// idempotent: existing files are never clobbered, and SCHEMA.md is never
// overwritten (init_wiki in init_wiki.py).
func InitWiki(projectRoot, wikiDir, rawDir string, upgrade bool, embedder Embedder, out, errOut io.Writer) error {
	absRoot, err := filepath.Abs(projectRoot)
	if err != nil {
		return err
	}
	if info, err := os.Stat(absRoot); err != nil || !info.IsDir() {
		return fmt.Errorf("base directory does not exist: %s", absRoot)
	}
	wiki := filepath.Join(absRoot, wikiDir)
	raw := filepath.Join(absRoot, rawDir)

	mode := "Initializing"
	if upgrade {
		mode = "Upgrading"
	}
	fmt.Fprintf(out, "%s LLM Wiki in: %s\n", mode, absRoot)
	fmt.Fprintf(out, "  Wiki directory: %s\n", wiki)
	fmt.Fprintf(out, "  Raw directory:  %s\n", raw)
	fmt.Fprintln(out)

	var created, skipped []string

	for _, sub := range subdirs {
		dir := filepath.Join(wiki, sub)
		if _, err := os.Stat(dir); os.IsNotExist(err) {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
			created = append(created, wikiDir+"/"+sub+"/")
		} else {
			skipped = append(skipped, wikiDir+"/"+sub+"/")
		}
	}
	for _, dir := range []struct {
		path  string
		label string
	}{
		{raw, rawDir},
		{filepath.Join(raw, "assets"), rawDir + "/assets"},
	} {
		if _, err := os.Stat(dir.path); os.IsNotExist(err) {
			if err := os.MkdirAll(dir.path, 0o755); err != nil {
				return err
			}
			created = append(created, dir.label+"/")
		} else {
			skipped = append(skipped, dir.label+"/")
		}
	}

	for _, tmpl := range templateMap {
		content, err := templateFS.ReadFile("assets/" + tmpl.asset)
		if err != nil {
			fmt.Fprintf(errOut, "Warning: template missing: %s\n", tmpl.asset)
			continue
		}
		dest := filepath.Join(wiki, filepath.FromSlash(tmpl.dest))
		if _, err := os.Stat(dest); err == nil {
			skipped = append(skipped, wikiDir+"/"+tmpl.dest)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(dest, content, 0o644); err != nil {
			return err
		}
		created = append(created, wikiDir+"/"+tmpl.dest)
	}

	if len(created) > 0 {
		fmt.Fprintln(out, "Created:")
		for _, path := range created {
			fmt.Fprintf(out, "  + %s\n", path)
		}
	}
	if len(skipped) > 0 {
		fmt.Fprintln(out, "Already existed (skipped):")
		for _, path := range skipped {
			fmt.Fprintf(out, "  = %s\n", path)
		}
	}

	// The Python plugin installs FastEmbed/sqlite-vec/PyYAML through uv
	// here. The Go binary is self-contained, so this step only builds and
	// verifies the local indexes.
	fmt.Fprintln(out)
	fmt.Fprintln(out, "Verifying the local retrieval index...")
	report, err := PrepareWiki(wiki, embedder, errOut)
	if err != nil {
		fmt.Fprintf(errOut, "Error: local retrieval setup failed: %v\n", err)
		return err
	}
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	fmt.Fprintln(out, string(data))

	if upgrade {
		gaps := DetectSchemaGaps(filepath.Join(wiki, "SCHEMA.md"))
		if len(gaps) > 0 {
			printSchemaUpgradeGuidance(filepath.Join(wiki, "SCHEMA.md"), gaps, out)
		} else {
			fmt.Fprintln(out)
			fmt.Fprintln(out, "SCHEMA.md is up to date with the current template — no manual merge needed.")
		}
		return nil
	}

	fmt.Fprintln(out)
	fmt.Fprintln(out, "Next steps:")
	fmt.Fprintf(out, "  1. Read %s/SCHEMA.md and customize it for your domain.\n", wikiDir)
	fmt.Fprintf(out, "  2. (Optional) Edit %s/graph/ontology.yaml to add domain-specific predicates.\n", wikiDir)
	fmt.Fprintf(out, "  3. Drop your first source into %s/.\n", rawDir)
	fmt.Fprintln(out, "  4. Ask your agent to ingest it.")
	return nil
}

// DetectSchemaGaps returns the SCHEMA.md markers missing from a wiki's
// schema (detect_schema_gaps in init_wiki.py).
func DetectSchemaGaps(schemaPath string) []schemaSectionMarker {
	data, err := os.ReadFile(schemaPath)
	if err != nil {
		return nil
	}
	text := string(data)
	var gaps []schemaSectionMarker
	for _, m := range schemaSectionMarkers {
		present := false
		if strings.HasPrefix(m.marker, "## ") {
			for _, line := range strings.Split(text, "\n") {
				if strings.TrimSpace(line) == m.marker {
					present = true
					break
				}
			}
		} else {
			present = strings.Contains(text, m.marker)
		}
		if !present {
			gaps = append(gaps, m)
		}
	}
	return gaps
}

func printSchemaUpgradeGuidance(schemaPath string, gaps []schemaSectionMarker, out io.Writer) {
	fmt.Fprintln(out)
	fmt.Fprintln(out, strings.Repeat("=", 64))
	fmt.Fprintf(out, "Upgrade required: %s\n", schemaPath)
	fmt.Fprintln(out, strings.Repeat("=", 64))
	fmt.Fprintln(out, "Your SCHEMA.md predates one or more sections or policy markers")
	fmt.Fprintln(out, "introduced by newer plugin versions. Merge the items below by hand.")
	fmt.Fprintln(out, "SCHEMA.md is co-evolved with you — this tool never overwrites it.")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "Missing sections:")
	for _, gap := range gaps {
		fmt.Fprintf(out, "  - [%s] %s\n", gap.version, gap.label)
	}
	fmt.Fprintln(out)
	fmt.Fprintln(out, "Reference template: the SCHEMA.md.template bundled with llm-wiki (see the plugin repository).")
	fmt.Fprintln(out, "Diff your SCHEMA.md against the template and copy the missing sections in.")
	fmt.Fprintln(out, "Or ask your agent to propose the edits interactively (one section at a time, never silent).")
}
