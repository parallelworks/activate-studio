#!/usr/bin/env bash
# tesseract for native Windows ARM64, in MSYS2's CLANGARM64 environment:
# the CLANGARM64 tesseract-ocr package with every DLL it loads, and English
# from tessdata_fast, as the other apps carry (deploy/common/pins.sh). The
# Studio finds it on PATH, with TESSDATA_PREFIX set to share/tessdata
# (desktop/wails/payload.go).
#
# Run it in MSYS2 (MSYSTEM=CLANGARM64) with curl and python3 installed and
# the CLANGARM64 tesseract-ocr and binutils packages:
#
#   pacman -S curl python3
#   pacboy -S tesseract-ocr:p binutils:p
#
# Usage: deploy/windows/build_ocr_msys2.sh
#   OUT_DIR    where ocr/ goes (default deploy/windows/out)
#   CACHE_DIR  downloads, kept between builds (default deploy/windows/.cache)
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck disable=SC2034  # read by the sourced lib.sh, for its messages
NAME=build_ocr_msys2
# shellcheck source=../common/lib.sh
. "$HERE/../common/lib.sh"
# shellcheck source=../common/pins.sh
. "$HERE/../common/pins.sh"
case "$(uname -s)" in MINGW*|MSYS*) ;; *) die "runs in MSYS2's CLANGARM64 environment" ;; esac
command -v tesseract >/dev/null || die "install the CLANGARM64 tesseract-ocr package"
OUT_DIR="${OUT_DIR:-$HERE/out}"
CACHE_DIR="${CACHE_DIR:-$HERE/.cache}"
mkdir -p "$CACHE_DIR"
fetch "https://github.com/tesseract-ocr/tessdata_fast/raw/$TESSDATA_TAG/eng.traineddata" \
  "$CACHE_DIR/eng-fast-$TESSDATA_TAG.traineddata" "$ENG_SHA256"

O="$OUT_DIR/ocr"
rm -rf "$O"
mkdir -p "$O/bin" "$O/share/tessdata"
cp "$(command -v tesseract)" "$O/bin/"
# Every DLL the program loads, from the CLANGARM64 tree; ldd lists them all,
# the ones the DLLs load included.
ldd "$O/bin/tesseract.exe" | awk '/=> \/clangarm64\// { print $3 }' | sort -u |
  while read -r d; do cp -n "$d" "$O/bin/"; done
# An ARM64 Windows program, not a stub or the x64 one: this build runs
# natively on Windows 11 on ARM. Read from the PE header, so no objdump of
# another architecture can answer for it.
python3 -I - "$O/bin/tesseract.exe" <<'PY' || die "the tesseract found is not an ARM64 Windows program"
import struct, sys
p = sys.argv[1]
b = open(p, 'rb').read(0x1000)
if b[:2] != b'MZ':
    sys.exit(f"{p} is not a Windows program: it starts {b[:8]!r}")
off = struct.unpack_from('<I', b, 0x3c)[0]
if off + 6 > len(b) or b[off:off+4] != b'PE\0\0':
    sys.exit(f"{p} has no PE header at {off:#x}")
machine = struct.unpack_from('<H', b, off + 4)[0]
if machine != 0xAA64:
    sys.exit(f"{p} is machine {machine:#06x}, not ARM64 (0xaa64)")
PY
cp "$CACHE_DIR/eng-fast-$TESSDATA_TAG.traineddata" "$O/share/tessdata/eng.traineddata"
[ -d /clangarm64/share/tessdata/configs ] && cp -R /clangarm64/share/tessdata/configs "$O/share/tessdata/"
echo "Done: $O ($(du -sm "$O" | cut -f1) MB, $(ls "$O"/bin/*.dll | wc -l) DLLs)"
