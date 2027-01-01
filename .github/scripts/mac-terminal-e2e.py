#!/usr/bin/env python3
# A terminal of the Studio's, opened as its page opens one: a WebSocket on
# GET /api/terminal/socket with the page's Origin, whose binary frames are
# a kind byte (2 input, 3 output, 5 error) and the bytes. Standard library
# only, for a macOS runner's python3.
#
#   mac-terminal-e2e.py hold API PIDFILE LOG
#       opens a shell, has it write its process id to PIDFILE, prints
#       "ready" once it has, and then keeps the socket open, writing what
#       the shell says to LOG, until the server closes it; the last line of
#       LOG is then "closed after N s".
#   mac-terminal-e2e.py echo API
#       opens a shell, types a command, and prints "ok" once its answer
#       comes back; exits 1 after 30 s without it.
import base64, os, socket, struct, sys, time, urllib.parse


def connect(api):
    u = urllib.parse.urlparse(api)
    host, port = u.hostname, u.port or 80
    s = socket.create_connection((host, port), timeout=30)
    key = base64.b64encode(os.urandom(16)).decode()
    req = (
        f"GET /api/terminal/socket?cols=100&rows=30 HTTP/1.1\r\n"
        f"Host: {host}:{port}\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"
        f"Sec-WebSocket-Key: {key}\r\nSec-WebSocket-Version: 13\r\n"
        f"Origin: http://{host}:{port}\r\n\r\n"
    )
    s.sendall(req.encode())
    head = b""
    while b"\r\n\r\n" not in head:
        b = s.recv(1)
        if not b:
            raise SystemExit("the server closed the connection before answering")
        head += b
    status = head.split(b"\r\n", 1)[0].decode(errors="replace")
    if " 101 " not in status + " ":
        rest = s.recv(4096).decode(errors="replace")
        raise SystemExit(f"no terminal: {status} {rest.strip()[:300]}")
    return s


def send(s, kind, data):
    payload = bytes([kind]) + data
    mask = os.urandom(4)
    n = len(payload)
    if n < 126:
        h = struct.pack("!BB", 0x82, 0x80 | n)
    elif n < 65536:
        h = struct.pack("!BBH", 0x82, 0x80 | 126, n)
    else:
        h = struct.pack("!BBQ", 0x82, 0x80 | 127, n)
    s.sendall(h + mask + bytes(b ^ mask[i % 4] for i, b in enumerate(payload)))


def exact(s, n):
    out = b""
    while len(out) < n:
        b = s.recv(n - len(out))
        if not b:
            raise EOFError
        out += b
    return out


def frames(s):
    """Yields (kind, bytes) for each data frame, until the socket closes."""
    while True:
        try:
            b0, b1 = exact(s, 2)
        except (EOFError, OSError):
            return
        n = b1 & 0x7F
        if n == 126:
            n = struct.unpack("!H", exact(s, 2))[0]
        elif n == 127:
            n = struct.unpack("!Q", exact(s, 8))[0]
        data = exact(s, n) if n else b""
        op = b0 & 0x0F
        if op == 8:
            return
        if op == 9:  # ping: answered, as a browser does
            mask = os.urandom(4)
            s.sendall(struct.pack("!BB", 0x8A, 0x80 | len(data)) + mask + bytes(x ^ mask[i % 4] for i, x in enumerate(data)))
            continue
        if op in (1, 2) and data:
            yield data[0], data[1:]


def hold(api, pidfile, log):
    s = connect(api)
    mark = "E2E-%d" % os.getpid()
    send(s, 2, f"echo $$ > '{pidfile}'; echo {mark}-READY\r".encode())
    t0 = time.time()
    ready = False
    with open(log, "ab") as f:
        s.settimeout(None)
        for kind, data in frames(s):
            f.write(data)
            f.flush()
            if not ready and (mark + "-READY").encode() in data and os.path.exists(pidfile):
                ready = True
                print("ready", flush=True)
        f.write(f"\nclosed after {round(time.time() - t0)} s\n".encode())
    if not ready:
        sys.exit(1)


def echo(api):
    s = connect(api)
    mark = "E2E-%d" % os.getpid()
    send(s, 2, f"echo {mark}-$((6*7))\r".encode())
    s.settimeout(30)
    seen = b""
    try:
        for kind, data in frames(s):
            if kind == 5:
                raise SystemExit("terminal error: " + data.decode(errors="replace"))
            seen += data
            if f"{mark}-42".encode() in seen:
                print("ok")
                return
    except socket.timeout:
        pass
    raise SystemExit("no answer from the terminal; it said: " + seen.decode(errors="replace")[-300:])


if __name__ == "__main__":
    if sys.argv[1] == "hold":
        hold(sys.argv[2], sys.argv[3], sys.argv[4])
    elif sys.argv[1] == "echo":
        echo(sys.argv[2])
    else:
        raise SystemExit("usage: hold API PIDFILE LOG | echo API")
