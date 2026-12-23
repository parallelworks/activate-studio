#!/usr/bin/env python3
"""The releases the bed's stand-in platform serves (see README.md).

  v8.3.0  the platform's own, as served on 23 December 2026: its manifest
          and pw-linux-amd64 byte for byte. The manifest's signature is
          checked against the release key and the file against the
          manifest, so the bed never serves a pw that is not the real one.
  v8.4.0, v8.5.0
          the bed's stand-in pw (a short bash script: it answers --version
          and upgrade itself, and runs the real v8.3.0 at /opt/pw-real
          for everything else), in manifests signed by a key made for the
          run. Each also has manifest-wrong-digest.json (rightly signed, a
          wrong digest) and manifest-wrong-signature.json (one byte of the
          signature changed).

Writes OUT/releases/<version>/..., OUT/trust.pem (the run's public key, for
the stand-in's upgrade), OUT/trust.b64 (the same, base64), and OUT/trusted-keys (the run's key and
the release key, comma-separated, built into the bed's studio-server).

Usage: mkreleases.py CACHE OUT
  CACHE holds manifest.json and pw-linux-amd64 as the platform serves them.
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
rel = os.path.join(out, "releases")
os.makedirs(rel, exist_ok=True)


def key_id(pub: bytes) -> str:
    return hashlib.sha256(pub).hexdigest()[:16]


# v8.3.0, as served.
env = json.load(open(os.path.join(cache, "manifest.json")))
pub = base64.b64decode(RELEASE_KEY)
assert env["keyId"] == key_id(pub), "the served manifest names another key"
payload = base64.b64decode(env["payload"])
Ed25519PublicKey.from_public_bytes(pub).verify(base64.b64decode(env["signature"]), payload)
m = json.loads(payload)
assert m["buildVersion"] == "v8.3.0", m["buildVersion"]
f = os.path.join(cache, "pw-linux-amd64")
want = m["binaries"]["pw-linux-amd64"]
h = hashlib.sha256()
with open(f, "rb") as fh:
    for b in iter(lambda: fh.read(1 << 20), b""):
        h.update(b)
assert os.path.getsize(f) == want["size"] and h.hexdigest() == want["sha256"], "pw-linux-amd64 is not the manifest's"
d = os.path.join(rel, "v8.3.0")
os.makedirs(d, exist_ok=True)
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
# answers --version and upgrade itself and runs the real pw v8.3.0 for
# everything else. See testdata/piko-install-bed/mkreleases.py.
V=@V@
me=$(basename "$0")
case "$1" in
  --version|version)
    if [ "$me" = piko ]; then echo "piko version $V"; else echo "pw version $V"; fi; exit 0 ;;
  upgrade|version-update)
    exec python3 /opt/bed/pw-upgrade.py "$0" "$V" /opt/bed/trust.pem "$@" ;;
esac
exec -a "$0" /opt/pw-real "$@"
'''


def envelope(payload: bytes, sig: bytes) -> bytes:
    return json.dumps({"schemaVersion": 1, "keyId": key_id(pk), "payload": base64.b64encode(payload).decode(),
                       "signature": base64.b64encode(sig).decode()}, indent=2).encode() + b"\n"


for v in ("v7.0.0", "v8.4.0", "v8.5.0"):
    d = os.path.join(rel, v)
    os.makedirs(d, exist_ok=True)
    body = STANDIN.replace("@V@", v).encode()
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
# gzip; v8.3.0's once, kept in CACHE beside the file.
import gzip
cached = os.path.join(cache, "pw-linux-amd64.gz")
if not os.path.exists(cached) or os.path.getmtime(cached) < os.path.getmtime(os.path.join(cache, "pw-linux-amd64")):
    with open(os.path.join(cache, "pw-linux-amd64"), "rb") as src, gzip.open(cached + ".part", "wb", compresslevel=6) as dst:
        shutil.copyfileobj(src, dst, 1 << 20)
    os.replace(cached + ".part", cached)
for v in ("v7.0.0", "v8.3.0", "v8.4.0", "v8.5.0"):
    d = os.path.join(out, "releases", v)
    g = os.path.join(d, "pw-linux-amd64.gz")
    if os.path.exists(g):
        os.unlink(g)
    if v == "v8.3.0":
        try:
            os.link(cached, g)
        except OSError:
            shutil.copyfile(cached, g)
    else:
        with open(os.path.join(d, "pw-linux-amd64"), "rb") as src, gzip.open(g, "wb") as dst:
            shutil.copyfileobj(src, dst)
print("releases: v8.3.0 (served, checked), v7.0.0, v8.4.0, v8.5.0 (the run's key " + key_id(pk) + "), each also gzipped")
