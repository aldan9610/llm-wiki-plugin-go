#!/usr/bin/env python3
"""Mock hosted LLM Wiki server for functional testing.

Implements the /api/v1 JSON API contract that llm-wiki-plugin-go's
`remote` client speaks (whoami, overview, wikis, tokens, pairing,
manifest, commit, changes, page, raw, search, read, diff, revision,
history, stats, lint, graph, review, settings, export) plus a minimal
Streamable-HTTP MCP endpoint at /mcp (initialize, tools/list,
tools/call) so the generated client configs can be exercised end to
end. Pages live in memory; every request is logged to argv[2].
"""
import gzip
import hashlib
import json
import re
import sys
import threading
import time
from datetime import datetime, timezone
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlparse

LOG_PATH = sys.argv[2] if len(sys.argv) > 2 else "/tmp/mock_hosted.log"
TOKEN = "test-token-123"
WIKI = "test-wiki"

LOCK = threading.Lock()


def now_iso():
    return datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


STATE = {
    "seq": 0,
    "pages": {},      # path -> {content, sha256, rev, updated_at, author}
    "raw": {},        # path -> {sha256, data}
    "commits": [],    # {seq, commit_id, created_at, author, message, paths}
    "settings": {"decisions": {"enabled": False, "backend": "stub", "model": "stub-1"},
                 "review": {"enabled": True}},
    "review_flags": [{"id": "rf-1", "status": "open", "kind": "stale", "path": "concepts/orphan-note.md",
                      "score": 0.42, "detail": "no inbound links"}],
    "tokens": [{"id": "tok-1", "label": "ci-agent", "scopes": ["read", "write"], "created_at": now_iso()}],
    "wikis": [{"id": WIKI, "created_at": now_iso(), "created_by": "ada"}],
    "pairings": [],
}


def sha(text):
    return hashlib.sha256(text.encode()).hexdigest()


def commit(author, message, ops):
    """Apply a batch of ops; returns (commit_id, seq, changed) or raises Conflict."""
    changed = []
    for op in ops:
        path, kind = op.get("path"), op.get("op")
        expected = op.get("expected_sha256", "")
        current = STATE["pages"].get(path)
        if kind in ("upsert", "delete") and expected is not None and expected != "":
            actual = current["sha256"] if current else ""
            if actual != expected:
                raise Conflict("sha_mismatch", f"{path}: expected {expected}, found {actual or 'absent'}")
        if kind == "upsert":
            if expected is None and current:
                raise Conflict("exists", f"{path}: page already exists")
            rev = (current["rev"] + 1) if current else 1
            content = op.get("content", "")
            STATE["pages"][path] = {"content": content, "sha256": sha(content), "rev": rev,
                                   "updated_at": now_iso(), "author": author}
            changed.append({"path": path, "rev": rev, "deleted": False, "sha256": sha(content)})
        elif kind == "delete":
            if current:
                del STATE["pages"][path]
                changed.append({"path": path, "rev": current["rev"] + 1, "deleted": True})
    STATE["seq"] += 1
    cid = f"c{STATE['seq']:06d}"
    STATE["commits"].append({"seq": STATE["seq"], "commit_id": cid, "created_at": now_iso(),
                             "author": author, "message": message,
                             "paths": sorted({c["path"] for c in changed})})
    return cid, STATE["seq"], changed


class Conflict(Exception):
    def __init__(self, reason, message):
        self.reason, self.message = reason, message


def search_wiki(query, top=10):
    terms = [t.lower() for t in re.findall(r"[a-z0-9]+", (query or "").lower())]
    rows = []
    for path, page in STATE["pages"].items():
        text = page["content"].lower()
        hits = sum(1 for t in terms if t in text)
        if hits == 0:
            continue
        score = round(hits / max(len(terms), 1), 4)
        snippet = next((l for l in page["content"].splitlines() if any(t in l.lower() for t in terms)), "")
        rows.append({"rel_path": path, "title": path, "type": path.split("/")[0].rstrip("s") or "page",
                     "heading_path": [], "retrievers": ["bm25"], "score": score,
                     "snippet": snippet.strip()[:120]})
    rows.sort(key=lambda r: -r["score"])
    return rows[:top]


def mcp_tool_search(query, top=5):
    rows = search_wiki(query, top)
    return "\n".join(f"{r['rel_path']}  ({r['score']})  {r['snippet']}" for r in rows) or "No results."


def mcp_tool_read(path):
    page = STATE["pages"].get(path)
    return page["content"] if page else f"page not found: {path}"


MCP_TOOLS = [
    {"name": "wiki_search",
     "description": "Search the hosted wiki.",
     "inputSchema": {"type": "object", "properties": {"query": {"type": "string"}},
                     "required": ["query"]}},
    {"name": "wiki_read",
     "description": "Read one hosted wiki page.",
     "inputSchema": {"type": "object", "properties": {"path": {"type": "string"}},
                     "required": ["path"]}},
]


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    # ---- plumbing ----
    def log_req(self, method, path, status, body_bytes=b""):
        with open(LOG_PATH, "a") as fh:
            fh.write(json.dumps({"t": now_iso(), "method": method, "path": path,
                                 "status": status, "bytes": len(body_bytes)}) + "\n")

    def send_json(self, obj, status=200):
        payload = json.dumps(obj).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(payload)))
        self.end_headers()
        self.wfile.write(payload)
        self.log_req(self.command, self.path, status, payload)

    def send_api_error(self, status, code, message, details=None):
        self.send_json({"error": {"code": code, "message": message, "details": details}}, status)

    def auth_ok(self):
        header = self.headers.get("Authorization", "")
        if header == f"Bearer {TOKEN}":
            return True
        self.send_api_error(401, "unauthorized", "bad or missing token")
        return False

    def body_json(self):
        length = int(self.headers.get("Content-Length", 0) or 0)
        raw = self.rfile.read(length) if length else b"{}"
        return json.loads(raw or b"{}")

    # ---- routing ----
    def do_GET(self):
        self.route("GET")

    def do_POST(self):
        self.route("POST")

    def do_PUT(self):
        self.route("PUT")

    def do_DELETE(self):
        self.route("DELETE")

    def do_PATCH(self):
        self.route("PATCH")

    def route(self, method):
        parsed = urlparse(self.path)
        path, query = parsed.path, parse_qs(parsed.query)
        if path == "/mcp":
            return self.handle_mcp()
        if not path.startswith("/api/v1/"):
            return self.send_api_error(404, "not_found", path)
        if not self.auth_ok():
            return None
        with LOCK:
            return self.api(method, path, query)

    # ---- MCP (Streamable HTTP) ----
    def handle_mcp(self):
        if self.headers.get("Authorization", "") != f"Bearer {TOKEN}":
            return self.send_api_error(401, "unauthorized", "bad or missing token")
        req = self.body_json()
        method = req.get("method", "")
        rid = req.get("id")
        result, error = None, None
        if method == "initialize":
            result = {"protocolVersion": "2025-03-26",
                      "capabilities": {"tools": {}},
                      "serverInfo": {"name": "llm-wiki-mock", "version": "1.0"}}
        elif method == "notifications/initialized":
            self.send_response(202)
            self.send_header("Content-Length", "0")
            self.end_headers()
            return
        elif method == "tools/list":
            result = {"tools": MCP_TOOLS}
        elif method == "tools/call":
            name = req.get("params", {}).get("name")
            args = req.get("params", {}).get("arguments", {})
            try:
                if name == "wiki_search":
                    text = mcp_tool_search(args.get("query", ""))
                elif name == "wiki_read":
                    text = mcp_tool_read(args.get("path", ""))
                else:
                    raise ValueError(f"unknown tool {name}")
                result = {"content": [{"type": "text", "text": text}], "isError": False}
            except Exception as exc:  # noqa: BLE001
                result = {"content": [{"type": "text", "text": str(exc)}], "isError": True}
        else:
            error = {"code": -32601, "message": f"method not found: {method}"}
        response = {"jsonrpc": "2.0", "id": rid, "result": result}
        if error:
            response = {"jsonrpc": "2.0", "id": rid, "error": error}
        payload = json.dumps(response).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(payload)))
        self.end_headers()
        self.wfile.write(payload)
        self.log_req("POST", "/mcp", 200, payload)

    # ---- API ----
    def api(self, method, path, query):
        if path == "/api/v1/whoami" and method == "GET":
            return self.send_json({"label": "Functional Test Agent", "wiki": WIKI,
                                   "scopes": ["read", "write", "raw:write", "admin"], "admin": True})
        if path == "/api/v1/overview" and method == "GET":
            pages = STATE["pages"]
            return self.send_json({"server_version": "mock-1.0", "seq": STATE["seq"],
                                   "pages": len(pages),
                                   "sections": sum(p["content"].count("\n## ") + 1 for p in pages.values()),
                                   "bytes": sum(len(p["content"]) for p in pages.values()),
                                   "vectors_enabled": False, "vector_lag": 0,
                                   "raw_enabled": True, "raw_files": len(STATE["raw"]),
                                   "decisions": STATE["settings"]["decisions"],
                                   "open_review_flags": sum(1 for f in STATE["review_flags"]
                                                            if f["status"] == "open")})
        if path == "/api/v1/admin/wikis":
            if method == "POST":
                body = self.body_json()
                wid = body.get("id", "")
                if not re.match(r"^[a-z0-9-]{1,40}$", wid):
                    return self.send_api_error(422, "invalid", "bad wiki id")
                created = not any(w["id"] == wid for w in STATE["wikis"])
                if created:
                    STATE["wikis"].append({"id": wid, "created_at": now_iso(), "created_by": "ada"})
                return self.send_json({"id": wid, "created": created})
            return self.send_json(STATE["wikis"])
        if path == "/api/v1/admin/tokens":
            if method == "POST":
                body = self.body_json()
                tok = {"id": f"tok-{len(STATE['tokens']) + 1}", "label": body.get("label", "agent"),
                       "scopes": body.get("scopes", ["read"]), "created_at": now_iso()}
                STATE["tokens"].append(tok)
                return self.send_json({"token": f"agent-secret-{tok['id']}",
                                       "info": {"id": tok["id"], "label": tok["label"],
                                                "scopes": tok["scopes"], "created_at": tok["created_at"]}})
            if method == "GET":
                if query.get("wiki"):
                    return self.send_json([t for t in STATE["tokens"]])
                return self.send_json(STATE["tokens"])
        if path.startswith("/api/v1/admin/tokens/") and method == "DELETE":
            tid = path.rsplit("/", 1)[1]
            STATE["tokens"] = [t for t in STATE["tokens"] if t["id"] != tid]
            return self.send_json({"revoked": tid})
        if path == "/api/v1/admin/pairing-codes" and method == "POST":
            code = f"PAIR-{int(time.time()) % 100000:05d}"
            exp = now_iso()
            STATE["pairings"].append(code)
            return self.send_json({"code": code, "expires_at": exp, "one_time": True})
        if path == "/api/v1/manifest" and method == "GET":
            return self.send_json({"seq": STATE["seq"],
                                   "pages": {p: v["sha256"] for p, v in STATE["pages"].items()},
                                   "raw": {r: v["sha256"] for r, v in STATE["raw"].items()}})
        if path == "/api/v1/commit" and method == "POST":
            body = self.body_json()
            try:
                cid, seq, changed = commit(self.headers.get("X-Agent", "agent"),
                                           body.get("message", ""), body.get("ops", []))
            except Conflict as exc:
                return self.send_api_error(409, "conflict", exc.message,
                                           {"reason": exc.reason})
            return self.send_json({"commit_id": cid, "seq": seq, "changed": changed})
        if path == "/api/v1/revert" and method == "POST":
            cid = self.body_json().get("commit_id", "")
            target = next((c for c in STATE["commits"] if c["commit_id"] == cid), None)
            if not target:
                return self.send_api_error(404, "not_found", "no such commit")
            inverse = []
            for entry in target["paths"]:
                page = STATE["pages"].get(entry)
                inverse.append({"op": "delete" if page else "upsert", "path": entry,
                                "content": (page or {}).get("content", "")})
            new_cid, seq, _ = commit("agent", f"revert {cid}", inverse)
            return self.send_json({"commit_id": new_cid, "seq": seq, "reverted": cid})
        if path == "/api/v1/changes" and method == "GET":
            since = int(query.get("since", ["0"])[0])
            limit = int(query.get("limit", ["100"])[0])
            entries = []
            for c in STATE["commits"]:
                if c["seq"] <= since:
                    continue
                for p in c["paths"]:
                    page = STATE["pages"].get(p)
                    if page:
                        entries.append({"path": p, "sha256": page["sha256"],
                                        "rev": page["rev"], "updated_at": page["updated_at"]})
                    else:
                        entries.append({"path": p, "deleted": True})
                    if len(entries) >= limit:
                        break
                if len(entries) >= limit:
                    break
            return self.send_json({"changes": entries, "next_since": STATE["seq"]})
        if path == "/api/v1/page" and method == "GET":
            rel = query.get("path", [""])[0]
            page = STATE["pages"].get(rel)
            if not page:
                return self.send_api_error(404, "not_found", f"no page {rel}")
            return self.send_json({"path": rel, "content": page["content"],
                                   "sha256": page["sha256"], "rev": page["rev"]})
        if path == "/api/v1/raw" and method == "GET":
            prefix = query.get("prefix", [""])[0]
            return self.send_json([{"path": p, "sha256": v["sha256"], "bytes": len(v["data"]),
                                    "content_type": "text/markdown", "uploaded_at": now_iso()}
                                   for p, v in sorted(STATE["raw"].items()) if p.startswith(prefix)])
        if path.startswith("/api/v1/raw/"):
            rel = path[len("/api/v1/raw/"):]
            if method == "PUT":
                length = int(self.headers.get("Content-Length", 0) or 0)
                data = self.rfile.read(length)
                STATE["raw"][rel] = {"data": data, "sha256": hashlib.sha256(data).hexdigest()}
                return self.send_json({"path": rel, "stored": True})
            if method == "GET":
                item = STATE["raw"].get(rel)
                if not item:
                    return self.send_api_error(404, "not_found", f"no raw file {rel}")
                self.send_response(200)
                self.send_header("Content-Type", "application/octet-stream")
                self.send_header("Content-Length", str(len(item["data"])))
                self.end_headers()
                self.wfile.write(item["data"])
                return self.log_req("GET", self.path, 200, item["data"])
        if path == "/api/v1/search" and method == "POST":
            body = self.body_json()
            return self.send_json({"mode": "lexical",
                                   "results": search_wiki(body.get("query", ""),
                                                          body.get("top", 10)),
                                   "vector_lag": 0})
        if path == "/api/v1/read" and method == "POST":
            body = self.body_json()
            pages = []
            for rel in body.get("paths", []):
                page = STATE["pages"].get(rel)
                if not page:
                    return self.send_api_error(404, "not_found", f"no page {rel}")
                pages.append({"path": rel, "content": page["content"], "rev": page["rev"],
                              "sha256": page["sha256"]})
            return self.send_json({"pages": pages})
        if path == "/api/v1/history" and method == "GET":
            path_filter = query.get("path", [""])[0]
            limit = int(query.get("limit", ["20"])[0])
            commits = [c for c in STATE["commits"]
                       if not path_filter or path_filter in c["paths"]][:limit]
            return self.send_json(commits)
        if path == "/api/v1/diff" and method == "GET":
            page_path = query.get("path", [""])[0]
            frm, to = query.get("from", ["1"])[0], query.get("to", ["2"])[0]
            return self.send_json({"path": page_path,
                                   "diff": f"--- {page_path} rev {frm}\n+++ {page_path} rev {to}\n"
                                           "-(revision {frm} content)\n+(revision {to} content)\n"})
        if path == "/api/v1/revision" and method == "GET":
            return self.send_json({"content": "# old revision\n\n(twice removed)\n",
                                  "rev": 1})
        if path == "/api/v1/stats" and method == "GET":
            pages = STATE["pages"]
            by_type = {}
            for p in pages:
                by_type[p.split("/")[0].rstrip("s") or "page"] = by_type.get(p.split("/")[0].rstrip("s") or "page", 0) + 1
            return self.send_json({"pages": len(pages), "bytes": sum(len(v["content"]) for v in pages.values()),
                                   "raw_files": len(STATE["raw"]), "seq": STATE["seq"],
                                   "pages_by_type": by_type})
        if path == "/api/v1/lint" and method == "POST":
            body = self.body_json()
            return self.send_json({"ok": body.get("fast", False) is False,
                                   "findings": [{"kind": "orphan", "path": "concepts/orphan-note.md"}]})
        if path == "/api/v1/graph" and method == "POST":
            body = self.body_json()
            op = body.get("op", "neighbors")
            node = body.get("node", "")
            return self.send_json({"op": op, "node": node,
                                   "neighbors": [{"node": "concept:bm25", "edges": 1}],
                                   "note": "mock graph response"})
        if path == "/api/v1/review" and method == "GET":
            status = query.get("status", ["all"])[0]
            return self.send_json([f for f in STATE["review_flags"]
                                   if status == "all" or f["status"] == status])
        if path.startswith("/api/v1/review/") and method == "POST":
            rid = path[len("/api/v1/review/"):]
            new = self.body_json().get("status", "resolved")
            for f in STATE["review_flags"]:
                if f["id"] == rid:
                    f["status"] = new
            return self.send_json({"id": rid, "status": new})
        if path == "/api/v1/settings":
            if method == "GET":
                return self.send_json(STATE["settings"])
            if method == "PATCH":
                patch = self.body_json()

                def merge(dst, src):
                    for key, value in src.items():
                        if isinstance(value, dict) and isinstance(dst.get(key), dict):
                            merge(dst[key], value)
                        else:
                            dst[key] = value
                merge(STATE["settings"], patch)
                return self.send_json(STATE["settings"])
        if path == "/api/v1/export" and method == "GET":
            lines = []
            for p, v in sorted(STATE["pages"].items()):
                lines.append(json.dumps({"path": p, "content": v["content"],
                                         "sha256": v["sha256"], "updated_at": v["updated_at"]}))
            lines.append(json.dumps({"done": True, "seq": STATE["seq"]}))
            payload = ("\n".join(lines) + "\n").encode()
            self.send_response(200)
            self.send_header("Content-Type", "application/x-ndjson")
            self.send_header("Content-Length", str(len(payload)))
            self.end_headers()
            self.wfile.write(payload)
            return self.log_req("GET", self.path, 200, payload)
        return self.send_api_error(404, "not_found", f"{method} {path}")


if __name__ == "__main__":
    with open(LOG_PATH, "w") as fh:
        fh.write("")
    # seed one page so the wiki is non-empty before import
    STATE["pages"]["index.md"] = {"content": "# Index\n\nHosted mock wiki.\n",
                                  "sha256": sha("# Index\n\nHosted mock wiki.\n"),
                                  "rev": 1, "updated_at": now_iso(), "author": "server"}
    STATE["seq"] = 1
    STATE["commits"].append({"seq": 1, "commit_id": "c000001", "created_at": now_iso(),
                             "author": "server", "message": "seed", "paths": ["index.md"]})
    ThreadingHTTPServer(("127.0.0.1", int(sys.argv[1])), Handler).serve_forever()
