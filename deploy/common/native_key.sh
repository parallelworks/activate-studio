#!/usr/bin/env bash
# The identity of a GUFI or OCR tree that a Windows or Linux build script
# makes: a short hash of the script, every file it reads (the license texts
# in deploy/common/licenses through their SHA-256 pins), the pins in
# deploy/common/pins.sh it builds from and, for Linux, the image it is built
# in. A release of the tree is a prerelease of this repository named
# NAME-KEY-SYSTEM (gufi-KEY-windows, gufi-KEY-linux, ocr-KEY-linux; made by
# .github/workflows/native-archives.yml), and windows-app.yml and
# linux-app.yml take the tree from the release they pin only when its name
# carries the key of the checkout they build. A change to any of these
# inputs builds the tree from source until a new release is made and pinned.
#
# Usage: deploy/common/native_key.sh gufi-windows | gufi-linux | ocr-linux
#   BUILD_IMAGE  for the Linux trees, the container image they are built in
set -euo pipefail
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
D="$HERE/.."
pins() { grep -E "^($1)_" "$HERE/pins.sh"; }
inputs() {
  case "$1" in
    gufi-windows)
      cat "$D/windows/build_gufi.sh" "$D/windows/cygdlls.sh" "$D/windows/cygwin_packages" "$HERE/lib.sh" "$HERE/gufi-no-lembed.patch"
      pins 'GUFI|GCC' ;;
    gufi-linux)
      cat "$D/linux/build_gufi.sh" "$D/linux/ci_mirrors.sh" "$D/linux/elf_check.py" "$HERE/lib.sh" "$HERE/license_texts.sh" "$HERE/gufi-no-lembed.patch"
      pins 'GUFI|PCRE2_SRC|GCC'
      echo "GUFI_LEMBED=0 image=${BUILD_IMAGE:?BUILD_IMAGE names the image the Linux trees are built in}" ;;
    ocr-linux)
      cat "$D/linux/build_ocr.sh" "$D/linux/ci_mirrors.sh" "$D/linux/elf_check.py" "$HERE/lib.sh" "$HERE/license_texts.sh" "$HERE/ocr_build.sh"
      pins 'TESSERACT|LEPTONICA|LIBPNG|JPEG_TURBO|LIBTIFF|LIBWEBP|GIFLIB|TESSDATA|ENG|GCC'
      echo "image=${BUILD_IMAGE:?BUILD_IMAGE names the image the Linux trees are built in}" ;;
    *) echo "usage: native_key.sh gufi-windows | gufi-linux | ocr-linux" >&2; exit 2 ;;
  esac
}
out="$(inputs "${1:-}")"
# A checkout on Windows may have CRLF line ends; the key is the same either way.
printf '%s\n' "$out" | tr -d '\r' | { sha256sum 2>/dev/null || shasum -a 256; } | cut -c1-12
