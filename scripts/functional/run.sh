#!/usr/bin/env bash
# Functional test suite for llm-wiki-plugin-go.
#
# Exercises every harness the system supports against a realistic 18-page
# fixture wiki:
#   1. Local CLI agent workflow (init, ingest, search, backlinks, lint, stats)
#   2. Optional semantic backend (mock OpenAI-compatible /embeddings ->
#      hybrid RRF search, vector cache, API key)
#   3. Graph layer (ontology, extract, lint, query: neighbors/edges/path/facts)
#   4. Hosted client (mock /api/v1 server: all 19 remote subcommands,
#      import/pull/roundtrip, conflict exit codes)
#   5. MCP harness (8 client configs: structural validation, token hygiene,
#      and a real initialize -> tools/list -> tools/call session)
#
# Usage: scripts/functional/run.sh [go-binary]
# Requires: go, python3, curl, tar. Exits non-zero on the first failing area.
set -u

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
WORK="$(mktemp -d /tmp/llm-wiki-func.XXXXXX)"
GO_BIN="${1:-go}"
LW="$WORK/llm-wiki-test"
EMBED_PORT="${LLM_WIKI_TEST_EMBED_PORT:-8901}"
HOSTED_PORT="${LLM_WIKI_TEST_HOSTED_PORT:-8902}"
SERVER="http://127.0.0.1:$HOSTED_PORT"
TOKEN="test-token-123"
export LLM_WIKI_CONFIG="$WORK/remote.json"

PASS=0
FAIL=0
EMBED_PID=""
HOSTED_PID=""

cleanup() {
  [ -n "$EMBED_PID" ] && kill "$EMBED_PID" 2>/dev/null
  [ -n "$HOSTED_PID" ] && kill "$HOSTED_PID" 2>/dev/null
  rm -rf "$WORK"
}
trap cleanup EXIT

check() { # check <name> <condition-exit-code>
  if [ "$2" -eq 0 ]; then
    echo "[PASS] $1"; PASS=$((PASS + 1))
  else
    echo "[FAIL] $1"; FAIL=$((FAIL + 1))
  fi
}

section() { echo; echo "===== $1 ====="; }

# ---------------------------------------------------------------- build
section "build"
("$GO_BIN" build -o "$LW" "$ROOT") >/dev/null 2>&1
check "go build" $?

# ---------------------------------------------------------------- local CLI
section "harness 1: agente CLI local (CLAUDE.md / AGENTS.md / GEMINI.md)"
PROJ="$WORK/proyecto"; mkdir -p "$PROJ"
"$LW" init "$PROJ" >/dev/null 2>&1
check "init crea estructura" $?
[ -f "$PROJ/wiki/SCHEMA.md" ] && [ -f "$PROJ/wiki/graph/ontology.yaml" ] && [ -d "$PROJ/wiki/sources" ]
check "SCHEMA, ontology y subdirectorios presentes" $?

bash "$ROOT/scripts/functional/fixture.sh" "$PROJ" >/dev/null
check "fixture de 18 páginas" $?

cd "$PROJ"
"$LW" search "hybrid retrieval" --wiki wiki 2>/dev/null | grep -q "concepts/hybrid-retrieval.md"
check "search BM25 encuentra la página relevante" $?

"$LW" search "embedding model local" --wiki wiki --cache 2>/dev/null | grep -q "bge-small"
check "search con --cache (índice de secciones)" $?

"$LW" search "" --wiki wiki --backlinks bm25 2>/dev/null | grep -q "hybrid-retrieval"
check "backlinks de bm25" $?

"$LW" lint wiki 2>/dev/null | grep -q "orphan-note"
check "lint reporta la página huérfana plantada" $?
"$LW" lint wiki 2>/dev/null | grep -q "this-page-does-not-exist"
check "lint reporta el wikilink roto plantado" $?

"$LW" stats wiki 2>/dev/null | grep -q "Pages:.*18"
check "stats cuenta 18 páginas" $?

# ---------------------------------------------------------------- graph
section "harness 3: capa de grafo"
"$LW" graph lint wiki 2>/dev/null | grep -q "No graph issues found"
check "graph lint limpio con fixture válida" $?

"$LW" graph extract wiki --out wiki/graph >/dev/null 2>&1
N_NODES=$(wc -l < wiki/graph/nodes.jsonl)
N_EDGES=$(wc -l < wiki/graph/edges.jsonl)
[ "$N_NODES" -eq 18 ] && [ "$N_EDGES" -gt 80 ]
check "graph extract: 18 nodos y $N_EDGES aristas" $?

"$LW" graph query wiki neighbors --node product:llm-wiki-plugin 2>/dev/null | grep -q "concept:bm25"
check "graph query neighbors" $?
"$LW" graph query wiki edges --subject person:ada-test 2>/dev/null | grep -q "founded"
check "graph query edges (con arista tipada founded)" $?
"$LW" graph query wiki path --from person:ada-test --to concept:bm25 2>/dev/null | grep -q "hops"
check "graph query path" $?
"$LW" graph query wiki facts --about company:acme-labs 2>/dev/null | grep -q "founded"
check "graph query facts" $?

# ---------------------------------------------------------------- semantic
section "harness 2: backend semántico (endpoint /embeddings)"
python3 "$ROOT/scripts/functional/mock_embed_server.py" "$EMBED_PORT" "$WORK/embed.log" &
EMBED_PID=$!
sleep 0.5
export LLM_WIKI_EMBED_URL="http://127.0.0.1:$EMBED_PORT/v1/embeddings"
export LLM_WIKI_EMBED_MODEL="mock-bge"
export LLM_WIKI_EMBED_API_KEY="test-key"

"$LW" search "hybrid retrieval combining bm25 with dense vectors" --wiki wiki --cache --json 2>/dev/null \
  | python3 -c "
import json,sys
d=json.load(sys.stdin)
ok = d['mode']=='hybrid' and any(set(r['retrievers'])=={'bm25','embedding'} for r in d['results'])
sys.exit(0 if ok else 1)"
check "búsqueda híbrida: mode=hybrid y fusión bm25+embedding (RRF)" $?

BATCHES_BEFORE=$(wc -l < "$WORK/embed.log")
"$LW" search "dense vector similarity" --wiki wiki --cache >/dev/null 2>&1
BATCHES_AFTER=$(wc -l < "$WORK/embed.log")
[ "$BATCHES_AFTER" -eq $((BATCHES_BEFORE + 1)) ]
check "caché de vectores: 2ª búsqueda solo embebe la query (+1 lote)" $?

unset LLM_WIKI_EMBED_URL LLM_WIKI_EMBED_MODEL LLM_WIKI_EMBED_API_KEY
kill "$EMBED_PID" 2>/dev/null; EMBED_PID=""

# ---------------------------------------------------------------- hosted
section "harness 4: cliente hosted (servidor /api/v1)"
python3 "$ROOT/scripts/functional/mock_hosted_server.py" "$HOSTED_PORT" "$WORK/hosted.log" &
HOSTED_PID=$!
sleep 0.5

"$LW" remote login --url "$SERVER" --token "$TOKEN" --profile mocktest >/dev/null 2>&1
check "remote login guarda el perfil" $?
"$LW" remote status --profile mocktest 2>/dev/null | grep -q "Functional Test Agent"
check "remote status" $?
"$LW" remote wiki list --profile mocktest 2>/dev/null | grep -q "test-wiki"
check "remote wiki list" $?
"$LW" remote pair --label agent --scopes read,write --profile mocktest 2>/dev/null | grep -qE "PAIR-[0-9]+"
check "remote pair crea código de emparejamiento" $?

"$LW" remote import wiki --raw raw --dry-run --profile mocktest 2>/dev/null | grep -q '"dry_run": true'
check "import --dry-run planifica sin escribir" $?

"$LW" remote import wiki --raw raw --profile mocktest 2>&1 | grep -qi "remote pages differ"
check "import se niega ante divergencia (sin --overwrite)" $?

"$LW" remote import wiki --raw raw --overwrite --profile mocktest >"$WORK/import.log" 2>&1
grep -q "Verification passed" "$WORK/import.log"
check "import --overwrite sube todo y verifica" $?
"$LW" remote import wiki --raw raw --overwrite --profile mocktest 2>/dev/null | grep -q '"identical": 23'
check "re-import idempotente (23 idénticas)" $?

rm -rf "$WORK/mirror"; mkdir -p "$WORK/mirror"
"$LW" remote pull "$WORK/mirror" --profile mocktest 2>/dev/null | grep -q "23 written"
check "remote pull escribe el espejo" $?
if diff -rq wiki "$WORK/mirror" 2>/dev/null | grep -v "^Only in" | grep -q .; then RC=1; else RC=0; fi
check "pull: espejo idéntico en contenido de páginas" $RC

"$LW" remote export "$WORK/exported.tar.gz" --profile mocktest 2>/dev/null | grep -q "Exported 23 pages"
tar -tzf "$WORK/exported.tar.gz" >/dev/null 2>&1 && tar -tzf "$WORK/exported.tar.gz" | grep -q "concepts/bm25.md"
check "remote export produce tar.gz válido con las páginas" $?

"$LW" remote search "hybrid retrieval" --profile mocktest 2>/dev/null | grep -q "hybrid-retrieval"
check "remote search" $?
"$LW" remote read concepts/bm25.md --profile mocktest 2>/dev/null | grep -q "BM25"
check "remote read" $?

cat > "$WORK/commit.json" <<'EOF'
{"message": "functional suite commit",
 "ops": [{"op": "upsert", "path": "synthesis/test-page.md", "content": "# Test\n\nFrom the functional suite.\n", "expected_sha256": null}]}
EOF
"$LW" remote commit "$WORK/commit.json" --profile mocktest 2>/dev/null | grep -q "Commit"
check "remote commit aplica ops" $?
cat > "$WORK/commit-conflict.json" <<'EOF'
{"message": "conflict",
 "ops": [{"op": "upsert", "path": "synthesis/test-page.md", "content": "# dup\n", "expected_sha256": null}]}
EOF
"$LW" remote commit "$WORK/commit-conflict.json" --profile mocktest >/dev/null 2>&1
[ $? -eq 3 ]
check "commit en conflicto termina con exit code 3" $?

"$LW" remote history --profile mocktest 2>/dev/null | grep -q "functional suite commit"
check "remote history" $?
"$LW" remote history concepts/bm25.md --diff 1 2 --profile mocktest >/dev/null 2>&1
check "remote history --diff" $?
"$LW" remote history concepts/bm25.md --rev 1 --profile mocktest >/dev/null 2>&1
check "remote history --rev" $?
CMT=$("$LW" remote history --json --profile mocktest 2>/dev/null | python3 -c "import json,sys; print(json.load(sys.stdin)[0]['commit_id'])")
"$LW" remote history --revert "$CMT" --profile mocktest 2>/dev/null | grep -q "Reverted"
check "remote history --revert" $?

"$LW" remote lint --profile mocktest 2>/dev/null | grep -q "findings"
check "remote lint" $?
"$LW" remote stats --profile mocktest 2>/dev/null | grep -q '"pages": 23'
check "remote stats" $?
"$LW" remote graph neighbors product:llm-wiki-plugin --profile mocktest 2>/dev/null | grep -q "neighbors"
check "remote graph (posicional)" $?
"$LW" remote graph --op neighbors product:llm-wiki-plugin --profile mocktest 2>/dev/null | grep -q "neighbors"
check "remote graph --op (flag)" $?
"$LW" remote review --profile mocktest 2>/dev/null | grep -q "rf-1"
check "remote review lista flags" $?
"$LW" remote review --resolve rf-1 --status resolved --profile mocktest 2>/dev/null | grep -q "resolved"
check "remote review resuelve flag" $?
"$LW" remote settings --set decisions.enabled=true --profile mocktest 2>/dev/null | grep -q '"enabled": true'
check "remote settings --set (PATCH anidado)" $?
"$LW" remote raw list "" --profile mocktest 2>/dev/null | grep -q "acme-memo"
check "remote raw list" $?
"$LW" remote raw get acme-memo.md --profile mocktest 2>/dev/null | grep -q "Acme"
check "remote raw get" $?
echo "suite upload" > "$WORK/up.txt"
"$LW" remote raw put "$WORK/up.txt" --as uploads/up.txt --profile mocktest >/dev/null 2>&1
"$LW" remote raw list "" --profile mocktest 2>/dev/null | grep -q "uploads/up.txt"
check "remote raw put + list refleja la subida" $?

# ---------------------------------------------------------------- MCP
section "harness 5: MCP (8 clientes + sesión real)"
python3 "$ROOT/scripts/functional/mcp_harness_test.py" "$LW" "$SERVER" "$TOKEN" "$LLM_WIKI_CONFIG"
MCP_RC=$?
check "suite MCP completa" $MCP_RC

kill "$HOSTED_PID" 2>/dev/null; HOSTED_PID=""

# ---------------------------------------------------------------- summary
echo
echo "=============================================="
echo "RESULTADO: $PASS pass, $FAIL fail"
echo "=============================================="
[ "$FAIL" -eq 0 ]
