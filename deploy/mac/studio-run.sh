#!/bin/bash
# The Studio's server, kept running by the LaunchAgent the app installs
# (Contents/Resources/studio-run.sh in the app), or, where no LaunchAgent can
# be installed, started by the app itself (launcher.sh, with
# STUDIO_SUPERVISOR=detached). Settings are read from studio.env before
# every start. The server starts again at once when it asks for a restart
# (exit 75) and after a short pause when it stops for any other reason; a
# TERM stops it and this loop. Exit 76, which a server the app started
# itself uses after an update replaced the app, runs the new copy's own run
# loop in place of this one.
#
# After an update (DATA/updates/pending.json, written by the server when it
# swaps a new copy of the app in), a server that stops three times within
# two minutes is taken as broken: the previous copy, kept beside the app as
# .<name>.previous, is put back and started instead, and
# DATA/updates/rolled-back.json says so. A server that stays up a minute
# clears the mark itself.
#
#
# The server is given the system's proxy settings (System Settings, Network,
# Proxies) as HTTPS_PROXY, HTTP_PROXY and NO_PROXY when studio.env sets no
# proxy itself; launchd passes none, and Node follows only those variables.
# A proxy set by an automatic configuration (PAC) file is not followed, and
# the log says so.
#
# Usage: studio-run.sh DATA_DIR
#        studio-run.sh --serve DATA_DIR start the server once, in the foreground (the
#                                       stand-in node/bin/node runs this; see serve)
#        studio-run.sh --system-proxy   print those variables, one KEY=VALUE a line
#        studio-run.sh --piko DATA_DIR [piko's arguments]
#                                       piko in the terminal on the Studio's chats, in
#                                       place of this script (ACTIVATE Studio piko; the
#                                       server's `piko` subcommand), in the server's
#                                       environment; it only reads, and takes no port
#                                       and no lock
set -u

# The system's proxy as KEY=VALUE lines, from `scutil --proxy`; PAC=<url>
# when an automatic configuration file is set, for the log.
system_proxy() {
  command -v scutil >/dev/null 2>&1 || return 0
  scutil --proxy 2>/dev/null | awk '
    /ExceptionsList : <array>/ { inlist = 1; next }
    inlist && /^[[:space:]]*}/ { inlist = 0; next }
    inlist {
      v = $0; sub(/^[[:space:]]*[0-9]+ : /, "", v); gsub(/[[:space:]]/, "", v)
      sub(/^\*\./, ".", v)
      if (v != "") ex = ex (ex == "" ? "" : ",") v
      next
    }
    / : / { k = $1; v = $0; sub(/^[^:]*: /, "", v); gsub(/[[:space:]]/, "", v); s[k] = v }
    END {
      if (s["HTTPSEnable"] == "1" && s["HTTPSProxy"] != "") print "HTTPS_PROXY=http://" s["HTTPSProxy"] (s["HTTPSPort"] != "" ? ":" s["HTTPSPort"] : "")
      if (s["HTTPEnable"] == "1" && s["HTTPProxy"] != "") print "HTTP_PROXY=http://" s["HTTPProxy"] (s["HTTPPort"] != "" ? ":" s["HTTPPort"] : "")
      if ((s["HTTPSEnable"] == "1" && s["HTTPSProxy"] != "") || (s["HTTPEnable"] == "1" && s["HTTPProxy"] != ""))
        print "NO_PROXY=localhost,127.0.0.1,::1" (ex != "" ? "," ex : "")
      if (s["ProxyAutoConfigEnable"] == "1" && s["ProxyAutoConfigURLString"] != "") print "PAC=" s["ProxyAutoConfigURLString"]
    }'
}

if [ "${1:-}" = --system-proxy ]; then
  system_proxy
  exit 0
fi

SERVE_ONCE=0 PIKO=0
if [ "${1:-}" = --serve ]; then
  SERVE_ONCE=1
  shift
elif [ "${1:-}" = --piko ]; then
  PIKO=1
  shift
fi

RES="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)"
DATA="${1:?usage: studio-run.sh DATA_DIR}"
CONFIG="$DATA/studio.env"
LOG="$DATA/logs/studio.log"
DEFAULT_KB="$HOME/Documents/ACTIVATE Studio"
RESTART=75
RELAUNCH=76
# The app this script is in; the agent names it, and an agent written
# before it did leaves it to be worked out here.
APP="${STUDIO_APP_BUNDLE:-$(cd "$RES/../.." && pwd -P)}"
PENDING="$DATA/updates/pending.json"
PREVIOUS="$(dirname "$APP")/.$(basename "$APP").previous"

stamp() { date '+%Y-%m-%d %H:%M:%S'; }

# The server's environment, as each start sets it, with nothing written:
# the defaults, then studio.env, which may change them (everything it sets
# is exported), the system's proxy, then what is not a setting. KB_DEFAULT
# is 1 where the documents folder is the default one, which serve makes.
studio_env() {
  unset KB_ROOT
  # Defaults that studio.env may change; everything it sets is exported.
  export PORT=4180 INDEX_BASE="$DATA/index" PYTHON_BIN="$RES/python/bin/python3" \
    STUDIO_GUFI_PREFIX="$RES/gufi" NODE_ENV=production
  # The app's own command, which Continue in a terminal shows for piko.
  local app_cmd
  app_cmd="$(dirname "$RES")/MacOS/ACTIVATE Studio"
  if [ -x "$app_cmd" ]; then export STUDIO_LAUNCHER="$app_cmd"; fi
  if [ -f "$CONFIG" ]; then
    set -a
    # shellcheck source=/dev/null
    . "$CONFIG"
    set +a
  fi
  # The system's proxy, read at each start since a laptop changes
  # networks, unless studio.env names one.
  if [ -z "${HTTPS_PROXY:-}${https_proxy:-}${HTTP_PROXY:-}${http_proxy:-}" ]; then
    while IFS='=' read -r key value; do
      case "$key" in
        HTTPS_PROXY|HTTP_PROXY) export "$key=$value" ;;
        NO_PROXY) [ -n "${NO_PROXY:-}${no_proxy:-}" ] || export "NO_PROXY=$value" ;;
        PAC) [ "$PIKO" = 1 ] || echo "$(stamp) the system's proxy is set by an automatic configuration file ($value), which the Studio does not follow; set HTTPS_PROXY in studio.env if it cannot reach the internet" ;;
      esac
    done < <(system_proxy)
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
  # Not settings: loopback only, the launcher's restart and settings file,
  # and where the app and its data are, for updates. Python writes no
  # bytecode caches, which would land inside the app and break its
  # signature's seal.
  export HOST=127.0.0.1 STUDIO_CONFIG_FILE="$CONFIG" STUDIO_RESTARTABLE=1 \
    STUDIO_APP_BUNDLE="$APP" STUDIO_DATA_DIR="$DATA" PYTHONDONTWRITEBYTECODE=1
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
  export STUDIO_PROJECT_ROOT="$RES/app" PATH="${PATH:-/usr/bin:/bin:/usr/sbin:/sbin}:/usr/local/bin:/opt/homebrew/bin:$HOME/.local/bin"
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

# The PATH the person's login shell sets, so programs they run by name in
# Terminal (the pw CLI above all) are found by the server too: launchd
# starts it with a short PATH. Interactive as well as login, since many set
# PATH in .zshrc; given five seconds, since a shell's startup files can wait
# on input or the network; empty when the shell does not answer. The same
# shell's KRB5CCNAME, when it sets one, comes along, so ssh to a host that
# takes Kerberos tickets finds the cache the person's Terminal uses (without
# it, macOS's default API: cache, which the session shares, is used).
login_env() {
  local sh out n=0 pid
  sh="${SHELL:-}"
  [ -x "$sh" ] || sh="$(dscl . -read "/Users/$(id -un)" UserShell 2>/dev/null | awk '{print $2}')"
  [ -x "$sh" ] || return 0
  out="$(mktemp "${TMPDIR:-/tmp}/studio-path.XXXXXX")" || return 0
  "$sh" -ilc 'printf "\n__STUDIO_PATH__=%s\n__STUDIO_KRB5CCNAME__=%s\n" "$PATH" "${KRB5CCNAME:-}"' </dev/null >"$out" 2>/dev/null &
  pid=$!
  while kill -0 "$pid" 2>/dev/null && [ "$n" -lt 50 ]; do sleep 0.1; n=$((n + 1)); done
  kill "$pid" 2>/dev/null
  grep -E '^__STUDIO_(PATH|KRB5CCNAME)__=' "$out" | tail -n 2
  rm -f "$out"
}
LOGIN_ENV="$(login_env)"
LOGIN_PATH="$(printf '%s\n' "$LOGIN_ENV" | sed -n 's/^__STUDIO_PATH__=//p' | tail -n 1)"
LOGIN_KRB5CCNAME="$(printf '%s\n' "$LOGIN_ENV" | sed -n 's/^__STUDIO_KRB5CCNAME__=//p' | tail -n 1)"
[ -n "${KRB5CCNAME:-}" ] || [ -z "$LOGIN_KRB5CCNAME" ] || export KRB5CCNAME="$LOGIN_KRB5CCNAME"

# One string from pending.json.
field() { sed -n "s/.*\"$1\": *\"\([^\"]*\)\".*/\1/p" "$PENDING" 2>/dev/null | head -n 1; }

# Put the previous copy of the app back and run its own loop in place of
# this one (the same process, so launchd sees no exit).
roll_back() {
  local from to failed
  from="$(field to)"
  to="$(field from)"
  if [ ! -d "$PREVIOUS" ]; then
    echo "$(stamp) ${from:-the new version} keeps stopping, and there is no previous copy to go back to" >>"$LOG"
    rm -f "$PENDING"
    return
  fi
  failed="$(dirname "$APP")/.$(basename "$APP").failed"
  rm -rf "$failed"
  if ! mv "$APP" "$failed"; then
    echo "$(stamp) could not move $APP aside to roll back" >>"$LOG"
    return
  fi
  if ! mv "$PREVIOUS" "$APP"; then
    mv "$failed" "$APP"
    echo "$(stamp) could not put $PREVIOUS back" >>"$LOG"
    return
  fi
  printf '{\n "from": "%s",\n "to": "%s",\n "at": "%s",\n "reason": "it stopped %s times within two minutes of starting"\n}\n' \
    "${from:-unknown}" "${to:-unknown}" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$1" >"$DATA/updates/rolled-back.json"
  rm -f "$PENDING"
  rm -rf "$failed"
  echo "$(stamp) ${from:-the new version} stopped $1 times within two minutes; ${to:-the previous version} is back" >>"$LOG"
  exec /bin/bash "$APP/Contents/Resources/studio-run.sh" "$DATA"
}

# One start of the server, in the foreground: the environment and the
# choice of server, then exec. The loop below runs it in a subshell; an
# older run loop reaches it through the stand-in node/bin/node (--serve).
serve() {
  studio_env
  [ "$KB_DEFAULT" = 1 ] && mkdir -p "$KB_ROOT"
  # The app's tesseract comes ahead of any other, with its English model
  # and configs, unless studio.env names another TESSDATA_PREFIX.
  # An older run loop that started this (--serve) has put its own
  # node/bin, now this copy's stand-in, on the PATH already: it is taken out.
  PATH="$(printf '%s' "${PATH:-}" | tr ':' '\n' | grep -vxF "$RES/node/bin" | paste -sd: - || true)"
  export PATH="$RES/node/bin:$RES/ocr/bin:${LOGIN_PATH:+$LOGIN_PATH:}${PATH:-/usr/bin:/bin:/usr/sbin:/sbin}:/usr/local/bin:/opt/homebrew/bin:$HOME/.local/bin"
  export TESSDATA_PREFIX="${TESSDATA_PREFIX:-$RES/ocr/share/tessdata}"
  # The embedding models ship with the app; the index refers to them.
  # The Go version carries no GGUF model (its server embeds with ONNX).
  model="$INDEX_BASE/models/minilm384.gguf"
  if [ -f "$RES/models/minilm384.gguf" ] && { [ -L "$model" ] || [ ! -e "$model" ]; }; then
    mkdir -p "$INDEX_BASE/models" && ln -sfn "$RES/models/minilm384.gguf" "$model"
  fi
  # The ONNX runtime library the Go server's embedder loads (app/lib,
  # where it looks on its own; named here so that a copy elsewhere on the
  # system is never used), and the STEP preview's modules (app/occt).
  if [ -f "$RES/app/lib/libonnxruntime.dylib" ]; then
    export STUDIO_ORT_LIB="${STUDIO_ORT_LIB:-$RES/app/lib/libonnxruntime.dylib}"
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
  # (app/bin/studio-server) where Resources/manifest.json says
  # "server": "go", or STUDIO_GO_SERVER=1 asks for it (in studio.env, or
  # from the window, which names the binary in STUDIO_GO_SERVER_BIN);
  # STUDIO_GO_SERVER=0 asks for Node. With a Node in the app, Node runs
  # behind the Go server on a loopback port for what is not ported yet and
  # its exit status is passed on; a app without one (node/PLACEHOLDER:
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
    echo "$(stamp) this app has no Node, and its Go server is missing or turned off (STUDIO_GO_SERVER=0)"
    exit 1
  fi
  echo "$(stamp) starting on http://127.0.0.1:$PORT/ with $KB_ROOT"
  exec "$RES/node/bin/node" "$RES/app/server/dist/main.js"
}

# The stand-in node/bin/node of a Go copy, run as its server by the run loop
# of a release before v1.170 (docs/UPDATES.md, "The Go version"): one start,
# under that loop, which restarts it and watches pending.json as it would
# Node.
if [ "$SERVE_ONCE" = 1 ]; then
  echo "$(stamp) an earlier version's run loop starts this copy's server (studio-run.sh --serve)"
  serve
  exit 1
fi

backoff=2
failures=
while [ "$stopping" = 0 ]; do
  # An update that replaces the whole app (requiresRelaunch, docs/UPDATES.md)
  # may hold no Node: this loop, the old copy's, stops, and the reopened app
  # starts its own server.
  if [ ! -x "$RES/node/bin/node" ] && [ ! -x "$RES/app/bin/studio-server" ] && [ -f "$DATA/updates/relaunch.json" ]; then
    echo "$(stamp) the app was replaced by a version that runs once the app is reopened; this run loop stops" >>"$LOG"
    exit 0
  fi
  # One previous log is kept.
  if [ -f "$LOG" ] && [ $(( $(wc -c <"$LOG") )) -gt 10485760 ]; then mv -f "$LOG" "$LOG.1"; fi
  ( serve ) >>"$LOG" 2>&1 &
  pid=$!
  started=$(date +%s)
  wait "$pid"
  code=$?
  # A signal ends the wait early; the server still finishes its own stop.
  while kill -0 "$pid" 2>/dev/null; do wait "$pid"; code=$?; done
  pid=
  [ "$stopping" = 1 ] && break
  if [ "$code" = "$RELAUNCH" ] && [ -f "$APP/Contents/Resources/studio-run.sh" ]; then
    # An update put a new copy of the app in place: its run loop takes over
    # this process (so the PID the app recorded stays right), reading its
    # own script rather than this one, and watches the update's mark.
    echo "$(stamp) the app was updated; its own run loop takes over" >>"$LOG"
    exec /bin/bash "$APP/Contents/Resources/studio-run.sh" "$DATA"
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
