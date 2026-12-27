#!/bin/bash
# check_piko_command.sh APP: the app's own executable passes `piko` to its
# launcher, which runs in its place (docs/MACOS.md, piko in a terminal).
#
#   1. On an account where the Studio was never opened (a fresh HOME, whose
#      data folder is not there), `piko -r x` says so in one line and exits
#      1, opens no window, and writes no file.
#   2. On an account where it was, with a stand-in pw (named in studio.env)
#      that prints its arguments and a session x kept in the account's
#      sessions folder,
#      `piko -r x` runs that pw with --resume x.
#
# Each run has a minute; a window opening instead would not end.
set -uo pipefail

APP="${1:?usage: check_piko_command.sh APP}"
EXE="$APP/Contents/MacOS/ACTIVATE Studio"
[ -x "$EXE" ] || { echo "check_piko_command: no $EXE" >&2; exit 2; }
T="$(mktemp -d)"
T="$(cd "$T" && pwd -P)"
trap 'rm -rf "$T"' EXIT
fail=0
bad() { echo "FAIL: $*"; fail=1; }

# run HOME ARGS...: the app's executable with a clean environment and HOME,
# from $T, killed after a minute; its output in $T/out, its status in $code.
run() {
  local home="$1"
  shift
  (cd "$T" && env -i HOME="$home" USER="$(id -un)" LOGNAME="$(id -un)" PATH=/usr/bin:/bin LANG=en_US.UTF-8 \
    perl -e 'alarm shift; exec @ARGV or die "exec: $!"' 60 "$EXE" "$@") >"$T/out" 2>&1
  code=$?
}

echo "1. never opened"
fresh="$T/fresh"
mkdir "$fresh"
run "$fresh" piko -r x
want="The Studio has not been opened on this account yet: open it once, then try again."
[ "$code" = 1 ] || bad "exit $code, not 1 (142 is the minute running out, as a window would)"
[ "$(cat "$T/out")" = "$want" ] || bad "it said: $(cat "$T/out")"
left="$(cd "$fresh" && find . -mindepth 1)"
[ -z "$left" ] || bad "it wrote: $left"
pids="$(pgrep -f "$EXE")"
if [ -n "$pids" ]; then
  bad "the app is still running ($pids)"
  for p in $pids; do kill "$p"; done
fi

echo "2. a chat, with a stand-in pw"
home="$T/opened"
data="$home/Library/Application Support/ACTIVATE Studio"
mkdir -p "$data/index" "$home/.local/bin" "$home/.local/state/pw/code-sessions"
printf '{"format":1}\n' >"$data/index/state-format.json"
: >"$home/.local/state/pw/code-sessions/x.jsonl"
printf '#!/bin/sh\nprintf "pw got:"\nprintf " [%%s]" "$@"\necho\n' >"$home/.local/bin/pw"
chmod 755 "$home/.local/bin/pw"
# Named in studio.env, as a deployment names its pw, so a pw elsewhere on
# the PATH is not taken first.
printf "PW_CLI='%s'\n" "$home/.local/bin/pw" >"$data/studio.env"
run "$home" piko -r x
[ "$code" = 0 ] || bad "exit $code, not 0"
grep -qxF "pw got: [code] [--resume] [x]" "$T/out" || bad "pw was not run with --resume x: $(cat "$T/out")"

if [ "$fail" = 0 ]; then
  echo "check_piko_command: ok"
else
  echo "check_piko_command: failed"
fi
exit "$fail"
