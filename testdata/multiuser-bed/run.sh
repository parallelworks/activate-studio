#!/usr/bin/env bash
# Runs the multi-user scenarios (scenarios.py) against a Linux build of the
# Studio in the bed: three hosts on a network of their own, a platform
# stand-in, and people signed in to the Studio and to pw on each host in
# different ways. See README.md.
#
# Usage: testdata/multiuser-bed/run.sh PAYLOAD|RELEASE [SCENARIO ...]
#   PAYLOAD  an unpacked Linux build: the activate-studio folder of
#            activate-studio-linux-x86_64.tar.gz
#   RELEASE  a release's tag (v1.215): its Linux build is downloaded with gh
#            and checked against its .sha256 first
# Environment:
#   SERVER=FILE   a studio-server to run in place of the payload's
#   WEB=DIR       a web build (web/dist) to serve in place of the payload's
#   REMOTE=DIR    the helpers a build on another machine runs, in place of
#                 the payload's app/bin/remote (DIR/linux-amd64/studio-remote)
#   SET=fast|all  the scenarios to run when none are named (default all)
#   PORT          the Studio's port on 127.0.0.1 (default 7945)
#   BED           the name prefix of the containers, network and volume
#                 (default mubed)
#   KEEP=1        leave the bed running afterwards
#   WALK=1        also run the browser walk (walk.mjs): PLAYWRIGHT_DIR names
#                 a folder whose node_modules holds playwright, WALK_OUT
#                 where its screenshots go, ENGINES, THEMES and WIDTHS what
#                 it walks (default webkit,chromium light,dark 1440,390)
#   RETRY_SCALE   pw code's retry waits, as a share of its own (default 0.02)
#   PULL          docker's --pull for rockylinux:8 (default missing)
#   RESULTS=FILE  the scenarios' results as JSON
#   BED_STEP_LIMIT  seconds a command of the scenarios may take (default 600):
#                 one that does not finish fails its scenario, named
#   BED_LIMIT     seconds the scenarios may take (default none): then they
#                 stop, and what ran is in RESULTS
#   BED_LOGS=DIR  where folder-permissions fails or the run is stopped, its
#                 Studios' logs, each ending with a goroutine dump
#   WALK_RESULTS=FILE  the walk's results as JSON
#   ADMIN_SHELL   olivia's login shell in extdb-remote: tcsh (default) or bash
#   CLUSTER_PROVIDER  the platform's provider of teamcluster as the workflow
#                 passes it (aws makes it a cloud cluster, whose home is
#                 deleted when it is destroyed; default none)
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here/../.." && pwd)"
[ $# -ge 1 ] || { echo "usage: $0 PAYLOAD|RELEASE [SCENARIO ...]" >&2; exit 2; }
PORT="${PORT:-7945}"; BED="${BED:-mubed}"
work="$(mktemp -d)"
started=$(date +%s)
cleanup() {
  if [ "${KEEP:-0}" = 1 ]; then echo "== kept $BED-* (its files in $work): BED=$BED $here/run.sh --down"; return; fi
  docker rm -f "$BED-team" "$BED-ada" "$BED-old" >/dev/null 2>&1 || true
  docker network rm "$BED-net" >/dev/null 2>&1 || true
  docker volume rm "$BED-run" "$BED-ipdisk" >/dev/null 2>&1 || true
  rm -rf "$work"
}
if [ "$1" = --down ]; then KEEP=0; cleanup; exit 0; fi
trap cleanup EXIT
# Stopped (a job cancelled): the scenarios keep their logs and results as
# they end, and nothing runs after them.
trap 'exit 130' INT
trap 'exit 143' TERM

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

echo "== the stand-ins"
mkdir -p "$work/stand" "$work/run"
(cd "$root/server-go" && CGO_ENABLED=0 go build -trimpath -o "$work/stand/pw-stand" ./cmd/pw-stand)
cp "$here/platform.json" "$here/tlsfront.py" "$here/start" "$work/stand/"
chmod 755 "$work/stand/start"

echo "== test keys and certificates, made for this run"
(
  cd "$work/run"
  openssl req -x509 -newkey rsa:2048 -nodes -keyout ca.key -out ca.pem -days 2 -subj /CN=multiuser-bed-test-ca 2>/dev/null
  openssl req -newkey rsa:2048 -nodes -keyout studio.key -out studio.csr -subj /CN=studio.bed 2>/dev/null
  printf 'subjectAltName=DNS:studio.bed\nextendedKeyUsage=serverAuth\n' > ext
  openssl x509 -req -in studio.csr -CA ca.pem -CAkey ca.key -CAcreateserial -out studio.pem -days 2 -extfile ext 2>/dev/null
  rm -f studio.csr ext ca.srl
  "$work/stand/pw-stand" keygen jwt.key jwt.pub
  echo normal > tls-mode
)

echo "== the image"
docker build -q -t studio-mubed:1 "$here" >/dev/null
for c in team ada old; do docker rm -f "$BED-$c" >/dev/null 2>&1 || true; done
docker network rm "$BED-net" >/dev/null 2>&1 || true
docker volume rm "$BED-run" >/dev/null 2>&1 || true
docker network create "$BED-net" >/dev/null
docker volume create "$BED-run" >/dev/null
# The run's shared folder: sockets of each host's broker, logs, keys.
docker run --rm -v "$BED-run:/run/bed" -v "$work/run:/src:ro" studio-mubed:1 \
  sh -c 'cp /src/* /run/bed/ && chmod 600 /run/bed/*.key && chmod 644 /run/bed/*.pem /run/bed/*.pub && chmod 666 /run/bed/tls-mode && chmod 755 /run/bed'

mounts=(-v "$payload:/opt/studio:ro" -v "$work/stand:/opt/stand:ro" -v "$BED-run:/run/bed")
studio_mounts=("${mounts[@]}")
[ -n "${SERVER:-}" ] && studio_mounts+=(-v "$(cd "$(dirname "$SERVER")" && pwd)/$(basename "$SERVER"):/opt/studio/app/bin/studio-server:ro")
[ -n "${REMOTE:-}" ] && studio_mounts+=(-v "$(cd "$REMOTE" && pwd):/opt/studio/app/bin/remote:ro")
web_env=()
if [ -n "${WEB:-}" ]; then studio_mounts+=(-v "$(cd "$WEB" && pwd):/opt/web:ro"); web_env=(-e STUDIO_WEB_DIST=/opt/web); fi
scale="${RETRY_SCALE:-0.02}"

echo "== the hosts"
docker run -d --name "$BED-team" --hostname teamcluster --network "$BED-net" --network-alias studio.bed --network-alias platform.bed \
  -p "127.0.0.1:$PORT:7700" "${studio_mounts[@]}" -v "$BED-ipdisk:/srv/ip-disk" ${MOUNTS_HERE:+--cap-add SYS_ADMIN --security-opt apparmor=unconfined} "${web_env[@]}" -e ROLE=studio -e RETRY_SCALE="$scale" -e STUDIO_CLUSTER_PROVIDER="${CLUSTER_PROVIDER:-}" \
  -e ACCOUNTS="olivia:2001:/bin/bash ada:2002:/bin/bash:sudo bob:2003:/usr/bin/tcsh cy:2004:/bin/bash dan:2005:/bin/bash eve:2006:/bin/bash fay:2007:/bin/bash gus:2008:/bin/bash" \
  -e GROUPS_HERE="research:10001:ada,bob field:3005:ada" \
  --entrypoint /opt/stand/start studio-mubed:1 >/dev/null
docker run -d --name "$BED-ada" --hostname ada-box --network "$BED-net" "${mounts[@]}" -e RETRY_SCALE="$scale" \
  -e ACCOUNTS="ada:2002:/bin/bash:sudo bob:2003:/usr/bin/tcsh" --entrypoint /opt/stand/start studio-mubed:1 >/dev/null
docker run -d --name "$BED-old" --hostname oldbox --network "$BED-net" "${mounts[@]}" -e RETRY_SCALE="$scale" \
  -e ACCOUNTS="cy:2004:/bin/bash" --pull "${PULL:-missing}" --entrypoint /opt/stand/start rockylinux:8 >/dev/null

for _ in $(seq 90); do curl -fsS "http://127.0.0.1:$PORT/healthz" >/dev/null 2>&1 && break; sleep 1; done
curl -fsS "http://127.0.0.1:$PORT/healthz" >/dev/null || { docker exec "$BED-team" tail -n 40 /srv/studio/server.log; exit 1; }
for h in ada-box oldbox; do
  for _ in $(seq 60); do docker exec "$BED-team" test -e "/run/bed/$h.up" && break; sleep 1; done
  docker exec "$BED-team" test -e "/run/bed/$h.up" || { echo "$h did not start"; docker logs "$BED-${h%%-*}" 2>&1 | tail -20; exit 1; }
done
echo "== up in $(( $(date +%s) - started ))s"

status=0
BED="$BED" STUDIO="http://127.0.0.1:$PORT" RUN="$work/run" STAND="$work/stand/pw-stand" SET="${SET:-all}" ADMIN_SHELL="${ADMIN_SHELL:-tcsh}" \
  python3 -I "$here/scenarios.py" "$@" || status=$?
if [ "${WALK:-0}" = 1 ]; then
  echo "== the browser walk"
  BED="$BED" STUDIO="http://127.0.0.1:$PORT" RUN="$work/run" STAND="$work/stand/pw-stand" \
    PLAYWRIGHT_SKIP_VALIDATE_HOST_REQUIREMENTS=1 node "$here/walk.mjs" || status=1
fi
echo "== done in $(( $(date +%s) - started ))s"
exit $status
