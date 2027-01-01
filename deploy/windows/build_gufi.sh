#!/usr/bin/env bash
# Build GUFI for native Windows, in Cygwin: the lean build (sqlite-vec,
# without sqlite-lembed and llama.cpp), with every DLL its tools load, the
# Cygwin runtime among them, so the tools run with no Cygwin installed. The
# Studio runs them as any other program and passes them paths with forward
# slashes, the only separator GUFI built here splits on.
#
# Run it in Cygwin with the packages deploy/windows/cygwin_packages lists.
#
# Usage: deploy/windows/build_gufi.sh
#   GUFI_REF     GUFI commit (default: the commit of GUFI's 0.8.1 tag,
#                deploy/common/pins.sh)
#   GUFI_SRC     an existing GUFI checkout to build instead of cloning
#   OUT_DIR      where gufi/ goes (default deploy/windows/out)
#   WORK         the build folder (default deploy/windows/.work)
#   GUFI_PREFIX  GUFI's install prefix (default WORK/install)
#   DEP_PREFIX   its dependencies' install prefix (default WORK/deps)
#   JOBS         parallel build jobs (default: the number of CPUs)
#
# Output: OUT_DIR/gufi/bin, the tools, getfattr and setfattr (the Studio's
# labels) and their DLLs; OUT_DIR/gufi/extras/sh.exe, which gufi_vt runs;
# and OUT_DIR/gufi-windows-x64.zip holding gufi/, with its .sha256, which
# deploy/windows/build_app.sh takes as GUFI_ZIP.
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck disable=SC2034  # read by the sourced lib.sh, for its messages
NAME=build_gufi
# shellcheck source=../common/lib.sh
. "$HERE/../common/lib.sh"
# shellcheck source=../common/pins.sh
. "$HERE/../common/pins.sh"
# shellcheck source=cygdlls.sh
. "$HERE/cygdlls.sh"
case "$(uname -s)" in CYGWIN*) ;; *) die "runs in Cygwin" ;; esac
OUT_DIR="${OUT_DIR:-$HERE/out}"
WORK="${WORK:-$HERE/.work}"
GUFI_PREFIX="${GUFI_PREFIX:-$WORK/install}"
DEP_PREFIX="${DEP_PREFIX:-$WORK/deps}"
JOBS="${JOBS:-$(nproc)}"
GUFI_REF="${GUFI_REF:-$GUFI_COMMIT}"
[[ "$GUFI_REF" =~ ^[A-Za-z0-9._][A-Za-z0-9._/-]*$ ]] || die "GUFI_REF is not a branch, tag or commit: '$GUFI_REF'"
mkdir -p "$WORK"

SRC="${GUFI_SRC:-$WORK/GUFI}"
if [ -z "${GUFI_SRC:-}" ]; then
  [ -d "$SRC/.git" ] || git clone -q "$GUFI_REPO" "$SRC"
  git -C "$SRC" fetch -q origin
  git -C "$SRC" checkout -q -f "$GUFI_REF"
  git -C "$SRC" clean -qfdx -e build
fi
patch="$HERE/../common/gufi-no-lembed.patch"
if git -C "$SRC" apply --check "$patch" 2>/dev/null; then
  git -C "$SRC" apply "$patch"
elif ! git -C "$SRC" apply --check -R "$patch" 2>/dev/null; then
  die "gufi-no-lembed.patch does not apply to $SRC"
fi

echo "GUFI..."
cmake -S "$SRC" -B "$SRC/build" -DCMAKE_BUILD_TYPE=Release -DCMAKE_INSTALL_PREFIX="$GUFI_PREFIX" -DDEP_INSTALL_PREFIX="$DEP_PREFIX" \
  -DDEP_USE_JEMALLOC=Off -DDEP_AI=On -DDEP_LEMBED=Off -DDEP_BUILD_THREADS="$JOBS" -DENABLE_SUDO_TESTS=Off -DBASH_COMPLETION=Off >/dev/null
cmake --build "$SRC/build" -j "$JOBS" >/dev/null
cmake --install "$SRC/build" >/dev/null

echo "Payload..."
G="$OUT_DIR/gufi"
rm -rf "$G"
mkdir -p "$G/bin" "$G/extras"
cp -a "$GUFI_PREFIX/bin/." "$G/bin/"
find "$GUFI_PREFIX" -name '*.dll' -exec cp -n {} "$G/bin/" \;
find "$DEP_PREFIX" -name '*.dll' -not -path '*/builds/*' -exec cp -n {} "$G/bin/" \;
cp /usr/bin/getfattr.exe /usr/bin/setfattr.exe "$G/bin/"
cyg_dlls "$G/bin" "$G"/bin/*.exe
cp /usr/bin/bash.exe "$G/extras/sh.exe"
cyg_dlls "$G/extras" "$G/extras/sh.exe"
# What extras has that bin has too is loaded from bin.
for f in "$G"/extras/*.dll; do [ -e "$G/bin/$(basename "$f")" ] && rm "$f"; done
for t in gufi_dir2index gufi_query gufi_sqlite3; do [ -x "$G/bin/$t.exe" ] || die "no $t.exe in $G/bin"; done
echo "Done: $G ($(du -sm "$G" | cut -f1) MB, $(ls "$G"/bin/*.dll | wc -l) DLLs)"

# The zip, in a set order; Cygwin's links are stored as the files they lead to.
cd "$OUT_DIR"
rm -f gufi-windows-x64.zip gufi-windows-x64.zip.sha256
python3 -I -c 'import os, sys, zipfile
top, out = sys.argv[1], sys.argv[2]
with zipfile.ZipFile(out, "w", zipfile.ZIP_DEFLATED) as z:
    for d, dirs, files in os.walk(top):
        dirs.sort()
        for f in sorted(files):
            z.write(os.path.join(d, f))' gufi gufi-windows-x64.zip
sha256sum gufi-windows-x64.zip >gufi-windows-x64.zip.sha256
echo "Archive: $OUT_DIR/gufi-windows-x64.zip, with .sha256"
