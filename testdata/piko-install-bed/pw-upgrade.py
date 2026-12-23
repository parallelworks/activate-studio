#!/usr/bin/env python3
"""`pw upgrade` of the bed's stand-in pw (see mkreleases.py).

It does what the real pw's upgrade does, as seen from the platform: the
version from /api/settings and /api/platform/deployment, then the signed
manifest from /cli/manifest.json, checked against the key the stand-in
trusts (the run's, as the real pw trusts the release key), then the file,
checked against the manifest's size and SHA-256, put beside the running pw
and moved over it in one step. A pw that cannot be written, or
PW_AGENT_UPGRADE_DISABLE, is refused before anything is fetched.

Usage: pw-upgrade.py SELF CURRENT_VERSION TRUST_PEM [upgrade flags...]
"""
import base64
import hashlib
import json
import os
import subprocess
import sys
import tempfile
import urllib.request

self_path, current, trust = sys.argv[1], sys.argv[2], sys.argv[3]
args = sys.argv[4:]
if args and args[0] in ("upgrade", "version-update"):
    args = args[1:]


def die(msg, code=1):
    print(f"[ERROR] {msg}", file=sys.stderr)
    sys.exit(code)


host = os.environ.get("PW_PLATFORM_HOST", "")
for i, a in enumerate(args):
    if a == "--platform-host" and i + 1 < len(args):
        host = args[i + 1]
    elif a.startswith("--platform-host="):
        host = a.split("=", 1)[1]
if not host:
    die("no platform to upgrade from: authenticate with 'pw auth', or pass --canary to upgrade to the canary build")
if os.environ.get("PW_AGENT_UPGRADE_DISABLE"):
    die("pw upgrade is turned off here (PW_AGENT_UPGRADE_DISABLE)")
target = os.path.realpath(self_path)
if not os.access(os.path.dirname(target), os.W_OK) or not os.access(target, os.W_OK):
    die(f"cannot replace {target}: permission denied (rerun with sudo if it lives in a system directory)")
base = "https://" + host.removeprefix("https://")


def get(path):
    with urllib.request.urlopen(base + path, timeout=60) as r:
        return r.read()


print(f"[INFO] Current version: {current}", file=sys.stderr)
try:
    ver = json.loads(get("/api/settings"))["version"]
    build = json.loads(get("/api/platform/deployment"))["buildVersion"]
    env = json.loads(get("/cli/manifest.json"))
except Exception as e:  # noqa: BLE001
    die(f"failed to fetch the {host} version: {e}")
payload = base64.b64decode(env["payload"])
with tempfile.TemporaryDirectory() as t:
    open(os.path.join(t, "p"), "wb").write(payload)
    open(os.path.join(t, "s"), "wb").write(base64.b64decode(env["signature"]))
    ok = subprocess.run(["openssl", "pkeyutl", "-verify", "-pubin", "-inkey", trust, "-rawin",
                         "-in", os.path.join(t, "p"), "-sigfile", os.path.join(t, "s")],
                        capture_output=True).returncode == 0
if not ok:
    die("the platform's CLI manifest is not signed by a key this pw trusts")
m = json.loads(payload)
if m["buildVersion"] != build:
    die(f"{host} may be partway through an update, so its pw can't be verified yet. Try again in a minute: "
        f"CLI manifest version does not match the platform: platform runs build {build} but its signed CLI manifest is for {m['buildVersion']}")
if ver == current:
    print(f"pw is already at {current}, the version of {host}")
    sys.exit(0)
name = "pw-linux-amd64"
want = m["binaries"][name]
fd, tmp = tempfile.mkstemp(prefix=".pw-upgrade-", dir=os.path.dirname(target))
try:
    h = hashlib.sha256()
    n = 0
    with os.fdopen(fd, "wb") as out, urllib.request.urlopen(base + "/cli/" + name, timeout=300) as r:
        while True:
            b = r.read(1 << 16)
            if not b:
                break
            out.write(b)
            h.update(b)
            n += len(b)
    if n != want["size"]:
        die(f"Refusing to install {name}: it is {n} bytes, the signed CLI manifest lists {want['size']}.")
    if h.hexdigest() != want["sha256"]:
        die(f"Refusing to install {name}: it does not match the digest in the signed CLI manifest.")
    os.chmod(tmp, 0o755)
    os.replace(tmp, target)
    tmp = ""
finally:
    if tmp and os.path.exists(tmp):
        os.unlink(tmp)
print(f"Upgraded pw from {current} to {ver}")
