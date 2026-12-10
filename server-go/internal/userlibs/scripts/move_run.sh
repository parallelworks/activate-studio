s=$1 bin=$2 from=$3 to=$4 tree=$5 src=$6 dst=${7:-}
# A library's index, the folder from, copied to to, and, where dst is
# given, the folder it is of, src, copied to dst (userlibs/moveindex.go).
# Each copy is made beside where it goes and checked against what it is of:
# every file, folder and link, their sizes and times, and for the index, the
# answers of a search. Nothing that was there is changed, and what is copied
# is removed where any of it fails.
uname -n > "$s/host" 2>/dev/null
echo $$ > "$s/pid"
umask 077
phase() { printf '%s\n' "$1" > "$s/phase"; }
fail() { printf '%s\n' "$1" > "$s/error"; exit 1; }
made1= made2=
ended() {
  rc=$?
  if [ "$rc" != 0 ]; then
    [ -n "$made1" ] && rmtree "$made1"
    [ -n "$made2" ] && rmtree "$made2"
  fi
  echo "$rc" > "$s/exit"
}
trap ended EXIT
trap 'fail "It was stopped."' HUP INT TERM
export PATH="$bin:$PATH"
phase prepare
from=$(cd -P -- "$from" 2>/dev/null && pwd -P) || fail "There is no index in $3."
tree="$from/${tree##*/}"
{ [ -f "$from/.studio-index.json" ] && [ -f "$tree/db.db" ]; } || fail "There is no index the Studio built in $from."
if [ -n "$dst" ]; then
  src=$(cd -P -- "$src" 2>/dev/null && pwd -P) || fail "$6 cannot be read."
  [ -O "$src" ] || fail "$src belongs to another account."
fi
own=${to%/indexes/*}
case "$own" in */.activate-studio) ;; *) fail "$to is not a folder of the Studio's." ;; esac
mkdir -p -- "${to%/*}" 2>/dev/null && chmod 700 -- "$own" 2>/dev/null && [ -O "$own" ] || fail "${to%/*} could not be made."
case "$(stat -c %a "$own" 2>/dev/null)" in *00) ;; *) fail "$own could not be kept to you alone." ;; esac
{ [ ! -e "$to" ] && [ ! -L "$to" ]; } || fail "$to is there already."
[ -z "$dst" ] || { [ ! -e "$dst" ] && [ ! -L "$dst" ]; } || fail "$dst is there already."
# Room for both, where the file system says.
need=$(du -skc -- "$from" ${dst:+"$src"} 2>/dev/null | tail -n 1 | cut -f1)
have=$(df -Pk -- "$own" 2>/dev/null | awk 'NR == 2 { print $4 }')
case "$need$have" in ''|*[!0-9]*) ;; *)
  [ "$need" -lt "$have" ] || fail "There is not enough room on the storage of $own: $((need / 1024)) MB to copy, and $((have / 1024)) MB free." ;;
esac
# copy FROM TO WHAT: FROM's contents in the new folder TO, with how far on.
copy() {
  mkdir -- "$2" 2>> "$s/copy.log" || fail "$2 could not be made."
  total=$(find "$1" 2>/dev/null | wc -l)
  phase "$3 0"
  cp -av -- "$1/." "$2/" 2>> "$s/copy.log" | awk -v t="$total" -v f="$s/phase" -v w="$3" \
    '{ n++; p = int(100 * n / t); if (p > 99) p = 99; if (p != q) { q = p; print w " " p > f; close(f) } }'
}
# held DIR: everything in it, as a checksum; nothing where it cannot be read.
held() {
  (cd -- "$1" && find . -mindepth 1 \( -type f -printf 'f %P %s %Ts\0' -o -type d -printf 'd %P\0' -o -type l -printf 'l %P %l\0' -o -printf 'o %P\0' \) > "$s/held") 2>> "$s/copy.log" || return 1
  LC_ALL=C sort -z "$s/held" | cksum
}
# same FROM TO: they hold the same; what changed while it was copied is
# copied once more.
same() {
  a=$(held "$1") || fail "$1 cannot be read whole: $(tail -n 1 "$s/copy.log")"
  [ "$a" = "$(held "$2")" ] && return 0
  cp -au -- "$1/." "$2/" 2>> "$s/copy.log"
  a=$(held "$1") && [ "$a" = "$(held "$2")" ] && return 0
  fail "The copy of $1 is not the same as it: $(tail -n 1 "$s/copy.log")"
}
id=${s##*/}
part="$to.$id"
copy "$from" "$part" copyindex; made1=$part
phase check
same "$from" "$part"
# A search answers the same of both, and does answer.
name=${tree##*/}
[ -n "$("$bin/gufi_query" -n 1 -E 'SELECT count(*) FROM entries;' "$part/$name" 2>> "$s/copy.log" | head -n 1)" ] || fail "A search of the copied index did not answer: $(tail -n 1 "$s/copy.log")"
asks() { "$bin/gufi_query" -n 4 -d '|' "$@" 2>> "$s/copy.log" | LC_ALL=C sort | cksum; }
entries='SELECT name, type, size, mtime, inode FROM vrpentries;'
[ "$(asks -E "$entries" "$tree")" = "$(asks -E "$entries" "$part/$name")" ] || fail "A search of the copied index did not answer as the index does."
word=$("$bin/gufi_query" -n 1 -E 'SELECT substr(wordf, 1, 400) FROM words WHERE length(wordf) > 3 LIMIT 1;' "$tree" 2>/dev/null | tr -cs 'A-Za-z' '\n' | grep -E '^[A-Za-z]{4,20}$' | head -n 1)
if [ -n "$word" ]; then
  found="SELECT tinode, fname FROM words WHERE words MATCH '$word';"
  [ "$(asks -E "$found" "$tree")" = "$(asks -E "$found" "$part/$name")" ] || fail "A search of the copied index did not answer as the index does."
fi
# The index is named by its folder, and its records name where things are.
base=$name
if [ -n "$dst" ]; then
  base=${dst##*/}
  [ "$base" = "$name" ] || mv -- "$part/$name" "$part/$base" || fail "The copied index could not be renamed."
fi
swap() {
  [ -f "$1" ] || return 0
  OLDIDX=$(json "$from") NEWIDX=$(json "$to") INDEX=$(json "$to/$base") SOURCE=${dst:+$(json "$dst")} awk '
    BEGIN { old = ENVIRON["OLDIDX"]; new = ENVIRON["NEWIDX"]; sub(/"$/, "", old); sub(/"$/, "", new) }
    /^ *"index": / { print "  \"index\": " ENVIRON["INDEX"] ","; next }
    ENVIRON["SOURCE"] != "" && /^ *"source": / { print "  \"source\": " ENVIRON["SOURCE"] ","; next }
    { s = $0; o = ""
      while (i = index(s, old)) { c = substr(s, i + length(old), 1); o = o substr(s, 1, i - 1) (c == "/" || c == "\"" ? new : old); s = substr(s, i + length(old)) }
      print o s }' "$1" > "$1.tmp" && mv -- "$1.tmp" "$1"
}
swap "$part/.studio-index.json" && swap "$part/.extdb/extdb.json" || fail "The copied index's record could not be written."
grep -qF -- "\"index\": $(json "$to/$base")" "$part/.studio-index.json" || fail "The copied index's record could not be written."
if [ -n "$dst" ]; then
  fpart="${dst%/*}/.studio-move-$id"
  copy "$src" "$fpart" copyfolder; made2=$fpart
  phase check
  same "$src" "$fpart"
  mv -nT -- "$fpart" "$dst" && [ ! -e "$fpart" ] || fail "$dst could not be made."
  made2=$dst
fi
mv -nT -- "$part" "$to" && [ ! -e "$part" ] || fail "$to could not be made."
made1=$to
phase done
exit 0
