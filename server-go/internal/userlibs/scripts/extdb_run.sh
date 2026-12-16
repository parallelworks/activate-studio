s=$1 bin=$2 idx=$3 tree=$4 tools=$5 src=$6 extvec=${7:-} fsid=${8:-}
# A library built here written in GUFI's common external database schema
# from the Studio's tables in its index, in place, with no file read again
# (docs/EXTDB-PREVIEW.md): Write now in Feature previews. Its outcome goes
# in the index's .studio-index.json as "extdb", which the Studio reads as
# it reads a build's.
uname -n > "$s/host" 2>/dev/null
echo $$ > "$s/pid"
phase() { printf '%s\n' "$1" > "$s/phase"; }
fail() { printf '%s\n' "$1" > "$s/error"; exit 1; }
trap 'echo $? > "$s/exit"; rm -f "$s/embed.env"' EXIT
# The embedding endpoint the Studio set up for this library's model, where
# it has one: written 0600 before this started and removed when it ends.
[ -f "$s/embed.env" ] && . "$s/embed.env"
export PATH="$bin:$PATH"
[ "$(uname -s)" = Darwin ] && export DYLD_LIBRARY_PATH="${bin%/*}/lib"
phase extdb
{ [ -f "$idx/.studio-index.json" ] && [ -f "$tree/db.db" ]; } || fail "There is no index the Studio built in $idx."
g="$HOME/.activate-studio/go/$tools"
helper="$g/studio-remote"
[ -n "$tools" ] || fail "The Studio has no helper for this system ($(uname -s) $(uname -m)), so it stays in the Studio's format."
kitready "$g" "$g.tmp-$$/studio-remote" "$s/tools.log" || fail "The Studio's helper could not be installed: $(tail -n 1 "$s/tools.log" 2>/dev/null)"
rm -f "$s/extdb.json"
# shellcheck disable=SC2086
"$helper" extdb --index "$tree" --dir "$idx/.extdb" --source "$src" ${fsid:+--fsid "$fsid"} --gufi-bin "$bin" ${extvec:+--vectors} ${STUDIO_EMBED_MODEL:+--embed-model "$STUDIO_EMBED_MODEL"} --report "$s/extdb.json" --manifest "$idx/.studio-index.json" > "$s/extdb.log" 2>&1
[ -s "$s/extdb.json" ] || fail "$(tail -n 1 "$s/extdb.log")"
phase done
exit 0
