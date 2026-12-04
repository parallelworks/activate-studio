#!/usr/bin/env bash
# Runs the query-only bed (README.md): a Studio built from this tree, a
# GUFI server whose login runs only gufi_query, and the walk (walk.mjs).
#
# Environment:
#   GUFI_BIN        a GUFI build: gufi_dir2index, gufi_query, and a
#                   gufi_sqlite3 with sqlite-vec
#   MODEL           the Studio's search model: a folder with model.onnx and
#                   tokenizer.json (minilm-l6)
#   PLAYWRIGHT_DIR  a folder whose node_modules holds playwright, with its
#                   Chromium and WebKit
#   PORT            the Studio's port on 127.0.0.1 (default 7792)
#   OUT             where the screenshots go (default a new temp folder)
#   KEEP=1          keep the bed's folder afterwards
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here/../.." && pwd)"
: "${GUFI_BIN:?set GUFI_BIN to a GUFI build}"
: "${MODEL:?set MODEL to the folder with model.onnx and tokenizer.json}"
: "${PLAYWRIGHT_DIR:?set PLAYWRIGHT_DIR to a folder whose node_modules holds playwright}"
PORT="${PORT:-7792}"
[ -f "$root/web/dist/index.html" ] || { echo "No web/dist/index.html: run pnpm build first." >&2; exit 1; }
bed="$(mktemp -d "${TMPDIR:-/tmp}/queryonly-bed.XXXXXX")"
OUT="${OUT:-$(mktemp -d "${TMPDIR:-/tmp}/queryonly-shots.XXXXXX")}"
server=""
cleanup() { [ -z "$server" ] || kill "$server" 2>/dev/null || true; [ -n "${KEEP:-}" ] || rm -rf "$bed"; }
trap cleanup EXIT

echo "== building the server"
(cd "$root/server-go" && go build -o "$bed/studio-server" ./cmd/studio-server)
echo "== the GUFI server's home"
tree="$(python3 -I "$here/setup.py" "$bed" "$GUFI_BIN" "$bed/studio-server" "$MODEL")"
mkdir -p "$bed/ix/models" "$bed/kb" "$bed/home"
cp -r "$MODEL" "$bed/ix/models/minilm-l6"

echo "== the Studio on 127.0.0.1:$PORT"
# Its own HOME and no pw CLI, so it offers no account's clusters or buckets.
env HOME="$bed/home" PW_CLI="$bed/no-pw-cli" STUDIO_NODE=off STUDIO_PROJECT_ROOT="$root" \
  PORT="$PORT" HOST=127.0.0.1 INDEX_BASE="$bed/ix" KB_ROOT="$bed/kb" GUFI_BIN="$GUFI_BIN" \
  STUDIO_REMOTE_SPAWN="$here/forced.sh" BED="$bed" BED_GUFI="$GUFI_BIN" STUDIO_WEB_DIST="$root/web/dist" \
  "$bed/studio-server" > "$bed/server.log" 2>&1 &
server=$!
for _ in $(seq 60); do curl -fsS "http://127.0.0.1:$PORT/healthz" >/dev/null 2>&1 && break; sleep 1; done
curl -fsS "http://127.0.0.1:$PORT/healthz" >/dev/null || { tail -n 40 "$bed/server.log"; exit 1; }
curl -fsS -X POST "http://127.0.0.1:$PORT/api/setup/complete" >/dev/null

echo "== the walk"
status=0
STUDIO="http://127.0.0.1:$PORT" BED="$bed" TREE="$tree" OUT="$OUT" PLAYWRIGHT_DIR="$PLAYWRIGHT_DIR" \
  PLAYWRIGHT_SKIP_VALIDATE_HOST_REQUIREMENTS=1 node "$here/walk.mjs" || status=1
echo "screenshots: $OUT"
exit $status
