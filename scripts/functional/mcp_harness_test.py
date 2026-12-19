#!/usr/bin/env python3
"""Functional validation of the MCP harness configs (repo version).

Usage: mcp_harness_test.py <llm-wiki-binary> <server-url> <token> <config-file>

For each of the 8 supported agent clients (claude-code, codex, cursor,
gemini, opencode, omp, pi, generic):
  1. `llm-wiki remote mcp-config <client>` must produce a snippet that
     parses as the client's format (shell / TOML / JSON).
  2. The URL must be <server>/mcp and the Authorization header must
     reference the LLM_WIKI_TOKEN env var, never a literal token.
  3. `--show-token` must embed the real token (opt-in mode).
Then an end-to-end MCP session: read the *generated* "generic" config,
substitute the env var, and drive initialize -> tools/list -> tools/call
against the mock server's /mcp endpoint (scripts/functional/mock_hosted_server.py).
"""
import json
import os
import subprocess
import sys
import urllib.request

LW, SERVER, TOKEN, CONFIG = sys.argv[1:5]
SERVER = SERVER.rstrip("/")
ENV = dict(os.environ, LLM_WIKI_CONFIG=CONFIG)
CLIENTS = ["claude-code", "codex", "cursor", "gemini", "opencode", "omp", "pi", "generic"]

passed, failed = 0, []


def check(name, cond, detail=""):
    global passed
    print(f"[{'PASS' if cond else 'FAIL'}] {name}" + (f"  {detail}" if detail and not cond else ""))
    if cond:
        passed += 1
    else:
        failed.append(name)


def mcp_config(client, *extra):
    out = subprocess.run([LW, "remote", "mcp-config", client, *extra],
                         capture_output=True, text=True, env=ENV)
    return out.stdout, out.stderr


# ---------- per-client structural validation ----------
for client in CLIENTS:
    snippet, _ = mcp_config(client)
    url_ok = f"{SERVER}/mcp" in snippet
    token_safe = TOKEN not in snippet and "LLM_WIKI_TOKEN" in snippet
    if client == "claude-code":
        cmd = snippet.strip()
        proc = subprocess.run(["bash", "-n", "-c", cmd], capture_output=True)
        check(f"{client}: shell command parses", proc.returncode == 0, proc.stderr)
    elif client == "codex":
        import tomllib
        try:
            parsed = tomllib.loads(snippet)
            section = parsed["mcp_servers"]["llm-wiki"]
            check("codex: TOML parses", True)
            check("codex: bearer_token_env_var",
                  section.get("bearer_token_env_var") == "LLM_WIKI_TOKEN")
        except Exception as exc:  # noqa: BLE001
            check("codex: TOML parses", False, str(exc))
    else:
        try:
            parsed = json.loads(snippet)
            server = parsed.get("mcpServers", parsed.get("mcp", {})).get("llm-wiki")
            check(f"{client}: JSON parses", server is not None)
            check(f"{client}: url key", str(server.get("url") or server.get("httpUrl") or "") == f"{SERVER}/mcp")
            auth = server.get("headers", {}).get("Authorization", "")
            check(f"{client}: Authorization header", auth.startswith("Bearer ${") or auth.startswith("Bearer {env"))
        except Exception as exc:  # noqa: BLE001
            check(f"{client}: JSON parses", False, str(exc))
    check(f"{client}: url apunta a /mcp", url_ok)
    check(f"{client}: token oculto, env var referenciada", token_safe)

    jout, _ = mcp_config(client, "--json")
    try:
        j = json.loads(jout)
        check(f"{client}: --json válido", j.get("client") == client and "snippet" in j)
    except Exception as exc:  # noqa: BLE001
        check(f"{client}: --json válido", False, str(exc))

# ---------- --show-token embeds the token ----------
snippet, _ = mcp_config("generic", "--show-token")
check("--show-token incluye el token real", TOKEN in snippet)

# ---------- end-to-end MCP session using the generated config ----------
config_json, _ = mcp_config("generic")
server_cfg = json.loads(config_json)["mcpServers"]["llm-wiki"]
mcp_url = server_cfg["url"]
auth_header = server_cfg["headers"]["Authorization"].replace("${LLM_WIKI_TOKEN}", TOKEN)


def rpc(method, params, msg_id):
    body = json.dumps({"jsonrpc": "2.0", "id": msg_id, "method": method,
                       "params": params}).encode()
    req = urllib.request.Request(mcp_url, data=body, method="POST", headers={
        "Content-Type": "application/json", "Authorization": auth_header})
    with urllib.request.urlopen(req, timeout=5) as resp:
        return json.loads(resp.read())


init = rpc("initialize", {"protocolVersion": "2025-03-26",
                         "capabilities": {}, "clientInfo": {"name": "functional-test", "version": "1"}}, 1)
check("MCP initialize", init["result"]["serverInfo"]["name"] == "llm-wiki-mock")

tools = rpc("tools/list", {}, 2)
names = [t["name"] for t in tools["result"]["tools"]]
check("MCP tools/list", "wiki_search" in names and "wiki_read" in names, str(names))

search = rpc("tools/call", {"name": "wiki_search", "arguments": {"query": "hybrid retrieval"}}, 3)
text = search["result"]["content"][0]["text"]
check("MCP tools/call wiki_search", "concepts/hybrid-retrieval.md" in text, text[:100])

read = rpc("tools/call", {"name": "wiki_read", "arguments": {"path": "concepts/bm25.md"}}, 4)
text = read["result"]["content"][0]["text"]
check("MCP tools/call wiki_read", text.startswith("---") and "BM25" in text, text[:80])

try:
    body = json.dumps({"jsonrpc": "2.0", "id": 9, "method": "tools/list",
                       "params": {}}).encode()
    req = urllib.request.Request(mcp_url, data=body, method="POST",
                                 headers={"Content-Type": "application/json"})
    urllib.request.urlopen(req, timeout=5)
    check("MCP sin token rechazado", False, "server accepted unauthenticated call")
except Exception:  # noqa: BLE001
    check("MCP sin token rechazado", True)

print(f"\n{passed} checks OK, {len(failed)} fallos" + (f": {failed}" if failed else ""))
sys.exit(1 if failed else 0)
