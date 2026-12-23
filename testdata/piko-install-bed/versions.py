#!/usr/bin/env python3
"""The releases the bed serves, from what the platform served (see README.md).

  PW_BASE   the version in the platform's manifest the bed fetched
  PW_NEXT   the next minor version, a stand-in newer release
  PW_AFTER  the minor version after that, a second stand-in
  PW_OLD    one below the least the Studio takes (pikoinstall.Oldest), a
            stand-in that is too old

Usage: versions.py MANIFEST [OFFER_GO]
  MANIFEST  the platform's signed manifest.json (its signature is checked
            by mkreleases.py)
  OFFER_GO  server-go/internal/pikoinstall/offer.go, where Oldest is; with
            none, or none found there, PW_OLD is one major below PW_BASE.
Prints the four as shell assignments.
"""
import base64
import json
import re
import sys


def parse(v):
    m = re.fullmatch(r"v?(\d+)\.(\d+)\.(\d+)", v.strip())
    if not m:
        raise SystemExit(f"not a version: {v!r}")
    return tuple(int(x) for x in m.groups())


def show(t):
    return "v%d.%d.%d" % t


def below(t):
    major, minor, patch = t
    if patch:
        return (major, minor, patch - 1)
    if minor:
        return (major, minor - 1, 0)
    return (major - 1, 0, 0)


env = json.load(open(sys.argv[1]))
base = parse(json.loads(base64.b64decode(env["payload"]))["buildVersion"])
old = (base[0] - 1, 0, 0)
if len(sys.argv) > 2:
    try:
        m = re.search(r'Oldest\s*=\s*struct\{[^}]*\}\{PW:\s*"([^"]+)"', open(sys.argv[2]).read())
    except OSError:
        m = None
    if m:
        old = below(parse(m.group(1)))
print(f"PW_BASE={show(base)}")
print(f"PW_NEXT={show((base[0], base[1] + 1, 0))}")
print(f"PW_AFTER={show((base[0], base[1] + 2, 0))}")
print(f"PW_OLD={show(old)}")
