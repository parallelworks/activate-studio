#!/usr/bin/env bash
# Build "ACTIVATE Studio.app" for macOS from this checkout, for Apple silicon
# (arm64) or Intel (x86_64) Macs.
#
# The app is the Wails window (desktop/wails), the Go server in
# Resources/app/bin with the ONNX runtime library and the embedding model,
# the built web app, GUFI (from GUFI's own macOS package, or built for an
# older macOS by deploy/mac/build_gufi.sh; either way loading its libraries
# from inside the app), tesseract for OCR (built by deploy/mac/build_ocr.sh)
# and the STEP preview's modules, with no Node and no Python. Resources/
# node/bin/node and app/server/dist/main.js are stand-ins that the updaters
# of v1.141 to v1.188 check for, marked by node/PLACEHOLDER (docs/UPDATES.md,
# "The Go version"). It builds on macOS or Linux (the Wails window only on a
# Mac); the .dmg is made only on macOS, where hdiutil exists, and OCR is
# built only on a Mac (or given as OCR_TARBALL).
#
# Usage: deploy/mac/build_app.sh
#   OUT_DIR     where the outputs go (default deploy/mac/out)
#   CACHE_DIR   downloads, kept between builds (default deploy/mac/.cache)
#   MACOS_ARCH  arm64 or x86_64: the Macs the app is for (default: this Mac's;
#               arm64 when built elsewhere). The Intel app needs GUFI_TARBALL,
#               since GUFI's package and the
#               Homebrew bottles it links are for Apple silicon here
#   GUFI_TARBALL  a gufi-macos-<arch>.tar.gz from build_gufi.sh, used instead
#               of GUFI's package when set
#   GUFI_PKG    a GUFI macOS .pkg on disk to use instead of the pinned download
#   OCR_TARBALL an ocr-macos-<arch>.tar.gz from build_ocr.sh; without it, a
#               Mac of that architecture runs build_ocr.sh (its archive is
#               kept in CACHE_DIR for the next build), and elsewhere the app
#               has no OCR
#   SKIP_BUILD  1 to use the existing web/dist
#   MIN_MACOS   LSMinimumSystemVersion; by default the newest macOS that any
#               bundled binary declares it needs
#   OCCT_DIR    a folder from server-go/scripts/occt/build.sh (the two
#               modules and their licenses), used instead of building them
#   MAC_SHELL   wails (default) or swift: the window. wails is desktop/wails
#               built for macOS (Go with cgo, on a Mac), with the Swift
#               window's features (docs/MACOS.md)
#
# Outputs in OUT_DIR: ACTIVATE Studio.app; activate-studio-macos-<arch>.tar.gz
# with its .sha256 and install.sh (the release assets install.sh fetches);
# activate-studio-macos-<arch>.dmg on macOS (deploy/mac/make_dmg.sh).
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_ROOT="$(cd "$HERE/../.." && pwd)"
OUT_DIR="${OUT_DIR:-$HERE/out}"
CACHE_DIR="${CACHE_DIR:-$HERE/.cache}"
APP_NAME="ACTIVATE Studio"
APP="$OUT_DIR/$APP_NAME.app"
RES="$APP/Contents/Resources"
BUNDLE_ID=com.parallelworks.activate-studio

# Pinned inputs shared with the other platforms are in deploy/common/pins.sh;
# every download is checked against its SHA-256 on each build, so a corrupt
# or replaced cache entry is caught too.
NAME=build_app
. "$HERE/../common/lib.sh"
. "$HERE/../common/pins.sh"
GUFI_PKG_URL=https://github.com/mar-file-system/GUFI/releases/download/0.8.1/gufi-0.8.1.macOS.arm64.pkg
GUFI_PKG_SHA256=36d83545421044eb6a810be6b649dbc485effda662950895baed94a350950532
GUFI_LICENSE_SHA256=9e40647012a77d1fdcac90a9b7241843900cb589631b5c7f7cbad793a91828aa
# GUFI's package links libomp and pcre2 from a Homebrew install it does not
# carry; the app takes them from Homebrew's macOS 15 bottles.
LIBOMP_VERSION=23.1.4
LIBOMP_SHA256=af8425bbe39630ec9b2022b67449ac737e0ed6d48e98a6309f841295d3c6f0f2
PCRE2_VERSION=10.49
PCRE2_SHA256=0ec47d18c50f5770db2b3f07b5b85644284cc6ee8e07e23b11d2727e95932b77

MAC_SHELL="${MAC_SHELL:-wails}"
case "$MAC_SHELL" in swift | wails) ;; *) echo "build_app: MAC_SHELL is swift or wails" >&2; exit 1 ;; esac
ARCH="${MACOS_ARCH:-$([ "$(uname -s)" = Darwin ] && uname -m || echo arm64)}"
case "$ARCH" in arm64) GO_ARCH=arm64 ;; x86_64) GO_ARCH=amd64 ;; *) die "MACOS_ARCH is arm64 or x86_64, not '$ARCH'" ;; esac
ASSET="activate-studio-macos-$ARCH"
# The ONNX runtime for the Go server's embedder, out of the onnxruntime wheel
# indexer/embed_deps.json pins by SHA-256 (the library is the same for every
# Python). onnxruntime has no Intel macOS wheels after 1.23; the embedder
# asks for an API version 1.23 serves (server-go/internal/embed/ort).
if [ "$ARCH" = arm64 ]; then
  ORT_VERSION=1.31.0
  ORT_WHEEL=macos-arm64-cp312
else
  ORT_VERSION=1.23.2
  ORT_WHEEL=macos-x86_64-cp312
fi
TOOLS="python3 curl tar git pnpm go"
for tool in $TOOLS; do
  command -v "$tool" >/dev/null 2>&1 || { echo "build_app: $tool is required" >&2; exit 1; }
done

mkdir -p "$OUT_DIR" "$CACHE_DIR"
WORK="$(mktemp -d "$OUT_DIR/.work.XXXXXX")"
trap 'rm -rf "$WORK"' EXIT

DESCRIBE="$(git -C "$PROJECT_ROOT" describe --tags --match 'v*' --always --dirty 2>/dev/null || echo dev)"
COMMIT="$(git -C "$PROJECT_ROOT" rev-parse --short HEAD 2>/dev/null || echo unknown)"
case "$DESCRIBE" in v*) VERSION="$DESCRIBE" ;; *) VERSION=dev ;; esac
SHORT_VERSION="$(printf '%s' "$VERSION" | sed -n 's/^v\([0-9][0-9.]*[0-9]\).*/\1/p')"
SHORT_VERSION="${SHORT_VERSION:-0.0}"
DISTANCE="$(printf '%s' "$VERSION" | sed -n 's/^v[0-9.]*-\([0-9][0-9]*\)-g.*/\1/p')"
BUNDLE_VERSION="$SHORT_VERSION${DISTANCE:+.$DISTANCE}"
echo "Building $APP_NAME.app $VERSION ($COMMIT) for $ARCH, window: $MAC_SHELL"

if [ "${SKIP_BUILD:-}" != 1 ]; then
  echo "Building web..."
  (cd "$PROJECT_ROOT" && pnpm build >/dev/null)
fi
[ -f "$PROJECT_ROOT/web/dist/index.html" ] || { echo "build_app: web/dist/index.html is missing; run pnpm build" >&2; exit 1; }

rm -rf "$APP"
mkdir -p "$APP/Contents/MacOS" "$RES/app/server/dist" "$RES/app/web" "$RES/app/deploy" "$RES/node/bin" "$RES/models"

echo "The Go server (studio-server, semantic-map, index-extract) for macOS $ARCH..."
mkdir -p "$RES/app/bin"
(cd "$PROJECT_ROOT/server-go" && CGO_ENABLED=0 GOOS=darwin GOARCH="$GO_ARCH" go build -trimpath -ldflags "-s -w" \
  -o "$RES/app/bin/" ./cmd/studio-server ./cmd/semantic-map ./cmd/index-extract)
# The helper a library's build on another system runs, for each system
# it is sent to: Linux x86_64 and aarch64, macOS arm64 (internal/userlibs);
# about 25 MB each.
"$PROJECT_ROOT/server-go/scripts/build_remote.sh" "$RES/app/bin/remote"
# The STEP preview's modules (occt-import-js, Open CASCADE, LGPL 2.1):
# separate files beside the server, not built into it, so they stay
# replaceable. OCCT_DIR names a folder with them already built
# (server-go/scripts/occt/build.sh); else they are built here.
echo "The STEP preview modules (occt-import-js)..."
mkdir -p "$RES/app/occt" "$RES/licenses"
# build.sh fetches occt-import-js and binaryen at the versions and npm
# integrity hashes it records, and stops on a mismatch.
occt="${OCCT_DIR:-$WORK/occt}"
[ -n "${OCCT_DIR:-}" ] || "$PROJECT_ROOT/server-go/scripts/occt/build.sh" "$occt" >/dev/null
cp "$occt/occt-import-js.wasm" "$occt/occt-import-js.noeh.wasm" "$RES/app/occt/"
cp "$occt/license.occt-import-js.txt" "$RES/licenses/occt-import-js-LICENSE.txt"
cp "$occt/license.occt.txt" "$RES/licenses/occt-LICENSE.txt"
# What the updaters of v1.141 to v1.188 check in a bundle before they
# install it (Resources/node/bin/node and app/server/dist/main.js are
# files): stand-ins, so that those installs take the Go version as an
# ordinary update.
printf '%s\n' "This app runs the Go server alone (app/bin/studio-server). node/bin/node and" \
  "app/server/dist/main.js are stand-ins for the checks of older updaters (docs/UPDATES.md)." >"$RES/node/PLACEHOLDER"
# The run loop of a release before v1.170 restarts the server with exit
# 75 when launchctl kickstart fails after an update, and so runs this
# file from the new copy as its server, with the new copy's main.js:
# it starts this copy's Go server once through studio-run.sh --serve.
cat >"$RES/node/bin/node" <<'STANDIN'
#!/bin/sh
# A stand-in for the checks of older updaters (docs/UPDATES.md, "The Go
# version"): this app runs the Go server and carries no Node.
res="$(cd "$(dirname "$0")/../.." && pwd -P)"
case "${1:-}" in
  */app/server/dist/main.js)
    if [ -n "${STUDIO_DATA_DIR:-}" ] && [ -f "$res/studio-run.sh" ]; then
      exec /bin/bash "$res/studio-run.sh" --serve "$STUDIO_DATA_DIR"
    fi ;;
esac
echo "ACTIVATE Studio runs without Node; this file is a stand-in for older updaters" >&2
exit 1
STANDIN
chmod 755 "$RES/node/bin/node"
printf '%s\n' '// A stand-in for the checks of older updaters: this app runs the Go server' \
  '// (app/bin/studio-server) and carries no Node server.' \
  "throw new Error('ACTIVATE Studio runs the Go server; there is no Node server here')" >"$RES/app/server/dist/main.js"

echo "Staging web, indexer pins, docs, change log, starters..."
cp -R "$PROJECT_ROOT/web/dist" "$RES/app/web/dist"
# The pins of what a build on another system is sent (internal/userlibs).
mkdir -p "$RES/app/indexer" && cp "$PROJECT_ROOT/indexer/embed_deps.json" "$RES/app/indexer/"
cp -R "$PROJECT_ROOT/docs" "$RES/app/docs"
# What's new and the notice after an update read it.
cp "$PROJECT_ROOT/CHANGELOG.md" "$RES/app/CHANGELOG.md"
cp -R "$PROJECT_ROOT/extensions-starter" "$RES/app/extensions-starter"
cp "$PROJECT_ROOT/deploy/gufi-index.yaml" "$RES/app/deploy/"
cp "$PROJECT_ROOT/package.json" "$RES/app/package.json"
BUILT_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
printf '{\n "version": "%s",\n "commit": "%s",\n "builtAt": "%s"\n}\n' \
  "$VERSION" "$COMMIT" "$BUILT_AT" >"$RES/app/build-info.json"

echo "The ONNX embedding model..."
python3 "$PROJECT_ROOT/indexer/fetch_embed.py" --cache "$CACHE_DIR/embed" --model "$RES/models/minilm-l6"
echo "The ONNX runtime $ORT_VERSION library, for the Go server's embedder..."
# Out of the pinned onnxruntime wheel, since Microsoft's release archives
# left GitHub. In app/lib: the embedder looks beside studio-server and in
# ../lib.
python3 "$PROJECT_ROOT/indexer/fetch_embed.py" --platform "$ORT_WHEEL" --cache "$CACHE_DIR/embed" \
  --ort-library "$RES/app/lib/libonnxruntime.dylib" --ort-licenses "$RES/licenses" --ort-version "$ORT_VERSION"

G="$RES/gufi"
if [ -n "${GUFI_TARBALL:-}" ]; then
  # A tree from build_gufi.sh, already relinked, signed and checked against
  # the macOS release it was built for; it carries its own README,
  # licenses and manifest.
  echo "GUFI from $GUFI_TARBALL (deploy/mac/build_gufi.sh)..."
  [ -f "$GUFI_TARBALL" ] || { echo "build_app: GUFI_TARBALL $GUFI_TARBALL does not exist" >&2; exit 1; }
  GUFI_SUM="$(sha256_of "$GUFI_TARBALL")"
  if [ -f "$GUFI_TARBALL.sha256" ] && [ "$(awk '{print $1; exit}' "$GUFI_TARBALL.sha256")" != "$GUFI_SUM" ]; then
    echo "build_app: $GUFI_TARBALL has SHA-256 $GUFI_SUM, not the one its .sha256 names" >&2
    exit 1
  fi
  mkdir -p "$WORK/gufi-tarball"
  tar -xzf "$GUFI_TARBALL" -C "$WORK/gufi-tarball"
  for f in manifest.json bin/gufi_query lib/gufi_vt.dylib licenses/GUFI-LICENSE.txt; do
    [ -e "$WORK/gufi-tarball/gufi/$f" ] || {
      echo "build_app: $GUFI_TARBALL has no gufi/$f; it is not an archive from build_gufi.sh" >&2; exit 1; }
  done
  mv "$WORK/gufi-tarball/gufi" "$G"
  python3 - "$G/manifest.json" "$GUFI_SUM" <<'PY'
import json, sys
m = json.load(open(sys.argv[1]))
print(f"  GUFI {m['gufi']['version']} ({m['gufi']['commit'][:12]}) for macOS {m['deploymentTarget']}, "
      f"built {m['builtAt']}; SHA-256 {sys.argv[2]}")
PY
else
  [ "$ARCH" = arm64 ] || die "GUFI for an Intel app comes from build_gufi.sh (GUFI_TARBALL); its package path here is for Apple silicon"
  echo "GUFI from its macOS package..."
  if [ -n "${GUFI_PKG:-}" ]; then
    PKG="$GUFI_PKG"
    echo "  using $PKG (SHA-256 $(sha256_of "$PKG"))"
  else
    PKG="$CACHE_DIR/$(basename "$GUFI_PKG_URL")"
    fetch "$GUFI_PKG_URL" "$PKG" "$GUFI_PKG_SHA256"
  fi
  python3 "$HERE/pkg_extract.py" "$PKG" "$G" --prefix Applications --only bin lib --drop-absolute-links
  # Libraries nothing here loads, whose own dependencies (OpenSSL, cJSON) the
  # package does not carry; and links whose targets it does not ship.
  rm -rf "$G/lib/pkgconfig" "$G"/lib/libllama-common* "$G/lib/libpresidio_plugin.dylib"
  for l in "$G"/lib/*; do
    if [ -L "$l" ] && [ ! -e "$l" ]; then rm -f "$l"; fi
  done
  bottle() {
    local name="$1" version="$2" sum="$3"
    fetch "https://ghcr.io/v2/homebrew/core/$name/blobs/sha256:$sum" \
      "$CACHE_DIR/$name-$version.arm64_sequoia.bottle.tar.gz" "$sum" -H "Authorization: Bearer QQ=="
    tar -xzf "$CACHE_DIR/$name-$version.arm64_sequoia.bottle.tar.gz" -C "$WORK"
  }
  bottle libomp "$LIBOMP_VERSION" "$LIBOMP_SHA256"
  bottle pcre2 "$PCRE2_VERSION" "$PCRE2_SHA256"
  mkdir -p "$G/licenses"
  cp "$WORK/libomp/$LIBOMP_VERSION/lib/libomp.dylib" "$WORK/pcre2/$PCRE2_VERSION/lib/libpcre2-8.0.dylib" "$G/lib/"
  chmod 755 "$G/lib/libomp.dylib" "$G/lib/libpcre2-8.0.dylib"
  cp "$WORK/libomp/$LIBOMP_VERSION/LICENSE.TXT" "$G/licenses/libomp-LICENSE.txt"
  cp "$WORK/pcre2/$PCRE2_VERSION/LICENCE.md" "$G/licenses/pcre2-LICENCE.md"
  fetch "https://raw.githubusercontent.com/mar-file-system/GUFI/$GUFI_COMMIT/LICENSE.txt" \
    "$CACHE_DIR/GUFI-LICENSE-$GUFI_COMMIT.txt" "$GUFI_LICENSE_SHA256"
  cp "$CACHE_DIR/GUFI-LICENSE-$GUFI_COMMIT.txt" "$G/licenses/GUFI-LICENSE.txt"
  CHANGED="$(python3 "$HERE/macho_relink.py" "$G" | wc -l)"
  echo "  relinked $((CHANGED)) files to load their libraries from the app (macho_relink.py)"
  cat >"$G/README.txt" <<README
GUFI, the Grand Unified File Index (Los Alamos National Laboratory)
https://github.com/mar-file-system/GUFI

These files come from GUFI's macOS package,
$GUFI_PKG_URL
(SHA-256 $GUFI_PKG_SHA256), and are modified: the ACTIVATE Studio build
(deploy/mac/macho_relink.py) rewrote the library references in bin/ and
lib/ so that the tools load their libraries from lib/ here, and recomputed
their ad hoc code signatures. libllama-common and libpresidio_plugin, which
nothing here loads, are left out. lib/libomp.dylib (LLVM OpenMP
$LIBOMP_VERSION) and lib/libpcre2-8.0.dylib (PCRE2 $PCRE2_VERSION) come from
Homebrew's bottles, since GUFI's package links them from a Homebrew
install. The licenses are in licenses/.
README
fi
if command -v codesign >/dev/null 2>&1; then
  for f in "$G"/bin/* "$G"/lib/*.dylib; do
    if [ -f "$f" ] && [ ! -L "$f" ] && file -b "$f" | grep -q Mach-O; then codesign --verify "$f"; fi
  done
fi

# OCR: tesseract and leptonica with the English model, loading their
# library from the tree and signed ad hoc, as build_ocr.sh made and checked
# them on the Mac it ran on.
O="$RES/ocr"
if [ -z "${OCR_TARBALL:-}" ] && [ "$(uname -s)" = Darwin ] && [ "$(uname -m)" = "$ARCH" ]; then
  # Built once per version of build_ocr.sh and deployment target, and kept
  # in the cache for the builds after.
  OCR_CACHE="$CACHE_DIR/ocr-$(sha256_of "$HERE/build_ocr.sh" | cut -c1-16)-${MACOSX_DEPLOYMENT_TARGET:-14.0}"
  if [ ! -f "$OCR_CACHE/ocr-macos-$ARCH.tar.gz" ]; then
    echo "OCR: building tesseract (deploy/mac/build_ocr.sh)..."
    OUT_DIR="$OCR_CACHE" CACHE_DIR="$CACHE_DIR" "$HERE/build_ocr.sh"
  fi
  OCR_TARBALL="$OCR_CACHE/ocr-macos-$ARCH.tar.gz"
fi
if [ -n "${OCR_TARBALL:-}" ]; then
  echo "OCR from $OCR_TARBALL (deploy/mac/build_ocr.sh)..."
  [ -f "$OCR_TARBALL" ] || { echo "build_app: OCR_TARBALL $OCR_TARBALL does not exist" >&2; exit 1; }
  OCR_SUM="$(sha256_of "$OCR_TARBALL")"
  if [ -f "$OCR_TARBALL.sha256" ] && [ "$(awk '{print $1; exit}' "$OCR_TARBALL.sha256")" != "$OCR_SUM" ]; then
    echo "build_app: $OCR_TARBALL has SHA-256 $OCR_SUM, not the one its .sha256 names" >&2
    exit 1
  fi
  mkdir -p "$WORK/ocr-tarball"
  tar -xzf "$OCR_TARBALL" -C "$WORK/ocr-tarball"
  for f in manifest.json bin/tesseract lib/libleptonica.6.dylib share/tessdata/eng.traineddata \
    share/tessdata/configs/tsv licenses/tesseract-LICENSE.txt; do
    [ -e "$WORK/ocr-tarball/ocr/$f" ] || {
      echo "build_app: $OCR_TARBALL has no ocr/$f; it is not an archive from build_ocr.sh" >&2; exit 1; }
  done
  mv "$WORK/ocr-tarball/ocr" "$O"
  python3 - "$O/manifest.json" "$OCR_SUM" <<'PY'
import json, sys
m = json.load(open(sys.argv[1]))
print(f"  tesseract {m['tesseract']} with leptonica {m['components']['leptonica']} for macOS "
      f"{m['deploymentTarget']}, built {m['builtAt']}; SHA-256 {sys.argv[2]}")
PY
  if command -v codesign >/dev/null 2>&1; then
    for f in "$O"/bin/* "$O"/lib/*.dylib; do codesign --verify "$f"; done
  fi
else
  echo "OCR: tesseract is built on a Mac (build_ocr.sh); without OCR_TARBALL this app has none"
fi

echo "Launcher, icon, Info.plist..."
cp "$HERE/launcher.sh" "$RES/launcher.sh"
cp "$HERE/studio-run.sh" "$RES/studio-run.sh"
# The public key updates are verified with; sign_release.sh signs them.
cp "$HERE/update-signing.pub" "$RES/update-signing.pub"
# On a Mac the app's executable is its own window (shell/StudioShell.swift),
# which runs the launcher and shows the Studio. Built elsewhere, it is the
# launcher itself, which opens the Studio in a browser's app window.
if [ "$(uname -s)" = Darwin ] && [ "$MAC_SHELL" = wails ] && [ "${NATIVE_WINDOW:-1}" = 1 ]; then
  # The Go window (desktop/wails, launcher_darwin.go): it runs the launcher
  # as the Swift one does.
  (cd "$PROJECT_ROOT/desktop/wails" && CGO_ENABLED=1 GOOS=darwin GOARCH="$GO_ARCH" MACOSX_DEPLOYMENT_TARGET=14.0 \
    CGO_CFLAGS="-arch $ARCH" CGO_LDFLAGS="-arch $ARCH -mmacosx-version-min=14.0" go build -trimpath -tags desktop,production \
    -ldflags "-s -w -X main.version=$VERSION" -o "$APP/Contents/MacOS/$APP_NAME" .)
  echo "  native window (Wails)"
elif [ "$(uname -s)" = Darwin ] && command -v swiftc >/dev/null 2>&1 && [ "${NATIVE_WINDOW:-1}" = 1 ]; then
  swiftc -O -target "$ARCH-apple-macos13" -o "$APP/Contents/MacOS/$APP_NAME" "$HERE/shell/StudioShell.swift"
  echo "  native window"
else
  cp "$HERE/launcher.sh" "$APP/Contents/MacOS/$APP_NAME"
  echo "  browser window (the native one is compiled only on a Mac)"
fi
chmod 755 "$APP/Contents/MacOS/$APP_NAME" "$RES/launcher.sh" "$RES/studio-run.sh"
# The app's icon, from the 1024-pixel image on Apple's icon grid
# (AppIcon.svg is its source). On a Mac, every size the .icns holds is made
# with sips and iconutil; elsewhere the one 1024-pixel PNG goes in as is,
# which macOS scales (it reads PNG entries).
ICON=
ICON_PNG="$HERE/AppIcon-1024.png"
if command -v iconutil >/dev/null 2>&1 && command -v sips >/dev/null 2>&1; then
  mkdir -p "$WORK/AppIcon.iconset"
  for s in 16 32 128 256 512; do
    sips -z "$s" "$s" "$ICON_PNG" --out "$WORK/AppIcon.iconset/icon_${s}x${s}.png" >/dev/null
    sips -z "$((s * 2))" "$((s * 2))" "$ICON_PNG" --out "$WORK/AppIcon.iconset/icon_${s}x${s}@2x.png" >/dev/null
  done
  iconutil -c icns "$WORK/AppIcon.iconset" -o "$RES/AppIcon.icns" && ICON=AppIcon
elif python3 - "$ICON_PNG" "$RES/AppIcon.icns" <<'PY'
import struct, sys
png = open(sys.argv[1], 'rb').read()
if png[:8] != b'\x89PNG\r\n\x1a\n' or struct.unpack('>II', png[16:24]) != (1024, 1024):
    sys.exit(1)
entry = b'ic10' + struct.pack('>I', 8 + len(png)) + png
open(sys.argv[2], 'wb').write(b'icns' + struct.pack('>I', 8 + len(entry)) + entry)
PY
then ICON=AppIcon; fi
[ -n "$ICON" ] || echo "  no app icon could be made; the app uses the generic icon"

# The copyright line the About window and Finder's Get Info show, as the
# NOTICE file states it.
COPYRIGHT="$(sed -n 's/^\(Copyright .*\)$/\1/p' "$PROJECT_ROOT/NOTICE" | head -n 1)"

MACHO_ALL=("$G"/bin/* "$G"/lib/*.dylib "$O"/bin/* "$O"/lib/*.dylib "$RES"/app/bin/* "$RES"/app/lib/*.dylib)
NEEDS="$(python3 "$HERE/macho_check.py" --arch "$ARCH" --print-minos "${MACHO_ALL[@]}")"
MIN_MACOS="${MIN_MACOS:-$NEEDS}"
APP_NAME="$APP_NAME" ARCH="$ARCH" BUNDLE_ID="$BUNDLE_ID" SHORT_VERSION="$SHORT_VERSION" BUNDLE_VERSION="$BUNDLE_VERSION" \
  MIN_MACOS="$MIN_MACOS" BUILD="$VERSION ($COMMIT, $BUILT_AT)" ICON="$ICON" COPYRIGHT="$COPYRIGHT" \
  python3 - "$APP/Contents/Info.plist" <<'PY'
import os, plistlib, sys
e = os.environ
info = {
    'CFBundleDevelopmentRegion': 'en',
    'CFBundleDisplayName': e['APP_NAME'],
    'CFBundleExecutable': e['APP_NAME'],
    'CFBundleIdentifier': e['BUNDLE_ID'],
    'CFBundleInfoDictionaryVersion': '6.0',
    'CFBundleName': e['APP_NAME'],
    'CFBundlePackageType': 'APPL',
    'CFBundleShortVersionString': e['SHORT_VERSION'],
    'CFBundleVersion': e['BUNDLE_VERSION'],
    'LSApplicationCategoryType': 'public.app-category.productivity',
    'LSArchitecturePriority': [e['ARCH']],
    'LSMinimumSystemVersion': e['MIN_MACOS'],
    'NSHighResolutionCapable': True,
    # The window loads the Studio from its own server on 127.0.0.1.
    'NSAppTransportSecurity': {'NSAllowsLocalNetworking': True},
    'NSMicrophoneUsageDescription': 'Voice input in Assistant.',
    'ActivateStudioBuild': e['BUILD'],
}
if e['ICON']:
    info['CFBundleIconFile'] = e['ICON']
if e['COPYRIGHT']:
    info['NSHumanReadableCopyright'] = e['COPYRIGHT']
with open(sys.argv[1], 'wb') as fh:
    plistlib.dump(info, fh)
PY
printf 'APPL????' >"$APP/Contents/PkgInfo"
# "server": "go" tells an updater of an earlier release which server the
# new copy runs (docs/UPDATES.md).
printf '{\n "version": "%s",\n "server": "go",\n "window": "%s",\n "onnxruntime": "%s"\n}\n' \
  "$VERSION" "$MAC_SHELL" "$ORT_VERSION" >"$RES/manifest.json"
echo "  LSMinimumSystemVersion $MIN_MACOS (bundled binaries need $NEEDS)"

# Links that lead nowhere: nothing follows them, and a signature check of
# the bundle fails on them.
find "$APP" -type l | while IFS= read -r l; do [ -e "$l" ] || rm -f "$l"; done

# The bundle's own signature, ad hoc: it seals the Info.plist and every file
# in the bundle. A downloaded app whose bundle has none is reported by
# Gatekeeper as damaged, with no way to open it. Last, since any change to
# the bundle after it breaks the seal. A release with the Developer ID
# certificate replaces it (sign_app.sh, then notarize.sh).
if command -v codesign >/dev/null 2>&1; then
  echo "Signing the app (ad hoc)..."
  codesign --force --sign - "$APP"
fi

echo "Checking the app..."
"$HERE/check_app.sh" "$APP"

echo "Packing..."
cd "$OUT_DIR"
rm -f "$ASSET.tar.gz" "$ASSET.tar.gz.sha256"
if [ "$(uname -s)" = Darwin ]; then
  COPYFILE_DISABLE=1 tar --no-mac-metadata -czf "$ASSET.tar.gz" "$APP_NAME.app"
else
  tar -czf "$ASSET.tar.gz" "$APP_NAME.app"
fi
echo "$(sha256_of "$ASSET.tar.gz")  $ASSET.tar.gz" >"$ASSET.tar.gz.sha256"
cp "$HERE/install.sh" "$OUT_DIR/install.sh"
chmod 755 "$OUT_DIR/install.sh"

if command -v hdiutil >/dev/null 2>&1; then
  echo "Disk image..."
  "$HERE/make_dmg.sh" "$APP" "$OUT_DIR/$ASSET.dmg"
fi

echo
echo "App:     $APP ($(du -sh "$APP" | cut -f1))"
echo "Archive: $OUT_DIR/$ASSET.tar.gz ($(du -h "$ASSET.tar.gz" | cut -f1)), with .sha256 and install.sh"
[ -f "$ASSET.dmg" ] && echo "Image:   $OUT_DIR/$ASSET.dmg ($(du -h "$ASSET.dmg" | cut -f1))"
exit 0
