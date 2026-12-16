#!/usr/bin/env bash
# The GUFI server's login in the query-only bed (README.md): a forced
# command. The Studio runs it as STUDIO_REMOTE_SPAWN, with <site> <command>.
# It writes each command line to its own file in $BED/forced, runs it when
# it starts with "gufi_query ", and refuses anything else.
cmd="$2"
mkdir -p "$BED/forced"
printf '%s' "$cmd" > "$(mktemp "$BED/forced/$(date +%s%N).XXXXXX")"
export HOME="$BED/host" PATH="$BED_GUFI:/usr/bin:/bin"
case "$cmd" in
  "gufi_query "*) eval "$cmd" ;;
  *) echo "This account runs only gufi_query." >&2; exit 1 ;;
esac
