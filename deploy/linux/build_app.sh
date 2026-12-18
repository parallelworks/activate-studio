#!/usr/bin/env bash
# Build the Linux x86_64 payload of ACTIVATE Studio from this checkout: the
# same contents as the macOS app's Resources, as a relocatable directory
# tree and an archive of it. It has no window shell and no packaging, which
# come after it; the tree runs from any path (deploy/linux/studio-run.sh at
# its top starts the server).
#
# The tree is the Go server (app/bin/studio-server) with the ONNX runtime
# library and the embedding model, the built web app, GUFI built by
# deploy/linux/build_gufi.sh (the lean one, GUFI_LEMBED=0, is enough),
# tesseract built by deploy/linux/build_ocr.sh, the STEP preview's modules,
# and the window shells, with no Node and no Python; the Go binaries are
# static. node/bin/node and app/server/dist/main.js are stand-ins that
# older updaters' checks look for, marked by node/PLACEHOLDER
# (docs/UPDATES.md, "The Go version"). Build GUFI and tesseract in a Rocky
# Linux 8 container (glibc 2.28) so the tree runs on RHEL 8 and later and
# on Ubuntu 22.04 and later: this script checks that no file in the tree
# needs a newer glibc (elf_check.py).
#
# Usage: deploy/linux/build_app.sh
#   OUT_DIR       where the outputs go (default deploy/linux/out)
#   CACHE_DIR     downloads, kept between builds (default deploy/linux/.cache)
#   GUFI_TARBALL  gufi-linux-x86_64.tar.gz from build_gufi.sh (required)
#   OCR_TARBALL   ocr-linux-x86_64.tar.gz from build_ocr.sh (required)
#   SKIP_BUILD    1 to use the existing web/dist
#   OCCT_DIR      a folder from server-go/scripts/occt/build.sh (the two
#                 modules and their licenses), used instead of building them
#   SHELL_DIR     a folder with activate-studio-wk41 and activate-studio-wk40,
#                 the window shells (desktop/linux/build_shell.sh); when set the
#                 tree also gets bin/, install.sh, uninstall.sh, the menu entry
#                 and icons (desktop/linux/add_desktop.sh)
#
# Outputs in OUT_DIR: activate-studio/ (the tree);
# activate-studio-linux-x86_64.tar.gz with its .sha256 and
# activate-studio-linux-x86_64.manifest.json (version, asset, SHA-256, size,
# the oldest glibc it needs, build time).
# shellcheck disable=SC2034  # settings and pins that the sourced files and the build read
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_ROOT="$(cd "$HERE/../.." && pwd)"
NAME=build_app
# shellcheck source=../common/lib.sh
. "$HERE/../common/lib.sh"
# shellcheck source=../common/pins.sh
. "$HERE/../common/pins.sh"
OUT_DIR="${OUT_DIR:-$HERE/out}"
CACHE_DIR="${CACHE_DIR:-$HERE/.cache}"
ASSET=activate-studio-linux-x86_64
TOP=activate-studio

# What only this platform pins (the rest is deploy/common/pins.sh).
# The ONNX runtime's own release for Linux x64, for the Go server's embedder.
ORT_VERSION=1.31.0
# The onnxruntime wheel the library comes out of (indexer/embed_deps.json
# pins it by SHA-256); the library is the same for every Python.
ORT_WHEEL=linux-x86_64-cp312
# The oldest targets' libraries: RHEL 8's glibc, and the libstdc++ GCC 8
# ships there.
MAX_GLIBC=2.28
MAX_GLIBCXX=3.4.25
MAX_CXXABI=1.3.11

[ "$(uname -s)" = Linux ] && [ "$(uname -m)" = x86_64 ] || die "builds on Linux x86_64"
TOOLS="python3 curl tar git pnpm go"
for tool in $TOOLS; do
  command -v "$tool" >/dev/null 2>&1 || die "$tool is required"
done
[ -n "${GUFI_TARBALL:-}" ] && [ -f "$GUFI_TARBALL" ] || die "GUFI_TARBALL names the archive from build_gufi.sh"
[ -n "${OCR_TARBALL:-}" ] && [ -f "$OCR_TARBALL" ] || die "OCR_TARBALL names the archive from build_ocr.sh"

mkdir -p "$OUT_DIR" "$CACHE_DIR"
OUT_DIR="$(cd "$OUT_DIR" && pwd -P)"
START="$(date +%s)"
WORK="$(mktemp -d "$OUT_DIR/.work.XXXXXX")"
trap 'rm -rf "$WORK"' EXIT
APP="$OUT_DIR/$TOP"
rm -rf "$APP"

DESCRIBE="$(git -C "$PROJECT_ROOT" describe --tags --match 'v*' --always --dirty 2>/dev/null || echo dev)"
COMMIT="$(git -C "$PROJECT_ROOT" rev-parse --short HEAD 2>/dev/null || echo unknown)"
case "$DESCRIBE" in v*) VERSION="$DESCRIBE" ;; *) VERSION=dev ;; esac
echo "Building the Linux payload $VERSION ($COMMIT)"

if [ "${SKIP_BUILD:-}" != 1 ]; then
  echo "Building web..."
  (cd "$PROJECT_ROOT" && pnpm build >/dev/null)
fi
[ -f "$PROJECT_ROOT/web/dist/index.html" ] || die "web/dist/index.html is missing; run pnpm build"

mkdir -p "$APP/app/server/dist" "$APP/app/web" "$APP/app/deploy" "$APP/node/bin" "$APP/models" "$APP/share"

echo "The Go server (studio-server, semantic-map, index-extract)..."
mkdir -p "$APP/app/bin"
(cd "$PROJECT_ROOT/server-go" && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" \
  -o "$APP/app/bin/" ./cmd/studio-server ./cmd/semantic-map ./cmd/index-extract)
# The helper a library's build on another system runs, for each system
# it is sent to: Linux x86_64 and aarch64, macOS arm64 (internal/userlibs);
# about 25 MB each.
"$PROJECT_ROOT/server-go/scripts/build_remote.sh" "$APP/app/bin/remote"
# The STEP preview's modules (occt-import-js, Open CASCADE, LGPL 2.1):
# separate files beside the server, not built into it, so they stay
# replaceable. OCCT_DIR names a folder with them already built
# (server-go/scripts/occt/build.sh); else they are built here.
echo "The STEP preview modules (occt-import-js)..."
mkdir -p "$APP/app/occt" "$APP/licenses"
# build.sh fetches occt-import-js and binaryen at the versions and npm
# integrity hashes it records, and stops on a mismatch.
occt="${OCCT_DIR:-$WORK/occt}"
[ -n "${OCCT_DIR:-}" ] || "$PROJECT_ROOT/server-go/scripts/occt/build.sh" "$occt" >/dev/null
cp "$occt/occt-import-js.wasm" "$occt/occt-import-js.noeh.wasm" "$APP/app/occt/"
cp "$occt/license.occt-import-js.txt" "$APP/licenses/occt-import-js-LICENSE.txt"
cp "$occt/license.occt.txt" "$APP/licenses/occt-LICENSE.txt"

# What the updaters of v1.187 to v1.188 check in a payload before they
# install it (an executable node/bin/node and app/server/dist/main.js):
# stand-ins, so that those installs take the Go version as an ordinary
# update.
printf '%s\n' "This payload runs the Go server alone (app/bin/studio-server). node/bin/node and" \
  "app/server/dist/main.js are stand-ins for the checks of older updaters (docs/UPDATES.md)." >"$APP/node/PLACEHOLDER"
printf '%s\n' '#!/bin/sh' 'echo "ACTIVATE Studio runs without Node; this file is a stand-in for older updaters" >&2' 'exit 1' >"$APP/node/bin/node"
chmod 755 "$APP/node/bin/node"
printf '%s\n' '// A stand-in for the checks of older updaters: this payload runs the Go server' \
  '// (app/bin/studio-server) and carries no Node server.' \
  "throw new Error('ACTIVATE Studio runs the Go server; there is no Node server here')" >"$APP/app/server/dist/main.js"

echo "Staging web, indexer pins, docs, change log, starters..."
cp -R "$PROJECT_ROOT/web/dist" "$APP/app/web/dist"
# The pins of what a build on another system is sent (internal/userlibs).
mkdir -p "$APP/app/indexer" && cp "$PROJECT_ROOT/indexer/embed_deps.json" "$APP/app/indexer/"
cp -R "$PROJECT_ROOT/docs" "$APP/app/docs"
# What's new and the notice after an update read it.
cp "$PROJECT_ROOT/CHANGELOG.md" "$APP/app/CHANGELOG.md"
cp -R "$PROJECT_ROOT/extensions-starter" "$APP/app/extensions-starter"
cp "$PROJECT_ROOT/deploy/gufi-index.yaml" "$APP/app/deploy/"
cp "$PROJECT_ROOT/package.json" "$APP/app/package.json"
BUILT_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
printf '{\n "version": "%s",\n "commit": "%s",\n "builtAt": "%s"\n}\n' \
  "$VERSION" "$COMMIT" "$BUILT_AT" >"$APP/app/build-info.json"
cp "$PROJECT_ROOT/LICENSE" "$APP/LICENSE"
cp "$PROJECT_ROOT/NOTICE" "$APP/NOTICE"

echo "The ONNX embedding model..."
python3 "$PROJECT_ROOT/indexer/fetch_embed.py" --cache "$CACHE_DIR/embed" --model "$APP/models/minilm-l6"

echo "The ONNX runtime $ORT_VERSION library, for the Go server's embedder..."
# Out of the pinned onnxruntime wheel, since Microsoft's release archives
# left GitHub. In app/lib: the embedder looks beside studio-server and in
# ../lib.
python3 "$PROJECT_ROOT/indexer/fetch_embed.py" --platform "$ORT_WHEEL" --cache "$CACHE_DIR/embed" \
  --ort-library "$APP/app/lib/libonnxruntime.so.1" --ort-licenses "$APP/licenses" --ort-version "$ORT_VERSION"

echo "GUFI from $GUFI_TARBALL (deploy/linux/build_gufi.sh)..."
GUFI_SUM="$(sha256_of "$GUFI_TARBALL")"
if [ -f "$GUFI_TARBALL.sha256" ] && [ "$(awk '{print $1; exit}' "$GUFI_TARBALL.sha256")" != "$GUFI_SUM" ]; then
  die "$GUFI_TARBALL has SHA-256 $GUFI_SUM, not the one its .sha256 names"
fi
mkdir -p "$WORK/gufi-tarball"
tar -xzf "$GUFI_TARBALL" -C "$WORK/gufi-tarball"
# No sqlite-lembed is needed: the lean GUFI (GUFI_LEMBED=0) will do.
for f in manifest.json bin/gufi_query bin/gufi_dir2index bin/gufi_trace2index bin/gufi_sqlite3 lib/gufi_vt.so lib/vec0.so \
  lib/libgomp.so.1 lib/libpcre2-8.so.0 licenses/GUFI-LICENSE.txt; do
  [ -e "$WORK/gufi-tarball/gufi/$f" ] || die "$GUFI_TARBALL has no gufi/$f; it is not an archive from build_gufi.sh"
done
mv "$WORK/gufi-tarball/gufi" "$APP/gufi"
# The GUFI tools the server runs (and gufi_vt, which runs gufi_query);
# gufi_trace2index builds a bucket library's index from its listing. The
# lean GUFI's programs come stripped (build_gufi.sh GUFI_LEMBED=0):
# stripped here, after patchelf, they would not load.
find "$APP/gufi/bin" -mindepth 1 -maxdepth 1 ! -name gufi_query ! -name gufi_dir2index ! -name gufi_trace2index ! -name gufi_sqlite3 -exec rm -f {} +
rm -f "$APP"/gufi/lib/*.py

echo "OCR from $OCR_TARBALL (deploy/linux/build_ocr.sh)..."
OCR_SUM="$(sha256_of "$OCR_TARBALL")"
if [ -f "$OCR_TARBALL.sha256" ] && [ "$(awk '{print $1; exit}' "$OCR_TARBALL.sha256")" != "$OCR_SUM" ]; then
  die "$OCR_TARBALL has SHA-256 $OCR_SUM, not the one its .sha256 names"
fi
mkdir -p "$WORK/ocr-tarball"
tar -xzf "$OCR_TARBALL" -C "$WORK/ocr-tarball"
for f in manifest.json bin/tesseract lib/libleptonica.so.6 share/tessdata/eng.traineddata \
  share/tessdata/configs/tsv licenses/tesseract-LICENSE.txt; do
  [ -e "$WORK/ocr-tarball/ocr/$f" ] || die "$OCR_TARBALL has no ocr/$f; it is not an archive from build_ocr.sh"
done
mv "$WORK/ocr-tarball/ocr" "$APP/ocr"

echo "Run loop, update key, icon..."
cp "$HERE/studio-run.sh" "$APP/studio-run.sh"
# Finishes or undoes an update that was cut off between its two moves; the
# run loop reads it in, and a launcher can run it from a leftover copy.
cp "$HERE/studio-recover.sh" "$APP/studio-recover.sh"
# The public key updates are verified with (deploy/linux/sign_release.sh signs
# them with the macOS app's key); a per-user install's server reads it from
# here before it installs an update.
cp "$HERE/../mac/update-signing.pub" "$APP/update-signing.pub"
# The icon a launcher entry or a package names, a 1024-pixel PNG.
cp "$HERE/../mac/AppIcon-1024.png" "$APP/share/activate-studio.png"
chmod 755 "$APP/studio-run.sh" "$APP/studio-recover.sh"
if [ -n "${SHELL_DIR:-}" ]; then
  echo "Window shells, launcher, installer..."
  "$PROJECT_ROOT/desktop/linux/add_desktop.sh" "$APP" "$SHELL_DIR"
fi

# Links that lead nowhere.
find "$APP" -type l | while IFS= read -r l; do [ -e "$l" ] || rm -f "$l"; done

# The tree's own manifest: what it was built from, and what the checks above
# found about the libraries it needs.
echo "Manifest..."
ELF_REPORT="$(python3 -I "$HERE/elf_check.py" --root "$APP" --skip bin/activate-studio-wk --skip app/bin/remote --max-glibc "$MAX_GLIBC" --max-glibcxx "$MAX_GLIBCXX" --max-cxxabi "$MAX_CXXABI" "$APP")"
ORT_VERSION="$ORT_VERSION" VERSION="$VERSION" COMMIT="$COMMIT" BUILT_AT="$BUILT_AT" \
  GUFI_SUM="$GUFI_SUM" OCR_SUM="$OCR_SUM" ELF_REPORT="$ELF_REPORT" MAX_GLIBC="$MAX_GLIBC" ASSET="$ASSET" \
  python3 - "$APP" <<'PY'
import json, os, re, sys
root = sys.argv[1]
e = os.environ
def load(p):
    return json.load(open(os.path.join(root, p)))
rep = e['ELF_REPORT']
newest = {k: re.search(rf'newest {k}: {k}_([0-9.]+)', rep).group(1) for k in ('GLIBC', 'GLIBCXX', 'CXXABI')}
needs = re.search(r'system libraries needed: (.*)', rep).group(1).split(', ')
gufi, ocr = load('gufi/manifest.json'), load('ocr/manifest.json')
manifest = {
    'name': 'ACTIVATE Studio',
    'platform': 'linux-x86_64',
    'version': e['VERSION'],
    'commit': e['COMMIT'],
    'builtAt': e['BUILT_AT'],
    'minGlibc': newest['GLIBC'],
    'newestSymbolVersions': {'glibc': newest['GLIBC'], 'glibcxx': newest['GLIBCXX'], 'cxxabi': newest['CXXABI']},
    'systemLibraries': needs,
    'components': {
        'gufi': {'version': gufi['gufi']['version'], 'commit': gufi['gufi']['commit'], 'archiveSha256': e['GUFI_SUM'],
                 'components': gufi['components']},
        'tesseract': {'version': ocr['tesseract'], 'archiveSha256': e['OCR_SUM'], 'components': ocr['components']},
    },
    'entry': 'studio-run.sh',
}
# "server": "go" and the placeholders tell an updater of an earlier release
# which server the new tree runs and which files are stand-ins.
manifest['server'] = 'go'
manifest['components']['studio-server'] = 'app/bin/studio-server'
manifest['components']['onnxruntime'] = e['ORT_VERSION']
manifest['placeholders'] = ['node/bin/node', 'app/server/dist/main.js']
# The window program, when the tree has one: the Studio's updater compares
# this file in the old and the new payload to tell the person to reopen the
# window (the shells are built together, so either one changes with the other).
if os.path.exists(os.path.join(root, 'bin', 'activate-studio-wk41')):
    manifest['shell'] = 'bin/activate-studio-wk41'
    manifest['shells'] = {'wk41': 'bin/activate-studio-wk41', 'wk40': 'bin/activate-studio-wk40'}
with open(os.path.join(root, 'manifest.json'), 'w') as fh:
    json.dump(manifest, fh, indent=1)
    fh.write('\n')
PY

echo "Checking the tree..."
"$HERE/check_app.sh" "$APP" --static

echo "Packing..."
cd "$OUT_DIR"
rm -f "$ASSET.tar.gz" "$ASSET.tar.gz.sha256" "$ASSET.manifest.json"
tar --owner=0 --group=0 --numeric-owner --sort=name -czf "$ASSET.tar.gz" "$TOP"
SUM="$(sha256_of "$ASSET.tar.gz")"
echo "$SUM  $ASSET.tar.gz" >"$ASSET.tar.gz.sha256"
# The archive's manifest, as the macOS release's: version, asset, checksum,
# size, and the oldest system it runs on. Unsigned here: a release signs a
# manifest of its own with deploy/linux/sign_release.sh, which the updater
# verifies.
ASSET_NAME="$ASSET.tar.gz" SUM="$SUM" SIZE="$(wc -c <"$ASSET.tar.gz" | tr -d ' ')" python3 - "$APP/manifest.json" "$ASSET.manifest.json" <<'PY'
import json, os, sys
m = json.load(open(sys.argv[1]))
out = {
    'version': m['version'], 'asset': os.environ['ASSET_NAME'], 'sha256': os.environ['SUM'],
    'size': int(os.environ['SIZE']), 'minGlibc': m['minGlibc'], 'builtAt': m['builtAt'],
}
with open(sys.argv[2], 'w') as fh:
    json.dump(out, fh, indent=1)
    fh.write('\n')
PY

echo
echo "Tree:    $APP ($(du -sh "$APP" | cut -f1))"
echo "Archive: $OUT_DIR/$ASSET.tar.gz ($(du -h "$ASSET.tar.gz" | cut -f1)), with .sha256 and $ASSET.manifest.json"
echo "Built in $(( $(date +%s) - START )) s"
