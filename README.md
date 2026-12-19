# llm-wiki-go — LLM Wiki for AI agents, as a single Go binary

A Go port of [praneybehl/llm-wiki-plugin](https://github.com/praneybehl/llm-wiki-plugin):
a local-first Markdown knowledge base that AI agents can search, cite, and
keep up to date. Turn PDFs, articles, transcripts, and notes into a wiki of
linked pages; ask questions later; keep the useful answers.

This repo ports the plugin's **entire local-mode toolkit and hosted-wiki
client** into one static binary with **zero external dependencies**
(standard library only). No Python, no uv, no FastEmbed setup — copy the
binary and go.

```
llm-wiki init .                # bootstrap a wiki with the upstream templates
llm-wiki search "adam optimizer" --cache --json
llm-wiki lint wiki
llm-wiki stats wiki
llm-wiki graph extract wiki && llm-wiki graph query wiki neighbors --node person:diederik-kingma
llm-wiki remote status         # hosted wiki client (v4 /api/v1)
```

## What is ported

The binary is a faithful re-implementation of the bundled Python scripts —
same wiki layout, same skip rules, same output formats, same JSON shapes —
so an existing wiki works with either toolkit.

| Upstream script | Go command |
| --- | --- |
| `init_wiki.py` + `setup_wiki.py` | `llm-wiki init [--upgrade]` |
| `wiki_search.py` | `llm-wiki search` (incl. `--backlinks`, `--top-linked`, `--json`, `--no-embed`, `--cache`) |
| `wiki_lint.py` | `llm-wiki lint` (incl. `--suggest-pages`) |
| `wiki_stats.py` | `llm-wiki stats` |
| `wiki_graph_extract.py` | `llm-wiki graph extract` |
| `wiki_graph_lint.py` | `llm-wiki graph lint` |
| `wiki_graph_query.py` | `llm-wiki graph query` (neighbors / edges / path / facts) |
| `wiki_remote.py` | `llm-wiki remote …` (login, status, wiki, token, pair, import, pull, export, raw, search, read, commit, history, lint, stats, graph, review, settings, mcp-config) |

The eleven wiki templates (SCHEMA.md, index.md, log.md, hidden page
templates, ontology.yaml, graph README/gitignores) ship embedded in the
binary and are written by `init`, adapted from the upstream assets.

## Quick start

```bash
go build -o llm-wiki .          # or: go build -o /usr/local/bin/llm-wiki .
./llm-wiki init ~/research       # creates ~/research/wiki and ~/research/raw
```

Then have your agent ingest sources into `wiki/` (the LLM writes the
pages; see [docs/agent-integration.md](docs/agent-integration.md)) and run
the tools over the result. A typical cycle:

```bash
llm-wiki search "diffusion training stability" --top 5 --cache
llm-wiki search "" --backlinks transformer
llm-wiki search "" --top-linked 10
llm-wiki lint wiki --suggest-pages
llm-wiki stats wiki
```

### Hybrid (semantic) search

BM25 is always available with no setup. Semantic search fuses with BM25
by reciprocal rank — exactly like upstream — but the embedding backend is
pluggable instead of a bundled local model:

```bash
export LLM_WIKI_EMBED_URL=http://localhost:11434/v1/embeddings   # any OpenAI-compatible endpoint
export LLM_WIKI_EMBED_MODEL=bge-m3                              # your model name
export LLM_WIKI_EMBED_API_KEY=…                                  # only if the endpoint needs one
llm-wiki search "adaptive optimizers" --cache                   # → mode: hybrid
```

Point the URL at a local server (Ollama, LM Studio, vLLM, …) and no wiki
or query text ever leaves the machine — the same privacy property the
upstream FastEmbed path gives you. Vectors are cached per section in
`wiki/.wiki-cache/embeddings.json`, content-hashed, so only new or
changed sections are re-embedded. Without the environment set, search
falls back to lexical BM25 (the `--no-embed` escape hatch still exists).

### Hosted wiki

The client is protocol-compatible with the upstream Cloudflare Worker
(v4 `/api/v1`), including the commit rules, conflict exit codes, import
verification, and the pull mirror:

```bash
llm-wiki remote login --url https://wiki.example.workers.dev --token lw_main_…
llm-wiki remote import ~/wiki --dry-run
llm-wiki remote pull ~/wiki-mirror --git
llm-wiki remote mcp-config claude-code
```

The Worker itself stays TypeScript — deploy it from the upstream repo
with its one-click flow; this port is a full client of its API.

## Command overview

Run `llm-wiki --help`, `llm-wiki <command> --help`, or
`llm-wiki remote --help` for every flag. Exit codes follow the upstream
convention: `0` success, `1` failure, `2` usage error, `3` conflict
(remote commands).

## Deviations from the upstream plugin

Honest list, so you know exactly what differs:

1. **No `graph.sqlite`.** `graph extract` writes `nodes.jsonl`,
   `edges.jsonl`, and `graph.graphml`; `graph query` reads the JSONL index
   directly instead of a SQLite file. Kept the CLI shape, dropped the
   binary artifact (this is what keeps the port dependency-free).
   `--formats sqlite` is accepted for compatibility and prints a note.
2. **Embeddings are pluggable, not bundled.** Upstream embeds locally with
   FastEmbed (`BAAI/bge-small-en-v1.5`) through sqlite-vec; this port
   calls any OpenAI-compatible `/embeddings` endpoint (including fully
   local ones) and stores vectors in `embeddings.json`. The RRF fusion,
   the 0.35 cosine-distance cutoff, and the `hybrid`/`lexical` mode
   labels are identical.
3. **The optional decision layer (`wiki_decide.py`, `--decide`) is not
   ported.** It is an LLM-gated filter around a decision-model backend;
   the corresponding flags are omitted.
4. **The evolution/learn scripts (`wiki_evolve*.py`) are not ported.**
   They are agent-host glue (adapters for nine agent runtimes, bounded
   API runners, budgets). The wiki-side artifacts they rely on
   (`.evolution/`, `.experience-template.json`, `.pattern-template.md`)
   are still created by `init`, so the upstream workflow can run against
   this wiki unchanged.
5. **No Claude Code plugin manifests.** The upstream repo ships ten
   `/wiki:*` slash commands and marketplace manifests; wiring the binary
   into any agent is documented in
   [docs/agent-integration.md](docs/agent-integration.md) instead.
6. **Cosmetic JSON formatting.** Go sorts object keys in some reports
   where Python preserved insertion order; the content is identical.
   Machine-readable fields the two toolkits exchange (the parse cache,
   nodes/edges JSONL, the vector cache) are stable.
7. **`init` needs no runtime setup.** Upstream init is only "ready" after
   uv installs FastEmbed/sqlite-vec/PyYAML and embeds the corpus; here
   the binary is self-contained, so the readiness report shows the
   parse-cache and (when configured) vector-index state only.

## Building and installing

Requires Go 1.27+ (only the standard library):

```bash
go build -o llm-wiki .
go test ./...
```

There is also an end-to-end functional suite that exercises every
integration the tool supports against a realistic 18-page fixture wiki:
the local CLI workflow, the optional `/embeddings` semantic backend
(mock server), the graph layer, the hosted-wiki client against a mock
`/api/v1` server (all `remote` subcommands, import/pull round-trips,
conflict exit codes), and the eight MCP client configs including a
real `initialize → tools/list → tools/call` session:

```bash
scripts/functional/run.sh go
```

Or install directly:

```bash
go install github.com/aldan9610/llm-wiki-plugin-go@latest
```

The module path is `github.com/aldan9610/llm-wiki-plugin-go`. If you fork
it under a different account, align it once:

```bash
go mod edit -module github.com/<you>/llm-wiki-plugin-go
find . -name '*.go' -exec sed -i 's|github.com/aldan9610/llm-wiki-plugin-go/|github.com/<you>/llm-wiki-plugin-go/|g' {} +
go build ./...
```

## Project layout

```
main.go, remotecli.go, clihelpers.go   CLI wiring
internal/wiki/       search, lint, stats, init, cache, BM25, embeddings
internal/graph/      yamlite (YAML subset), ontology, extract, lint, query
internal/remote/     hosted-wiki client: connection, commands, transfer
internal/wiki/assets the embedded wiki templates
```

## Credits

The design, the workflows, the templates, and the exact semantics all
come from [llm-wiki-plugin](https://github.com/praneybehl/llm-wiki-plugin)
by Praney Behl (MIT). This port keeps that license and adds its
modifications under the same terms.
