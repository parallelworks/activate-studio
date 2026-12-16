"""The TLS in front of the bed's session proxy: the Studio's address as a
machine sees it, https://studio.bed:8443. Its mode is read from DIR/tls-mode
at each connection, so a scenario switches it without a restart:

  normal    TLS 1.2 and 1.3, the usual ciphers
  mtls12    asks for a client certificate and fails the handshake without
            one, at TLS 1.2 at most, as many such proxies run
  mtls      the same, with TLS 1.3 offered too
  modern    TLS 1.3 only, with its modern ciphers

It is OpenSSL's TLS (Python's ssl), as most proxies are: a missing client
certificate ends a TLS 1.2 handshake with a handshake_failure alert, which
curl reports as `curl: (35) ... sslv3 alert handshake failure`, and a TLS 1.3
one with certificate_required after the handshake (curl 56). Each
connection is then spliced to the session proxy.

Usage: python3 -I tlsfront.py LISTEN_HOST:PORT UPSTREAM_HOST:PORT DIR
"""
import os, select, socket, ssl, sys, threading

listen, upstream, d = sys.argv[1], sys.argv[2], sys.argv[3]


def ctx(mode):
    c = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    c.load_cert_chain(os.path.join(d, "studio.pem"), os.path.join(d, "studio.key"))
    c.minimum_version = ssl.TLSVersion.TLSv1_2
    if mode in ("mtls12", "mtls"):
        c.verify_mode = ssl.CERT_REQUIRED
        c.load_verify_locations(os.path.join(d, "ca.pem"))
    if mode == "mtls12":
        c.maximum_version = ssl.TLSVersion.TLSv1_2
    if mode == "modern":
        c.minimum_version = ssl.TLSVersion.TLSv1_3
    return c


CTX = {m: ctx(m) for m in ("normal", "mtls12", "mtls", "modern")}


def mode():
    try:
        m = open(os.path.join(d, "tls-mode")).read().strip()
    except OSError:
        m = ""
    return m if m in CTX else "normal"


def splice(t, u):
    """Copies both ways in one thread, since an SSL socket is not read and
    written from two at once, until either side closes and what it sent
    has gone on."""
    t.setblocking(False)
    u.setblocking(False)
    out = {t: b"", u: b""}
    peer = {t: u, u: t}
    while True:
        w = [s for s in (t, u) if out[s]]
        if t.pending():
            rd, wr = [t], []
        else:
            rd, wr, _ = select.select([t, u], w, [], 60)
        for s in wr:
            try:
                out[s] = out[s][s.send(out[s]):]
            except (ssl.SSLWantWriteError, ssl.SSLWantReadError, BlockingIOError):
                pass
            except OSError:
                return
        for s in rd:
            try:
                x = s.recv(65536)
            except (ssl.SSLWantReadError, ssl.SSLWantWriteError, BlockingIOError):
                continue
            except OSError:
                x = b""
            if not x:
                rest = peer[s]
                rest.setblocking(True)
                try:
                    rest.sendall(out[rest])
                except OSError:
                    pass
                return
            out[peer[s]] += x


def serve(conn, addr):
    m = mode()
    try:
        t = CTX[m].wrap_socket(conn, server_side=True)
    except (ssl.SSLError, OSError) as e:
        print(f"{addr[0]} {m}: handshake failed: {e}", flush=True)
        conn.close()
        return
    h, p = upstream.rsplit(":", 1)
    try:
        u = socket.create_connection((h, int(p)))
    except OSError as e:
        print(f"{addr[0]} {m}: upstream: {e}", flush=True)
        t.close()
        return
    print(f"{addr[0]} {m}: {t.version()}", flush=True)
    try:
        splice(t, u)
    finally:
        t.close()
        u.close()


def main():
    h, p = listen.rsplit(":", 1)
    s = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    s.bind((h, int(p)))
    s.listen(64)
    while True:
        c, a = s.accept()
        threading.Thread(target=serve, args=(c, a), daemon=True).start()


main()
