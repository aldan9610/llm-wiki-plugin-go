#!/usr/bin/env python3
"""Mock OpenAI-compatible /embeddings endpoint for functional testing.

Deterministic hashed bag-of-words embeddings (256 dims, L2-normalized):
texts that share tokens get high cosine similarity, so the hybrid
search pipeline can be validated end-to-end offline. Logs every request
(one line per batch) to the file given as argv[2].
"""
import json
import math
import re
import sys
from http.server import BaseHTTPRequestHandler, HTTPServer

LOG_PATH = sys.argv[2] if len(sys.argv) > 2 else "/tmp/mock_embed.log"
DIM = 256


def tokenize(text):
    return re.findall(r"[a-z0-9]+", text.lower())


def embed(text):
    vec = [0.0] * DIM
    tokens = tokenize(text)
    for i, tok in enumerate(tokens):
        # position-dampened hashing: earlier tokens weigh more
        h = int(hashlib_sha256(tok)) % DIM
        w = 1.0 / math.sqrt(i + 1)
        vec[h] += w
        # bigram-ish smoothing into a second bucket
        h2 = (h * 7 + 13) % DIM
        vec[h2] += w * 0.5
    norm = math.sqrt(sum(v * v for v in vec)) or 1.0
    return [round(v / norm, 8) for v in vec]


def hashlib_sha256(tok):
    import hashlib
    return int.from_bytes(hashlib.sha256(tok.encode()).digest()[:4], "big")


class Handler(BaseHTTPRequestHandler):
    def do_POST(self):
        length = int(self.headers.get("Content-Length", 0))
        body = json.loads(self.rfile.read(length) or b"{}")
        inputs = body.get("input", [])
        if isinstance(inputs, str):
            inputs = [inputs]
        data = [
            {"object": "embedding", "index": i, "embedding": embed(t)}
            for i, t in enumerate(inputs)
        ]
        with open(LOG_PATH, "a") as fh:
            fh.write(json.dumps({
                "path": self.path,
                "model": body.get("model"),
                "auth": bool(self.headers.get("Authorization")),
                "texts": len(inputs),
                "first": (inputs[0][:60] if inputs else ""),
            }) + "\n")
        payload = json.dumps({"object": "list", "data": data,
                              "model": body.get("model")}).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(payload)))
        self.end_headers()
        self.wfile.write(payload)

    def log_message(self, *args):
        pass


if __name__ == "__main__":
    port = int(sys.argv[1])
    with open(LOG_PATH, "w") as fh:
        fh.write("")
    HTTPServer(("127.0.0.1", port), Handler).serve_forever()
