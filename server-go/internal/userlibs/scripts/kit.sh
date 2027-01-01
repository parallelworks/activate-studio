# The functions the build scripts share, put ahead of each
# (scripts.go).
# rm -rf, opening the folders first where one keeps it out: an index of a
# folder its owner may not write has index folders of that mode.
rmtree() { [ -e "$1" ] || return 0; rm -rf "$1" 2>/dev/null && return 0; chmod u+rwx "$(dirname "$1")" 2>/dev/null; chmod -R u+rwx "$1" 2>/dev/null; rm -rf "$1"; }
# kitready DIR CHECKER LOG: DIR whole, from DIR.files.
kitready() {
  [ -f "$1/ok" ] && return 0
  while [ -f "$1.sending" ] && [ -n "$(find "$1.sending" -mmin -10 2>/dev/null)" ]; do sleep 1; done
  t="$1.tmp-$$"; rmtree "$t"
  if [ -f "$1.files/SHA256SUMS" ] && mkdir -p "$t" && cp "$1.files"/* "$t"/ 2>"$3" && { [ ! -f "$t/studio-remote" ] || chmod 755 "$t/studio-remote"; } &&
    "$2" verify "$t" $(awk '{ print $2 "=" $1 }' "$t/SHA256SUMS") >> "$3" 2>&1; then
    : > "$t/ok"
    [ -e "$1" ] || mv "$t" "$1"
    [ -f "$1/ok" ] && rmtree "$1.files"
  fi
  rmtree "$t"
  [ -f "$1/ok" ] && return 0
  # Why the Studio sent none, or not all of it.
  if [ -s "$1.why" ]; then { echo; cat "$1.why"; } >> "$3"; fi
  return 1
}
# A JSON string of one line.
json() { printf '"%s"' "$(printf '%s' "$1" | tr '\n\t' '  ' | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g')"; }
