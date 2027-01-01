#!/usr/bin/env python3
"""The releases the bed's stand-in platform serves (see README.md).

  PW_BASE  the platform's own, as it served it: its manifest and
           pw-linux-amd64 byte for byte. The manifest's signature is checked
           against the release key and the file against the manifest, so
           the bed never serves a pw that is not the real one.
  PW_NEXT, PW_AFTER, PW_OLD
           the bed's stand-in pw (a short bash script: it answers --version
           and upgrade itself, and runs the test copy of the real PW_BASE
           made for its version at bed start, /opt/pw-test/<version>, for
           everything else), in manifests signed by a key made for the
           run. Each also has manifest-wrong-digest.json (rightly signed, a
           wrong digest) and manifest-wrong-signature.json (one byte of the
           signature changed).
The four versions come from versions.py, in the environment.

Writes OUT/releases/<version>/..., OUT/releases/served (PW_BASE), OUT/trust.pem (the run's public key, for
the stand-in's upgrade), OUT/trust.b64 (the same, base64), and OUT/trusted-keys (the run's key and
the release key, comma-separated, built into the bed's studio-server).

Usage: mkreleases.py CACHE OUT
  CACHE holds manifest.json and pw-linux-amd64 as the platform served them.
"""
import base64
import hashlib
import json
import os
import shutil
import sys

from cryptography.hazmat.primitives import serialization
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey, Ed25519PublicKey

RELEASE_KEY = "iLVAEbxEfTOVPYgI3ddeWWgsNxEUlpUX/0V/lqHVFvg="  # keyId dc7f1681d4a41c8f, in every pw
cache, out = sys.argv[1], sys.argv[2]
BASE, NEXT, AFTER, OLD = (os.environ[k] for k in ("PW_BASE", "PW_NEXT", "PW_AFTER", "PW_OLD"))
rel = os.path.join(out, "releases")
os.makedirs(rel, exist_ok=True)


def key_id(pub: bytes) -> str:
    return hashlib.sha256(pub).hexdigest()[:16]


# PW_BASE, as served.
env = json.load(open(os.path.join(cache, "manifest.json")))
pub = base64.b64decode(RELEASE_KEY)
assert env["keyId"] == key_id(pub), "the served manifest names another key"
payload = base64.b64decode(env["payload"])
Ed25519PublicKey.from_public_bytes(pub).verify(base64.b64decode(env["signature"]), payload)
m = json.loads(payload)
assert m["buildVersion"] == BASE, m["buildVersion"]
f = os.path.join(cache, "pw-linux-amd64")
want = m["binaries"]["pw-linux-amd64"]
h = hashlib.sha256()
with open(f, "rb") as fh:
    for b in iter(lambda: fh.read(1 << 20), b""):
        h.update(b)
assert os.path.getsize(f) == want["size"] and h.hexdigest() == want["sha256"], "pw-linux-amd64 is not the manifest's"
d = os.path.join(rel, BASE)
os.makedirs(d, exist_ok=True)
open(os.path.join(rel, "served"), "w").write(BASE + "\n")
shutil.copyfile(os.path.join(cache, "manifest.json"), os.path.join(d, "manifest.json"))
if os.path.exists(os.path.join(d, "pw-linux-amd64")):
    os.unlink(os.path.join(d, "pw-linux-amd64"))
try:
    os.link(f, os.path.join(d, "pw-linux-amd64"))
except OSError:
    shutil.copyfile(f, os.path.join(d, "pw-linux-amd64"))

# The run's key.
sk = Ed25519PrivateKey.generate()
pk = sk.public_key().public_bytes(serialization.Encoding.Raw, serialization.PublicFormat.Raw)
open(os.path.join(out, "trust.b64"), "w").write(base64.b64encode(pk).decode() + "\n")
# The keys the bed's studio-server trusts: the run's and the release key, as
# a set value replaces the release key and is not added beside it.
open(os.path.join(out, "trusted-keys"), "w").write(base64.b64encode(pk).decode() + "," + RELEASE_KEY + "\n")
open(os.path.join(out, "trust.pem"), "wb").write(sk.public_key().public_bytes(serialization.Encoding.PEM, serialization.PublicFormat.SubjectPublicKeyInfo))

STANDIN = r'''#!/bin/bash
# The piko install bed's stand-in pw, version @V@. Not the real pw: it
# answers --version and upgrade itself and runs the real pw @BASE@ for
# everything else: /opt/pw-test/@V@ is a test copy of it with the version
# text changed, made at bed start, never served as a release (see start).
# See testdata/piko-install-bed/mkreleases.py.
V=@V@
me=$(basename "$0")
case "$1" in
  --version|version)
    if [ "$me" = piko ]; then echo "piko version $V"; else echo "pw version $V"; fi; exit 0 ;;
  upgrade|version-update)
    exec python3 /opt/bed/pw-upgrade.py "$0" "$V" /opt/bed/trust.pem "$@" ;;
esac
real=/opt/pw-test/$V
[ -x "$real" ] || real=/opt/pw-real
exec -a "$0" "$real" "$@"
'''


def envelope(payload: bytes, sig: bytes) -> bytes:
    return json.dumps({"schemaVersion": 1, "keyId": key_id(pk), "payload": base64.b64encode(payload).decode(),
                       "signature": base64.b64encode(sig).decode()}, indent=2).encode() + b"\n"


for v in (OLD, NEXT, AFTER):
    d = os.path.join(rel, v)
    os.makedirs(d, exist_ok=True)
    body = STANDIN.replace("@V@", v).replace("@BASE@", BASE).encode()
    open(os.path.join(d, "pw-linux-amd64"), "wb").write(body)
    entry = {"sha256": hashlib.sha256(body).hexdigest(), "size": len(body)}
    man = {"schemaVersion": 1, "createdAt": "2026-12-23T00:00:00Z", "buildVersion": v, "releaseVersion": v,
           "commit": "0" * 40, "binaries": {"pw-linux-amd64": entry}}
    p = json.dumps(man, indent=1).encode()
    open(os.path.join(d, "manifest.json"), "wb").write(envelope(p, sk.sign(p)))
    bad = dict(man, binaries={"pw-linux-amd64": dict(entry, sha256=hashlib.sha256(b"not this").hexdigest())})
    bp = json.dumps(bad, indent=1).encode()
    open(os.path.join(d, "manifest-wrong-digest.json"), "wb").write(envelope(bp, sk.sign(bp)))
    sig = bytearray(sk.sign(p))
    sig[10] ^= 0x01
    open(os.path.join(d, "manifest-wrong-signature.json"), "wb").write(envelope(p, bytes(sig)))
# Each file gzipped, as the platform sends it to a client that asks for
# gzip; PW_BASE's once, kept in CACHE beside the file.
import gzip
cached = os.path.join(cache, "pw-linux-amd64.gz")
if not os.path.exists(cached) or os.path.getmtime(cached) < os.path.getmtime(os.path.join(cache, "pw-linux-amd64")):
    with open(os.path.join(cache, "pw-linux-amd64"), "rb") as src, gzip.open(cached + ".part", "wb", compresslevel=6) as dst:
        shutil.copyfileobj(src, dst, 1 << 20)
    os.replace(cached + ".part", cached)
for v in (OLD, BASE, NEXT, AFTER):
    d = os.path.join(out, "releases", v)
    g = os.path.join(d, "pw-linux-amd64.gz")
    if os.path.exists(g):
        os.unlink(g)
    if v == BASE:
        try:
            os.link(cached, g)
        except OSError:
            shutil.copyfile(cached, g)
    else:
        with open(os.path.join(d, "pw-linux-amd64"), "rb") as src, gzip.open(g, "wb") as dst:
            shutil.copyfileobj(src, dst)
print(f"releases: {BASE} (served, checked), {OLD}, {NEXT}, {AFTER} (the run's key " + key_id(pk) + "), each also gzipped")
