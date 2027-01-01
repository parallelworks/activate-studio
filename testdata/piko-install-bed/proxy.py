#!/usr/bin/env python3
"""A CONNECT proxy for the piko install bed.

It forwards CONNECT host:port, resolving each host through MAP (host=addr,
comma-separated) first, so that in the proxy case the platform is reached
only through it. Every request is logged as a JSON line to LOG: the host
asked for and whether it was allowed. Anything but CONNECT gets 405.

Usage: proxy.py ADDR:PORT LOG [MAP]

With ALLOW set (host:port, comma-separated), only those are forwarded: any
other is refused with 403, and logged.
"""
import os
import json
import select
import socket
import sys
import threading
import time

ADDR, LOG = sys.argv[1], sys.argv[2]
ALLOW = set(a for a in os.environ.get("ALLOW", "").split(",") if a)
MAP = dict(kv.split("=", 1) for kv in (sys.argv[3].split(",") if len(sys.argv) > 3 and sys.argv[3] else []))
lock = threading.Lock()


def log(rec):
    with lock, open(LOG, "a") as f:
        f.write(json.dumps(rec) + "\n")


def pipe(a, b):
    socks = [a, b]
    try:
        while True:
            r, _, _ = select.select(socks, [], [], 300)
            if not r:
                return
            for s in r:
                d = s.recv(65536)
                if not d:
                    return
                (b if s is a else a).sendall(d)
    finally:
        a.close()
        b.close()


def handle(c):
    try:
        head = b""
        while b"\r\n\r\n" not in head and len(head) < 65536:
            d = c.recv(4096)
            if not d:
                return c.close()
            head += d
        line = head.split(b"\r\n", 1)[0].decode(errors="replace")
        parts = line.split()
        if len(parts) < 2 or parts[0] != "CONNECT":
            log({"t": time.time(), "request": line, "allowed": False})
            c.sendall(b"HTTP/1.1 405 Method Not Allowed\r\nContent-Length: 0\r\n\r\n")
            return c.close()
        host, port = parts[1].rsplit(":", 1)
        if ALLOW and f"{host}:{port}" not in ALLOW:
            log({"t": time.time(), "host": host, "port": port, "allowed": False, "error": "not allowed"})
            c.sendall(b"HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\n\r\n")
            return c.close()
        addr = MAP.get(host, host)
        try:
            u = socket.create_connection((addr, int(port)), timeout=10)
        except OSError as e:
            log({"t": time.time(), "host": host, "port": port, "allowed": False, "error": str(e)})
            c.sendall(b"HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\n\r\n")
            return c.close()
        log({"t": time.time(), "host": host, "port": port, "allowed": True})
        c.sendall(b"HTTP/1.1 200 Connection Established\r\n\r\n")
        pipe(c, u)
    except OSError:
        c.close()


if __name__ == "__main__":
    h, p = ADDR.rsplit(":", 1)
    s = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    s.bind((h, int(p)))
    s.listen(64)
    while True:
        c, _ = s.accept()
        threading.Thread(target=handle, args=(c,), daemon=True).start()
