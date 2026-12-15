#!/usr/bin/env python3
"""Fetch what the ONNX embedding backend and the document readers need,
pinned in embed_deps.json.

  --deps DIR    onnxruntime, tokenizers and numpy wheels for one platform,
                and the document readers (pure Python: pypdf for PDFs, with
                typing_extensions for Python 3.10, xlrd for .xls and olefile
                for .ppt), unpacked into DIR (a site-packages, or
                indexer/.deps, which embed_onnx.py and enrich.py add to
                sys.path themselves); with --readers-only, the readers alone
  --model DIR   the int8 all-MiniLM-L6-v2 ONNX model and its tokenizer, as
                DIR/model.onnx and DIR/tokenizer.json
  --download    the wheels for --platform and the model files into --cache
                alone, installing nothing: what the Studio sends to another
                system for a build there, which runs this script with that
                cache, --no-readers and no network
  --download-readers
                the document readers' wheels into --cache alone: what the
                Studio sends to another system before its text pass, which
                runs this script with that cache, --readers-only and no
                network
  --ort-library FILE
                the ONNX Runtime C library alone, out of the onnxruntime
                wheel pinned for --platform, written to FILE, with its
                LICENSE and ThirdPartyNotices.txt in --ort-licenses: what
                the Go server's embedder loads. Microsoft's release
                archives on GitHub carried the same library until the
                repository was taken down in November 2026; the wheel's
                gives the same vectors. --ort-version, when given, must be
                the onnxruntime version pinned for --platform: a wheel's
                own "version" (Intel Macs, whose last onnxruntime is
                1.23.2), else the one under "packages".

Every download is checked against its SHA-256, and kept in --cache so a
second run needs no network. --platform names the wheels to take (for
example macos-arm64-cp312 when the macOS app is built on another machine);
by default, those for the Python running this script. Standard library
only, so it runs before anything is installed.

Without these, embed.py and the server keep using the older GGUF model
through sqlite-lembed: search by meaning still works, slower.
"""
import argparse
import hashlib
import json
import platform
import re
import shutil
import sys
import tempfile
import urllib.error
import urllib.request
import zipfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
PINS = json.loads((HERE / 'embed_deps.json').read_text())

# Parts of the packages the backend never imports: onnxruntime's model
# tooling and the packages' own test suites.
TRIM = ('onnxruntime/tools', 'onnxruntime/transformers', 'onnxruntime/quantization', 'onnxruntime/datasets',
        'numpy/tests', 'numpy/*/tests', 'numpy/_core/tests')


def this_platform() -> str:
    machine = platform.machine().lower()
    arch = {'amd64': 'x86_64', 'x86_64': 'x86_64', 'arm64': 'aarch64', 'aarch64': 'aarch64'}.get(machine, machine)
    system = sys.platform
    py = f'cp{sys.version_info.major}{sys.version_info.minor}'
    if system == 'darwin':
        return f'macos-{"arm64" if arch == "aarch64" else arch}-{py}'
    if system.startswith('linux'):
        return f'linux-{arch}-{py}'
    return f'{system}-{arch}-{py}'


def sha256(path: Path) -> str:
    h = hashlib.sha256()
    with path.open('rb') as f:
        for block in iter(lambda: f.read(1 << 20), b''):
            h.update(block)
    return h.hexdigest()


def fetch(url: str, want: str, cache: Path) -> Path:
    """A pinned download, from the cache when it is already there and intact."""
    cache.mkdir(parents=True, exist_ok=True)
    dest = cache / f'{want[:16]}-{url.rsplit("/", 1)[-1]}'
    if dest.exists() and sha256(dest) == want:
        return dest
    part = dest.with_name(dest.name + '.part')
    try:
        with urllib.request.urlopen(url, timeout=120) as r, part.open('wb') as f:
            shutil.copyfileobj(r, f)
    except (urllib.error.URLError, OSError) as exc:
        part.unlink(missing_ok=True)
        raise SystemExit(f'could not download {url}: {exc}. Without network, search by meaning keeps using the older model.')
    got = sha256(part)
    if got != want:
        part.unlink(missing_ok=True)
        raise SystemExit(f'{url} has SHA-256 {got}, not the pinned {want}; nothing was installed.')
    part.replace(dest)
    return dest


def install_deps(target: Path, plat: str, cache: Path) -> None:
    wheels = PINS['wheels'].get(plat)
    if not wheels:
        known = ', '.join(sorted(PINS['wheels']))
        raise SystemExit(f'no pinned wheels for {plat} (there are: {known}); search by meaning keeps using the older model.')
    target.mkdir(parents=True, exist_ok=True)
    for pkg, w in wheels.items():
        whl = fetch(w['url'], w['sha256'], cache)
        # A wheel is a zip laid out as site-packages wants it. An older copy
        # of the package goes first, so files it dropped do not linger.
        with zipfile.ZipFile(whl) as z:
            tops = {n.split('/', 1)[0] for n in z.namelist()}
            for top in tops:
                shutil.rmtree(target / top, ignore_errors=True)
            for info in z.infolist():
                z.extract(info, target)
                mode = (info.external_attr >> 16) & 0o777
                if mode:
                    (target / info.filename).chmod(mode)
        print(f'{pkg} {w.get("version", PINS["packages"][pkg])} into {target}')
    for pattern in TRIM:
        for p in target.glob(pattern):
            shutil.rmtree(p, ignore_errors=True)


def install_readers(target: Path, cache: Path) -> None:
    """The document readers: pure-Python wheels, the same on every platform."""
    target.mkdir(parents=True, exist_ok=True)
    for pkg, w in PINS['readers'].items():
        whl = fetch(w['url'], w['sha256'], cache)
        with zipfile.ZipFile(whl) as z:
            for top in {n.split('/', 1)[0] for n in z.namelist()}:
                shutil.rmtree(target / top, ignore_errors=True)
            z.extractall(target)
        print(f'{pkg} {w["version"]} into {target}')


def download(plat: str, cache: Path) -> None:
    """The wheels for a platform and the model files, into the cache only."""
    wheels = PINS['wheels'].get(plat)
    if not wheels:
        raise SystemExit(f'no pinned wheels for {plat}')
    for w in wheels.values():
        fetch(w['url'], w['sha256'], cache)
    for f in PINS['model']['files'].values():
        fetch(f['url'], f['sha256'], cache)
    print(f'the packages for {plat} and {PINS["model"]["id"]} in {cache}')


def download_readers(cache: Path) -> None:
    """The document readers' wheels, into the cache only."""
    for w in PINS['readers'].values():
        fetch(w['url'], w['sha256'], cache)
    print(f'the document readers in {cache}')


# The C library in an onnxruntime wheel: libonnxruntime.so.1.31.0 on Linux,
# libonnxruntime.1.31.0.dylib on macOS (as server-go/internal/userlibs
# finds it for a build on another system).
ORT_MEMBER = re.compile(r'onnxruntime/capi/libonnxruntime(\.so\.\d[\d.]*|\.\d[\d.]*\.dylib)')
ORT_LICENSES = (('onnxruntime/LICENSE', 'onnxruntime-LICENSE.txt'),
                ('onnxruntime/ThirdPartyNotices.txt', 'onnxruntime-ThirdPartyNotices.txt'))


def install_ort_library(dest: Path, licenses, plat: str, cache: Path, version: str) -> None:
    """The ONNX Runtime library out of the pinned onnxruntime wheel."""
    w = PINS['wheels'].get(plat, {}).get('onnxruntime')
    if not w:
        known = ', '.join(sorted(PINS['wheels']))
        raise SystemExit(f'no pinned onnxruntime wheel for {plat} (there are: {known})')
    pinned = w.get('version', PINS['packages']['onnxruntime'])
    if version and version != pinned:
        raise SystemExit(f'the build wants ONNX Runtime {version}, but embed_deps.json pins onnxruntime {pinned} for {plat}')
    whl = fetch(w['url'], w['sha256'], cache)
    with zipfile.ZipFile(whl) as z:
        libs = [n for n in z.namelist() if ORT_MEMBER.fullmatch(n)]
        if len(libs) != 1:
            raise SystemExit(f'{whl.name} has {len(libs)} ONNX Runtime libraries, not one: {libs}')
        dest.parent.mkdir(parents=True, exist_ok=True)
        tmp = dest.with_name(f'.{dest.name}.part')
        with z.open(libs[0]) as src, tmp.open('wb') as out:
            shutil.copyfileobj(src, out)
        tmp.chmod(0o755)
        tmp.replace(dest)
        if licenses:
            licenses.mkdir(parents=True, exist_ok=True)
            for member, name in ORT_LICENSES:
                with z.open(member) as src, (licenses / name).open('wb') as out:
                    shutil.copyfileobj(src, out)
    print(f'ONNX Runtime {pinned} ({libs[0].rsplit("/", 1)[-1]} from the {plat} wheel) as {dest}')


def install_model(target: Path, cache: Path) -> None:
    target.mkdir(parents=True, exist_ok=True)
    for name, f in PINS['model']['files'].items():
        src = fetch(f['url'], f['sha256'], cache)
        tmp = target / f'.{name}.part'
        shutil.copyfile(src, tmp)
        tmp.replace(target / name)
    (target / 'MODEL').write_text(PINS['model']['id'] + '\n')
    print(f'{PINS["model"]["id"]} into {target}')


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__.split('\n\n')[0])
    ap.add_argument('--deps', help='unpack the wheels into this directory')
    ap.add_argument('--model', help='put model.onnx and tokenizer.json in this directory')
    ap.add_argument('--platform', default='', help=f'wheels for this platform (default {this_platform()})')
    ap.add_argument('--cache', default='', help='keep downloads here (default: a folder in the temp directory)')
    ap.add_argument('--readers-only', action='store_true', help='with --deps, only the document readers')
    ap.add_argument('--no-readers', action='store_true', help='with --deps, leave out the document readers')
    ap.add_argument('--download', action='store_true', help='only download the wheels for --platform and the model into --cache')
    ap.add_argument('--download-readers', action='store_true', help='only download the document readers into --cache')
    ap.add_argument('--ort-library', help='write the ONNX Runtime C library from the onnxruntime wheel for --platform to this file')
    ap.add_argument('--ort-licenses', help='with --ort-library, put its LICENSE and ThirdPartyNotices.txt in this directory')
    ap.add_argument('--ort-version', default='', help='with --ort-library, the ONNX Runtime version the build expects')
    args = ap.parse_args()
    if not args.deps and not args.model and not args.download and not args.download_readers and not args.ort_library:
        ap.error('give --deps, --model, or both, or --download, --download-readers or --ort-library')
    cache = Path(args.cache) if args.cache else Path(tempfile.gettempdir()) / 'studio-embed-cache'
    if args.download:
        download(args.platform or this_platform(), cache)
    if args.download_readers:
        download_readers(cache)
    if args.deps:
        if not args.no_readers:
            install_readers(Path(args.deps), cache)
        if not args.readers_only:
            install_deps(Path(args.deps), args.platform or this_platform(), cache)
    if args.model:
        install_model(Path(args.model), cache)
    if args.ort_library:
        install_ort_library(Path(args.ort_library), Path(args.ort_licenses) if args.ort_licenses else None,
                            args.platform or this_platform(), cache, args.ort_version)
    return 0


if __name__ == '__main__':
    raise SystemExit(main())
