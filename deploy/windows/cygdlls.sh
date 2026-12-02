# cyg_dlls DEST FILE...: copy into DEST every Cygwin DLL the files load, and
# the DLLs those load, that DEST does not have yet (found with cygcheck), so
# the programs run with no Cygwin installed. Sourced by build_gufi.sh and
# build_ocr.sh.
cyg_dlls() {
  local dest="$1" bin dll p pass
  shift
  bin="$(cygpath -w /bin)"
  for pass in 1 2 3; do
    for dll in $(for f in "$@" "$dest"/*.dll; do
      [ -e "$f" ] && cygcheck "$f" 2>/dev/null | tr -d '\r' | sed 's/^ *//' | grep -iF "$bin\\" | grep -i '\.dll$'
    done | sort -u); do
      p="$(cygpath -u "$dll")"
      [ -e "$dest/$(basename "$p")" ] || cp "$p" "$dest/"
    done
  done
}
