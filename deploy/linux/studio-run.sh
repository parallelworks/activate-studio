#!/bin/bash
# The Studio's server for the Linux app: runs it with the payload's own
# Node, Python, GUFI and tesseract, and keeps it running. The payload is a
# relocatable tree and this script is at its top, so it runs from any path.
# Settings are read from studio.env in the data directory before every
# start. The server starts again at once when it asks for a restart (exit
# 75) and after a short pause when it stops for any other reason; a TERM
# stops it and this loop. Exit 76, which the server uses after an update
# replaced the payload, runs the new copy's own run loop in place of this
# one.
#
# After an update (DATA/updates/pending.json, written by the server when it
# swaps a new payload in; only a per-user install updates itself), a server
# that stops three times within two minutes is taken as broken: the previous
# payload, kept beside this one as .<name>.previous, is put back and started
# instead, and DATA/updates/rolled-back.json says so. A server that stays up
# a minute clears the mark itself.
#
# An update replaces the payload's directory in two moves, so a process cut
# off between them leaves no payload at its path. Before each start, and
# when the server stops, this loop looks for that (studio-recover.sh, read in
# at the start so that it is still here when the directory is not): it puts
# the previous payload back, or finishes the swap when the new one is
# complete, and then runs whichever copy is now at its path.
#
# What the macOS app's run loop does and this one does not, for now: read
# the desktop's proxy settings (the server follows HTTPS_PROXY, HTTP_PROXY
# and NO_PROXY from the environment or studio.env).
#
# With --once the script starts the server one time and exits with its exit
# status, for the desktop window (desktop/wails), which does the restarting
# itself: it starts the server again after 75, and after 76 starts the
# updated payload's copy of this script. STUDIO_RUN_PORT is the port to use
# unless studio.env names one (4180 when neither is set). Without --once
# the PORT default is 4180 as before.
#
# With --rollback the script only does the rollback described above, for a
# window that supervises the server itself and has counted the stops:
# studio-run.sh --rollback DATA_DIR [STOPS].
#
# With --piko the script runs piko in the terminal on the Studio's chats in
# place of itself (activate-studio piko; the server's `piko` subcommand):
# studio-run.sh --piko DATA_DIR [piko's arguments]. It sets the server's
# environment and only reads: it takes no port and no lock, stops or starts
# no Studio, and writes nothing of its own.
#
# Usage: studio-run.sh [--once | --rollback | --piko] DATA_DIR
set -u

ONCE=0 ROLLBACK_ONLY=0 PIKO=0
case "${1:-}" in
  --once) ONCE=1; shift ;;
  --rollback) ROLLBACK_ONLY=1; shift ;;
  --piko) PIKO=1; shift ;;
esac
RES="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)"
DATA="${1:?usage: studio-run.sh [--once | --rollback | --piko] DATA_DIR}"
CONFIG="$DATA/studio.env"
LOG="$DATA/logs/studio.log"
DEFAULT_KB="${STUDIO_DEFAULT_KB:-$HOME/Documents/ACTIVATE Studio}"
RESTART=75
RELAUNCH=76
PENDING="$DATA/updates/pending.json"
PREVIOUS="$(dirname "$RES")/.$(basename "$RES").previous"

# The server's environment, as each start sets it, with nothing written:
# the defaults, then studio.env, which may change them (everything it sets
# is exported), then what is not a setting. KB_DEFAULT is 1 where the
# documents folder is the default one, which the server's start makes.
studio_env() {
  unset KB_ROOT
  export PORT="${STUDIO_RUN_PORT:-4180}" INDEX_BASE="$DATA/index" PYTHON_BIN="$RES/python/bin/python3" \
    STUDIO_GUFI_PREFIX="$RES/gufi" NODE_ENV=production
  if [ -f "$CONFIG" ]; then
    set -a
    # shellcheck source=/dev/null
    . "$CONFIG"
    set +a
  fi
  KB_DEFAULT=0
  if [ -n "${KB_ROOT:-}" ]; then
    # A folder the person chose holds their own material: no starter
    # folders are written into it.
    [ -n "${KB_STARTER_DIRS+set}" ] || export KB_STARTER_DIRS=
  else
    # The default folder; on first start the server writes a README and
    # a few starter folders into it.
    export KB_ROOT="$DEFAULT_KB"
    KB_DEFAULT=1
  fi
  # Not settings: loopback only, the restart and settings file, and where
  # the data is. Python writes no bytecode caches, which would land inside
  # the payload (read-only when a package installed it). The payload's own
  # path is not given as STUDIO_APP_BUNDLE, which is the macOS app's
  # updater: the server finds the payload it runs from (see
  # docs/LINUX-APP.md, Updates).
  export HOST=127.0.0.1 STUDIO_CONFIG_FILE="$CONFIG" STUDIO_RESTARTABLE=1 \
    STUDIO_DATA_DIR="$DATA" PYTHONDONTWRITEBYTECODE=1
}

if [ "$PIKO" = 1 ]; then
  shift
  # piko is given the terminal's own environment, as it was before this
  # script and the launcher changed it: written on a pipe (descriptor 3),
  # each KEY=VALUE ended by a NUL, before studio_env, and read by the
  # subcommand, which keeps the server's environment for itself. Nothing
  # goes to disk or into the arguments. What the launcher added
  # (STUDIO_PIKO_ADDED names it), its own variables and bash's $_ are
  # left out. env -0 has the exported functions too (as Lmod's module,
  # BASH_FUNC_module%%); where env has no -0, compgen -e has the variables
  # only.
  terminal_env() {
    local kv v skip=" ${STUDIO_PIKO_ADDED:-} STUDIO_PIKO_ADDED STUDIO_PIKO_COMMAND STUDIO_PIKO_FROM_WINDOW _ "
    if env -0 </dev/null >/dev/null 2>&1; then
      while IFS= read -r -d '' kv; do
        case "$skip" in *" ${kv%%=*} "*) continue ;; esac
        printf '%s\0' "$kv"
      done < <(env -0)
      return
    fi
    for v in $(compgen -e); do
      case "$skip" in *" $v "*) continue ;; esac
      printf '%s=%s\0' "$v" "${!v}"
    done
  }
  exec 3< <(terminal_env)
  unset STUDIO_PIKO_ADDED
  export STUDIO_PIKO_TERMINAL_ENV=3
  studio_env
  # pw where the server looks for it too; the terminal's PATH is the
  # person's own already.
  export STUDIO_PROJECT_ROOT="$RES/app" PATH="${PATH:-/usr/bin:/bin}:/usr/local/bin:$HOME/.local/bin"
  go_bin="${STUDIO_GO_SERVER_BIN:-$RES/app/bin/studio-server}"
  if [ ! -x "$go_bin" ]; then
    echo "This version of ACTIVATE Studio has no piko command: update it, then try again." >&2
    exit 1
  fi
  exec "$go_bin" piko "$@"
fi

mkdir -p "$DATA/index/models" "$DATA/logs"

pid=
stopping=0
trap 'stopping=1; [ -n "$pid" ] && kill -TERM "$pid" 2>/dev/null' TERM INT HUP

stamp() { date '+%Y-%m-%d %H:%M:%S'; }

# The PATH the person's login shell sets, so programs they run by name in a
# terminal (the pw CLI above all) are found by the server too: a service or
# a desktop launcher starts it with a short PATH. Interactive as well as
# login, since many set PATH in .bashrc; given five seconds, since a
# shell's startup files can wait on input or the network; empty when the
# shell does not answer. The same shell's KRB5CCNAME, when it sets one,
# comes along, so ssh to a host that takes Kerberos tickets finds the cache
# the person's terminal uses.
#
login_probe() {
  local sh="$1" owner="${2:-}" out n=0 pid stat parent
  out="$(mktemp "${TMPDIR:-/tmp}/studio-path.XXXXXX")" || return 0
  "$sh" -ilc 'printf "\n__STUDIO_PATH__=%s\n__STUDIO_KRB5CCNAME__=%s\n" "$PATH" "${KRB5CCNAME:-}"' </dev/null >"$out" 2>/dev/null &
  pid=$!
  while kill -0 "$pid" 2>/dev/null && [ "$n" -lt 50 ]; do
    if [ -n "$owner" ]; then
      # PPID in Bash is static; procfs shows reparenting when the server group dies.
      # A read that fails says nothing about the parent, so the probe then keeps to its timeout.
      if IFS= read -r stat 2>/dev/null </proc/self/stat; then
        read -r _ parent _ <<<"${stat##*) }"
        [ "$parent" = "$owner" ] || break
      fi
    fi
    sleep 0.1
    n=$((n + 1))
  done
  grep -E '^__STUDIO_(PATH|KRB5CCNAME)__=' "$out" | tail -n 2
  rm -f "$out"
  if [ -n "$owner" ]; then
    # The watchdog is the group leader; kill same-group helpers even if the shell exited.
    kill -KILL 0
  elif [ "$n" -eq 50 ]; then
    # With a terminal there is no group of its own; the shell shares our group.
    kill -KILL "$pid" 2>/dev/null || true
  fi
}

login_env() {
  local sh="${SHELL:-}" owner="$BASHPID" pid
  [ -x "$sh" ] || sh="$(getent passwd "$(id -un)" 2>/dev/null | cut -d: -f7)"
  [ -x "$sh" ] || return 0
  if command -v setsid >/dev/null 2>&1; then
    # A background login shell can stop the server's whole group with SIGTTIN (#1099).
    # Detach the watchdog with the shell; owner was captured before the async fork.
    setsid /bin/bash -c "$(declare -f login_probe); login_probe \"\$@\"" probe "$sh" "$owner" &
    wait "$!" 2>/dev/null || true
  elif ! (exec 9</dev/tty) 2>/dev/null; then
    # The same watchdog without setsid: job control makes it the leader of a
    # group of its own, so a kill of the run loop's group leaves it running to
    # end the login shell's group (docs/LINUX-APP.md, Use).
    set -m
    /bin/bash -c "$(declare -f login_probe); login_probe \"\$@\"" probe "$sh" "$owner" &
    pid=$!
    set +m
    wait "$pid" 2>/dev/null || true
  else
    # A terminal could stop a group of its own (SIGTTIN); the probe stays in the
    # run loop's group, whose leftover is named in docs/LINUX-APP.md, Use.
    login_probe "$sh" 2>/dev/null
  fi
}
LOGIN_ENV="$(login_env)"
LOGIN_PATH="$(printf '%s\n' "$LOGIN_ENV" | sed -n 's/^__STUDIO_PATH__=//p' | tail -n 1)"
LOGIN_KRB5CCNAME="$(printf '%s\n' "$LOGIN_ENV" | sed -n 's/^__STUDIO_KRB5CCNAME__=//p' | tail -n 1)"
[ -n "${KRB5CCNAME:-}" ] || [ -z "$LOGIN_KRB5CCNAME" ] || export KRB5CCNAME="$LOGIN_KRB5CCNAME"

# One string from pending.json.
field() { sed -n "s/.*\"$1\": *\"\([^\"]*\)\".*/\1/p" "$PENDING" 2>/dev/null | head -n 1; }

# The recovery function, read in while the payload is here.
# shellcheck source=studio-recover.sh
[ -f "$RES/studio-recover.sh" ] && . "$RES/studio-recover.sh"

# Finish or undo a cut-off update (see the top). Cheap when nothing is wrong:
# two tests. Runs the loop of the payload it put back or completed in place
# of this one.
recover() {
  type studio_recover >/dev/null 2>&1 || return 0
  [ -f "$RES/studio-run.sh" ] && [ ! -f "$DATA/updates/swap.json" ] && return 0
  studio_recover "$RES" "$DATA" >/dev/null 2>&1
  if [ $? = 10 ] && [ -f "$RES/studio-run.sh" ]; then
    if [ "$ONCE" = 1 ]; then exec /bin/bash "$RES/studio-run.sh" --once "$DATA"; fi
    exec /bin/bash "$RES/studio-run.sh" "$DATA"
  fi
  return 0
}

# Put the previous payload back and run its own loop in place of this one.
roll_back() {
  local from to failed
  from="$(field to)"
  to="$(field from)"
  if [ ! -d "$PREVIOUS" ]; then
    echo "$(stamp) ${from:-the new version} keeps stopping, and there is no previous copy to go back to" >>"$LOG"
    rm -f "$PENDING"
    return
  fi
  failed="$(dirname "$RES")/.$(basename "$RES").failed"
  # The payload has read-only directories (Python's), which rm cannot empty.
  chmod -R u+w "$failed" 2>/dev/null
  rm -rf "$failed"
  if ! mv "$RES" "$failed"; then
    echo "$(stamp) could not move $RES aside to roll back" >>"$LOG"
    return
  fi
  if ! mv "$PREVIOUS" "$RES"; then
    mv "$failed" "$RES"
    echo "$(stamp) could not put $PREVIOUS back" >>"$LOG"
    return
  fi
  printf '{\n "from": "%s",\n "to": "%s",\n "at": "%s",\n "reason": "it stopped %s times within two minutes of starting"\n}\n' \
    "${from:-unknown}" "${to:-unknown}" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$1" >"$DATA/updates/rolled-back.json"
  rm -f "$PENDING"
  chmod -R u+w "$failed" 2>/dev/null
  rm -rf "$failed"
  echo "$(stamp) ${from:-the new version} stopped $1 times within two minutes; ${to:-the previous version} is back" >>"$LOG"
  [ "$ROLLBACK_ONLY" = 1 ] && return 0
  exec /bin/bash "$RES/studio-run.sh" "$DATA"
}

if [ "$ROLLBACK_ONLY" = 1 ]; then roll_back "${2:-3}"; exit 0; fi

backoff=2
failures=
while [ "$stopping" = 0 ]; do
  recover
  # An update that replaces the whole app (requiresRelaunch, docs/UPDATES.md)
  # may hold no Node: this loop, the old copy's, stops, and the reopened app
  # starts its own server.
  if [ ! -x "$RES/node/bin/node" ] && [ ! -x "$RES/app/bin/studio-server" ] && [ -f "$DATA/updates/relaunch.json" ]; then
    echo "$(stamp) the app was replaced by a version that runs once the app is reopened; this run loop stops" >>"$LOG"
    exit 0
  fi
  # One previous log is kept.
  if [ -f "$LOG" ] && [ $(( $(wc -c <"$LOG") )) -gt 10485760 ]; then mv -f "$LOG" "$LOG.1"; fi
  (
    studio_env
    [ "$KB_DEFAULT" = 1 ] && mkdir -p "$KB_ROOT"
    # STUDIO_RUN_LOOP is this loop's process id, which tells the server
    # that something starts it again on a new payload (the window, with
    # --once).
    STUDIO_RUN_LOOP="$$"
    [ "$ONCE" = 1 ] && STUDIO_RUN_LOOP="$$ window"
    export STUDIO_RUN_LOOP
    # The payload's Node and tesseract come ahead of any other, with its
    # English model and configs, unless studio.env names another
    # TESSDATA_PREFIX.
    export PATH="$RES/node/bin:$RES/ocr/bin:${LOGIN_PATH:+$LOGIN_PATH:}${PATH:-/usr/bin:/bin}:/usr/local/bin:$HOME/.local/bin"
    export TESSDATA_PREFIX="${TESSDATA_PREFIX:-$RES/ocr/share/tessdata}"
    # The embedding models ship with the payload; the index refers to them.
    # The Go version carries no GGUF model (its server embeds with ONNX).
    model="$INDEX_BASE/models/minilm384.gguf"
    if [ -f "$RES/models/minilm384.gguf" ] && { [ -L "$model" ] || [ ! -e "$model" ]; }; then
      mkdir -p "$INDEX_BASE/models" && ln -sfn "$RES/models/minilm384.gguf" "$model"
    fi
    # The ONNX runtime library the Go server's embedder loads (app/lib,
    # where it looks on its own; named here so that a copy elsewhere on the
    # system is never used), and the STEP preview's modules (app/occt).
    if [ -f "$RES/app/lib/libonnxruntime.so.1" ]; then
      export STUDIO_ORT_LIB="${STUDIO_ORT_LIB:-$RES/app/lib/libonnxruntime.so.1}"
    fi
    if [ -f "$RES/app/occt/occt-import-js.wasm" ]; then
      export STUDIO_OCCT_WASM="${STUDIO_OCCT_WASM:-$RES/app/occt/occt-import-js.wasm}"
    fi
    # A Go-only payload has no Python; the Go server then reads with its own.
    if [ -f "$RES/node/PLACEHOLDER" ] && [ ! -x "$PYTHON_BIN" ]; then unset PYTHON_BIN; fi
    onnx="$INDEX_BASE/models/minilm-l6"
    if [ -d "$RES/models/minilm-l6" ] && { [ -L "$onnx" ] || [ ! -e "$onnx" ]; }; then
      ln -sfn "$RES/models/minilm-l6" "$onnx"
    fi
    # Which server runs (docs/UPDATES.md, "The Go version"): the Go server
    # (app/bin/studio-server) where the payload's manifest.json says
    # "server": "go", or STUDIO_GO_SERVER=1 asks for it (in studio.env, or
    # from the window, which names the binary in STUDIO_GO_SERVER_BIN);
    # STUDIO_GO_SERVER=0 asks for Node. With a Node in the payload, Node runs
    # behind the Go server on a loopback port for what is not ported yet and
    # its exit status is passed on; a payload without one (node/PLACEHOLDER:
    # node/bin/node is there only for the checks of older updaters) has the
    # Go server answer everything itself.
    go_bin="${STUDIO_GO_SERVER_BIN:-$RES/app/bin/studio-server}"
    want_go="${STUDIO_GO_SERVER:-}"
    if [ -z "$want_go" ]; then
      want_go=0
      [ -n "${STUDIO_GO_SERVER_BIN:-}" ] && want_go=1
      grep -q '"server": *"go"' "$RES/manifest.json" 2>/dev/null && want_go=1
    fi
    real_node=0
    [ -x "$RES/node/bin/node" ] && [ ! -e "$RES/node/PLACEHOLDER" ] && real_node=1
    if [ "$want_go" = 1 ] && [ -x "$go_bin" ]; then
      export STUDIO_PROJECT_ROOT="$RES/app"
      [ -x "$RES/app/bin/semantic-map" ] && export STUDIO_SEMANTIC_MAP_BIN="${STUDIO_SEMANTIC_MAP_BIN:-$RES/app/bin/semantic-map}"
      if [ "$real_node" = 1 ]; then
        echo "$(stamp) starting the Go server on http://127.0.0.1:$PORT/ with $KB_ROOT, Node behind it"
        export STUDIO_NODE_SPAWN=1 STUDIO_NODE_BIN="$RES/node/bin/node" STUDIO_NODE_MAIN="$RES/app/server/dist/main.js"
      else
        echo "$(stamp) starting the Go server on http://127.0.0.1:$PORT/ with $KB_ROOT"
        export STUDIO_NODE=off PATH="${PATH#"$RES/node/bin:"}"
      fi
      exec "$go_bin"
    fi
    if [ "$real_node" = 0 ]; then
      echo "$(stamp) this payload has no Node, and its Go server is missing or turned off (STUDIO_GO_SERVER=0)"
      exit 1
    fi
    echo "$(stamp) starting on http://127.0.0.1:$PORT/ with $KB_ROOT"
    exec "$RES/node/bin/node" "$RES/app/server/dist/main.js"
  ) >>"$LOG" 2>&1 &
  pid=$!
  started=$(date +%s)
  wait "$pid"
  code=$?
  # A signal ends the wait early; the server still finishes its own stop.
  while kill -0 "$pid" 2>/dev/null; do wait "$pid"; code=$?; done
  pid=
  [ "$stopping" = 1 ] && break
  [ "$ONCE" = 1 ] && exit "$code"
  if [ "$code" = "$RELAUNCH" ] && [ -f "$RES/studio-run.sh" ]; then
    # An update replaced the payload: its own run loop takes over this
    # process, reading its own script rather than this one.
    echo "$(stamp) the payload was updated; its own run loop takes over" >>"$LOG"
    exec /bin/bash "$RES/studio-run.sh" "$DATA"
  fi
  if [ -f "$PENDING" ]; then
    now=$(date +%s)
    if [ $(( now - started )) -gt 60 ]; then
      rm -f "$PENDING"
      failures=
    elif [ "$code" != "$RESTART" ]; then
      # Stops in the last two minutes, this one included.
      recent='' n=0
      for t in $failures $now; do
        if [ $(( now - t )) -le 120 ]; then recent="$recent $t"; n=$((n + 1)); fi
      done
      failures="$recent"
      [ "$n" -ge 3 ] && roll_back "$n"
    fi
  fi
  if [ "$code" = "$RESTART" ]; then
    backoff=2
    continue
  fi
  [ $(( $(date +%s) - started )) -gt 60 ] && backoff=2
  echo "$(stamp) the server stopped with status $code; starting it again in ${backoff}s" >>"$LOG"
  sleep "$backoff" &
  wait $!
  backoff=$(( backoff * 2 > 60 ? 60 : backoff * 2 ))
done
exit 0
