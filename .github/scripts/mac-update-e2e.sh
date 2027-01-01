#!/usr/bin/env bash
# The update every Mac user makes next: the release people have (v1.239 by
# default) installed in ~/Applications and opened, a shell open in the
# Studio's terminal, and the update to the release under test asked for as
# Settings, Updates asks for a version (POST /api/updates/install with its
# version), through the app's own download, signature check and swap, and
# followed until the Studio has restarted on it. Checked after: the server
# and the copy in ~/Applications are the new version, its signature
# verifies, the previous copy is kept for a rollback, the LaunchAgent is
# loaded, the open terminal was ended with its shell (no shell of the old
# copy left running), and a new terminal answers. Then the app is
# uninstalled through the updated copy, keeping the data.
#
# Usage: mac-update-e2e.sh FROM_DMG_URL TO_VERSION OUT_DIR
#   TO_VERSION  a published release with a macOS build, such as v1.239.4;
#               a Preview one (vX.Y.N) sets the Studio to Preview first
#
# OUT_DIR gets summary.txt (each step, timed), shots/*.png, updates.txt (the
# update status as it went), terminal.txt (what the open terminal showed,
# to its end), and the Studio's logs and updates folder. A failed check
# ends the run with "FAIL: why".
set -uo pipefail

URL="$1"
TO_VERSION="$2"
OUT="$3"
APP_NAME="ACTIVATE Studio"
DEST="$HOME/Applications/$APP_NAME.app"
PREV="$HOME/Applications/.$APP_NAME.app.previous"
DATA="$HOME/Library/Application Support/$APP_NAME"
AGENT_LABEL=com.parallelworks.activate-studio
API=http://127.0.0.1:4180
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
mkdir -p "$OUT/shots"
SUMMARY="$OUT/summary.txt"
T0=$(date +%s)
N=0

log() { printf '%4ss  %s\n' "$(( $(date +%s) - T0 ))" "$*" | tee -a "$SUMMARY"; }
shot() {
  N=$((N + 1))
  local f
  f="$(printf '%02d' "$N")-$1.png"
  if screencapture -x "$OUT/shots/$f" 2>/dev/null; then log "screenshot $f"; else log "screenshot $f could not be taken"; fi
}
collect() {
  [ -d "$DATA/logs" ] && cp -R "$DATA/logs" "$OUT/logs" 2>/dev/null
  [ -d "$DATA/updates" ] && cp -R "$DATA/updates" "$OUT/updates-folder" 2>/dev/null
  ls -la "$HOME/Applications" >"$OUT/applications.txt" 2>&1
  return 0
}
fail() { log "FAIL: $*"; shot failure; collect; exit 1; }
version() { curl -fsS --max-time 3 "$API/api/version" 2>/dev/null; }
field() { python3 -c 'import json,sys; d=json.load(sys.stdin); print(eval(sys.argv[1], {"d": d}))' "$1" 2>/dev/null; }
bundle_version() { /usr/libexec/PlistBuddy -c 'Print :CFBundleShortVersionString' "$1/Contents/Info.plist" 2>/dev/null; }
same() { [ "${1#v}" = "${2#v}" ]; }
windows() { pgrep -fl "MacOS/$APP_NAME" | tr '\n' '|'; }

log "runner: $(sw_vers -productName) $(sw_vers -productVersion), user $(id -un)"

# 1. The release people have, installed in ~/Applications as Install leaves
# it: copied from its disk image, with no quarantine mark.
DMG="$OUT/../from.dmg"
curl -fsSL -o "$DMG" "$URL" || fail "could not download $URL"
MNT="$(mktemp -d)"
hdiutil attach -nobrowse -readonly -mountpoint "$MNT" "$DMG" >/dev/null || fail "could not mount $DMG"
mkdir -p "$HOME/Applications"
ditto "$MNT/$APP_NAME.app" "$DEST" || fail "could not copy the app to $DEST"
hdiutil detach "$MNT" >/dev/null 2>&1 || true
xattr -dr com.apple.quarantine "$DEST" 2>/dev/null || true
FROM="$(bundle_version "$DEST")"
log "installed $FROM in $DEST"
same "$FROM" "$TO_VERSION" && fail "the release to update to, $TO_VERSION, is the one installed"

# GitHub answers unauthenticated API requests from a runner's shared address
# with HTTP 403 once its hourly limit is spent, which a person's own Mac,
# checking once an hour, does not meet. With GH_TOKEN set, the Studio's
# release list goes through a local proxy that adds the job's token
# (STUDIO_UPDATE_URL, read from studio.env); the request is otherwise the
# app's own, and the downloads go to GitHub directly.
if [ -n "${GH_TOKEN:-}" ]; then
  python3 -I - >"$OUT/api-proxy.log" 2>&1 <<'PY' &
import http.server, os, sys, urllib.error, urllib.request
class P(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        h = {"Authorization": "Bearer " + os.environ["GH_TOKEN"]}
        for k in ("accept", "user-agent", "x-github-api-version", "if-none-match"):
            if self.headers.get(k):
                h[k] = self.headers[k]
        try:
            r = urllib.request.urlopen(urllib.request.Request("https://api.github.com" + self.path, headers=h), timeout=60)
            code, body, hs = r.status, r.read(), r.headers
        except urllib.error.HTTPError as e:
            code, body, hs = e.code, e.read(), e.headers
        except Exception as e:
            code, body, hs = 502, str(e).encode(), {}
        self.send_response(code)
        self.send_header("Content-Length", str(len(body)))
        for k in ("content-type", "etag"):
            if hs.get(k):
                self.send_header(k, hs[k])
        self.end_headers()
        self.wfile.write(body)
        print(self.path, code, flush=True)
http.server.ThreadingHTTPServer(("127.0.0.1", 4199), P).serve_forever()
PY
  PROXY=$!
  for _ in $(seq 1 20); do curl -fsS --max-time 10 -o /dev/null "http://127.0.0.1:4199/repos/parallelworks/activate-studio/releases?per_page=1" && break; sleep 1; done
  curl -fsS --max-time 10 -o /dev/null "http://127.0.0.1:4199/repos/parallelworks/activate-studio/releases?per_page=1" \
    || fail "the local API proxy does not answer: $(tr '\n' ' ' <"$OUT/api-proxy.log")"
  mkdir -p "$DATA"
  printf "PORT='4180'\nSTUDIO_UPDATE_URL='http://127.0.0.1:4199'\n" >"$DATA/studio.env"
  log "the release list goes through a local proxy with the job's token (GitHub's unauthenticated limit on shared runners)"
fi

open "$DEST" &
v=
for _ in $(seq 1 120); do v="$(version)" && break; sleep 2; done
[ -n "$v" ] || fail "the server of $FROM did not answer"
log "the server answers: $v"
launchctl print "gui/$(id -u)/$AGENT_LABEL" >/dev/null 2>&1 || fail "the LaunchAgent is not loaded"
log "runs under the LaunchAgent; windows: $(windows)"
case "$TO_VERSION" in
  v*.*.*)
    curl -fsS -X PUT -H 'content-type: application/json' -d '{"updates":{"channel":"prerelease"}}' "$API/api/settings" >/dev/null \
      || fail "could not set the Studio to Preview"
    log "set to Preview, as Settings, Updates does, for $TO_VERSION"
    ;;
esac
sleep 6
shot before-update

# 2. A shell open in the Studio's terminal, as the terminal page opens one.
python3 -I "$HERE/mac-terminal-e2e.py" hold "$API" "$OUT/shell.pid" "$OUT/terminal.txt" >"$OUT/terminal-hold.out" 2>&1 &
HOLD=$!
for _ in $(seq 1 30); do grep -q ready "$OUT/terminal-hold.out" 2>/dev/null && break; sleep 1; done
grep -q ready "$OUT/terminal-hold.out" || fail "no terminal opened: $(tr '\n' ' ' <"$OUT/terminal-hold.out")"
SHELL_PID="$(cat "$OUT/shell.pid")"
log "a terminal is open: its shell is $SHELL_PID ($(ps -o comm= -p "$SHELL_PID")); the Studio counts $(curl -fsS "$API/api/updates/terminals")"

# 3. The update to TO_VERSION, as Settings, Updates asks for a version.
s="$(curl -fsS -X POST "$API/api/updates/check")" || fail "the update check failed"
for _ in $(seq 1 45); do
  [ "$(echo "$s" | field 'd["state"]')" = checking ] || break
  sleep 2
  s="$(curl -fsS "$API/api/updates")" || fail "the update status could not be read"
done
echo "$s" >"$OUT/updates.txt"
[ "$(echo "$s" | field 'd["state"]')" = error ] && log "check error: $(echo "$s" | field 'd["error"]')"
log "check: mode $(echo "$s" | field 'd["mode"]'), channel $(echo "$s" | field 'd["policy"]["channel"]'), latest $(echo "$s" | field 'd["latest"]["version"] if d.get("latest") else ""'), canInstall $(echo "$s" | field 'd["canInstall"]'), reason $(echo "$s" | field 'd["reason"]')"
r="$(curl -sS -w '\n%{http_code}' -X POST -H 'content-type: application/json' -d "{\"version\":\"$TO_VERSION\"}" "$API/api/updates/install")"
code="${r##*$'\n'}"
echo "${r%$'\n'*}" >>"$OUT/updates.txt"
[ "$code" = 200 ] || fail "the install of $TO_VERSION was refused ($code): ${r%$'\n'*}"
log "install of $TO_VERSION requested: state $(echo "${r%$'\n'*}" | field 'd["state"]')"

# 4. Followed until the server answers with the new version.
last=
new=
for _ in $(seq 1 240); do
  sleep 2
  if s="$(curl -fsS --max-time 3 "$API/api/updates" 2>/dev/null)"; then
    st="$(echo "$s" | field 'd["state"]')"
    cur="$(echo "$s" | field 'd["current"]["version"]')"
    p="$(echo "$s" | field '(d.get("progress") or {}).get("bytes", "")')"
    line="state $st, running $cur${p:+, $p bytes}"
    [ "$line" != "$last" ] && { log "$line"; echo "$s" >>"$OUT/updates.txt"; last="$line"; }
    [ "$st" = error ] && fail "the update failed: $(echo "$s" | field 'd["error"]')"
    if same "$cur" "$TO_VERSION"; then new="$cur"; break; fi
  else
    [ "$last" != down ] && { log "the server is restarting (no answer)"; last=down; }
  fi
done
[ -n "$new" ] || fail "the Studio did not come back on $TO_VERSION"
log "the server runs $new: $(version)"
sleep 8
shot after-update

# 5. The copy, the previous copy, how it runs, and the terminal.
TO="$(bundle_version "$DEST")"
log "the copy in ~/Applications is version $TO (was $FROM)"
same "$TO" "$TO_VERSION" || fail "the copy in ~/Applications is $TO, not $TO_VERSION"
codesign --verify --deep --strict "$DEST" 2>>"$SUMMARY" || fail "the updated copy's signature does not verify"
log "the updated copy's signature verifies"
[ -d "$PREV" ] || fail "no previous copy at $PREV for a rollback"
log "the previous copy is kept for a rollback: version $(bundle_version "$PREV")"
launchctl print "gui/$(id -u)/$AGENT_LABEL" >/dev/null 2>&1 || fail "the LaunchAgent is not loaded after the update"
log "the LaunchAgent is loaded after the update"
log "reopen mark: $( [ -f "$DATA/updates/reopen" ] && cat "$DATA/updates/reopen" || echo none); windows: $(windows)"
for _ in $(seq 1 10); do kill -0 "$HOLD" 2>/dev/null || break; sleep 1; done
kill -0 "$HOLD" 2>/dev/null && fail "the terminal opened before the update is still connected"
log "the terminal opened before the update was ended: $(tail -n 2 "$OUT/terminal.txt" | tr -d '\r' | tr '\n' ' ')"
kill -0 "$SHELL_PID" 2>/dev/null && fail "its shell $SHELL_PID still runs: $(ps -ww -o command= -p "$SHELL_PID")"
log "and its shell with it"
t="$(python3 -I "$HERE/mac-terminal-e2e.py" echo "$API" 2>&1)" || fail "a new terminal does not answer: $t"
log "a new terminal answers on $TO"
tail -n 15 "$DATA/logs/agent.log" >"$OUT/agent-tail.txt" 2>/dev/null || true
collect

# 6. Uninstalled through the updated app, keeping the data: no server, run
# loop or LaunchAgent is left, and the data folder stays.
[ -n "${PROXY:-}" ] && { kill "$PROXY" 2>/dev/null; wait "$PROXY" 2>/dev/null; }
osascript -e "tell application \"$APP_NAME\" to quit" >/dev/null 2>&1 || true
sleep 2
"$DEST/Contents/MacOS/$APP_NAME" --uninstall --dry-run >"$OUT/uninstall-plan.txt" 2>&1
log "uninstall plan: $(tr '\t\n' ' |' <"$OUT/uninstall-plan.txt")"
"$DEST/Contents/MacOS/$APP_NAME" --uninstall >>"$SUMMARY" 2>&1 || fail "--uninstall failed"
sleep 3
[ -e "$DEST" ] && fail "the app is still in $DEST after --uninstall"
version >/dev/null && fail "the server still answers after --uninstall"
left="$(pgrep -fl 'studio-run.sh|ACTIVATE Studio.app/Contents/' || true)"
[ -n "$left" ] && fail "processes left after --uninstall: $left"
launchctl print "gui/$(id -u)/$AGENT_LABEL" >/dev/null 2>&1 && fail "a LaunchAgent is still loaded after --uninstall"
[ -e "$HOME/Library/LaunchAgents/$AGENT_LABEL.plist" ] && fail "the LaunchAgent is left after --uninstall"
[ -d "$DATA" ] || fail "--uninstall removed the data folder, which it should keep"
log "uninstalled: no app, server, run loop or LaunchAgent left; the data folder is kept"
log "PASS"
