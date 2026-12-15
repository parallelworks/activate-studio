#!/usr/bin/env python3
"""The terminal end to end for deploy/linux/check_app.sh, run with the
payload's own Python so a test host needs no WebSocket client.

Usage: terminal_check.py PORT QUERY MARKER-COMMAND EXPECT [SECONDS]

Opens the Studio's terminal WebSocket (/api/terminal/socket?QUERY) on
127.0.0.1:PORT as the Studio's own page would (same Origin), types
MARKER-COMMAND and a line asking for TERM, and waits for EXPECT in the
shell's output and for TERM=xterm-256color. Exits 0 when both arrive, 1
when the shell ends or the time runs out first (printing what it said), 2
when the socket cannot be opened.

The frames are the terminal's: one type byte and a payload, 0x02 input and
0x01 resize from the page, 0x03 output, 0x04 exit and 0x05 error from the
server.
"""
import base64
import os
import socket
import struct
import sys
import time

port, query, command, expect = sys.argv[1], sys.argv[2], sys.argv[3], sys.argv[4]
limit = float(sys.argv[5]) if len(sys.argv) > 5 else 20.0
host = f'127.0.0.1:{port}'

try:
    s = socket.create_connection(('127.0.0.1', int(port)), timeout=limit)
except OSError as e:
    print(f'cannot connect: {e}')
    sys.exit(2)
key = base64.b64encode(os.urandom(16)).decode()
s.sendall((
    f'GET /api/terminal/socket?{query}&cols=100&rows=30 HTTP/1.1\r\n'
    f'Host: {host}\r\nOrigin: http://{host}\r\n'
    'Upgrade: websocket\r\nConnection: Upgrade\r\n'
    f'Sec-WebSocket-Key: {key}\r\nSec-WebSocket-Version: 13\r\n\r\n'
).encode())

buf = b''
while b'\r\n\r\n' not in buf:
    chunk = s.recv(4096)
    if not chunk:
        break
    buf += chunk
head, _, buf = buf.partition(b'\r\n\r\n')
if not head.startswith(b'HTTP/1.1 101'):
    print('refused:', (head + b'\n' + buf).decode(errors='replace')[:600])
    sys.exit(2)


def send(kind, payload):
    """One masked binary frame, as a client must send it."""
    data = bytes([kind]) + payload
    mask = os.urandom(4)
    n = len(data)
    if n < 126:
        hdr = struct.pack('!BB', 0x82, 0x80 | n)
    elif n < 65536:
        hdr = struct.pack('!BBH', 0x82, 0x80 | 126, n)
    else:
        hdr = struct.pack('!BBQ', 0x82, 0x80 | 127, n)
    s.sendall(hdr + mask + bytes(b ^ mask[i % 4] for i, b in enumerate(data)))


def frames():
    """The server's frames, as they arrive (unmasked)."""
    global buf
    while True:
        while len(buf) < 2:
            chunk = s.recv(65536)
            if not chunk:
                return
            buf += chunk
        n = buf[1] & 0x7F
        at = 2
        if n == 126:
            need = 4
        elif n == 127:
            need = 10
        else:
            need = 2
        while len(buf) < need:
            chunk = s.recv(65536)
            if not chunk:
                return
            buf += chunk
        if n == 126:
            n, at = struct.unpack('!H', buf[2:4])[0], 4
        elif n == 127:
            n, at = struct.unpack('!Q', buf[2:10])[0], 10
        while len(buf) < at + n:
            chunk = s.recv(65536)
            if not chunk:
                return
            buf += chunk
        op, payload, buf = buf[0] & 0x0F, buf[at:at + n], buf[at + n:]
        if op == 0x8:
            return
        if op == 0x2 and payload:
            yield payload


send(0x01, b'{"cols":120,"rows":40}')
send(0x02, command.encode() + b'\n')
# Only the answer holds "TERM=" right after the name; the typed line does not.
send(0x02, b"printf '%s=%s\\n' TERM \"$TERM\"\n")

seen = ''
deadline = time.time() + limit
s.settimeout(max(1.0, deadline - time.time()))
try:
    for f in frames():
        if f[0] == 0x03:
            seen += f[1:].decode(errors='replace')
            if expect in seen and 'TERM=xterm-256color' in seen:
                print('ok')
                sys.exit(0)
        elif f[0] in (0x04, 0x05):
            print('the shell ended first:', f[1:].decode(errors='replace'))
            break
        if time.time() > deadline:
            break
        s.settimeout(max(1.0, deadline - time.time()))
except (socket.timeout, OSError):
    pass
print('not seen; the shell said:', repr(seen[-800:]))
sys.exit(1)
