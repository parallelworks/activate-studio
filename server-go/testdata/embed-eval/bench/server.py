"""A tiny OpenAI-compatible embeddings endpoint for evaluation runs.

POST /v1/embeddings {"model": "...", "input": [...]} -> {"data": [...], "usage": {...}}

Vectors come from fastembed (ONNX, CPU). It is benchmark infrastructure,
not part of the product: it lets cmd/emb-eval measure real models through
the same client the Studio uses against any OpenAI-compatible endpoint.

    pip install fastembed
    python server.py 8011
"""
import json
import sys
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

from fastembed import TextEmbedding

_models = {}
_lock = threading.Lock()


def model(name):
    with _lock:
        if name not in _models:
            _models[name] = TextEmbedding(model_name=name, cache_dir="/tmp/fastembed")
        return _models[name]


class Handler(BaseHTTPRequestHandler):
    def do_POST(self):
        n = int(self.headers.get("Content-Length", "0"))
        body = json.loads(self.rfile.read(n) or b"{}")
        name = body.get("model", "")
        inputs = body.get("input", [])
        if isinstance(inputs, str):
            inputs = [inputs]
        try:
            m = model(name)
            vecs = list(m.embed(inputs))
            tokens = sum(max(1, len(t) // 4) for t in inputs)
            out = {
                "data": [{"index": i, "embedding": [float(x) for x in v]} for i, v in enumerate(vecs)],
                "usage": {"prompt_tokens": tokens, "total_tokens": tokens},
                "model": name,
            }
            payload = json.dumps(out).encode()
            self.send_response(200)
        except Exception as e:  # noqa: BLE001
            payload = json.dumps({"error": {"message": str(e)}}).encode()
            self.send_response(400)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(payload)))
        self.end_headers()
        self.wfile.write(payload)

    def do_GET(self):
        self.send_response(200)
        self.send_header("Content-Length", "2")
        self.end_headers()
        self.wfile.write(b"ok")

    def log_message(self, *args):
        pass


if __name__ == "__main__":
    port = int(sys.argv[1]) if len(sys.argv) > 1 else 8011
    ThreadingHTTPServer(("127.0.0.1", port), Handler).serve_forever()
