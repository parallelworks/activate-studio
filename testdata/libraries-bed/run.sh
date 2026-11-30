#!/usr/bin/env bash
# Runs the libraries matrix (matrix.py) against a Linux build of the Studio
# in the bed (Dockerfile): see README.md.
#
# Usage: testdata/libraries-bed/run.sh PAYLOAD|RELEASE [PHASE ...]
#   PAYLOAD  an unpacked Linux build: the activate-studio folder of
#            activate-studio-linux-x86_64.tar.gz
#   RELEASE  a release's tag (v1.209.1): its Linux build is downloaded with
#            gh and checked against its .sha256 first
# Environment:
#   SERVER=FILE   a studio-server to run in place of the payload's (a build
#                 of the branch under test: CGO_ENABLED=0 go build ./cmd/studio-server)
#   PORT          the bed's port on 127.0.0.1 (default 7790)
#   BED           the container's name (default studio-libbed)
#   KEEP=1        leave the container running afterwards
#   WALK=1        also run the browser walk (walk.mjs, Playwright)
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here/../.." && pwd)"
[ $# -ge 1 ] || { echo "usage: $0 PAYLOAD|RELEASE [PHASE ...]" >&2; exit 2; }
PORT="${PORT:-7790}"; BED="${BED:-studio-libbed}"
work="$(mktemp -d)"
cleanup() {
  if [ "${KEEP:-0}" = 1 ]; then echo "== kept $BED (its stand-in in $work): docker rm -f $BED; rm -rf $work"; return; fi
  docker rm -f "$BED" >/dev/null 2>&1 || true; rm -rf "$work"
}
trap cleanup EXIT

if [[ "$1" =~ ^v[0-9]+\.[0-9]+ ]]; then
  echo "== the Linux build of $1"
  mkdir -p "$work/dl" "$work/payload"
  gh release download "$1" -R "${STUDIO_RELEASE_REPO:-parallelworks/activate-studio}" -D "$work/dl" -p 'activate-studio-linux-x86_64.tar.gz*'
  (cd "$work/dl" && sha256sum -c activate-studio-linux-x86_64.tar.gz.sha256 >/dev/null) || { echo "$1: the tarball does not match its .sha256" >&2; exit 1; }
  tar -xzf "$work/dl/activate-studio-linux-x86_64.tar.gz" -C "$work/payload"
  set -- "$work/payload/activate-studio" "${@:2}"
fi
[ -x "$1/app/bin/studio-server" ] || { echo "$1 holds no app/bin/studio-server" >&2; exit 2; }
payload="$(cd "$1" && pwd)"; shift

echo "== the platform stand-in"
(cd "$root/server-go" && CGO_ENABLED=0 go build -o "$work/stand/pw-stand" ./cmd/pw-stand)
cp "$here/platform.json" "$work/stand/"
echo "== the image"
docker build -q -t studio-libbed:1 "$here" >/dev/null
docker rm -f "$BED" >/dev/null 2>&1 || true
mounts=(-v "$payload:/opt/studio:ro" -v "$work/stand:/opt/stand:ro")
[ -n "${SERVER:-}" ] && mounts+=(-v "$(cd "$(dirname "$SERVER")" && pwd)/$(basename "$SERVER"):/opt/studio/app/bin/studio-server:ro")
echo "== the bed ($BED on 127.0.0.1:$PORT)"
docker run -d --name "$BED" --hostname teamcluster -p "127.0.0.1:$PORT:7700" "${mounts[@]}" studio-libbed:1 >/dev/null
for _ in $(seq 60); do curl -fsS "http://127.0.0.1:$PORT/healthz" >/dev/null 2>&1 && break; sleep 1; done
curl -fsS "http://127.0.0.1:$PORT/healthz" >/dev/null || { docker exec "$BED" tail -n 40 /srv/studio/server.log; exit 1; }
echo "== the matrix"
status=0
BED="$BED" STUDIO="http://127.0.0.1:$PORT" python3 -I "$here/matrix.py" "$@" || status=$?
if [ "${WALK:-0}" = 1 ]; then
  echo "== the browser walk"
  BED="$BED" STUDIO="http://127.0.0.1:$PORT" PLAYWRIGHT_SKIP_VALIDATE_HOST_REQUIREMENTS=1 node "$here/walk.mjs" || status=1
fi
exit $status
