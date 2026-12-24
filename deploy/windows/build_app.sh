#!/usr/bin/env bash
# Build ACTIVATE Studio for Windows x64 from this checkout, on Linux or macOS:
# one folder the app runs from wherever it is put, and a zip of it.
#
#   ACTIVATE Studio.exe          the window (desktop/wails), cross-compiled, with
#                                its icon, version and manifest
#   app\bin\studio-server.exe    the Go server, semantic-map.exe, the ONNX
#                                runtime's DLLs (from its NuGet package), and
#                                remote\ (the helper sent to other systems)
#   app\web\dist, app\occt, ...  the built web app, the STEP preview's modules,
#                                the docs, as in the other apps' app/
#   gufi\                        GUFI as deploy/windows/build_gufi.sh made it
#                                under Cygwin, with its DLLs
#   ocr\                         tesseract as build_ocr.sh made it (optional)
#   models\minilm-l6             the embedding model
#   install.ps1, uninstall.ps1   a per-user install: the folder copied to
#                                %LOCALAPPDATA%\Programs\ACTIVATE Studio, a Start
#                                menu shortcut and an entry in Settings, Apps
#
# The window starts the server itself (desktop/wails/payload.go), so the tree
# has no run script. GUFI and tesseract are built on Windows, GUFI in Cygwin
# and tesseract in MSYS2; the rest needs Go, Python 3, curl, git and pnpm.
#
# Usage: deploy/windows/build_app.sh
#   ARCH        amd64 (x64, the default) or arm64
#   GUFI_DIR    the gufi folder build_gufi.sh made (bin\, extras\); default
#               deploy/windows/out/gufi when it is there
#   GUFI_ZIP    or a zip holding that folder as gufi/
#   OCR_DIR     the ocr folder build_ocr.sh made; default deploy/windows/out/ocr
#               when it is there
#   OCR_ZIP     or a zip holding it as ocr/; with neither the app has no OCR
#   VC_DIR      the folder build_vc.ps1 made (the Visual C++ runtime DLLs);
#               default deploy/windows/out/vc when it is there
#   VC_ZIP      or a zip holding it as vc/
#   OUT_DIR     where the outputs go (default deploy/windows/out)
#   CACHE_DIR   downloads, kept between builds (default deploy/windows/.cache)
#   SKIP_BUILD  1 to use the existing web/dist
#   OCCT_DIR    a folder from server-go/scripts/occt/build.sh (the two modules
#               and their licenses), used instead of building them
#
# Outputs in OUT_DIR: "ACTIVATE Studio" (the app's folder) and
# activate-studio-windows-x64.zip (arm64: activate-studio-windows-arm64.zip)
# with its .sha256.
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PROJECT_ROOT="$(cd "$HERE/../.." && pwd)"
# shellcheck disable=SC2034  # read by the sourced lib.sh, for its messages
NAME=build_app
# shellcheck source=../common/lib.sh
. "$HERE/../common/lib.sh"
# download, and a fetch that tries again where a host fails for a moment;
# it replaces lib.sh's.
# shellcheck source=../common/download.sh
. "$HERE/../common/download.sh"
# shellcheck source=../common/pins.sh
. "$HERE/../common/pins.sh"
OUT_DIR="${OUT_DIR:-$HERE/out}"
CACHE_DIR="${CACHE_DIR:-$HERE/.cache}"
APP_NAME="ACTIVATE Studio"
ARCH="${ARCH:-amd64}"
case "$ARCH" in
  amd64) PLATFORM=x64 ;;
  arm64) PLATFORM=arm64 ;;
  *) die "ARCH is amd64 or arm64, not '$ARCH'" ;;
esac
ASSET="activate-studio-windows-$PLATFORM"

# ONNX Runtime has no Windows archive in its own release; its NuGet package
# carries the DLLs (runtimes/win-x64/native).
ORT_VERSION=1.31.0
ORT_NUPKG_SHA256=7e35fdb4f5adb62f01e60798e2e5ed05108f5fbbe1cca03fbcc37903cf7c5e3b
GUFI_LICENSE_SHA256=9e40647012a77d1fdcac90a9b7241843900cb589631b5c7f7cbad793a91828aa
# The licenses of the programs the payload copies: Cygwin's runtime is LGPL 3,
# attr's tools (getfattr, setfattr) LGPL 2.1, and tesseract and its trained
# data Apache 2.0. Each is shipped as its full text.
LGPL3_SHA256=e3a994d82e644b03a792a930f574002658412f62407f5fee083f2555c5f23118
LGPL21_SHA256=20e50fe7aae3e56378ebf0417d9de904f55a0e61e4df315333e632a4d3555d95
APACHE2_SHA256=cfc7749b96f63bd31c3c42b5c471bf756814053e847c10f3eb003417bc523d30
# go-winres writes the window's icon, version and manifest as a resource file.
WINRES=github.com/tc-hib/go-winres@v0.3.3

TOOLS="go python3 curl git"
[ "${SKIP_BUILD:-}" = 1 ] || TOOLS="$TOOLS pnpm"
for tool in $TOOLS; do
  command -v "$tool" >/dev/null 2>&1 || die "$tool is required"
done
GUFI_DIR="${GUFI_DIR:-}"
if [ -z "$GUFI_DIR" ] && [ -z "${GUFI_ZIP:-}" ] && [ -d "$HERE/out/gufi" ]; then GUFI_DIR="$HERE/out/gufi"; fi
[ -n "$GUFI_DIR" ] || [ -n "${GUFI_ZIP:-}" ] || die "GUFI_DIR or GUFI_ZIP names GUFI as deploy/windows/build_gufi.sh made it"
OCR_DIR="${OCR_DIR:-}"
if [ -z "$OCR_DIR" ] && [ -z "${OCR_ZIP:-}" ] && [ -d "$HERE/out/ocr" ]; then OCR_DIR="$HERE/out/ocr"; fi

mkdir -p "$OUT_DIR" "$CACHE_DIR"
OUT_DIR="$(cd "$OUT_DIR" && pwd -P)"
START="$(date +%s)"
WORK="$(mktemp -d "$OUT_DIR/.work.XXXXXX")"
trap 'rm -rf "$WORK"' EXIT
APP="$OUT_DIR/$APP_NAME"
rm -rf "$APP"

DESCRIBE="$(git -C "$PROJECT_ROOT" describe --tags --match 'v*' --always --dirty 2>/dev/null || echo dev)"
COMMIT="$(git -C "$PROJECT_ROOT" rev-parse --short HEAD 2>/dev/null || echo unknown)"
case "$DESCRIBE" in v*) VERSION="$DESCRIBE" ;; *) VERSION=dev ;; esac
# Windows' file version: four numbers (v1.220-3-gabc: 1.220.3.0).
NUMERIC="$(printf '%s' "$VERSION" | sed -n 's/^v\([0-9][0-9]*\)\.\([0-9][0-9]*\)\(-\([0-9][0-9]*\)-g.*\)*$/\1.\2.\4/p' | sed 's/\.$/.0/')"
NUMERIC="${NUMERIC:-0.0.0}.0"
echo "Building $APP_NAME for Windows $PLATFORM $VERSION ($COMMIT)"

if [ "${SKIP_BUILD:-}" != 1 ]; then
  echo "Building the web app..."
  (cd "$PROJECT_ROOT" && pnpm --filter @activate-studio/web build >/dev/null)
fi
[ -f "$PROJECT_ROOT/web/dist/index.html" ] || die "web/dist is missing; build the web app (pnpm --filter @activate-studio/web build)"

mkdir -p "$APP/app/bin" "$APP/app/web" "$APP/app/deploy" "$APP/app/indexer" "$APP/app/occt" "$APP/models" "$APP/licenses"

# The Go modules, fetched before anything is built: a fetch from the module
# proxy or the checksum database is sometimes reset mid-stream (HTTP/2
# INTERNAL_ERROR), and the go command does not try again itself. What is
# fetched is checked against go.sum either way, so a retry ships the same.
retry() {
  local n
  for n in 1 2 3 4; do
    "$@" && return 0
    [ "$n" = 4 ] && return 1
    echo "  failed (try $n of 4); trying again in $((n * 5)) s"
    sleep $((n * 5))
  done
}
echo "The Go modules..."
(cd "$PROJECT_ROOT/server-go" && retry go mod download) || die "could not fetch the server's Go modules"
(cd "$PROJECT_ROOT/desktop/wails" && retry go mod download) || die "could not fetch the window's Go modules"

echo "The Go server (studio-server.exe, semantic-map.exe)..."
(cd "$PROJECT_ROOT/server-go" && CGO_ENABLED=0 GOOS=windows GOARCH="$ARCH" go build -trimpath -ldflags "-s -w" \
  -o "$APP/app/bin/" ./cmd/studio-server ./cmd/semantic-map)
# The helper a library's build on another system runs, for each system it is
# sent to (internal/userlibs), as in the other apps.
"$PROJECT_ROOT/server-go/scripts/build_remote.sh" "$APP/app/bin/remote"

echo "The STEP preview modules (occt-import-js)..."
occt="${OCCT_DIR:-$WORK/occt}"
[ -n "${OCCT_DIR:-}" ] || "$PROJECT_ROOT/server-go/scripts/occt/build.sh" "$occt" >/dev/null
cp "$occt/occt-import-js.wasm" "$occt/occt-import-js.noeh.wasm" "$APP/app/occt/"
cp "$occt/license.occt-import-js.txt" "$APP/licenses/occt-import-js-LICENSE.txt"
cp "$occt/license.occt.txt" "$APP/licenses/occt-LICENSE.txt"

echo "Staging web, docs, change log, starters..."
cp -R "$PROJECT_ROOT/web/dist" "$APP/app/web/dist"
cp "$PROJECT_ROOT/indexer/embed_deps.json" "$APP/app/indexer/"
cp -R "$PROJECT_ROOT/docs" "$APP/app/docs"
cp "$PROJECT_ROOT/CHANGELOG.md" "$APP/app/CHANGELOG.md"
cp -R "$PROJECT_ROOT/extensions-starter" "$APP/app/extensions-starter"
cp "$PROJECT_ROOT/deploy/gufi-index.yaml" "$APP/app/deploy/"
cp "$PROJECT_ROOT/package.json" "$APP/app/package.json"
BUILT_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
printf '{\n "version": "%s",\n "commit": "%s",\n "builtAt": "%s"\n}\n' "$VERSION" "$COMMIT" "$BUILT_AT" >"$APP/app/build-info.json"
cp "$PROJECT_ROOT/LICENSE" "$APP/LICENSE"
cp "$PROJECT_ROOT/NOTICE" "$APP/NOTICE"
# The public key a future updater checks releases with, as the other apps carry.
cp "$HERE/../mac/update-signing.pub" "$APP/update-signing.pub"

echo "The ONNX embedding model..."
python3 "$PROJECT_ROOT/indexer/fetch_embed.py" --cache "$CACHE_DIR/embed" --model "$APP/models/minilm-l6"

echo "The ONNX runtime $ORT_VERSION DLLs, for the Go server's embedder..."
NUPKG="$CACHE_DIR/microsoft.ml.onnxruntime.$ORT_VERSION.nupkg"
fetch "https://api.nuget.org/v3-flatcontainer/microsoft.ml.onnxruntime/$ORT_VERSION/microsoft.ml.onnxruntime.$ORT_VERSION.nupkg" \
  "$NUPKG" "$ORT_NUPKG_SHA256"
# Beside studio-server.exe: the embedder looks there, and Windows looks for a
# DLL's own imports in the program's folder. The package carries both the x64
# and the ARM64 runtime.
python3 -I - "$NUPKG" "$APP/app/bin" "$APP/licenses" "$PLATFORM" <<'PY'
import sys, zipfile
z = zipfile.ZipFile(sys.argv[1])
native = 'runtimes/win-%s/native/' % sys.argv[4]
for src, dst in ((native + 'onnxruntime.dll', sys.argv[2] + '/onnxruntime.dll'),
                 (native + 'onnxruntime_providers_shared.dll', sys.argv[2] + '/onnxruntime_providers_shared.dll'),
                 ('LICENSE', sys.argv[3] + '/onnxruntime-LICENSE.txt'),
                 ('ThirdPartyNotices.txt', sys.argv[3] + '/onnxruntime-ThirdPartyNotices.txt')):
    with z.open(src) as i, open(dst, 'wb') as o:
        o.write(i.read())
PY

# unpack_into DEST DIR ZIP TOP: DIR copied to DEST, or TOP/ out of ZIP.
unpack_into() {
  local dest="$1" dir="$2" zip="$3" top="$4"
  if [ -n "$dir" ]; then
    [ -d "$dir" ] || die "$dir is not a folder"
    cp -R "$dir" "$dest"
  else
    [ -f "$zip" ] || die "$zip does not exist"
    python3 -I - "$zip" "$WORK/$top-zip" <<'PY'
import sys, zipfile
zipfile.ZipFile(sys.argv[1]).extractall(sys.argv[2])
PY
    [ -d "$WORK/$top-zip/$top" ] || die "$zip holds no $top/ folder"
    mv "$WORK/$top-zip/$top" "$dest"
  fi
}

# copy_license SRC DST SHA256: a license text from deploy/windows/licenses,
# checked against its pin. The texts are in the repository because the FSF's
# site is not reachable from GitHub's Windows runners (www.gnu.org timed out
# every attempt on 2026-12-10), and they are static.
copy_license() {
  local src="$1" dst="$2" sum="$3" got
  [ -f "$src" ] || die "$src is missing"
  got="$(sha256_of "$src")"
  [ "$got" = "$sum" ] || die "$src has SHA-256 $got, expected $sum"
  cp "$src" "$dst"
}

echo "GUFI${GUFI_DIR:+ from $GUFI_DIR}${GUFI_ZIP:+ from $GUFI_ZIP}..."
unpack_into "$APP/gufi" "$GUFI_DIR" "${GUFI_ZIP:-}" gufi
for f in bin/gufi_query.exe bin/gufi_dir2index.exe bin/gufi_sqlite3.exe bin/cygwin1.dll bin/getfattr.exe bin/setfattr.exe; do
  [ -f "$APP/gufi/$f" ] || die "GUFI has no $f; it is not what deploy/windows/build_gufi.sh makes"
done
mkdir -p "$APP/gufi/licenses"
fetch "https://raw.githubusercontent.com/mar-file-system/GUFI/$GUFI_COMMIT/LICENSE.txt" \
  "$CACHE_DIR/GUFI-LICENSE-$GUFI_COMMIT.txt" "$GUFI_LICENSE_SHA256"
cp "$CACHE_DIR/GUFI-LICENSE-$GUFI_COMMIT.txt" "$APP/gufi/licenses/GUFI-LICENSE.txt"
gcc_licenses "$APP/gufi/licenses" gcc
copy_license "$HERE/licenses/lgpl-3.0.txt" "$APP/gufi/licenses/cygwin-LGPL-3.0.txt" "$LGPL3_SHA256"
copy_license "$HERE/licenses/lgpl-2.1.txt" "$APP/gufi/licenses/attr-LGPL-2.1.txt" "$LGPL21_SHA256"
cat >"$APP/gufi/README.txt" <<README
GUFI, the Grand Unified File Index (Los Alamos National Laboratory)
https://github.com/mar-file-system/GUFI, commit $GUFI_COMMIT

Built for Windows in Cygwin by deploy/windows/build_gufi.sh, which copies
in every Cygwin DLL the tools load so that they run without Cygwin:
cygwin1.dll (the Cygwin runtime, LGPL 3, https://cygwin.com, the text in
licenses/cygwin-LGPL-3.0.txt), GCC's runtime libraries (cyggcc_s,
cygstdc++, cyggomp: GPL 3 with the GCC Runtime Library Exception,
licenses/gcc-*), and the libraries GUFI links. bin/ also holds getfattr and
setfattr (attr, LGPL 2.1, licenses/attr-LGPL-2.1.txt), with which the Studio
keeps labels. extras/sh.exe is Cygwin's bash, which gufi_vt runs.
README
if [ "$PLATFORM" = arm64 ]; then
  cat >>"$APP/gufi/README.txt" <<'NOTE'

On ARM64 Windows these are the x64 build: Cygwin, which GUFI is built in,
has no ARM64 port, and Windows 11 on ARM runs x64 programs emulated.
NOTE
fi

if [ -n "$OCR_DIR" ] || [ -n "${OCR_ZIP:-}" ]; then
  echo "OCR${OCR_DIR:+ from $OCR_DIR}${OCR_ZIP:+ from $OCR_ZIP}..."
  unpack_into "$APP/ocr" "$OCR_DIR" "${OCR_ZIP:-}" ocr
  for f in bin/tesseract.exe share/tessdata/eng.traineddata; do
    [ -f "$APP/ocr/$f" ] || die "OCR has no $f; it is not what deploy/windows/build_ocr.sh makes"
  done
  # tesseract and its trained data are Apache 2.0; MSYS2's tesseract is a
  # package of the upstream sources, and the package's license text is not on
  # the build computer, so the full Apache text goes in.
  mkdir -p "$APP/ocr/licenses"
  copy_license "$HERE/licenses/apache-2.0.txt" "$APP/ocr/licenses/tesseract-Apache-2.0.txt" "$APACHE2_SHA256"
  cat >"$APP/ocr/README.txt" <<OCRREADME
tesseract for native Windows, from MSYS2's tesseract-ocr package (CLANG64
for x64, CLANGARM64 for ARM64; deploy/windows/build_ocr.sh), with English
from tessdata_fast. tesseract and tessdata_fast are Apache 2.0: the text is
in licenses/tesseract-Apache-2.0.txt, and https://github.com/tesseract-ocr
has the sources. The DLLs beside it are the MSYS2 packages tesseract loads
(leptonica and its image libraries, and LLVM's C++ runtime), each under its
own license, listed with its sources at https://packages.msys2.org.
OCRREADME
else
  echo "OCR: no OCR_DIR or OCR_ZIP (deploy/windows/build_ocr.sh); this app has no OCR"
fi

VC_DIR="${VC_DIR:-}"
if [ -z "$VC_DIR" ] && [ -z "${VC_ZIP:-}" ] && [ -d "$HERE/out/vc" ]; then VC_DIR="$HERE/out/vc"; fi
if [ -n "$VC_DIR" ] || [ -n "${VC_ZIP:-}" ]; then
  echo "The Visual C++ runtime${VC_DIR:+ from $VC_DIR}${VC_ZIP:+ from $VC_ZIP}..."
  unpack_into "$APP/vcdlls" "$VC_DIR" "${VC_ZIP:-}" vc
  # VCRUNTIME140_1.dll is the x64 programs' exception-handling runtime; the
  # ARM64 programs import it from VCRUNTIME140.dll.
  need="msvcp140.dll msvcp140_1.dll vcruntime140.dll"
  if [ "$ARCH" = amd64 ]; then need="$need vcruntime140_1.dll"; fi
  for f in $need; do
    [ -f "$APP/vcdlls/$f" ] || die "the Visual C++ runtime has no $f"
  done
  # Beside the programs that load them, so the zip is whole on its own: the
  # updater replaces the folder with this zip, and Windows looks for a
  # program's DLLs in the program's own folder, not in vcdlls.
  for d in "$APP" "$APP/app/bin"; do
    cp "$APP"/vcdlls/*.dll "$d/"
  done
else
  echo "The Visual C++ runtime: no VC_DIR or VC_ZIP (deploy/windows/build_vc.ps1); a computer without it cannot load the embedder"
fi

echo "The window..."
# Built from a copy, with the icon, version and manifest (per-monitor DPI,
# the common controls' current look) as a resource file beside main.go.
cp -R "$PROJECT_ROOT/desktop/wails" "$WORK/shell"
(cd "$WORK/shell" && GOOS='' GOARCH='' retry go run "$WINRES" simply --arch "$ARCH" --out rsrc --manifest gui \
  --icon "$HERE/../mac/AppIcon-1024.png" --product-name "$APP_NAME" --file-description "$APP_NAME" \
  --original-filename "$APP_NAME.exe" --product-version "$NUMERIC" --file-version "$NUMERIC" \
  --copyright "$(sed -n 's/^\(Copyright .*\)$/\1/p' "$PROJECT_ROOT/NOTICE" | head -n 1)")
[ -f "$WORK/shell/rsrc_windows_$ARCH.syso" ] || die "go-winres wrote no rsrc_windows_$ARCH.syso"
(cd "$WORK/shell" && CGO_ENABLED=0 GOOS=windows GOARCH="$ARCH" go build -trimpath -tags desktop,production \
  -ldflags "-s -w -H=windowsgui -X main.version=$VERSION" -o "$APP/$APP_NAME.exe" .)

echo "Install scripts, manifest..."
cp "$HERE/install.ps1" "$HERE/uninstall.ps1" "$APP/"
GUFI_FROM="${GUFI_ZIP:-$GUFI_DIR}" OCR_FROM="${OCR_ZIP:-$OCR_DIR}" VC_FROM="${VC_ZIP:-$VC_DIR}" \
  VERSION="$VERSION" COMMIT="$COMMIT" BUILT_AT="$BUILT_AT" PLATFORM="$PLATFORM" \
  ORT_VERSION="$ORT_VERSION" GUFI_COMMIT="$GUFI_COMMIT" python3 -I - "$APP" "$APP_NAME" <<'PY'
import json, os, sys
root, name = sys.argv[1], sys.argv[2]
e = os.environ
m = {
    'name': name,
    'platform': 'windows-' + e['PLATFORM'],
    'version': e['VERSION'],
    'commit': e['COMMIT'],
    'builtAt': e['BUILT_AT'],
    # Which server the tree runs: the window reads "server" (desktop/wails).
    'server': 'go',
    'window': 'wails',
    'shell': name + '.exe',
    'components': {
        'studio-server': 'app/bin/studio-server.exe',
        'onnxruntime': e['ORT_VERSION'],
        'gufi': {'commit': e['GUFI_COMMIT'], 'from': os.path.basename(e['GUFI_FROM'])},
    },
}
if e.get('OCR_FROM'):
    m['components']['tesseract'] = {'from': os.path.basename(e['OCR_FROM'])}
if e.get('VC_FROM'):
    m['components']['vcruntime'] = {'from': os.path.basename(e['VC_FROM'])}
with open(os.path.join(root, 'manifest.json'), 'w') as f:
    json.dump(m, f, indent=1)
    f.write('\n')
PY

echo "Checking the app..."
"$HERE/check_app.sh" "$APP"

echo "Packing..."
cd "$OUT_DIR"
rm -f "$ASSET.zip" "$ASSET.zip.sha256"
python3 -I - "$APP_NAME" "$ASSET.zip" <<'PY'
import os, sys, zipfile
top, out = sys.argv[1], sys.argv[2]
with zipfile.ZipFile(out, 'w', zipfile.ZIP_DEFLATED, compresslevel=9) as z:
    for d, dirs, files in os.walk(top):
        dirs.sort()
        for f in sorted(files):
            z.write(os.path.join(d, f))
PY
echo "$(sha256_of "$ASSET.zip")  $ASSET.zip" >"$ASSET.zip.sha256"

echo
echo "App:     $APP ($(du -sh "$APP" | cut -f1))"
echo "Archive: $OUT_DIR/$ASSET.zip ($(du -h "$ASSET.zip" | cut -f1)), with .sha256"
echo "Built in $(( $(date +%s) - START )) s"
