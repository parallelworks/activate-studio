#!/usr/bin/env python3
"""Writes files/models.json: every file the setups the Studio offers download, as Hugging Face lists it at the
revision Speakrail's configs pin, with its size and checksum. Run it after moving Commit in pins.go:

    python3 pin.py <a checkout of speakrail/speakrail at that commit>

sha256 is the checksum of a file Hugging Face keeps in LFS; git is the blob id of one it keeps in git.
"""
import fnmatch
import json
import sys
import tomllib
import urllib.request
from pathlib import Path

SETUPS = ("mac-e4b", "nvidia-e4b-12gb", "nvidia-e4b-16gb", "nvidia-12b-24gb-highctx")


def listing(repo, revision, folder):
    url = f"https://huggingface.co/api/models/{repo}/tree/{revision}" + (f"/{folder}" if folder else "") + "?recursive=true"
    out = []
    while url:
        with urllib.request.urlopen(url, timeout=60) as r:
            out += [x for x in json.load(r) if x["type"] == "file"]
            link = r.headers.get("Link") or ""
        url = link.split("<")[1].split(">")[0] if 'rel="next"' in link else None
    return out


def files(config):
    out = []
    for d in config["download"]:
        base = d.get("from", "").strip("/")
        for x in listing(d["repo"], d["revision"], base):
            rel = x["path"][len(base) + 1:] if base else x["path"]
            if not rel.startswith(".") and any(fnmatch.fnmatch(rel, p) for p in d["include"]):
                f = {"dest": f"{d['to']}/{rel}", "repo": d["repo"], "revision": d["revision"], "path": x["path"], "size": x["size"]}
                f.update({"sha256": x["lfs"]["oid"]} if x.get("lfs") else {"git": x["oid"]})
                out.append(f)
    return sorted(out, key=lambda f: f["dest"])


configs = Path(sys.argv[1]) / "configs"
lock = {s: files(tomllib.loads((configs / f"{s}.toml").read_text())) for s in SETUPS}
(Path(__file__).parent / "files" / "models.json").write_text(json.dumps(lock, indent=1) + "\n")
for s, fs in lock.items():
    print(s, len(fs), f"{sum(f['size'] for f in fs) / 1e9:.1f} GB")
