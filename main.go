// Command llm-wiki is a Go port of the LLM Wiki plugin toolkit
// (https://github.com/praneybehl/llm-wiki-plugin): a local-first Markdown
// knowledge base for AI agents with section-level hybrid search, structural
// lint, stats, a compiled graph layer, wiki bootstrap, and a client for
// hosted LLM Wiki servers.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/aldan9610/llm-wiki-plugin-go/internal/graph"
	"github.com/aldan9610/llm-wiki-plugin-go/internal/remote"
	"github.com/aldan9610/llm-wiki-plugin-go/internal/wiki"
)

// Version mirrors the upstream plugin version this port tracks.
const Version = "4.0.1"

func main() {
	if err := run(os.Args[1:]); err != nil {
		if errors.Is(err, errHelp) {
			os.Exit(0)
		}
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(exitCodeFor(err))
	}
}

func exitCodeFor(err error) int {
	var usageErr *remote.UsageError
	if errors.As(err, &usageErr) {
		return 2
	}
	return remote.ExitCode(err)
}

func run(args []string) error {
	if len(args) == 0 {
		usage(os.Stderr)
		os.Exit(2)
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "init":
		return cmdInit(rest)
	case "search":
		return cmdSearch(rest)
	case "lint":
		return cmdLint(rest)
	case "stats":
		return cmdStats(rest)
	case "graph":
		return cmdGraph(rest)
	case "remote":
		return cmdRemote(rest)
	case "version", "--version", "-v":
		fmt.Printf("llm-wiki %s (llm-wiki-go, Go port of llm-wiki-plugin)\n", Version)
		return nil
	case "--help", "-h", "help":
		usage(os.Stdout)
		return nil
	default:
		fmt.Fprintf(os.Stderr, "llm-wiki: unknown command %q\n\n", cmd)
		usage(os.Stderr)
		os.Exit(2)
	}
	return nil
}

func usage(w *os.File) {
	fmt.Fprint(w, `Usage: llm-wiki <command> [options]

Commands:
  init      Bootstrap or upgrade a wiki at a chosen location
  search    Section-level BM25 and hybrid search over wiki pages
  lint      Structural health check (orphans, broken links, oversize, frontmatter)
  stats     Wiki size, page count by type, and link density
  graph     Compile, lint, and query the optional knowledge graph
  remote    Client for a hosted LLM Wiki server (login, import, pull, search, ...)
  version   Print the version

Local-mode command options mirror the upstream Python scripts. The
optional semantic search backend is configured with LLM_WIKI_EMBED_URL,
LLM_WIKI_EMBED_MODEL, and LLM_WIKI_EMBED_API_KEY (any OpenAI-compatible
endpoint; a local server keeps all text on your machine).

Run "llm-wiki <command> --help" for command options.
`)
}

// stringList is a repeatable string flag (--tag a --tag b).
type stringList []string

func (l *stringList) String() string { return strings.Join(*l, ",") }

func (l *stringList) Set(value string) error {
	*l = append(*l, value)
	return nil
}

// twoInts is a flag that takes exactly two integers (--diff FROM TO).
type twoInts [2]int

func (t *twoInts) String() string { return fmt.Sprintf("%d %d", t[0], t[1]) }

func (t *twoInts) Set(value string) error {
	n, err := strconv.Atoi(value)
	if err != nil {
		return fmt.Errorf("expected an integer: %v", err)
	}
	if t[0] == 0 {
		t[0] = n
	} else if t[1] == 0 {
		t[1] = n
	} else {
		return errors.New("--diff takes exactly two values")
	}
	return nil
}

// optionalValueFlags lets "--cache" accept an optional value the way
// argparse's nargs="?" does: a following non-flag token becomes the value.
func optionalValueFlag(args []string, name string) []string {
	for i := 0; i < len(args); i++ {
		if "--"+name != args[i] {
			continue
		}
		if i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
			// Keep the pair for the standard flag parser.
			return args
		}
		rewritten := append([]string{}, args...)
		rewritten = append(rewritten[:i+1], append([]string{""}, rewritten[i+1:]...)...)
		return rewritten
	}
	return args
}

func cmdInit(args []string) error {
	fs := newFlagSet("llm-wiki init", `Bootstrap or upgrade an LLM Wiki at a chosen filesystem location.

Usage:
  llm-wiki init <base-dir> [--wiki-dir wiki] [--raw-dir raw] [--upgrade]`)
	var wikiDir, rawDir string
	var upgrade bool
	fs.StringVar(&wikiDir, "wiki-dir", "wiki", "Name of the wiki subdirectory (default: wiki).")
	fs.StringVar(&rawDir, "raw-dir", "raw", "Name of the raw sources subdirectory (default: raw).")
	fs.BoolVar(&upgrade, "upgrade", false, "Upgrade an existing wiki: add missing files idempotently and surface SCHEMA.md sections to merge by hand.")
	positional, err := parseMixed(fs, args)
	if err != nil {
		return err
	}
	if len(positional) != 1 {
		fs.Usage()
		os.Exit(2)
	}
	return wiki.InitWiki(positional[0], wikiDir, rawDir, upgrade, wiki.LoadEmbedder(), os.Stdout, os.Stderr)
}

func cmdSearch(args []string) error {
	fs := newFlagSet("llm-wiki search", `Section-level BM25 and hybrid search over wiki pages.

Usage:
  llm-wiki search "query terms" [options]

Options:
  --wiki <dir>            Wiki directory (default: ./wiki)
  --top N                 Return top N results (default: 10)
  --type <type>           Filter by frontmatter type (source|entity|concept|synthesis|...)
  --tag <tag>             Filter by tag (repeatable)
  --since YYYY-MM-DD      Only pages updated on or after this date
  --backlinks <slug>      Find pages that link to <slug>; ignores the query
  --top-linked N          Show the N most-linked-to pages (hubs); ignores the query
  --cache [<path>]        Incremental parse cache (default: wiki/.wiki-cache/search-index.json)
  --granularity <mode>    Search sections (default) or whole pages
  --per-page N            Maximum section results per page (default: 2)
  --json                  Emit structured evidence rows
  --no-embed              Force lexical-only BM25 search`)
	var opts wiki.SearchOptions
	var tags stringList
	var backlinks string
	var topLinked int
	var cacheFlag string
	fs.StringVar(&opts.Wiki, "wiki", "wiki", "Wiki directory (default: ./wiki).")
	fs.IntVar(&opts.Top, "top", 10, "Top N results (default: 10).")
	fs.StringVar(&opts.Type, "type", "", "Filter by frontmatter type.")
	fs.Var(&tags, "tag", "Filter by tag (repeatable).")
	fs.StringVar(&opts.Since, "since", "", "Only pages updated on or after YYYY-MM-DD.")
	fs.StringVar(&backlinks, "backlinks", "", "Find pages linking to this slug.")
	fs.IntVar(&topLinked, "top-linked", 0, "Show the N most-linked-to pages.")
	fs.StringVar(&cacheFlag, "cache", "", "Incremental parse cache path (default with no value: wiki/.wiki-cache/search-index.json).")
	fs.StringVar(&opts.Granularity, "granularity", "section", "Search sections (default) or whole pages.")
	fs.IntVar(&opts.PerPage, "per-page", 2, "Maximum section results per page (default: 2).")
	fs.BoolVar(&opts.JSON, "json", false, "Emit structured JSON search results.")
	fs.BoolVar(&opts.NoEmbed, "no-embed", false, "Force lexical-only search.")
	args = optionalValueFlag(args, "cache")
	positional, err := parseMixed(fs, args)
	if err != nil {
		return err
	}
	if len(positional) > 0 {
		opts.Query = positional[0]
	}
	opts.Tags = tags
	opts.Embedder = wiki.LoadEmbedder()

	cachePath := ""
	switch {
	case strings.HasSuffix(cacheFlag, ".json"):
		cachePath = cacheFlag
	case cacheFlag == "AUTO" || cacheFlag == "true":
		cachePath = opts.Wiki + string(os.PathSeparator) + ".wiki-cache" + string(os.PathSeparator) + "search-index.json"
	}
	if cacheFlag == "" {
		cachePath = "" // no --cache: build the index in memory each run
	}

	if _, err := os.Stat(opts.Wiki); err != nil {
		return fmt.Errorf("Wiki directory not found: %s", opts.Wiki)
	}
	if backlinks != "" {
		return wiki.BacklinksCommand(opts.Wiki, cachePath, backlinks, os.Stdout, os.Stderr)
	}
	if topLinked > 0 {
		return wiki.TopLinkedCommand(opts.Wiki, cachePath, topLinked, os.Stdout, os.Stderr)
	}
	if opts.Query == "" {
		fs.Usage()
		os.Exit(1)
	}
	return wiki.SearchCommand(opts.Wiki, cachePath, opts, os.Stdout, os.Stderr)
}

func cmdLint(args []string) error {
	fs := newFlagSet("llm-wiki lint", `Structural health check for an LLM Wiki.

Usage:
  llm-wiki lint [<wiki-dir>] [options]

Options:
  --soft-cap N        Page-size soft cap in lines (default: 400)
  --hard-cap N        Page-size hard cap in lines (default: 800)
  --required-fm a,b   Required frontmatter fields (default: type,title,tags,created,updated)
  --suggest-pages     Surface terms appearing in many pages without a page
  --suggest-min N     Minimum occurrences for --suggest-pages (default: 5)
  --json              Emit JSON instead of text`)
	var opts wiki.LintOptions
	var wikiDir string
	fs.StringVar(&wikiDir, "wiki", "wiki", "Wiki directory (default: ./wiki).")
	fs.IntVar(&opts.SoftCap, "soft-cap", 400, "Page-size soft cap in lines.")
	fs.IntVar(&opts.HardCap, "hard-cap", 800, "Page-size hard cap in lines.")
	fs.StringVar(&requiredFM, "required-fm", "type,title,tags,created,updated", "Required frontmatter fields, comma-separated.")
	fs.BoolVar(&opts.SuggestPages, "suggest-pages", false, "Surface page candidates.")
	fs.IntVar(&opts.SuggestMin, "suggest-min", 5, "Minimum page count for suggestions.")
	fs.BoolVar(&opts.JSON, "json", false, "Emit JSON.")
	positional, err := parseMixed(fs, args)
	if err != nil {
		return err
	}
	if len(positional) > 0 {
		wikiDir = positional[0]
	}
	if _, err := os.Stat(wikiDir); err != nil {
		return fmt.Errorf("Wiki directory not found: %s", wikiDir)
	}
	opts.RequiredFM = strings.Split(requiredFM, ",")
	return wiki.LintCommand(wikiDir, opts, os.Stdout)
}

var requiredFM string

func cmdStats(args []string) error {
	fs := newFlagSet("llm-wiki stats", `Quick summary of wiki size, shape, and link density.

Usage:
  llm-wiki stats [<wiki-dir>]`)
	var wikiDir string
	fs.StringVar(&wikiDir, "wiki", "wiki", "Wiki directory (default: ./wiki).")
	positional, err := parseMixed(fs, args)
	if err != nil {
		return err
	}
	if len(positional) > 0 {
		wikiDir = positional[0]
	}
	if _, err := os.Stat(wikiDir); err != nil {
		return fmt.Errorf("Wiki directory not found: %s", wikiDir)
	}
	return wiki.StatsCommand(wikiDir, os.Stdout)
}

func cmdGraph(args []string) error {
	if len(args) == 0 {
		graphUsage(os.Stderr)
		os.Exit(2)
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "-h", "--help":
		graphUsage(os.Stdout)
		return nil
	case "extract":
		return cmdGraphExtract(rest)
	case "lint":
		return cmdGraphLint(rest)
	case "query":
		return cmdGraphQuery(rest)
	default:
		fmt.Fprintf(os.Stderr, "llm-wiki graph: unknown subcommand %q\n\n", sub)
		graphUsage(os.Stderr)
		os.Exit(2)
	}
	return nil
}

func graphUsage(w *os.File) {
	fmt.Fprint(w, `Usage: llm-wiki graph <subcommand> [options]

Subcommands:
  extract   Compile the markdown wiki into graph artifacts (nodes.jsonl, edges.jsonl, graph.graphml)
  lint      Validate typed graph metadata against the ontology
  query     Query the compiled graph (neighbors, edges, path, facts)

Markdown is canonical; the graph is a regenerable index.
`)
}

func cmdGraphExtract(args []string) error {
	fs := newFlagSet("llm-wiki graph extract", `Compile the markdown wiki into a queryable graph.

Usage:
  llm-wiki graph extract <wiki-dir> [--out <dir>] [--formats jsonl,graphml] [--ontology <path>]`)
	var outDir, formats, ontologyPath string
	fs.StringVar(&outDir, "out", "", "Output directory (default: <wiki-dir>/graph).")
	fs.StringVar(&formats, "formats", "jsonl,sqlite,graphml", "Comma-list: jsonl, sqlite (accepted, not written), graphml.")
	fs.StringVar(&ontologyPath, "ontology", "", "Ontology file (default: <wiki-dir>/graph/ontology.yaml).")
	positional, err := parseMixed(fs, args)
	if err != nil {
		return err
	}
	if len(positional) != 1 {
		fs.Usage()
		os.Exit(2)
	}
	wikiDir := positional[0]
	if _, err := os.Stat(wikiDir); err != nil {
		return fmt.Errorf("Wiki directory not found: %s", wikiDir)
	}
	var selected []string
	for _, format := range strings.Split(formats, ",") {
		format = strings.TrimSpace(strings.ToLower(format))
		if format != "" {
			selected = append(selected, format)
		}
	}
	nodes, edges, breakdown, err := graph.Extract(wikiDir, outDir, ontologyPath, selected)
	if err != nil {
		return err
	}
	if outDir == "" {
		outDir = wikiDir + string(os.PathSeparator) + "graph"
	}
	fmt.Printf("Extracted %d nodes, %d edges → %s\n", nodes, edges, outDir)
	for _, row := range breakdown {
		fmt.Printf("  %-20s %s\n", row[0], row[1])
	}
	return nil
}

func cmdGraphLint(args []string) error {
	fs := newFlagSet("llm-wiki graph lint", `Validate the typed graph metadata in a wiki.

Usage:
  llm-wiki graph lint [<wiki-dir>] [--ontology <path>] [--json]`)
	var wikiDir, ontologyPath string
	var jsonOut bool
	fs.StringVar(&wikiDir, "wiki", "wiki", "Wiki directory (default: ./wiki).")
	fs.StringVar(&ontologyPath, "ontology", "", "Ontology file (default: <wiki-dir>/graph/ontology.yaml).")
	fs.BoolVar(&jsonOut, "json", false, "Emit JSON.")
	positional, err := parseMixed(fs, args)
	if err != nil {
		return err
	}
	if len(positional) > 0 {
		wikiDir = positional[0]
	}
	if _, err := os.Stat(wikiDir); err != nil {
		return fmt.Errorf("Wiki directory not found: %s", wikiDir)
	}
	return graph.GraphLintCommand(wikiDir, ontologyPath, jsonOut, os.Stdout)
}

func cmdGraphQuery(args []string) error {
	fs := newFlagSet("llm-wiki graph query", `Query the compiled wiki graph.

Usage:
  llm-wiki graph query <wiki-dir> neighbors --node <id>
  llm-wiki graph query <wiki-dir> edges --subject <id> [--predicate <p>]
  llm-wiki graph query <wiki-dir> path --from <id> --to <id> [--max-depth N]
  llm-wiki graph query <wiki-dir> facts --about <id>

Common options:
  --index <dir>    Graph directory (default: <wiki-dir>/graph)
  --json           Emit JSON instead of text`)
	var params graph.QueryParams
	var wikiDir, indexDir string
	var jsonOut bool
	fs.StringVar(&wikiDir, "wiki", "", "Wiki directory.")
	fs.StringVar(&indexDir, "index", "", "Graph directory (default: <wiki-dir>/graph).")
	fs.BoolVar(&jsonOut, "json", false, "Emit JSON.")
	fs.StringVar(&params.Node, "node", "", "Node id for neighbors or facts.")
	fs.StringVar(&params.Node, "about", "", "Node id for facts (alias of --node).")
	fs.StringVar(&params.Subject, "subject", "", "Subject node id for edges.")
	fs.StringVar(&params.From, "from", "", "Path start node.")
	fs.StringVar(&params.To, "to", "", "Path end node.")
	fs.StringVar(&params.Predicate, "predicate", "", "Filter by predicate.")
	fs.IntVar(&params.MaxDepth, "max-depth", 6, "Maximum path length (path).")
	positional, err := parseMixed(fs, args)
	if err != nil {
		return err
	}
	if len(positional) < 2 {
		fs.Usage()
		os.Exit(2)
	}
	wikiDir = positional[0]
	op := positional[1]
	if indexDir == "" {
		indexDir = wikiDir + string(os.PathSeparator) + "graph"
	}
	return graph.QueryCommand(wikiDir, indexDir, op, params, jsonOut, os.Stdout, os.Stderr)
}

func newFlagSet(name, description string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, "%s\n\n", description)
		fs.PrintDefaults()
	}
	return fs
}
