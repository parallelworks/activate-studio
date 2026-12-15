#!/usr/bin/env bash
# tesseract for native Windows, in Cygwin: Cygwin's tesseract-ocr package with
# every DLL it loads, and English from tessdata_fast, as the other apps carry
# (deploy/common/pins.sh). The Studio finds it on PATH, with TESSDATA_PREFIX
# set to share/tessdata (deploy/windows/run.ps1).
#
# Run it in Cygwin with the tesseract-ocr package installed.
#
# Usage: deploy/windows/build_ocr.sh
#   OUT_DIR    where ocr/ goes (default deploy/windows/out)
#   CACHE_DIR  downloads, kept between builds (default deploy/windows/.cache)
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck disable=SC2034  # read by the sourced lib.sh, for its messages
NAME=build_ocr
# shellcheck source=../common/lib.sh
. "$HERE/../common/lib.sh"
# shellcheck source=../common/pins.sh
. "$HERE/../common/pins.sh"
# shellcheck source=cygdlls.sh
. "$HERE/cygdlls.sh"
case "$(uname -s)" in CYGWIN*) ;; *) die "runs in Cygwin" ;; esac
command -v tesseract >/dev/null || die "install Cygwin's tesseract-ocr package"
OUT_DIR="${OUT_DIR:-$HERE/out}"
CACHE_DIR="${CACHE_DIR:-$HERE/.cache}"
mkdir -p "$CACHE_DIR"
fetch "https://github.com/tesseract-ocr/tessdata_fast/raw/$TESSDATA_TAG/eng.traineddata" \
  "$CACHE_DIR/eng-fast-$TESSDATA_TAG.traineddata" "$ENG_SHA256"

O="$OUT_DIR/ocr"
rm -rf "$O"
mkdir -p "$O/bin" "$O/share/tessdata"
cp "$(command -v tesseract)" "$O/bin/"
cyg_dlls "$O/bin" "$O/bin/tesseract.exe"
cp "$CACHE_DIR/eng-fast-$TESSDATA_TAG.traineddata" "$O/share/tessdata/eng.traineddata"
[ -d /usr/share/tessdata/configs ] && cp -R /usr/share/tessdata/configs "$O/share/tessdata/"
echo "Done: $O, $(cygcheck -f "$(command -v tesseract)" | tr -d '\r') ($(du -sm "$O" | cut -f1) MB)"
