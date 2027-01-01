#!/usr/bin/env bash
# The terminal bed: a Studio built from this tree serves the built page
# (web/dist), and the walk (walk.mjs) opens its terminal in Chromium and
# WebKit, has the shell ask the terminal a mode (DECRQM, as piko does at its
# start) and print a line after it, and finds that line drawn. It checks
# the built bundle, where a minifier once dropped a declaration in xterm's
# requestMode and left the terminal blank from then on.
#
# Environment:
#   PLAYWRIGHT_DIR  a folder whose node_modules holds playwright, with its
#                   Chromium and WebKit
#   PORT            the Studio's port on 127.0.0.1 (default 7794)
#   OUT             where the screenshots go (default a new temp folder)
#   ENGINES         default chromium,webkit
#   KEEP=1          keep the bed's folder afterwards
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here/../.." && pwd)"
: "${PLAYWRIGHT_DIR:?set PLAYWRIGHT_DIR to a folder whose node_modules holds playwright}"
PORT="${PORT:-7794}"
[ -f "$root/web/dist/index.html" ] || { echo "No web/dist/index.html: run pnpm build first." >&2; exit 1; }
bed="$(mktemp -d "${TMPDIR:-/tmp}/terminal-bed.XXXXXX")"
OUT="${OUT:-$(mktemp -d "${TMPDIR:-/tmp}/terminal-shots.XXXXXX")}"
server=""
cleanup() { [ -z "$server" ] || kill "$server" 2>/dev/null || true; [ -n "${KEEP:-}" ] || rm -rf "$bed"; }
trap cleanup EXIT

echo "== building the server"
(cd "$root/server-go" && go build -o "$bed/studio-server" ./cmd/studio-server)
mkdir -p "$bed/ix" "$bed/kb" "$bed/home"

echo "== the Studio on 127.0.0.1:$PORT"
# Its own HOME and no pw CLI; the shell is bash with no startup files.
env HOME="$bed/home" SHELL=/bin/bash PW_CLI="$bed/no-pw-cli" STUDIO_NODE=off STUDIO_PROJECT_ROOT="$root" \
  PORT="$PORT" HOST=127.0.0.1 INDEX_BASE="$bed/ix" KB_ROOT="$bed/kb" STUDIO_WEB_DIST="$root/web/dist" \
  "$bed/studio-server" > "$bed/server.log" 2>&1 &
server=$!
for _ in $(seq 60); do curl -fsS "http://127.0.0.1:$PORT/healthz" >/dev/null 2>&1 && break; sleep 1; done
curl -fsS "http://127.0.0.1:$PORT/healthz" >/dev/null || { tail -n 40 "$bed/server.log"; exit 1; }
curl -fsS -X POST "http://127.0.0.1:$PORT/api/setup/complete" >/dev/null

echo "== the walk"
status=0
STUDIO="http://127.0.0.1:$PORT" OUT="$OUT" PLAYWRIGHT_DIR="$PLAYWRIGHT_DIR" \
  PLAYWRIGHT_SKIP_VALIDATE_HOST_REQUIREMENTS=1 node "$here/walk.mjs" || status=1
echo "screenshots: $OUT"
exit $status
