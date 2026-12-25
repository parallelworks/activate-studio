#!/usr/bin/env bash
# Tests deploy/common/download.sh (through lib.sh) against a stand-in
# server on loopback (CI's gufi job runs it): a failure of the moment (5xx,
# 429, an empty reply, a stalled transfer, a refused connection) is tried
# again; a 404, a certificate not trusted and a wrong checksum fail at
# once; fetch tries each mirror once a round; and gh_download, with a
# stand-in gh, tries again on gh's HTTP 5xx and 429 and a reset, not on a
# 404 or a release not found. Needs python3, curl and openssl; no network
# beyond loopback.
#
# Usage: deploy/common/test_download.sh
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
NAME=test_download
# shellcheck source=lib.sh
. "$HERE/lib.sh"
# shellcheck source=download.sh
. "$HERE/download.sh"
DOWNLOAD_WAITS="0 0 0"

T="$(mktemp -d)"
SERVER_PID=''
cleanup() {
  [ -z "$SERVER_PID" ] || kill "$SERVER_PID" 2>/dev/null || true
  rm -rf "$T"
}
trap cleanup EXIT

# The stand-in: each path answers by its name, one answer a request, in
# turn (the last answer repeats); /count/PATH says how many requests PATH
# had. Plain on one port, TLS with a certificate no one trusts on the other.
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj /CN=127.0.0.1 \
  -keyout "$T/key.pem" -out "$T/cert.pem" >/dev/null 2>&1
cat >"$T/server.py" <<'PY'
import http.server, socketserver, ssl, sys, threading, time

BODY = b"the file\n"
PLAN = {
    "/ok": ["200"],
    "/503-503-200": ["503", "503", "200"],
    "/429-200": ["429", "200"],
    "/500": ["500"],
    "/404": ["404"],
    "/empty-200": ["empty", "200"],
    "/stall-200": ["stall", "200"],
    "/mirror-a": ["503"],
    "/mirror-b": ["404"],
    "/mirror-c": ["503", "200"],
}
seen = {}
lock = threading.Lock()

class H(http.server.BaseHTTPRequestHandler):
    def log_message(self, *a):
        pass

    def do_GET(self):
        if self.path.startswith("/count/"):
            n = str(seen.get(self.path[len("/count"):], 0)).encode()
            self.send_response(200); self.send_header("Content-Length", str(len(n))); self.end_headers(); self.wfile.write(n)
            return
        with lock:
            i = seen.get(self.path, 0)
            seen[self.path] = i + 1
        plan = PLAN.get(self.path, ["404"])
        a = plan[min(i, len(plan) - 1)]
        if a == "empty":
            self.close_connection = True
            return
        if a == "stall":
            self.send_response(200); self.send_header("Content-Length", "1000000"); self.end_headers()
            self.wfile.write(b"x" * 10); self.wfile.flush()
            time.sleep(30)
            return
        code = int(a)
        body = BODY if code == 200 else b"no\n"
        self.send_response(code); self.send_header("Content-Length", str(len(body))); self.end_headers(); self.wfile.write(body)

class S(socketserver.ThreadingMixIn, http.server.HTTPServer):
    daemon_threads = True
    allow_reuse_address = True

plain = S(("127.0.0.1", 0), H)
tls = S(("127.0.0.1", 0), H)
ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
ctx.load_cert_chain(sys.argv[1], sys.argv[2])
tls.socket = ctx.wrap_socket(tls.socket, server_side=True)
# A port nothing listens on, for a refused connection.
closed = socketserver.TCPServer(("127.0.0.1", 0), H)
refused = closed.server_address[1]
closed.server_close()
with open(sys.argv[3] + ".part", "w") as f:
    f.write("%d %d %d\n" % (plain.server_address[1], tls.server_address[1], refused))
import os
os.rename(sys.argv[3] + ".part", sys.argv[3])
threading.Thread(target=tls.serve_forever, daemon=True).start()
plain.serve_forever()
PY
python3 -I "$T/server.py" "$T/cert.pem" "$T/key.pem" "$T/ports" &
SERVER_PID=$!
for _ in $(seq 100); do [ -f "$T/ports" ] && break; sleep 0.1; done
[ -f "$T/ports" ] || { echo "the stand-in did not start" >&2; exit 1; }
read -r PORT TLS_PORT REFUSED <"$T/ports"
U="http://127.0.0.1:$PORT"
SUM="$(printf 'the file\n' | { sha256sum 2>/dev/null || shasum -a 256; } | awk '{print $1}')"

FAILS=0
ok() { echo "ok   $*"; }
bad() { echo "FAIL $*"; FAILS=$((FAILS + 1)); }
count() { curl -fsS "$U/count$1"; }
# expect DESCRIPTION WANT_RC PATH TRIES: download PATH, its result and how
# many requests it made.
expect() {
  local what="$1" want="$2" path="$3" tries="$4" rc=0 n
  download "$U$path" "$T/out" >"$T/log" 2>&1 || rc=$?
  n="$(count "$path")"
  if [ "$rc" = "$want" ] && [ "$n" = "$tries" ]; then
    ok "$what ($n requests)"
  else
    bad "$what: exit $rc (want $want), $n requests (want $tries)"
    sed 's/^/     /' "$T/log"
  fi
  if [ "$want" = 0 ]; then
    [ "$(cat "$T/out" 2>/dev/null)" = "the file" ] && ok "  and the file arrived" || bad "  the file did not arrive"
  else
    [ ! -e "$T/out" ] && ok "  and nothing is left" || bad "  a file is left: $T/out"
  fi
  rm -f "$T/out"
}

expect "503 twice, then the file" 0 /503-503-200 3
expect "429, then the file" 0 /429-200 2
expect "an empty reply, then the file" 0 /empty-200 2
expect "500 every time: four tries, then it fails" 1 /500 4
expect "404: one try" 1 /404 1
# A transfer that stops: --speed-time here is a few seconds, not a minute
# (the later option wins).
rc=0
download "$U/stall-200" "$T/out" --speed-time 2 >"$T/log" 2>&1 || rc=$?
n="$(count /stall-200)"
[ "$rc" = 0 ] && [ "$n" = 2 ] && [ "$(cat "$T/out")" = "the file" ] && ok "a stalled transfer, then the file ($n requests)" ||
  { bad "a stalled transfer: exit $rc, $n requests"; sed 's/^/     /' "$T/log"; }
rm -f "$T/out"

# A refused connection: tried again (four tries, each said).
rc=0
download "http://127.0.0.1:$REFUSED/x" "$T/out" >"$T/log" 2>&1 || rc=$?
n="$(grep -c 'trying again' "$T/log" || true)"
[ "$rc" = 1 ] && [ "$n" = 3 ] && ok "a refused connection: four tries" || { bad "a refused connection: exit $rc, $n waits"; sed 's/^/     /' "$T/log"; }

# A certificate no one trusts: one try, curl's 60, not tried again.
rc=0
download "https://127.0.0.1:$TLS_PORT/ok" "$T/out" >"$T/log" 2>&1 || rc=$?
n="$(grep -c 'trying again' "$T/log" || true)"
[ "$rc" = 1 ] && [ "$n" = 0 ] && grep -q 'curl: (60)' "$T/log" && ok "a certificate not trusted: one try" ||
  { bad "a certificate not trusted: exit $rc, $n waits"; sed 's/^/     /' "$T/log"; }

# fetch with a wrong checksum: one request, no other round.
rc=0
(fetch "$U/ok" "$T/cache-file" 0000000000000000000000000000000000000000000000000000000000000000) >"$T/log" 2>&1 || rc=$?
n="$(count /ok)"
[ "$rc" != 0 ] && [ "$n" = 1 ] && [ ! -e "$T/cache-file" ] && [ ! -e "$T/cache-file.part" ] &&
  grep -q 'gave SHA-256' "$T/log" && ok "fetch, a wrong checksum: one request, nothing kept" ||
  { bad "fetch, a wrong checksum: exit $rc, $n requests"; sed 's/^/     /' "$T/log"; }

# fetch with three mirrors: a 503 every time, a 404, and a 503 then the file.
# Each round tries each address still worth a try once, in order.
rc=0
(fetch "$U/mirror-a $U/mirror-b $U/mirror-c" "$T/cache-file" "$SUM") >"$T/log" 2>&1 || rc=$?
a="$(count /mirror-a)" b="$(count /mirror-b)" c="$(count /mirror-c)"
order="$(grep -o 'fetching [^ ]*' "$T/log" | sed 's|.*/||' | tr '\n' ' ')"
[ "$rc" = 0 ] && [ "$a $b $c" = "2 1 2" ] && [ "$order" = "mirror-a mirror-b mirror-c mirror-a mirror-c " ] &&
  [ "$(cat "$T/cache-file")" = "the file" ] && ok "fetch, three mirrors: $order" ||
  { bad "fetch, three mirrors: exit $rc, requests $a $b $c, order $order"; sed 's/^/     /' "$T/log"; }

# fetch again: the cached file is checked, and nothing is asked for.
rc=0
(fetch "$U/mirror-c" "$T/cache-file" "$SUM") >"$T/log" 2>&1 || rc=$?
[ "$rc" = 0 ] && [ "$(count /mirror-c)" = 2 ] && ok "fetch, a file in the cache: no request" || bad "fetch, a file in the cache: exit $rc"

# gh_download, with a stand-in gh on the PATH: it says each line of
# $T/gh-plan in turn (the last repeats) and fails, or succeeds at "ok", and
# keeps its arguments in $T/gh-args.
mkdir -p "$T/bin"
cat >"$T/bin/gh" <<'SH'
#!/usr/bin/env bash
n=$(($(cat "$GH_T/gh-n" 2>/dev/null || echo 0) + 1))
echo "$n" >"$GH_T/gh-n"
echo "$*" >>"$GH_T/gh-args"
line="$(sed -n "${n}p" "$GH_T/gh-plan")"
[ -n "$line" ] || line="$(tail -n 1 "$GH_T/gh-plan")"
[ "$line" = ok ] && exit 0
echo "$line" >&2
exit 1
SH
chmod +x "$T/bin/gh"
# expect_gh DESCRIPTION WANT_RC TRIES PLAN...: gh_download's result and tries.
expect_gh() {
  local what="$1" want="$2" tries="$3" rc=0 n
  shift 3
  printf '%s\n' "$@" >"$T/gh-plan"
  rm -f "$T/gh-n" "$T/gh-args"
  GH_T="$T" PATH="$T/bin:$PATH" gh_download release download v1 -p 'a*' -D "$T/dl" >"$T/log" 2>&1 || rc=$?
  n="$(cat "$T/gh-n")"
  if [ "$rc" = "$want" ] && [ "$n" = "$tries" ]; then
    ok "gh: $what ($n tries)"
  else
    bad "gh: $what: exit $rc (want $want), $n tries (want $tries)"
    sed 's/^/     /' "$T/log"
  fi
}
expect_gh "HTTP 503, then the file" 0 2 "HTTP 503: Service Unavailable (https://api.github.com/repos/o/r/releases/tags/v1)" ok
grep -q -- '--clobber' "$T/gh-args" && [ "$(head -n 1 "$T/gh-args")" = "release download v1 -p a* -D $T/dl" ] &&
  ok "gh: the second try overwrites what the first left" || bad "gh: the arguments: $(cat "$T/gh-args")"
expect_gh "a reset, then 502, then the file" 0 3 "read tcp 10.0.0.1:1->10.0.0.2:443: read: connection reset by peer" "HTTP 502: Bad Gateway" ok
expect_gh "HTTP 429 every time: four tries" 1 4 "HTTP 429: Too Many Requests"
expect_gh "HTTP 404: one try" 1 1 "HTTP 404: Not Found (https://api.github.com/repos/o/r/releases/tags/v1)"
expect_gh "release not found: one try" 1 1 "release not found"
expect_gh "no file matches: one try" 1 1 "no assets match the file pattern"

if [ "$FAILS" -gt 0 ]; then
  echo "$FAILS failed"
  exit 1
fi
echo "all passed"
