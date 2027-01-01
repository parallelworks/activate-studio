#!/usr/bin/env bash
# Runs the piko install bed (see README.md): each case in a container of
# its own, on a Docker network with no route out, against a Linux build of
# the Studio, with the stand-in platform, model endpoints and proxy, then
# the case's checks (scenarios.py) and its page steps (walk.mjs).
#
# Usage: testdata/piko-install-bed/run.sh PAYLOAD|RELEASE [CASE[:VARIANT] ...]
#   PAYLOAD  an unpacked Linux build: the activate-studio folder of
#            activate-studio-linux-x86_64.tar.gz
#   RELEASE  a release's tag (v1.235.1): its Linux build, downloaded with gh
#            and checked against its .sha256
#   CASE     install-endpoint, install-settings, install-no-endpoint,
#            pw-there, update-remove,
#            endpoints, shared, offer-off, broken-platform, release-key,
#            looks, signed-endpoint-after (default
#            all); pw-there:3b runs one variant
# Environment:
#   PW_CACHE=DIR   a folder for each release the platform served,
#                  VERSION/manifest.json and VERSION/pw-linux-amd64, as it
#                  served them; fetched from https://activate.parallel.works/cli/
#                  where the cache has none, and never replaced
#   PW_FETCH=1     fetch what the platform serves now, into its own folder
#   PW_VERSION=V   the cached release to run with (default the newest); the
#                  stand-in newer and older releases are made from it
#   SERVER=FILE    a studio-server to run in place of the payload's, as it
#                  was built: the release-key case runs it as it is
#   TRUST_X=NAME   the package value that holds the keys piko's releases
#                  are checked against (Go's -ldflags -X NAME=...; default
#                  the Studio's pikoinstall.trustedKeys). The bed builds
#                  studio-server from SRC (default this checkout) with the
#                  run's key and the release key in it, for every case but
#                  release-key; TRUST_X= (empty) runs SERVER as it is
#   WEB=DIR        a web build (web/dist) to serve in place of the payload's
#   ENGINES        chromium,webkit (default both)
#   JOBS           cases at a time (default 2)
#   CPUSET=LIST    the processors the containers may use (docker --cpuset-cpus)
#   PLAYWRIGHT_DIR a folder whose node_modules holds playwright 1.62.1
#   EXPECT=main    exit 0 when every main check passes, whatever the new
#                  ones do (a run against main); otherwise every check
#   KEEP=1         leave the containers and the run's folder
#   BED            the name prefix (default pikobed)
set -euo pipefail
TRUST_X="${TRUST_X-github.com/parallelworks/activate-studio/server-go/internal/pikoinstall.trustedKeys}"
here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here/../.." && pwd)"
[ $# -ge 1 ] || { sed -n '2,30p' "$0" >&2; exit 2; }
BED="${BED:-pikobed}"; JOBS="${JOBS:-2}"
ENGINES="${ENGINES:-chromium,webkit}"
work="$(mktemp -d "${TMPDIR:-/tmp}/piko-bed.XXXXXX")"
started=$(date +%s)
cleanup() {
  if [ "${KEEP:-0}" = 1 ]; then echo "== kept $BED-* and $work"; return; fi
  docker ps -aq --filter "name=^$BED-" | xargs -r docker rm -f >/dev/null 2>&1 || true
  docker network rm "$BED-net" >/dev/null 2>&1 || true
  # The cases' folders hold files the containers' root wrote.
  [ -d "$work/units" ] && docker run --rm -v "$work/units:/u" piko-bed:1 sh -c 'rm -rf /u/*' >/dev/null 2>&1 || true
  rm -rf "$work"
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
[ -n "${PLAYWRIGHT_DIR:-}" ] && [ -d "$PLAYWRIGHT_DIR/node_modules/playwright" ] || { echo "PLAYWRIGHT_DIR must name a folder whose node_modules holds playwright" >&2; exit 2; }

pwcache="${PW_CACHE:-$HOME/.cache/piko-install-bed}"
mkdir -p "$pwcache"
# A cache of one release, as the bed kept it before, moves into that
# release's folder: it is kept, as every release fetched is.
if [ -s "$pwcache/manifest.json" ]; then
  v=$(python3 -I "$here/versions.py" "$pwcache/manifest.json" | sed -n 's/^PW_BASE=//p')
  mkdir -p "$pwcache/$v"
  for f in manifest.json pw-linux-amd64 pw-linux-amd64.gz; do [ -e "$pwcache/$f" ] && mv -n "$pwcache/$f" "$pwcache/$v/"; done
fi
if [ "${PW_FETCH:-0}" = 1 ] || ! ls -d "$pwcache"/v*/ >/dev/null 2>&1; then
  echo "== pw as the platform serves it now"
  f="$pwcache/.fetch"; rm -rf "$f"; mkdir -p "$f"
  curl -fsS -o "$f/manifest.json" https://activate.parallel.works/cli/manifest.json
  v=$(python3 -I "$here/versions.py" "$f/manifest.json" | sed -n 's/^PW_BASE=//p')
  if [ -d "$pwcache/$v" ]; then echo "   $v is in the cache already"; rm -rf "$f"
  else curl -fsS --compressed -o "$f/pw-linux-amd64" https://activate.parallel.works/cli/pw-linux-amd64 && mv "$f" "$pwcache/$v"; fi
fi
pwv="${PW_VERSION:-$(ls -d "$pwcache"/v*/ | xargs -n1 basename | sort -V | tail -1)}"
cache="$pwcache/$pwv"
[ -s "$cache/manifest.json" ] && [ -s "$cache/pw-linux-amd64" ] || { echo "no release $pwv in $pwcache" >&2; exit 2; }
# The releases follow what the platform served: the stand-ins are the next
# two minor versions and one below the least the Studio takes.
eval "$(python3 -I "$here/versions.py" "$cache/manifest.json" "${SRC:-$root}/server-go/internal/pikoinstall/offer.go")"
export PW_BASE PW_NEXT PW_AFTER PW_OLD
echo "== pw $PW_BASE as the platform served it; stand-ins $PW_NEXT, $PW_AFTER and $PW_OLD"

echo "== the releases, keys and certificates, made for this run"
mkdir -p "$work/run" "$work/bed" "$work/units"
python3 -I "$here/mkreleases.py" "$cache" "$work"
(cd "$root/server-go" && CGO_ENABLED=0 go build -trimpath -o "$work/bed/pw-stand" ./cmd/pw-stand)
cp "$here/platform.py" "$here/versions.py" "$here/endpoint.py" "$here/proxy.py" "$here/pw-upgrade.py" "$here/oidc.json" "$here/start" "$work/trust.pem" "$work/bed/"
chmod 755 "$work/bed/start"
(
  cd "$work/run"
  cert() {  # name ca names...
    local n=$1 ca=$2; shift 2
    openssl req -newkey rsa:2048 -nodes -keyout "$n.key" -out "$n.csr" -subj "/CN=$1" 2>/dev/null
    printf 'subjectAltName=%s\nextendedKeyUsage=serverAuth\n' "$(printf 'DNS:%s,' "$@" | sed 's/,$//')" > ext
    openssl x509 -req -in "$n.csr" -CA "$ca.pem" -CAkey "$ca.key" -CAcreateserial -out "$n.pem" -days 2 -extfile ext 2>/dev/null
    rm -f "$n.csr" ext "$ca.srl"
  }
  openssl req -x509 -newkey rsa:2048 -nodes -keyout ca.key -out ca.pem -days 2 -subj /CN=piko-bed-test-ca 2>/dev/null
  openssl req -x509 -newkey rsa:2048 -nodes -keyout ownca.key -out ownca.pem -days 2 -subj /CN=an-authority-of-its-own 2>/dev/null
  cert platform ca platform.bed elsewhere.bed
  cert models ca models.bed
  cert own ownca models.bed
  rm -f ca.key ownca.key
  printf 'bed-model-token-%s\n' "$(openssl rand -hex 12)" > model-token
  cp "$work/trust.b64" .
  "$work/bed/pw-stand" keygen jwt.key jwt.pub
)

echo "== the image"
docker build -q -t piko-bed:1 "$here" >/dev/null
docker ps -aq --filter "name=^$BED-" | xargs -r docker rm -f >/dev/null 2>&1 || true
docker network rm "$BED-net" >/dev/null 2>&1 || true
docker network create --internal "$BED-net" >/dev/null

web_mount=(); web_env=()
if [ -n "${WEB:-}" ]; then web_mount=(-v "$(cd "$WEB" && pwd):/opt/web:ro"); web_env=(-e STUDIO_WEB_DIST=/opt/web); fi
# The server as built (SERVER, or the build's own), and the bed's: the same
# source with the run's key beside the release key, as the keys piko's
# releases are checked against. No variable gives a release build a key.
plain="${SERVER:-$payload/app/bin/studio-server}"
plain="$(cd "$(dirname "$plain")" && pwd)/$(basename "$plain")"
bedserver="$plain"
if [ -n "${TRUST_X:-}" ]; then
  echo "== studio-server from ${SRC:-$root}, with the run's key and the release key in $TRUST_X"
  (cd "${SRC:-$root}/server-go" && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X $TRUST_X=$(cat "$work/trusted-keys")" -o "$work/studio-server-bed" ./cmd/studio-server)
  bedserver="$work/studio-server-bed"
fi

# The cases: CASE[:VARIANT], each in every engine.
all="install-endpoint install-settings install-no-endpoint pw-there:3a pw-there:3b pw-there:3c pw-there:3d update-remove endpoints shared offer-off:7a offer-off:7b offer-off:7c broken-platform broken-platform:8p release-key looks other-site login-files:profile login-files:bash_login other-shell:tcsh other-shell:ksh other-shell:zdotdir ticks:pathfail ticks:otherpiko new-release too-old stall signed-endpoint-after"
[ $# -gt 0 ] || set -- $all
units=()
for c in "$@"; do
  case "$c" in
    pw-there) for v in 3a 3b 3c 3d; do units+=("pw-there:$v"); done ;;
    offer-off) for v in 7a 7b 7c; do units+=("offer-off:$v"); done ;;
    login-files) for v in profile bash_login; do units+=("login-files:$v"); done ;;
    other-shell) for v in tcsh ksh zdotdir; do units+=("other-shell:$v"); done ;;
    ticks) for v in pathfail otherpiko; do units+=("ticks:$v"); done ;;
    *) units+=("$c") ;;
  esac
done

unit() {  # case variant engine
  local case=$1 variant=$2 engine=$3
  local name="$BED-$case${variant:+-$variant}-$engine"
  local d="$work/units/${name#"$BED-"}"
  mkdir -p "$d"
  cp "$work/run/"* "$d/"
  chmod 644 "$d/"*
  local runner=pat accounts="pat:2001:/bin/bash" shared=0 proxy=0
  case "$variant" in
    tcsh) accounts="pat:2001:/usr/bin/tcsh" ;;
    ksh) accounts="pat:2001:/usr/bin/ksh" ;;
    zdotdir) accounts="pat:2001:/usr/bin/zsh" ;;
    pathfail) accounts="pat:2001:/usr/bin/fish" ;;
  esac
  if [ "$case" = shared ]; then runner=olivia; accounts="olivia:2001:/bin/bash ada:2002:/bin/bash bob:2003:/bin/bash"; shared=1; fi
  [ "$variant" = 8p ] && proxy=1
  local server="$bedserver"
  [ "$case" = release-key ] && server="$plain"
  CASE=$case STUDIO=x CONTAINER=x RUN="$d" python3 -I "$here/scenarios.py" setup "$variant" "$runner"
  docker run -d --name "$name" --hostname "${case}-box" --network "$BED-net" ${CPUSET:+--cpuset-cpus "$CPUSET"} \
    -v "$payload:/opt/studio:ro" -v "$server:/opt/studio/app/bin/studio-server:ro" "${web_mount[@]}" "${web_env[@]}" \
    -v "$work/bed:/opt/bed:ro" -v "$cache/pw-linux-amd64:/opt/pw-real:ro" -v "$work/releases:/opt/releases:ro" -v "$d:/run/bed" \
    -e ACCOUNTS="$accounts" -e RUNNER="$runner" -e SHARED="$shared" -e PROXY="$proxy" \
    -e PW_BASE="$PW_BASE" -e PW_NEXT="$PW_NEXT" -e PW_AFTER="$PW_AFTER" -e PW_OLD="$PW_OLD" \
    --entrypoint /opt/bed/start piko-bed:1 >/dev/null 2>"$d/docker.err" || {
      echo "FAIL [$case${variant:+-$variant}/$engine] [main] the container started  ($(tr '\n' ' ' < "$d/docker.err" | cut -c1-300))" | tee "$d/out.txt"
      echo "{\"where\":\"$case/$engine\",\"name\":\"the container started\",\"kind\":\"main\",\"ok\":false}" >> "$d/results.jsonl"
      return 0; }
  local ip
  ip=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$name")
  for _ in $(seq 90); do curl -fsS "http://$ip:7700/healthz" >/dev/null 2>&1 && break; sleep 1; done
  if ! curl -fsS "http://$ip:7700/healthz" >/dev/null 2>&1; then
    echo "FAIL [$case${variant:+-$variant}/$engine] [main] the Studio started  ($(tail -n 5 "$d/server.log" 2>/dev/null | tr '\n' ' '))" | tee "$d/out.txt"
    echo "{\"where\":\"$case/$engine\",\"name\":\"the Studio started\",\"kind\":\"main\",\"ok\":false}" >> "$d/results.jsonl"
  else
    CASE=$case VARIANT=$variant ENGINE=$engine STUDIO="http://$ip:7700" CONTAINER="$name" RUN="$d" RUNNER="$runner" \
      STAND="$work/bed/pw-stand" RELEASES="$work/releases" RESULTS="$d/results.jsonl" WALK_OUT="$work/shots" PLAYWRIGHT_DIR="$PLAYWRIGHT_DIR" \
      PLAYWRIGHT_SKIP_VALIDATE_HOST_REQUIREMENTS=1 WALK="node $here/walk.mjs" \
      python3 -I "$here/scenarios.py" > "$d/out.txt" 2>&1 || true
  fi
  [ "${KEEP:-0}" = 1 ] || docker rm -f "$name" >/dev/null 2>&1 || true
  cat "$d/out.txt"
}

echo "== up in $(( $(date +%s) - started ))s; ${#units[@]} cases, in $ENGINES, $JOBS at a time"
running=0
for u in "${units[@]}"; do
  for e in ${ENGINES//,/ }; do
    # Cases with no page step run once.
    case "${u%%:*}" in other-site|login-files|too-old) [ "$e" = "${ENGINES%%,*}" ] || continue; e=api ;; esac
    unit "${u%%:*}" "$( [[ "$u" == *:* ]] && echo "${u#*:}" )" "$e" &
    running=$((running + 1))
    if [ "$running" -ge "$JOBS" ]; then wait -n || true; running=$((running - 1)); fi
  done
done
wait || true

mkdir -p "${OUT:-$root/.piko-bed-out}"
cat "$work"/units/*/results.jsonl > "${OUT:-$root/.piko-bed-out}/results.jsonl" 2>/dev/null || true
[ -d "$work/shots" ] && cp -r "$work/shots" "${OUT:-$root/.piko-bed-out}/" 2>/dev/null || true
status=0
python3 -I - "${OUT:-$root/.piko-bed-out}/results.jsonl" "${EXPECT:-all}" <<'EOF' || status=$?
import json, sys
rows = [json.loads(l) for l in open(sys.argv[1]) if l.strip()]
c = {(k, ok): 0 for k in ("new", "main") for ok in (True, False)}
for r in rows:
    c[(r["kind"], r["ok"])] += 1
print(f"== new: {c[('new', True)]} passed, {c[('new', False)]} failed; main: {c[('main', True)]} passed, {c[('main', False)]} failed")
for r in rows:
    if r["kind"] == "main" and not r["ok"]:
        print(f"   main FAIL [{r['where']}] {r['name']}: {r.get('detail', '')[:200]}")
bad = c[("main", False)] + (0 if sys.argv[2] == "main" else c[("new", False)])
sys.exit(1 if bad else 0)
EOF
echo "== done in $(( $(date +%s) - started ))s; results in ${OUT:-$root/.piko-bed-out}"
exit $status
