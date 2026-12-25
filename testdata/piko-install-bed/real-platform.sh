#!/usr/bin/env bash
# The one install from the real platform (activate.parallel.works), on
# Linux, as a person does it: the Studio in a container whose network has no
# route out, a HOME of its own that starts empty, no sign-in, and a proxy
# that forwards activate.parallel.works:443 alone and logs every host it was
# asked for. The install goes through the chat's menu and the dialog
# (real.mjs), with the PATH line on. Then: pw's SHA-256 against the
# platform's signed manifest, piko and pw in a new terminal of that HOME, and
# what was written in the HOME (listed before and after). Nothing of the
# host's own is mounted but the build, read only.
#
# Usage: testdata/piko-install-bed/real-platform.sh PAYLOAD SERVER WEB
#   PAYLOAD  an unpacked Linux build (the activate-studio folder)
#   SERVER   the studio-server to run, as it is built for release
#   WEB      the web build (web/dist) to serve
# Environment: PLAYWRIGHT_DIR (as run.sh), OUT (default .piko-bed-out/real).
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here/../.." && pwd)"
[ $# -eq 3 ] || { sed -n '2,17p' "$0" >&2; exit 2; }
payload="$(cd "$1" && pwd)"
server="$(cd "$(dirname "$2")" && pwd)/$(basename "$2")"
web="$(cd "$3" && pwd)"
out="${OUT:-$root/.piko-bed-out/real}"
mkdir -p "$out"
work="$(mktemp -d "${TMPDIR:-/tmp}/piko-real.XXXXXX")"
mkdir -p "$work/run" "$work/proxy"
chmod 777 "$work/proxy"
cleanup() {
  docker rm -f pikoreal-studio pikoreal-proxy >/dev/null 2>&1 || true
  docker network rm pikoreal-net >/dev/null 2>&1 || true
  docker run --rm -v "$work:/w" piko-bed:1 sh -c 'rm -rf /w/*' >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT

docker build -q -t piko-bed:1 "$here" >/dev/null
docker rm -f pikoreal-studio pikoreal-proxy >/dev/null 2>&1 || true
docker network rm pikoreal-net >/dev/null 2>&1 || true
docker network create --internal pikoreal-net >/dev/null

# The proxy: on Docker's own network, which reaches out, and on the
# Studio's, which does not.
docker run -d --name pikoreal-proxy -v "$here:/opt/bed:ro" -v "$work/proxy:/run/real" -e ALLOW=activate.parallel.works:443 \
  --entrypoint python3 piko-bed:1 -I /opt/bed/proxy.py 0.0.0.0:3128 /run/real/proxy.log >/dev/null
docker network connect pikoreal-net pikoreal-proxy

docker run -d --name pikoreal-studio --hostname real-box --network pikoreal-net \
  -v "$payload:/opt/studio:ro" -v "$server:/opt/studio/app/bin/studio-server:ro" -v "$web:/opt/web:ro" -e STUDIO_WEB_DIST=/opt/web \
  -v "$here:/opt/bed:ro" -v "$work/run:/run/bed" \
  -e REAL=1 -e REAL_PROXY=pikoreal-proxy:3128 -e ACCOUNTS=pat:2001:/bin/bash -e RUNNER=pat \
  --entrypoint /opt/bed/start piko-bed:1 >/dev/null
ip=$(docker inspect -f '{{(index .NetworkSettings.Networks "pikoreal-net").IPAddress}}' pikoreal-studio)
for _ in $(seq 90); do curl -fsS "http://$ip:7700/healthz" >/dev/null 2>&1 && break; sleep 1; done
curl -fsS "http://$ip:7700/healthz" >/dev/null
S="http://$ip:7700"
H=(-H "Origin: $S" -H 'Sec-Fetch-Site: same-origin' -H 'Content-Type: application/json')
curl -fsS -X POST "${H[@]}" -d '{}' "$S/api/setup/complete" >/dev/null
asked() { wc -l < "$work/proxy/proxy.log" 2>/dev/null || echo 0; }

echo "== the routes, before"
o=$(curl -sS "${H[@]}" "$S/api/piko/offer"); sleep 2
echo "offer: $(python3 -I -c 'import json,sys; print(json.load(sys.stdin).get("state"))' <<<"$o"); hosts asked so far: $(asked)"
o=$(curl -sS "${H[@]}" "$S/api/piko/offer?install=1")
echo "offer?install=1: $(python3 -I -c 'import json,sys; d=json.load(sys.stdin); print(json.dumps(d.get("install") or d.get("reason")))' <<<"$o"); hosts asked so far: $(asked)"

echo "== the dialog, as a person uses it"
STUDIO="http://$ip:7700" OUT="$out" PLAYWRIGHT_DIR="$PLAYWRIGHT_DIR" PLAYWRIGHT_SKIP_VALIDATE_HOST_REQUIREMENTS=1 \
  node "$here/real.mjs" > "$out/walk.json"
python3 -I -c 'import json,sys; d=json.load(open(sys.argv[1])); print(json.dumps({k: d.get(k) for k in ("menu","row","dialog","checkboxes","steps","error")}, indent=1)); print("dialog:", d.get("dialogText","")[:600].replace("\n"," | ")); print("done:", d.get("doneText","")[:600].replace("\n"," | "))' "$out/walk.json"
curl -fsS "${H[@]}" "$S/api/piko/install" > "$out/progress.json"; echo "progress: $(cat "$out/progress.json")"

echo "== the routes, after"
echo "offer: $(curl -sS "${H[@]}" "$S/api/piko/offer" | python3 -I -c 'import json,sys; print(json.load(sys.stdin).get("state"))')"
echo "getting started, its piko step: $(curl -sS "${H[@]}" "$S/api/me/getting-started" | python3 -I -c 'import json,sys; d=json.load(sys.stdin); s=[x for x in (d.get("steps") or d.get("items") or []) if "piko" in json.dumps(x).lower() or "pwcode" in json.dumps(x).lower()]; print(json.dumps(s)[:300] if s else json.dumps(d)[:300])')"
echo "a second Install: $(curl -sS -o /dev/stderr -w '%{http_code}' -X POST "${H[@]}" -d '{"install":true,"addPath":true}' "$S/api/piko/install" 2>&1)"

echo "== pw against the platform's signed manifest, read now"
curl -fsS -o "$work/manifest.json" https://activate.parallel.works/cli/manifest.json
want=$(python3 -I - "$work/manifest.json" <<'EOF'
import base64, hashlib, json, sys
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PublicKey
env = json.load(open(sys.argv[1]))
pub = base64.b64decode("iLVAEbxEfTOVPYgI3ddeWWgsNxEUlpUX/0V/lqHVFvg=")
payload = base64.b64decode(env["payload"])
Ed25519PublicKey.from_public_bytes(pub).verify(base64.b64decode(env["signature"]), payload)
assert env["keyId"] == hashlib.sha256(pub).hexdigest()[:16]
m = json.loads(payload)
b = m["binaries"]["pw-linux-amd64"]
print(m.get("releaseVersion") or m.get("buildVersion"), b["sha256"], b["size"])
EOF
)
echo "manifest (signature checked against the release key): $want"
got=$(docker exec pikoreal-studio sh -c 'sha256sum /home/pat/.local/bin/pw | cut -c1-64; stat -c %s /home/pat/.local/bin/pw; readlink /home/pat/.local/bin/piko')
echo "installed: $(echo $got)"
set -- $want; wsha=$2; wsize=$3; set -- $got
[ "$1" = "$wsha" ] && [ "$2" = "$wsize" ] && echo "PASS the installed pw is the manifest's (SHA-256 and size)" || echo "FAIL the installed pw is not the manifest's"

echo "== a new terminal of that HOME"
docker exec -u pat -e HOME=/home/pat -e USER=pat -e TERM=xterm -w /home/pat pikoreal-studio env -i HOME=/home/pat USER=pat TERM=xterm PATH=/usr/local/bin:/usr/bin:/bin \
  bash -l -i -c 'echo "piko is $(command -v piko)"; piko --version; pw --version; piko --help 2>&1 | grep -m1 -i usage -A1' </dev/null 2>&1 | grep -v -e 'cannot set terminal process group' -e 'no job control' || true
docker exec -u pat -w /home/pat pikoreal-studio env -i HOME=/home/pat USER=pat TERM=xterm PATH=/usr/local/bin:/usr/bin:/bin \
  bash -i -c 'echo "piko (not a login shell) is $(command -v piko)"' </dev/null 2>&1 | grep -v -e 'cannot set terminal process group' -e 'no job control' || true

echo "== what is in the HOME, before and after"
docker exec pikoreal-studio sh -c 'cd /home/pat && find . -mindepth 1 | sort' > "$work/home-after.txt"
echo "before: $(wc -l < "$work/run/home-before.txt") entries"; sed 's/^/  /' "$work/run/home-before.txt"
echo "after, added:"; comm -13 "$work/run/home-before.txt" "$work/home-after.txt" | sed 's/^/  /'
echo "after, gone:"; comm -23 "$work/run/home-before.txt" "$work/home-after.txt" | sed 's/^/  /'
docker exec pikoreal-studio sh -c 'for f in /home/pat/.bashrc /home/pat/.zshrc /home/pat/.profile /home/pat/.bash_profile /home/pat/.config/fish/conf.d/activate-studio-piko.fish; do [ -f "$f" ] && { echo "  $f:"; sed "s/^/    /" "$f"; }; done; true'

echo "== the hosts the proxy was asked for"
python3 -I -c 'import json,sys,collections; c=collections.Counter((r.get("host"), r.get("port"), r.get("allowed")) for r in map(json.loads, open(sys.argv[1]))); [print(f"  {h}:{p} allowed={a} x{n}") for (h,p,a),n in sorted(c.items(), key=str)]' "$work/proxy/proxy.log" 2>/dev/null || echo "  (none)"
cp "$work/proxy/proxy.log" "$out/proxy.log" 2>/dev/null || true
docker exec pikoreal-studio sh -c 'grep -i -e piko -e error /run/bed/server.log | tail -20' > "$out/server-tail.txt" || true
echo "== results in $out"
