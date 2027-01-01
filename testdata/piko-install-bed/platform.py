#!/usr/bin/env python3
"""The stand-in platform of the piko install bed.

It serves what the Studio and pw read from an ACTIVATE platform to install
and update pw with piko, and to sign pw in with a code:

  GET  /api/settings                 {"version": ...}, the platform's version
  GET  /api/platform/deployment      {"releaseVersion", "buildVersion", ...}
  GET  /cli/manifest.json            the signed manifest of the release
  GET  /cli/pw-linux-amd64           the release's pw
  GET  /api/oidc/.well-known/openid-configuration
  POST /api/oidc/device_authorization, /api/oidc/token, /api/oidc/register
                                     a device-code issuer that shows the code
                                     BEDC-0DE1 and never approves it

With the file SIGNIN_FILE ("<key> <account>", a key made up for the run;
the case signed-endpoint-after writes it), a request with that key (a
bearer, or Basic as pw sends it) is the account's, as a signed-in pw and
the Studio ask: who it is (GET /api/auth/whoami, and its organization),
its sessions (none), ACTIVATE's one model (bed:bed/bed-activate, GET
/api/openai/v1/models) and its answers (POST
/api/openai/v1/chat/completions), which the bed's tools model gives
(MODEL_UPSTREAM, with the run's model token). Any other request with the
key answers {}. Without the file, or with another key, nothing of this is
served: no sign-in is real.

Which release it serves, and what goes wrong, is the file MODE_FILE, read at
each request: "<release> [fault]", such as "v8.3.0" or "v8.4.0 half". The
releases are folders of RELEASES (the one served, named in RELEASES/served,
and the stand-ins made from it: see versions.py), each with
manifest.json, pw-linux-amd64 and, for the bed's own, manifest-*.json
variants made by mkreleases.py. Faults:

  wrong-digest     a manifest, rightly signed, whose digest is not the file's
  wrong-signature  the manifest with one byte of its signature changed
  no-manifest      404 for the manifest
  half             the file stops half way, its length promised whole
  slow             the file at SLOW bytes a second (default 400)
  stall            the file's first 64 KB (or half), then nothing, the connection held
                   open for 10 minutes
  redirect         the file is a 302 to another host (elsewhere.bed)
  404              404 for the file
  down             every request refused with 503

Every request is logged as a JSON line to LOG.

Usage: platform.py ADDR:PORT CERT KEY RELEASES MODE_FILE LOG [REDIRECT_PORT]
"""
import base64
import json
import os
import ssl
import sys
import threading
import time
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

ADDR, CERT, KEY, RELEASES, MODE_FILE, LOG = sys.argv[1:7]
REDIRECT_PORT = int(sys.argv[7]) if len(sys.argv) > 7 else 8444
SERVED = open(os.path.join(RELEASES, "served")).read().strip()
SLOW = int(os.environ.get("SLOW", "400"))
SIGNIN_FILE = os.environ.get("SIGNIN_FILE", "/run/bed/activate-signin")
MODEL_UPSTREAM = os.environ.get("MODEL_UPSTREAM", "https://models.bed:8101/v1")
MODEL_TOKEN_FILE = os.environ.get("MODEL_TOKEN_FILE", "/run/bed/model-token")
# The platform names a model owner:provider/model-name, as piko asks.
ACTIVATE_MODEL, UPSTREAM_MODEL = "bed:bed/bed-activate", "bed-coder"
lock = threading.Lock()


def mode():
    try:
        parts = open(MODE_FILE).read().split()
    except OSError:
        parts = []
    return (parts[0] if parts else SERVED), (parts[1] if len(parts) > 1 else "")


def signin():
    """The made-up key and its account, or (None, None)."""
    try:
        key, account = open(SIGNIN_FILE).read().split()[:2]
        return key, account
    except (OSError, ValueError):
        return None, None


def log(rec):
    with lock, open(LOG, "a") as f:
        f.write(json.dumps(rec) + "\n")


class H(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    server_version = "bed-platform"

    def log_message(self, *a):
        pass

    def send_bytes(self, code, b, ctype="application/json", extra=None):
        self.send_response(code)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(b)))
        for k, v in (extra or {}).items():
            self.send_header(k, v)
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(b)

    def send_obj(self, code, o):
        self.send_bytes(code, json.dumps(o).encode())

    def do_HEAD(self):
        self.do_GET()

    def do_GET(self):
        rel, fault = mode()
        path = self.path.split("?")[0]
        log({"t": time.time(), "method": self.command, "host": self.headers.get("Host", ""), "path": self.path, "release": rel, "fault": fault,
             "via": self.headers.get("Via", ""), "ua": self.headers.get("User-Agent", ""), "accept": self.headers.get("Accept-Encoding", ""), "auth": self.auth_kind()})
        if fault == "down":
            return self.send_obj(503, {"error": "down"})
        d = os.path.join(RELEASES, rel)
        if path == "/api/settings":
            return self.send_obj(200, {"version": rel, "platformName": "Bed platform", "maintenanceMode": False})
        if path == "/api/platform/deployment":
            return self.send_obj(200, {"releaseVersion": rel, "buildVersion": rel, "artifactVersion": rel, "sourceCommit": "0" * 40})
        if path == "/api/oidc/.well-known/openid-configuration":
            base = "https://" + self.headers.get("Host", "platform.bed:8443")
            o = json.load(open(os.path.join(os.path.dirname(os.path.abspath(__file__)), "oidc.json")))
            return self.send_obj(200, json.loads(json.dumps(o).replace("https://activate.parallel.works", base)))
        if path == "/cli/manifest.json":
            if fault == "no-manifest":
                return self.send_obj(404, {"error": "not found"})
            name = {"wrong-digest": "manifest-wrong-digest.json", "wrong-signature": "manifest-wrong-signature.json"}.get(fault, "manifest.json")
            f = os.path.join(d, name)
            if not os.path.exists(f):
                f = os.path.join(d, "manifest.json")
            return self.send_bytes(200, open(f, "rb").read())
        if path.startswith("/cli/pw-"):
            f = os.path.join(d, os.path.basename(path))
            if fault == "404" or not os.path.exists(f):
                return self.send_obj(404, {"error": "not found"})
            if fault == "redirect":
                self.send_response(302)
                self.send_header("Location", f"https://elsewhere.bed:{REDIRECT_PORT}{path}")
                self.send_header("Content-Length", "0")
                self.end_headers()
                return
            # Gzipped when asked, as the platform serves it.
            gz = "gzip" in (self.headers.get("Accept-Encoding") or "") and os.path.exists(f + ".gz")
            if gz:
                f += ".gz"
            size = os.path.getsize(f)
            self.send_response(200)
            self.send_header("Content-Type", "application/octet-stream")
            if gz:
                self.send_header("Content-Encoding", "gzip")
            self.send_header("Content-Length", str(size))
            self.end_headers()
            if self.command == "HEAD":
                return
            with open(f, "rb") as fh:
                if fault == "half":
                    self.wfile.write(fh.read(size // 2))
                    self.wfile.flush()
                    self.close_connection = True
                    self.connection.shutdown(2)
                    return
                if fault == "stall":
                    self.wfile.write(fh.read(min(64 << 10, size // 2)))
                    self.wfile.flush()
                    time.sleep(600)
                    self.close_connection = True
                    return
                if fault == "slow":
                    while True:
                        b = fh.read(max(SLOW // 10, 1))
                        if not b:
                            break
                        self.wfile.write(b)
                        self.wfile.flush()
                        time.sleep(0.1)
                    return
                while True:
                    b = fh.read(1 << 20)
                    if not b:
                        break
                    self.wfile.write(b)
            return
        if self.signed_in():
            return self.signed_get(path)
        self.send_obj(404, {"error": "not found"})

    def auth_kind(self):
        """How a request names its key, never the key itself."""
        a = self.headers.get("Authorization", "").split(" ")[0]
        return " ".join(x for x in (a, "X-Api-Key" if self.headers.get("X-Api-Key") else "") if x)

    def signed_in(self):
        """The key as a bearer, or as either part of Basic, as pw sends it."""
        key, _ = signin()
        if key is None:
            return False
        kind, _, val = self.headers.get("Authorization", "").partition(" ")
        if kind == "Bearer":
            return val == key
        if kind == "Basic":
            try:
                return key in base64.b64decode(val).decode().split(":", 1)
            except ValueError:
                return False
        return False

    def signed_get(self, path):
        _, account = signin()
        if path == "/api/auth/whoami":
            return self.send_bytes(200, ("user:" + account).encode(), "text/plain")
        if path == "/api/auth/whoami/organization":
            return self.send_obj(200, "bed")
        if path == "/api/sessions":
            return self.send_obj(200, [])
        if path == "/api/code/sessions":
            return self.send_obj(200, {"machines": [], "sessions": []})
        if path.endswith("/openai/v1/models"):
            return self.send_obj(200, {"object": "list", "data": [{"id": ACTIVATE_MODEL, "object": "model", "owned_by": "bed"}]})
        return self.send_obj(200, {})

    def signed_completion(self, body):
        """ACTIVATE's model answers as the bed's tools model does."""
        try:
            q = json.loads(body or "{}")
        except ValueError:
            return self.send_obj(400, {"error": "not JSON"})
        q["model"] = UPSTREAM_MODEL
        token = open(MODEL_TOKEN_FILE).read().strip()
        req = urllib.request.Request(MODEL_UPSTREAM + "/chat/completions", data=json.dumps(q).encode(), method="POST",
                                     headers={"Content-Type": "application/json", "Authorization": "Bearer " + token})
        try:
            res = urllib.request.urlopen(req, timeout=300)
        except urllib.error.HTTPError as e:
            return self.send_bytes(e.code, e.read())
        except OSError as e:
            return self.send_obj(502, {"error": str(e)})
        self.send_response(res.status)
        self.send_header("Content-Type", res.headers.get("Content-Type", "application/json"))
        self.send_header("Connection", "close")
        self.end_headers()
        self.close_connection = True
        while True:
            b = res.read1(65536) if hasattr(res, "read1") else res.read(65536)
            if not b:
                break
            self.wfile.write(b)
            self.wfile.flush()

    def do_POST(self):
        n = int(self.headers.get("Content-Length") or 0)
        body = self.rfile.read(n).decode(errors="replace") if n else ""
        path = self.path.split("?")[0]
        log({"t": time.time(), "method": "POST", "path": self.path, "body": body[:200]})
        base = "https://" + self.headers.get("Host", "platform.bed:8443")
        if path == "/api/oidc/device_authorization":
            return self.send_obj(200, {"device_code": "bed-device-code", "user_code": "BEDC-0DE1",
                                       "verification_uri": base + "/device",
                                       "verification_uri_complete": base + "/device?user_code=BEDC-0DE1",
                                       "expires_in": 900, "interval": 2})
        if path == "/api/oidc/token":
            return self.send_obj(400, {"error": "authorization_pending"})
        if path == "/api/oidc/register":
            return self.send_obj(201, {"client_id": "bed-client", "client_id_issued_at": 0, "token_endpoint_auth_method": "none"})
        if self.signed_in():
            if path.endswith("/openai/v1/chat/completions"):
                return self.signed_completion(body)
            return self.send_obj(200, {})
        self.send_obj(404, {"error": "not found"})


def serve(addr, handler):
    host, port = addr.rsplit(":", 1)
    srv = ThreadingHTTPServer((host, int(port)), handler)
    ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    ctx.load_cert_chain(CERT, KEY)
    srv.socket = ctx.wrap_socket(srv.socket, server_side=True)
    return srv


if __name__ == "__main__":
    # The other host a redirect points to: it would serve the file, and
    # must never be asked for it.
    other = serve(f"0.0.0.0:{REDIRECT_PORT}", H)
    threading.Thread(target=other.serve_forever, daemon=True).start()
    serve(ADDR, H).serve_forever()
