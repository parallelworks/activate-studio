#!/usr/bin/env bash
# tesseract for native Windows, in MSYS2: the tesseract-ocr package of the
# CLANG64 environment for x64, or of CLANGARM64 for ARM64, with every DLL it
# loads, and English from tessdata_fast, as the other apps carry
# (deploy/common/pins.sh). The Studio finds it on PATH, with TESSDATA_PREFIX
# set to share/tessdata (desktop/wails/payload.go).
#
# Run it in MSYS2 (MSYSTEM=CLANG64 or CLANGARM64) with curl and python3
# installed and that environment's tesseract-ocr and binutils packages:
#
#   pacman -S curl python3
#   pacboy -S tesseract-ocr:p binutils:p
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
case "$(uname -s)" in MINGW*|MSYS*|CLANG*) ;; *) die "runs in MSYS2's CLANG64 or CLANGARM64 environment" ;; esac
case "${MSYSTEM:-}" in
  CLANG64) PREFIX=/clang64 MACHINE=0x8664 ARCH_NAME=x64 ;;
  CLANGARM64) PREFIX=/clangarm64 MACHINE=0xAA64 ARCH_NAME=ARM64 ;;
  *) die "MSYSTEM is '${MSYSTEM:-}': run it in CLANG64 (x64) or CLANGARM64 (ARM64)" ;;
esac
command -v tesseract >/dev/null || die "install the $MSYSTEM tesseract-ocr package"
OUT_DIR="${OUT_DIR:-$HERE/out}"
CACHE_DIR="${CACHE_DIR:-$HERE/.cache}"
mkdir -p "$CACHE_DIR"
fetch "https://github.com/tesseract-ocr/tessdata_fast/raw/$TESSDATA_TAG/eng.traineddata" \
  "$CACHE_DIR/eng-fast-$TESSDATA_TAG.traineddata" "$ENG_SHA256"

O="$OUT_DIR/ocr"
rm -rf "$O"
mkdir -p "$O/bin" "$O/share/tessdata"
cp "$(command -v tesseract)" "$O/bin/"
# Every DLL the program loads, from the environment's tree; ldd lists them
# all, the ones the DLLs load included.
ldd "$O/bin/tesseract.exe" | awk -v p="$PREFIX/" 'index($3, p) == 1 { print $3 }' | sort -u |
  while read -r d; do cp -n "$d" "$O/bin/"; done
# A Windows program of this architecture, not a stub or another one's: the
# ARM64 build runs natively on Windows 11 on ARM. Read from the PE header, so
# no objdump of another architecture can answer for it.
python3 -I - "$O/bin/tesseract.exe" "$MACHINE" <<'PY' || die "the tesseract found is not an $ARCH_NAME Windows program"
import struct, sys
p = sys.argv[1]
b = open(p, 'rb').read(0x1000)
if b[:2] != b'MZ':
    sys.exit(f"{p} is not a Windows program: it starts {b[:8]!r}")
off = struct.unpack_from('<I', b, 0x3c)[0]
if off + 6 > len(b) or b[off:off+4] != b'PE\0\0':
    sys.exit(f"{p} has no PE header at {off:#x}")
machine = struct.unpack_from('<H', b, off + 4)[0]
want = int(sys.argv[2], 16)
if machine != want:
    sys.exit(f"{p} is machine {machine:#06x}, not {want:#06x}")
PY
cp "$CACHE_DIR/eng-fast-$TESSDATA_TAG.traineddata" "$O/share/tessdata/eng.traineddata"
[ -d "$PREFIX/share/tessdata/configs" ] && cp -R "$PREFIX/share/tessdata/configs" "$O/share/tessdata/"
echo "Done: $O ($(du -sm "$O" | cut -f1) MB, $(ls "$O"/bin/*.dll | wc -l) DLLs)"
