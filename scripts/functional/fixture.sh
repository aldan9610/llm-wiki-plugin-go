#!/usr/bin/env bash
# Crea la wiki fixture para el test funcional de llm-wiki-plugin-go.
# Dominio: el propio ecosistema del plugin. Hechos reales (repo, autor,
# modelo BGE) + entidades claramente ficticias (Acme Labs, Ada Test,
# Konvy) para ejercitar el grafo sin atribuir hechos falsos a terceros.
set -euo pipefail

P=${1:?usage: fixture.sh <project-root>}
W=$P/wiki
R=$P/raw

# ---------- fuentes crudas ----------
cat > "$R/llm-wiki-plugin-readme.md" <<'EOF'
# llm-wiki-plugin

A Claude Code plugin that gives coding agents a durable, local-first
knowledge base. Agents search it, cite it, and keep it current while
they work. Ten /wiki:* slash commands, hybrid BM25 + semantic search,
structural lint, wiki stats, an optional knowledge-graph layer, and a
client for the hosted wiki. MIT licensed. Author: Praney Behl.
EOF

cat > "$R/bge-small-notes.md" <<'EOF'
# bge-small-en-v1.5 — model card notes

BAAI general text embedding model, 33M parameters, 384 dimensions.
Strong quality/size trade-off for local semantic retrieval; the
reference CPU stack runs it through FastEmbed (ONNX). English-centric
with multilingual variants in the same family.
EOF

cat > "$R/acme-memo.md" <<'EOF'
# Acme Labs internal memo (fixture)

Fictional memo backing the fixture's typed relationships: Ada Test
founded Acme Labs, proposed the Go-port decision, Konvy competes with
llm-wiki-plugin for local-wiki tooling, and the two portability claims
oppose each other.
EOF

# ---------- sources ----------
cat > "$W/sources/acme-internal-memo.md" <<'EOF'
---
type: source
title: "Acme Labs internal memo (fictional)"
tags: [test-fixture]
authors: [Ada Test]
url: https://example.invalid/acme-memo
raw: ../raw/acme-memo.md
ingested: 2026-12-18
created: 2026-12-18
updated: 2026-12-18
---

# Acme Labs internal memo (fixture source)

Fictional source page that backs the fixture's typed graph
relationships: [[ada-test]] founded [[acme-labs]] and proposed
[[decision-port-to-go]], [[konvy]] competes with [[llm-wiki-plugin]],
and [[claim-single-binary]] contradicts [[claim-fastembed-required]].
EOF

cat > "$W/sources/github-llm-wiki-plugin.md" <<'EOF'
---
type: source
title: "llm-wiki-plugin GitHub repository"
tags: [tooling, retrieval]
authors: [Praney Behl]
url: https://github.com/praneybehl/llm-wiki-plugin
raw: ../raw/llm-wiki-plugin-readme.md
ingested: 2026-12-18
created: 2026-12-18
updated: 2026-12-18
---

# llm-wiki-plugin (GitHub repository)

The upstream repository ships a Claude Code plugin that gives coding
agents a durable, local-first Markdown knowledge base. Agents search
it, cite it, and keep it current while they work, so project knowledge
survives across sessions instead of dying inside chat transcripts.

## What it provides

Ten `/wiki:*` slash commands, hybrid search that combines [[bm25]] with
optional semantic vectors (see [[hybrid-retrieval]]), a structural lint,
wiki statistics, an optional [[knowledge-graph]] layer, and a client for
the hosted wiki. The search index is a local parse cache; nothing leaves
the machine unless the hosted client is used.

## People and tooling

The repository is authored by [[praney-behl]]. The plugin itself is the
tool described at [[llm-wiki-plugin]]; this page summarizes the raw
readme kept verbatim under `raw/`.

## Where this fits

- [[praney-behl]] — author entity
- [[llm-wiki-plugin]] — product entity
- [[bm25]], [[hybrid-retrieval]], [[knowledge-graph]] — concepts touched
EOF

cat > "$W/sources/bge-small-model-card.md" <<'EOF'
---
type: source
title: "bge-small-en-v1.5 model card notes"
tags: [embeddings, models]
authors: [BAAI]
url: https://huggingface.co/BAAI/bge-small-en-v1.5
raw: ../raw/bge-small-notes.md
ingested: 2026-12-18
created: 2026-12-18
updated: 2026-12-18
---

# bge-small-en-v1.5 (model card notes)

A 33M-parameter, 384-dimension English text embedding model from
[[baai]], the organization that also publishes the paper summarized
at [[bge-small-en-v1-5]]. It is the reference local embedding model
for semantic retrieval in [[hybrid-retrieval]] setups: small enough
for CPU inference, strong enough for section-level retrieval.

## Why it matters here

The upstream plugin embeds passages locally with this model through
FastEmbed. Any OpenAI-compatible /embeddings endpoint can serve the
same role for [[hybrid-retrieval]].

## Where this fits

- [[baai]] — organization entity
- [[bge-small-en-v1-5]] — paper entity
- [[hybrid-retrieval]] — concept touched
EOF

# ---------- entities ----------
cat > "$W/entities/praney-behl.md" <<'EOF'
---
type: entity
kind: person
title: "Praney Behl"
tags: [people]
sources: [github-llm-wiki-plugin]
created: 2026-12-18
updated: 2026-12-18
---

# Praney Behl

Author of the [[llm-wiki-plugin]] Claude Code plugin, a local-first
Markdown knowledge base for coding agents. The repository at
[[github-llm-wiki-plugin]] credits them as the project author.

## In this wiki

Creator and maintainer of [[llm-wiki-plugin]]; works on agent tooling
around [[hybrid-retrieval]] and [[knowledge-graph]] ideas.
EOF

cat > "$W/entities/baai.md" <<'EOF'
---
type: entity
kind: organization
title: "BAAI (Beijing Academy of Artificial Intelligence)"
tags: [organizations]
sources: [bge-small-model-card]
created: 2026-12-18
updated: 2026-12-18
graph:
  node_type: organization
  relationships:
    - predicate: authored
      object: paper:bge-small-en-v1-5
      source: bge-small-model-card
      evidence: "Model card notes credit BAAI with the model."
      confidence: high
---

# BAAI

The research organization behind the BGE family of embedding models,
including [[bge-small-en-v1-5]] used for local [[hybrid-retrieval]].
EOF

cat > "$W/entities/acme-labs.md" <<'EOF'
---
type: entity
kind: company
title: "Acme Labs (fictional)"
tags: [test-fixture]
sources: [acme-internal-memo]
created: 2026-12-18
updated: 2026-12-18
graph:
  node_type: company
  aliases: [Acme]
---

# Acme Labs

A fictional company used by this wiki's test fixture. In the scenario,
Acme Labs builds [[konvy]], a competing local wiki tool, and hosts the
Go port effort tracked at [[decision-port-to-go]]. No real-world facts
are attributed to it.
EOF

cat > "$W/entities/ada-test.md" <<'EOF'
---
type: entity
kind: person
title: "Ada Test (fictional)"
tags: [test-fixture]
sources: [acme-internal-memo]
created: 2026-12-18
updated: 2026-12-18
graph:
  node_type: person
  relationships:
    - predicate: founded
      object: company:acme-labs
      source: acme-internal-memo
      evidence: "Memo: Ada Test founded Acme Labs."
      confidence: high
    - predicate: proposed
      object: decision:decision-port-to-go
      source: acme-internal-memo
      evidence: "Memo: Ada proposed porting the plugin to Go."
      confidence: high
---

# Ada Test

A fictional engineer in this wiki's fixture scenario. Founder of
[[acme-labs]] and proposer of [[decision-port-to-go]], the decision to
port [[llm-wiki-plugin]] to a single static binary.
EOF

cat > "$W/entities/llm-wiki-plugin.md" <<'EOF'
---
type: entity
kind: product
title: "llm-wiki-plugin"
tags: [tooling, retrieval]
sources: [github-llm-wiki-plugin]
created: 2026-12-18
updated: 2026-12-18
graph:
  node_type: product
  relationships:
    - predicate: depends_on
      object: concept:bm25
      source: github-llm-wiki-plugin
      evidence: "README: hybrid search combines BM25 with optional vectors."
      confidence: high
    - predicate: depends_on
      object: concept:hybrid-retrieval
      source: github-llm-wiki-plugin
      evidence: "README: hybrid search over wiki sections."
      confidence: high
    - predicate: competes_with
      object: product:konvy
      source: acme-internal-memo
      evidence: "Memo: overlapping local-wiki tooling audience."
      confidence: medium
---

# llm-wiki-plugin

A Claude Code plugin by [[praney-behl]] that maintains a local-first
Markdown wiki for coding agents: hybrid search, lint, stats, an
optional [[knowledge-graph]] layer, and a hosted-wiki client. Its
retrieval core builds on [[bm25]] plus optional vectors, i.e. classic
[[hybrid-retrieval]]. See [[github-llm-wiki-plugin]] for the source
summary. Compared against [[konvy]] in [[go-port-comparison]].
EOF

cat > "$W/entities/konvy.md" <<'EOF'
---
type: entity
kind: product
title: "Konvy (fictional)"
tags: [test-fixture]
sources: [acme-internal-memo]
created: 2026-12-18
updated: 2026-12-18
graph:
  node_type: product
---

# Konvy

A fictional local wiki tool by [[acme-labs]], compared against
[[llm-wiki-plugin]] in [[go-port-comparison]]. Fixture note: this
page also links to [[this-page-does-not-exist]] on purpose to give
the structural lint a broken link to catch.
EOF

cat > "$W/entities/bge-small-en-v1-5.md" <<'EOF'
---
type: entity
kind: paper
title: "bge-small-en-v1.5 (embedding model)"
tags: [embeddings, models]
sources: [bge-small-model-card]
created: 2026-12-18
updated: 2026-12-18
---

# bge-small-en-v1.5

A 384-dimension English embedding model from [[baai]], summarized from
[[bge-small-model-card]]. The go-to local model for [[hybrid-retrieval]]
in [[llm-wiki-plugin]]-style setups.
EOF

# ---------- concepts ----------
cat > "$W/concepts/bm25.md" <<'EOF'
---
type: concept
title: "BM25"
tags: [retrieval]
sources: [github-llm-wiki-plugin]
created: 2026-12-18
updated: 2026-12-18
---

# BM25

The classic sparse ranking function used as the lexical half of
[[hybrid-retrieval]]. In [[llm-wiki-plugin]] it ranks wiki sections
when the semantic backend is off, and remains the fallback path when
vectors are unavailable. Contrast with the dense half described in
[[bge-small-en-v1-5]].
EOF

cat > "$W/concepts/hybrid-retrieval.md" <<'EOF'
---
type: concept
title: "Hybrid retrieval"
tags: [retrieval]
sources: [github-llm-wiki-plugin, bge-small-model-card]
created: 2026-12-18
updated: 2026-12-18
graph:
  node_type: concept
  relationships:
    - predicate: depends_on
      object: concept:bm25
      source: github-llm-wiki-plugin
      evidence: "Hybrid = lexical BM25 + dense vectors."
      confidence: high
---

# Hybrid retrieval

Combining sparse lexical ranking ([[bm25]]) with dense vector
similarity (e.g. [[bge-small-en-v1-5]]) so a query benefits from both
exact term matches and semantic paraphrase. The retrieval model behind
[[llm-wiki-plugin]] search.
EOF

cat > "$W/concepts/knowledge-graph.md" <<'EOF'
---
type: concept
title: "Knowledge graph layer"
tags: [graph]
sources: [github-llm-wiki-plugin]
created: 2026-12-18
updated: 2026-12-18
---

# Knowledge graph layer

An optional compiled layer over the wiki: pages declare typed
relationships in frontmatter, an ontology validates them, and agents
query neighbors, paths, and facts. Markdown stays canonical; the
graph is a regenerable index. Used by [[llm-wiki-plugin]] and explored
in [[go-port-comparison]].
EOF

# ---------- synthesis ----------
cat > "$W/synthesis/go-port-comparison.md" <<'EOF'
---
type: synthesis
title: "Local wiki tooling: llm-wiki-plugin vs Konvy, porting to Go"
tags: [comparison, decisions]
sources: [github-llm-wiki-plugin, bge-small-model-card]
created: 2026-12-18
updated: 2026-12-18
---

# Local wiki tooling: porting llm-wiki-plugin to Go

Comparing [[llm-wiki-plugin]] with [[konvy]] and recording the porting
decision. The plugin's core is [[hybrid-retrieval]] over sections
with [[bm25]] fallback; Konvy (fictional) ships a similar local index
but as a heavier runtime. The port to a single static binary is tracked
as [[decision-port-to-go]]; the portability claim is
[[claim-single-binary]] and the counter-claim is
[[claim-fastembed-required]].

## Dimensions compared

- Distribution: single static binary vs Python plugin pack.
- Retrieval: identical [[bm25]] baseline; vectors via any
  OpenAI-compatible endpoint (see [[bge-small-en-v1-5]]).
EOF

cat > "$W/synthesis/decision-port-to-go.md" <<'EOF'
---
type: synthesis
title: "Decision: port llm-wiki-plugin to Go"
tags: [decisions]
sources: [acme-internal-memo]
created: 2026-12-18
updated: 2026-12-18
graph:
  node_type: decision
---

# Decision: port llm-wiki-plugin to Go

Fixture decision node. [[ada-test]] proposed porting
[[llm-wiki-plugin]] to a single static Go binary, motivated by
[[claim-single-binary]] and opposed by [[claim-fastembed-required]].
Recorded here so the graph layer has a decision node to query.
EOF

cat > "$W/synthesis/claim-single-binary.md" <<'EOF'
---
type: synthesis
title: "Claim: a single static binary is enough"
tags: [claims]
sources: [acme-internal-memo]
created: 2026-12-18
updated: 2026-12-18
graph:
  node_type: claim
  relationships:
    - predicate: contradicts
      object: claim:claim-fastembed-required
      source: acme-internal-memo
      evidence: "Memo records both claims as opposing positions."
      confidence: high
---

# Claim: a single static binary is enough

Fixture claim node: for agent-facing retrieval, a single static binary
with [[bm25]] plus any OpenAI-compatible embedding endpoint replaces
the Python FastEmbed dependency ([[bge-small-en-v1-5]] results can be
served remotely or by a local server). Contradicted by
[[claim-fastembed-required]].
EOF

cat > "$W/synthesis/claim-fastembed-required.md" <<'EOF'
---
type: synthesis
title: "Claim: local FastEmbed is required"
tags: [claims]
sources: [bge-small-model-card]
created: 2026-12-18
updated: 2026-12-18
graph:
  node_type: claim
  relationships:
    - predicate: contradicts
      object: claim:claim-single-binary
      source: acme-internal-memo
      evidence: "Memo records both claims as opposing positions."
      confidence: high
---

# Claim: local FastEmbed is required

Fixture claim node: keeping text on the machine requires the local
FastEmbed stack around [[bge-small-en-v1-5]], so a static binary
cannot match the reference setup. Contradicts
[[claim-single-binary]].
EOF

# ---------- orphans (para el lint) ----------
cat > "$W/concepts/orphan-note.md" <<'EOF'
---
type: concept
title: "Orphan scratch note"
tags: [scratch]
created: 2026-12-18
updated: 2026-12-18
---

# Orphan scratch note

This page links to nothing and nothing links to it. It exists so the
structural lint has a real orphan to report.
EOF

echo "fixture creada: $(find "$W" -name '*.md' | wc -l) páginas"
