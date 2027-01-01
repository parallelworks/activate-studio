s=$1 bin=$2 src=$3 idx=$4 threads=$5 tools=$6 model=$7 create=$8 meaning=${9:-} text=${10:-} onnx=${11:-} reads=${12:-} embeds=${13:-} depth=${14:-} ext=${15:-} extvec=${16:-} fsid=${17:-}
uname -n > "$s/host" 2>/dev/null
echo $$ > "$s/pid"
phase() { printf '%s\n' "$1" > "$s/phase"; }
fail() { printf '%s\n' "$1" > "$s/error"; exit 1; }
trap 'echo $? > "$s/exit"; rm -f "$s/embed.env"' EXIT
# The embedding endpoint the Studio set up for this library's model, where
# it has one: written 0600 before the build started and removed when it
# ends, so the key is never on a command line or in a log here.
[ -f "$s/embed.env" ] && . "$s/embed.env"
export PATH="$bin:$PATH"
[ "$(uname -s)" = Darwin ] && export DYLD_FALLBACK_LIBRARY_PATH="${bin%/*}/lib:/usr/local/lib:/usr/lib"
phase prepare
if [ ! -d "$src" ]; then
  [ "$create" = 1 ] || fail "$src is not a folder."
  mkdir -p "$src" || fail "$src could not be created."
fi
src=$(cd "$src" && pwd -P) || fail "$src cannot be read."
[ "$src" != / ] || fail "Indexing / is not supported; choose a folder."
# The index folder is written to either way; the check said it can be made.
mkdir -p "$idx" || fail "$idx could not be created."
idx=$(cd "$idx" && pwd -P)
# The Studio's own folder, under home or on shared storage, is the person's
# alone.
case "$idx" in */.activate-studio/indexes/?*)
  own=${idx%/.activate-studio/indexes/*}/.activate-studio
  chmod 700 "$own" 2>/dev/null
  # Home is the person's as it is; storage others reach has to keep the mode.
  [ "$own" = "$(cd ~ 2>/dev/null && pwd -P)/.activate-studio" ] || { [ -O "$own" ] && case "$(stat -c %a "$own" 2>/dev/null || stat -f %Lp "$own")" in *00) ;; *) false ;; esac; } || fail "$own could not be kept to you alone." ;;
esac
# A new index folder is marked as the Studio's until it holds its record.
[ -n "$(ls -A "$idx")" ] || printf '%s\n' "$src" > "$idx/.studio-index-of"
base=${src##*/}; tree="$idx/$base"; stage="$idx/.build"
# Whether this build writes GUFI's common external database schema, whose
# shards alone search reads: the Studio's own tables are dropped then.
exton=false
if [ "$ext" = 1 ] || grep -q '"format": *"ext"' "$idx/.extdb/extdb.json" 2>/dev/null; then exton=true; fi
# The library's endpoint model, where the vectors stay in the Studio's own
# tables (studio_vectors in each db.db); the conversion makes them in its
# artifact instead, so it alone gets the model there.
embedmodel=
[ -n "$STUDIO_EMBED_MODEL" ] && [ "$exton" = false ] && embedmodel=$STUDIO_EMBED_MODEL
rmtree "$stage"
phase index
# The Studio's own folder is left out, where the index may be inside the
# folder indexed.
skip=
if "$bin/gufi_dir2index" --help 2>&1 | grep -q -e --skip-file; then printf '.activate-studio\n' > "$s/skip"; skip=1; fi
case "$idx/" in "$src/"*)
  [ "$skip" = 1 ] || fail "$idx is inside the folder being indexed, and the GUFI in $bin cannot leave it out."
  case "${idx#"$src"}" in */.activate-studio/?*) ;; *) fail "$idx is inside the folder being indexed." ;; esac ;;
esac
dir2index() { "$bin/gufi_dir2index" -n "$threads" ${skip:+--skip-file "$s/skip"} -x "$src" "$stage" > "$s/dir2index.log" 2>&1 || fail "gufi_dir2index failed: $(tail -n 3 "$s/dir2index.log" | tr '\n' ' ')"; }
dir2index
# gufi_dir2index gives each index folder the mode of its source folder
# before the folders inside it make theirs, so for a user other than root
# a source folder its owner may not write (0555, say) has what is inside it
# left out, with a "mkdir ... failure" line for each. Those index folders
# are made first and the build is run again; what the index records about
# the source is unchanged.
if grep -q '^mkdir .*/db\.db failure: ' "$s/dir2index.log"; then
  rmtree "$stage"
  find "$src" -name .activate-studio -prune -o -type d ! -perm -700 -print0 2>/dev/null | while IFS= read -r -d '' d; do
    find "$d" -mindepth 1 -maxdepth 1 -type d -print0 2>/dev/null | while IFS= read -r -d '' c; do
      if [ -r "$c" ] && [ -x "$c" ]; then mkdir -p "$stage/$base${c#"$src"}"; fi
    done
  done
  dir2index
fi
[ -d "$stage/$base" ] || fail "gufi_dir2index wrote no tree at $stage/$base."
# The index folders opened for this user, so the text pass can write in them
# and the tree can be moved; below its top, their group and other bits stay
# the source's.
[ "$(id -u)" = 0 ] || find "$stage/$base" -type d ! -perm -700 -exec chmod u+rwx {} + 2>/dev/null
# The top of the tree is the person's alone, as the rest of what a build
# writes is, in an index folder they opened to others too. Where the file
# system takes no chmod it keeps its mode, and the build goes on.
[ "$(id -u)" = 0 ] || chmod go-rwx "$stage/$base" || echo "The top of the index at $idx could not be closed to other accounts; it keeps the mode of $src."
new="$stage/$base"
# The folders of files still arriving, which the Studio names once they are
# whole. gufi_dir2index passes over whole names, and these end in something
# random. The Studio's own folder goes too, where GUFI did not pass over it.
find "$new" -mindepth 1 -type d \( -name '.studio-upload-*' -o -name '.studio-transfer-*' -o -name .activate-studio \) -prune -exec rm -rf {} + 2>> "$s/dir2index.log"
# The Studio's helper, which runs the text pass and the embedder, kept in
# ~/.activate-studio/go/<version>, and ONNX Runtime with the embedding
# model, kept in ~/.activate-studio/embed/<version>: each taken into use
# once, from what the Studio sends while the build runs (it keeps
# <version>.sending touched as it goes, and removes it when done), after
# the helper has checked every file against the SHA256SUMS sent last.
# Several builds may take one into use at once; the first to finish keeps
# its copy.
g="$HOME/.activate-studio/go/$tools"
helper="$g/studio-remote"
toolsready() { kitready "$g" "$g.tmp-$$/studio-remote" "$s/tools.log"; }
e="$HOME/.activate-studio/embed/$onnx"
onnxready() { kitready "$e" "$helper" "$s/onnx.log"; }
fulltext=false vectors=false textwhy= vecwhy=
rm -f "$s/text.json" "$s/embed.json"
if [ "$reads" = 1 ]; then
  if [ -z "$tools" ]; then textwhy="the Studio has no helper for this system ($(uname -s) $(uname -m))"
  elif ! toolsready; then textwhy="the Studio's helper could not be installed: $(tail -n 1 "$s/tools.log" 2>/dev/null)"; fi
fi
if [ "$reads" = 1 ] && [ -z "$textwhy" ]; then
  phase extract
  # shellcheck disable=SC2086
  if "$helper" text --kb-root "$src" --index "$new" --extract-cache "$idx/.extract" --report "$s/text.json" $text > "$s/text.log" 2>&1; then fulltext=true; else textwhy="the text pass stopped: $(tail -n 1 "$s/text.log")"; fi
  if [ "$fulltext" = true ] && [ -x "$bin/gufi_sqlite3" ] && [ "$embeds" = 1 ]; then
    phase embed
    onnxdir=
    if [ -n "$onnx" ] && onnxready; then onnxdir=$e; fi
    if [ -n "$onnxdir" ] || [ -n "$model" ]; then
      # The ONNX model when its kit is there, else the GGUF one.
      # shellcheck disable=SC2086
      STUDIO_ORT_LIB=${onnxdir:+$(ls "$onnxdir"/libonnxruntime.* 2>/dev/null | head -n 1)} "$helper" embed --index "$new" ${model:+--model "$model"} ${onnxdir:+--onnx "$onnxdir"} --gufi-sqlite3 "$bin/gufi_sqlite3" --cache "$idx/.embed-cache.db" --prune --report "$s/embed.json" ${embedmodel:+--embed-model "$embedmodel"} $meaning > "$s/embed.log" 2>&1 && vectors=true
      [ "$vectors" = true ] || vecwhy="the embedding pass stopped: $(tail -n 1 "$s/embed.log")"
    else
      vecwhy="the embedding model could not be installed: $(tail -n 1 "$s/onnx.log" 2>/dev/null)"
    fi
  fi
  # The Studio searches the text with gufi_query, whose SQLite must read it.
  if [ "$fulltext" = true ]; then "$bin/gufi_query" -n 1 --max-level 0 -E 'SELECT count(*) FROM words;' "$new" >/dev/null 2>&1 || { fulltext=false; textwhy="gufi_query on this system cannot read the text tables"; }; fi
fi
# What the index holds, whatever the passes reported, counted before its
# text and vectors may move out of its db.db files. A folder without the
# table answers nothing.
sumq() { "$bin/gufi_query" -n "$threads" -E "$1" "$new" 2>/dev/null | awk '{ n += $1 } END { print n + 0 }'; }
pdfwords=$(sumq "SELECT count(*) FROM words WHERE lower(fname) LIKE '%.pdf';")
pdfvectors=$(sumq "SELECT count(DISTINCT g.fname) FROM gchunks g JOIN gvec_rowids v ON v.rowid = g.cid WHERE lower(g.fname) LIKE '%.pdf';")
vectorrows=$(sumq 'SELECT count(*) FROM gvec_rowids;')
# GUFI's common external database schema (docs/EXTDB-PREVIEW.md), where the
# Studio asks for it or the library was written so before: the text, and
# with extvec the vectors, move from the Studio's tables in each db.db to
# shards beside it, with the spread tree and record in $idx/.extdb. Where
# that cannot be done here, the index keeps the Studio's tables and the
# manifest says why in one line.
extwhy= extdone=
rm -f "$s/extdb.json"
if [ "$exton" = true ]; then
  if [ "$reads" != 1 ]; then extdone='{"format": "ext", "files": 0, "shards": 0, "vectors": 0, "chunks": 0, "dropped": 0}'
  elif [ "$fulltext" != true ]; then extwhy="there is no text to write"
  elif [ -z "$tools" ]; then extwhy="the Studio has no helper for this system ($(uname -s) $(uname -m))"
  elif ! toolsready; then extwhy="the Studio's helper could not be installed: $(tail -n 1 "$s/tools.log" 2>/dev/null)"
  else
    phase extdb
    # shellcheck disable=SC2086
    "$helper" extdb --index "$new" --dir "$idx/.extdb" --source "$src" ${fsid:+--fsid "$fsid"} --gufi-bin "$bin" ${extvec:+--vectors} ${STUDIO_EMBED_MODEL:+--embed-model "$STUDIO_EMBED_MODEL"} --report "$s/extdb.json" > "$s/extdb.log" 2>&1 || extwhy=$(tail -n 1 "$s/extdb.log")
  fi
  [ -n "$extwhy" ] && [ ! -s "$s/extdb.json" ] && extdone=$(printf '{"format": "studio", "why": %s}' "$(json "$extwhy")")
fi
# The Studio's own AGENTS.md files are not the library's: the text pass
# takes them out, and this does where there is none.
if [ "$reads" != 1 ] && [ -n "$tools" ] && [ -f "$g/ok" ]; then "$helper" leaveout --kb-root "$src" --index "$new" >> "$s/dir2index.log" 2>&1; fi
# The index answers whole until here: the new one, text and vectors in it,
# takes its place in one move.
rmtree "$idx/.old"
if [ -d "$tree" ]; then mv "$tree" "$idx/.old"; fi
mv "$new" "$tree" || fail "The new index could not be moved into place."
rmtree "$stage"; rmtree "$idx/.old"
case "$depth" in meaning-*) if [ "$vectors" != true ] && [ -z "$vecwhy" ]; then
  if [ "$fulltext" != true ]; then vecwhy="there is no text to embed"
  elif [ ! -x "$bin/gufi_sqlite3" ]; then vecwhy="there is no gufi_sqlite3 in $bin"
  else vecwhy="there is no embedding model for this system"; fi
fi ;; esac
phase count
c=$("$bin/gufi_query" -n "$threads" -d '|' -a 1 -I 'CREATE TABLE t (d INT64, f INT64);' -K 'CREATE TABLE agg (d INT64, f INT64);' \
  -E 'INSERT INTO t SELECT count(*), sum(totfiles) FROM vrsummary;' -J 'INSERT INTO agg SELECT * FROM t;' -G 'SELECT sum(d), sum(f) FROM agg;' "$tree" 2>/dev/null | tail -n 1)
dirs=${c%%|*}; files=${c##*|}
case "$dirs" in ''|*[!0-9]*) dirs=0 ;; esac
case "$files" in ''|*[!0-9]*) files=0 ;; esac
report() { if [ -s "$1" ]; then cat "$1"; elif [ -n "$2" ]; then printf '%s' "$2"; else printf null; fi; }
{
  printf '{\n  "version": 1,\n  "source": %s,\n  "index": %s,\n  "indexDir": %s,\n' "$(json "$src")" "$(json "$tree")" "$(json "$idx")"
  printf '  "builtAt": %s,\n  "gufiBin": %s,\n' "$(json "$(date -u +%Y-%m-%dT%H:%M:%SZ)")" "$(json "$bin")"
  printf '  "directories": %s,\n  "files": %s,\n  "fullText": %s,\n  "vectors": %s,\n' "$dirs" "$files" "$fulltext" "$vectors"
  printf '  "depth": %s,\n  "pdfWords": %s,\n  "pdfVectors": %s,\n  "vectorRows": %s,\n' "$(json "$depth")" "$pdfwords" "$pdfvectors" "$vectorrows"
  printf '  "textWhy": %s,\n  "vectorsWhy": %s,\n  "text": %s,\n  "embed": %s,\n  "extdb": %s\n}\n' "$(json "$textwhy")" "$(json "$vecwhy")" "$(report "$s/text.json")" "$(report "$s/embed.json")" "$(report "$s/extdb.json" "$extdone")"
} > "$idx/.studio-index.json.tmp" && mv "$idx/.studio-index.json.tmp" "$idx/.studio-index.json" && rm -f "$idx/.studio-index-of"
phase done
exit 0