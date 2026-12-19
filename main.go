// Command llm-wiki is a Go port of the LLM Wiki plugin toolkit
// (https://github.com/praneybehl/llm-wiki-plugin): a local-first Markdown
// knowledge base for AI agents with section-level hybrid search, structural
// lint, stats, a compiled graph layer, wiki bootstrap, and a client for
// hosted LLM Wiki servers.
package main

import (
	"fmt"
	"os"
)

// Version mirrors the upstream plugin version this port tracks.
const Version = "4.0.1"

func main() {
	if len(os.Args) < 2 {
		usage(os.Stderr)
		os.Exit(2)
	}
	cmd := os.Args[1]
	if cmd == "--version" || cmd == "version" {
		fmt.Printf("llm-wiki %s (llm-wiki-go, Go port of llm-wiki-plugin)\n", Version)
		return
	}
	fmt.Fprintf(os.Stderr, "llm-wiki: unknown command %q\n\n", cmd)
	usage(os.Stderr)
	os.Exit(2)
}

func usage(w *os.File) {
	fmt.Fprint(w, `Usage: llm-wiki <command> [options]

Commands:
  init      Bootstrap or upgrade a wiki at a chosen location
  search    Section-level BM25 and hybrid search over wiki pages
  lint      Structural health check (orphans, broken links, oversize, frontmatter)
  stats     Wiki size, page count by type, and link density
  graph     Compile, lint, and query the optional knowledge graph
  remote    Client for a hosted LLM Wiki server (import, pull, search, commit, ...)
  version   Print the version

Run "llm-wiki <command> --help" for command options.
`)
}
