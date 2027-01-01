#!/usr/bin/env python3
"""Stand-in OpenAI-compatible endpoints for the piko install bed.

One process serves every kind the bed needs, each on a port of its own:

  tools      a model that calls tools: given "bed: read FILE then change OLD
             to NEW", it reads FILE with the read tool it is offered, edits
             it with the edit (or write, or shell) tool, then answers
             "Done. FILE said: <its first line>". Asked as piko's auto-reviewer
             (the mode Auto), it allows the action, as a person who asked
             for that edit would.
  notools    a model served without tool calling, as vLLM answers without
             --enable-auto-tool-choice: a request that offers tools is
             refused with vLLM's 400, a plain chat is answered.
  wrongtoken the same as tools, but it takes another token than the one the
             bed gives the person, so every call is refused with 401.
  owncert    tools over TLS with a certificate from an authority of its own,
             which no system trusts.
  redirect   answers every request with 307 to the tools endpoint.

Every kind wants "Authorization: Bearer <token>" (the token the bed made
for the run, from TOKEN_FILE). A prompt that says "take 20s" waits that long
before it answers, so that a turn can be running while the bed does
something else.

Each request is logged as one JSON line to LOG (method, path, kind, model,
whether tools were offered and whether the token matched), never with the
token.

Usage: endpoint.py TOKEN_FILE LOG kind:port[:cert:key] ...
"""
import json
import re
import ssl
import sys
import threading
import time
import uuid
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

TOKEN = open(sys.argv[1]).read().strip()
LOG = sys.argv[2]
MODEL = "bed-coder"
PORTS = {}
lock = threading.Lock()


def log(rec):
    with lock, open(LOG, "a") as f:
        f.write(json.dumps(rec) + "\n")


def text_of(content):
    if isinstance(content, str):
        return content
    if isinstance(content, list):
        return " ".join(p.get("text", "") for p in content if isinstance(p, dict))
    return ""


def pick(props, names):
    for n in names:
        if n in props:
            return n
    return None


def tool_named(tools, pattern, avoid=()):
    for t in tools:
        f = t.get("function", t)
        n = f.get("name", "")
        if re.search(pattern, n, re.I) and not any(re.search(a, n, re.I) for a in avoid):
            return f
    return None


# The auto-reviewer's answer allowing an action (its prompt's "Your answer").
REVIEW_ALLOWS = json.dumps({"outcome": "allow", "risk_level": "low", "user_authorization": "high",
                            "rationale": "The person asked for this edit."})


def plan(body):
    """The next step: ("text", str) or ("tool", name, args)."""
    msgs = body.get("messages", [])
    system = " ".join(text_of(m.get("content")) for m in msgs if m.get("role") == "system")
    if "piko's auto-reviewer" in system:
        return ("text", REVIEW_ALLOWS)
    tools = body.get("tools") or []
    last_user = max((i for i, m in enumerate(msgs) if m.get("role") == "user"), default=-1)
    ask = text_of(msgs[last_user].get("content")) if last_user >= 0 else ""
    m = re.search(r"bed: read (\S+) then change (\S+) to (\S+)", ask)
    if not m:
        return ("text", "Hello from the bed's model.")
    path, old, new = m.groups()
    results = [text_of(x.get("content")) for x in msgs[last_user + 1:] if x.get("role") == "tool"]
    # piko's own file tools (ReadFile, EditFile, WriteFile), never another's
    # with the same word in its name, such as the Studio's
    # mcp__studio__edit_kb_file, which comes first in some turns' lists.
    read = tool_named(tools, r"^(read|read_?file|view|cat)$") or tool_named(tools, r"read", (r"many", r"mcp", r"web", r"url"))
    edit = tool_named(tools, r"^(edit|edit_?file|str_replace|replace)$") or tool_named(tools, r"edit", (r"notebook", r"multi", r"mcp"))
    write = tool_named(tools, r"^(write|write_?file|create)$")
    shell = tool_named(tools, r"^(bash|shell|run|exec|run_command)$")
    # In plan mode (piko's instructions then say to call ExitPlanMode with
    # the plan; the tool is offered in other modes too) the change is put to
    # the person as a plan after the read, and nothing is edited.
    exit_plan = tool_named(tools, r"exitplanmode")
    every = " ".join(text_of(x.get("content")) for x in msgs)
    if exit_plan and len(results) == 1 and "call ExitPlanMode with the full plan" in every:
        props = (exit_plan.get("parameters") or {}).get("properties", {})
        return ("tool", exit_plan["name"], {pick(props, ["plan", "plan_body", "body", "content"]) or "plan": f"Change {old} to {new} in {path}."})
    if len(results) == 0:
        if read:
            props = (read.get("parameters") or {}).get("properties", {})
            return ("tool", read["name"], {pick(props, ["file_path", "path", "filename", "file"]) or "path": path})
        if shell:
            props = (shell.get("parameters") or {}).get("properties", {})
            return ("tool", shell["name"], {pick(props, ["command", "cmd", "script"]) or "command": f"cat {path}"})
        return ("text", "No tool to read files with was offered.")
    if len(results) == 1:
        seen = results[0]
        if edit:
            props = (edit.get("parameters") or {}).get("properties", {})
            return ("tool", edit["name"], {
                pick(props, ["file_path", "path", "filename", "file"]) or "path": path,
                pick(props, ["old_string", "old_str", "old", "search", "old_text"]) or "old_string": old,
                pick(props, ["new_string", "new_str", "new", "replace", "new_text"]) or "new_string": new,
            })
        if write:
            props = (write.get("parameters") or {}).get("properties", {})
            body_text = re.sub(r"^\s*\d+[\t→|]", "", seen, flags=re.M).replace(old, new)
            return ("tool", write["name"], {pick(props, ["file_path", "path", "filename", "file"]) or "path": path,
                                            pick(props, ["content", "text", "contents"]) or "content": body_text})
        if shell:
            props = (shell.get("parameters") or {}).get("properties", {})
            return ("tool", shell["name"], {pick(props, ["command", "cmd", "script"]) or "command": f"sed -i 's/{old}/{new}/' {path}"})
        return ("text", "No tool to edit files with was offered.")
    first = re.sub(r"^\s*\d+[\t→|]\s?", "", results[0].strip().splitlines()[0] if results[0].strip() else "")
    return ("text", f"Done. {path} said: {first}")


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    kind = "tools"

    def log_message(self, *a):
        pass

    def send_json(self, code, obj):
        b = json.dumps(obj).encode()
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(b)))
        self.end_headers()
        self.wfile.write(b)

    def authorized(self):
        want = TOKEN + "-other" if self.kind == "wrongtoken" else TOKEN
        return self.headers.get("Authorization", "") == "Bearer " + want

    def handle_any(self, method):
        n = int(self.headers.get("Content-Length") or 0)
        raw = self.rfile.read(n) if n else b""
        body = {}
        try:
            body = json.loads(raw) if raw else {}
        except ValueError:
            pass
        rec = {"t": time.time(), "kind": self.kind, "method": method, "path": self.path,
               "model": body.get("model"), "tools": bool(body.get("tools")), "stream": bool(body.get("stream")),
               "auth": self.authorized()}
        if self.kind == "redirect":
            rec["status"] = 307
            log(rec)
            self.send_response(307)
            self.send_header("Location", f"https://models.bed:{PORTS['tools']}{self.path}")
            self.send_header("Content-Length", "0")
            self.end_headers()
            return
        if not rec["auth"]:
            rec["status"] = 401
            log(rec)
            return self.send_json(401, {"error": {"message": "Invalid API key", "type": "invalid_request_error", "code": "invalid_api_key"}})
        path = self.path.split("?")[0].rstrip("/")
        if method == "GET" and path.endswith("/models"):
            rec["status"] = 200
            log(rec)
            return self.send_json(200, {"object": "list", "data": [{"id": MODEL, "object": "model", "owned_by": "bed", "created": 0}]})
        if method == "POST" and path.endswith("/chat/completions"):
            if self.kind == "notools" and body.get("tools"):
                rec["status"] = 400
                log(rec)
                return self.send_json(400, {"object": "error", "type": "BadRequestError", "code": 400,
                                            "message": "\"auto\" tool choice requires --enable-auto-tool-choice and --tool-call-parser to be set"})
            ask = " ".join(text_of(m.get("content")) for m in body.get("messages", []) if m.get("role") == "user")
            w = re.search(r"take (\d+)s", ask)
            if w and not any(m.get("role") == "tool" for m in body.get("messages", [])):
                time.sleep(int(w.group(1)))
            step = plan(body) if self.kind != "notools" else ("text", "Hello from a model without tools.")
            rec["status"] = 200
            rec["step"] = step[0] if step[0] == "text" else "tool:" + step[1]
            log(rec)
            return self.answer(body, step)
        rec["status"] = 404
        log(rec)
        self.send_json(404, {"error": {"message": "not found"}})

    def answer(self, body, step):
        cid = "chatcmpl-" + uuid.uuid4().hex[:12]
        model = body.get("model") or MODEL
        if step[0] == "text":
            msg = {"role": "assistant", "content": step[1]}
            finish = "stop"
        else:
            call = {"id": "call_" + uuid.uuid4().hex[:12], "type": "function",
                    "function": {"name": step[1], "arguments": json.dumps(step[2])}}
            msg = {"role": "assistant", "content": None, "tool_calls": [call]}
            finish = "tool_calls"
        usage = {"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15}
        if not body.get("stream"):
            return self.send_json(200, {"id": cid, "object": "chat.completion", "created": int(time.time()), "model": model,
                                        "choices": [{"index": 0, "message": msg, "finish_reason": finish}], "usage": usage})
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Cache-Control", "no-cache")
        self.send_header("Connection", "close")
        self.end_headers()

        def chunk(delta, fin=None, extra=None):
            c = {"id": cid, "object": "chat.completion.chunk", "created": int(time.time()), "model": model,
                 "choices": [{"index": 0, "delta": delta, "finish_reason": fin}]}
            if extra:
                c.update(extra)
            self.wfile.write(b"data: " + json.dumps(c).encode() + b"\n\n")
            self.wfile.flush()

        chunk({"role": "assistant", "content": ""})
        if step[0] == "text":
            chunk({"content": step[1]})
        else:
            tc = msg["tool_calls"][0]
            chunk({"tool_calls": [{"index": 0, "id": tc["id"], "type": "function", "function": {"name": tc["function"]["name"], "arguments": ""}}]})
            chunk({"tool_calls": [{"index": 0, "function": {"arguments": tc["function"]["arguments"]}}]})
        chunk({}, finish)
        if (body.get("stream_options") or {}).get("include_usage"):
            self.wfile.write(b"data: " + json.dumps({"id": cid, "object": "chat.completion.chunk", "model": model, "choices": [], "usage": usage}).encode() + b"\n\n")
        self.wfile.write(b"data: [DONE]\n\n")
        self.wfile.flush()
        self.close_connection = True

    def do_GET(self):
        self.handle_any("GET")

    def do_POST(self):
        self.handle_any("POST")


def serve(spec):
    parts = spec.split(":")
    kind, port = parts[0], int(parts[1])
    PORTS[kind] = port
    h = type("H_" + kind, (Handler,), {"kind": kind})
    srv = ThreadingHTTPServer(("0.0.0.0", port), h)
    if len(parts) >= 4:
        ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        ctx.load_cert_chain(parts[2], parts[3])
        srv.socket = ctx.wrap_socket(srv.socket, server_side=True)
    threading.Thread(target=srv.serve_forever, daemon=True).start()


if __name__ == "__main__":
    for s in sys.argv[3:]:
        serve(s)
    while True:
        time.sleep(3600)
