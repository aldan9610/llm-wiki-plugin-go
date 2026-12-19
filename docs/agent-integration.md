# Wiring the binary into an agent

The upstream plugin ships as a Claude Code plugin (ten `/wiki:*` slash
commands) or an agentskills.io skill. This port is a plain CLI, so any
agent that can run commands can use it. The wiki itself is agent-agnostic
Markdown.

## One-time setup

1. Put the binary on `PATH` (for example `/usr/local/bin/llm-wiki`).
2. Bootstrap the wiki: `llm-wiki init <project-root>` (or
   `llm-wiki init ~ --wiki-dir wiki --raw-dir wiki/raw` for one personal
   wiki across projects).
3. Add a stanza to your agent's memory file so every session finds it.

## Memory file stanza

For Claude Code (`CLAUDE.md`), Codex / Cursor / OpenCode / Pi (`AGENTS.md`),
or Gemini CLI (`GEMINI.md`):

```markdown
## Wiki

A shared knowledge base lives at `<WIKI_ROOT>`. Read `<WIKI_ROOT>/SCHEMA.md`
first when doing wiki work.

- When a source arrives: save it verbatim under `<RAW_ROOT>/`, then
  summarize it into `<WIKI_ROOT>/sources/`, update the entity/concept
  pages it touches, and append one line to `<WIKI_ROOT>/log.md`.
- To answer questions: read `<WIKI_ROOT>/index.md` first, read the
  candidate pages, cite them with [[wikilinks]], and offer to file the
  answer back into `<WIKI_ROOT>/synthesis/`.
- Tools (run them, do not reimplement them):
  - `llm-wiki search "<query>" --wiki <WIKI_ROOT> --cache --json`
  - `llm-wiki search "" --wiki <WIKI_ROOT> --backlinks <slug>`
  - `llm-wiki lint <WIKI_ROOT>` / `llm-wiki stats <WIKI_ROOT>`
  - `llm-wiki graph lint <WIKI_ROOT>` / `llm-wiki graph extract <WIKI_ROOT>`
    (only after a page gained `graph:` metadata)
- Every page needs frontmatter: type, title, tags, created, updated;
  non-source pages list their `sources:` slugs.
```

## Hosted wiki

For a wiki hosted on the upstream Cloudflare Worker, give the agent the
URL instead and let it use either MCP (configure with
`llm-wiki remote mcp-config <client>`) or the CLI:

```markdown
- The wiki is hosted at <URL>. Use `llm-wiki remote search/read/commit`
  (profile "default" is already logged in). On a conflict, re-read the page
  and retry; never overwrite another agent's change.
```

Keep a read-only Git mirror with `llm-wiki remote pull <dir> --git`.

## Notes

- The graph layer is optional: pages without `graph:` frontmatter are
  still nodes with `mentions` edges.
- `wiki/.wiki-cache/` is regenerable state; never commit or hand-edit it.
- Set `LLM_WIKI_EMBED_URL` / `LLM_WIKI_EMBED_MODEL` (an OpenAI-compatible
  endpoint, ideally local) to enable hybrid search; otherwise searches
  run lexical BM25.
