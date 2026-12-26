package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/codesessions"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
	"github.com/parallelworks/activate-studio/server-go/internal/sessions"
	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// "Set up for me": the Studio adds itself to pw code on the machine a
// relayed chat's session runs on, so the person need not run the command
// themselves. It reaches the machine as remote libraries do, with pw ssh
// and the person's own ACTIVATE credential (never the Studio's account),
// and writes one entry in their pw code user settings.
//
// The entry needs no key of its own. It is a stdio server, bridgeShim,
// that asks the pw CLI on that machine for its access token at run time
// (pw auth token --print, which renews a sign-in about to expire) and
// sends each message to the Studio's MCP endpoint through the session
// proxy with it. So nothing secret is written to the machine, a revoked
// sign-in stops it, and the token never reaches a command line there: it
// goes to curl in a file only the person can read. ACTIVATE makes API
// keys only from a browser session on the platform, so the Studio could
// not make one as the person in any case.
//
// pw code reads MCP servers when a session starts: sessions started on the
// machine from then on have the tools, and one already open (the relayed
// session among them) keeps the tools it started with.

// bridgeShimName is the shim's $0, by which the entry is known as the
// Studio's.
const bridgeShimName = "studio-mcp"

// bridgeShim is the entry's command: sh -c bridgeShim studio-mcp <url> <pw>,
// or, for tools that come over a relay (toolsrelay.go), sh -c bridgeShim
// studio-mcp relay:<id> <pw> [<url>]: each message then goes to the relay
// the Studio holds to this machine, and to <url> where there is none and
// one is given. A message the relay took is not sent again, since it may
// have run.
//
// It reads one JSON-RPC message a line, posts it to <url> with the pw
// CLI's token (fetched again every four minutes, and once more on a 401),
// and writes the Studio's answer as one line. A notification has no
// answer; a request the Studio did not answer gets a JSON-RPC error, so
// pw code is not left waiting. The error says why, from curl's own exit
// code and message when no HTTP answer came (DNS, a refused or timed out
// connection, TLS, a proxy), and the same line goes to stderr, which pw
// code logs. ${...} is not used, since pw code would read ${NAME} as its
// own.
var bridgeShim = `u=$1; p=$2; r=
case "$u" in relay:*) r="$HOME/.local/state/studio-mcp/$(uname -n)-$(printf %s "$u" | cksum | cut -d' ' -f1)"; u=$3 ;; esac
umask 077
d=$(mktemp -d 2>/dev/null) || { d="$TMPDIR"; [ -n "$d" ] || d=/tmp; d="$d/studio-mcp.$$"; mkdir -p "$d" || exit 1; }
ro=$$-$(basename "$d" | tr -cd 'A-Za-z0-9')
trap 'rm -rf "$d"; [ -z "$r" ] || rm -f "$r"/?."$ro"-*' EXIT
trap 'exit 0' HUP INT TERM
h=$(printf '%s' "$u" | sed 's|^[A-Za-z]*://||; s|[/?#].*||')
case "$h" in *:*) hp=$h ;; *) hp=$h:443 ;; esac
t=; a=0
tok() { t=$("$p" auth token --print 2>/dev/null | tail -n 1); a=$(date +%s); printf 'Authorization: Bearer %s\n' "$t" >"$d/h"; }
` + pickCurl + `
` + curlUsedSh + `
` + relayShim + `
fail() {
  printf 'studio-mcp: %s\n' "$w" >&2
  i=$(sed -nE 's/^\{"jsonrpc":"2\.0","id":(-?[0-9]+|"[^"\\]*")[,}].*/\1/p' "$d/b")
  [ -z "$i" ] || printf '{"jsonrpc":"2.0","id":%s,"error":{"code":-32000,"message":"%s"}}\n' "$i" "$w"
}
post() { "$cu" -sS --connect-timeout 30 --max-time 900 -o "$d/o" -w '%{http_code}' -H @"$d/h" -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' --data-binary @"$d/b" "$u" 2>"$d/e"; }
why() {
  case "$c" in
  000|'') e=$(grep '^curl: (' "$d/e" | tail -n 1); [ -n "$e" ] || e=$(grep . "$d/e" | tail -n 1)
    e=$(printf '%s' "$e" | tr '\r\t' '  ' | tr -d '\000-\037"\\' | cut -c1-300 | sed 's/ *$//')
    ` + curlCase() + `
    w="$w. curl exit $x: $e. $(cw)" ;;
  401|403) if [ -z "$t" ]; then w="` + whyNoToken + `"; elif [ "$c" = 401 ]; then w="` + why401 + `"; else w="` + why403 + `"; fi ;;
  404) w="Nothing answers at $u (HTTP 404): the Studio may be stopped, or at another address." ;;
  502|503|504) w="ACTIVATE reached no Studio at $u (HTTP $c): it may be stopped or still starting." ;;
  *) w="The Studio did not answer (HTTP $c)." ;;
  esac
}
while IFS= read -r l || [ -n "$l" ]; do
  [ -n "$l" ] || continue
  printf '%s' "$l" >"$d/b"
  if [ -n "$r" ]; then
    case "$l" in *'"method":"initialize"'*) c=15 ;; *) c=40 ;; esac
    [ -z "$u" ] || c=3
    relay $c; case $? in
    0) tr -d '\r\n' <"$d/o" >"$d/o2"; [ ! -s "$d/o2" ] || { cat "$d/o2"; echo; }; continue ;;
    2) w="` + whyRelayLost + `"; fail; continue ;;
    esac
    [ -n "$u" ] || { w="` + whyNoRelay + `"; fail; continue; }
  fi
  n=$(date +%s)
  if [ -z "$t" ] || [ $((n - a)) -ge 240 ]; then tok; fi
  c=$(post); x=$?
  if [ "$c" = 401 ]; then tok; c=$(post); x=$?; fi
  case "$c" in
  200) tr -d '\r\n' <"$d/o"; echo ;;
  202|204) ;;
  *) why; fail ;;
  esac
done
`

// relayShim is the shim's way to a relay on its machine (toolsRelayScript):
// up is whether one listens there, by its heartbeat, and relay sends it the
// message in $d/b, waiting up to $1 seconds for one, and answers 0 with the
// Studio's answer in $d/o, 1 when none took the message, and 2 when one did
// and its answer is lost. $r is the relay's directory, and $ro this shim's
// part of the names of the files it makes there.
const relayShim = `up() {
  ra=$(cat "$r/alive" 2>/dev/null); case "$ra" in ''|*[!0-9]*) return 1 ;; esac
  rn=$(date +%s); [ -p "$r/in" ] && [ $((rn - ra)) -lt 90 ]
}
rq=0
relay() {
  rk=0; until up; do rk=$((rk + 1)); [ $rk -le $1 ] || return 1; sleep 1; done
  rq=$((rq + 1)); ri=$ro-$rq; rb=$(cat "$r/boot" 2>/dev/null)
  mkfifo -m 600 "$r/w.$ri" 2>/dev/null || return 1
  cp "$d/b" "$r/t.$ri" && mv -f "$r/t.$ri" "$r/q.$ri" || { rm -f "$r/w.$ri"; return 1; }
  exec 4<>"$r/w.$ri"
  printf '%s\n' "$ri" 1<>"$r/in"
  ( rk=0; rl=0; while sleep 2; do
      rk=$((rk + 2))
      if [ -f "$r/a.$ri" ]; then continue; fi
      if [ -f "$r/q.$ri" ]; then [ $rk -lt $(($1 + 10)) ] || { echo n >&4; exit; }; continue; fi
      [ "$(cat "$r/boot" 2>/dev/null)" = "$rb" ] && [ $rk -lt 900 ] || { echo g >&4; exit; }
      if up; then rl=0; else rl=$((rl + 2)); fi
      [ $rl -lt 60 ] || { echo g >&4; exit; }
    done ) </dev/null >/dev/null 2>&1 &
  rp=$!
  read -r rz <&4
  kill $rp 2>/dev/null; wait $rp 2>/dev/null
  exec 4>&-
  rm -f "$r/w.$ri"
  case "$rz" in
  a) mv -f "$r/a.$ri" "$d/o" && return 0 ;;
  n) mv -f "$r/q.$ri" "$d/q" 2>/dev/null && return 1 ;;
  esac
  rm -f "$r/a.$ri" "$r/p.$ri" "$r/q.$ri"
  return 2
}`

// What the shim says when its relay is not there, and when it dropped with
// a message in it.
const (
	whyNoRelay   = "The Studio these tools are from is closed, or its connection to this machine dropped. Open ACTIVATE Studio, wait a few seconds, then try again."
	whyRelayLost = "The connection to the Studio dropped while it ran this, so it may have run. Look before you run it again."
)

// bridgeLook finds pw and curl on the machine, who its pw CLI is signed
// in as, and the studio entry in the person's pw code user settings.
var bridgeLook = `p=$(command -v pw 2>/dev/null)
if [ -z "$p" ]; then for c in "$HOME/pw/pw" "$HOME/.local/bin/pw" "$HOME/bin/pw" /usr/local/bin/pw /opt/homebrew/bin/pw; do if [ -x "$c" ]; then p=$c; break; fi; done; fi
printf 'pw=%s\n' "$p"
if [ -x /usr/bin/curl ] || command -v curl >/dev/null 2>&1; then echo curl=1; fi
[ -n "$p" ] || exit 0
w=$("$p" auth whoami 2>&1) && printf 'who=%s\n' "$(printf '%s' "$w" | tail -n 1)" || printf 'whoerr=%s\n' "$(printf '%s' "$w" | tail -n 1)"
printf 'entry=%s\n' "$("$p" code mcp get --scope user "$1" -o json 2>/dev/null | tr -d '\r\n')"
`

// bridgePaste is the command a person pastes in a terminal on the machine
// to do what Set up for me does there: the same entry, which uses that
// machine's own pw sign-in, so it needs no key. Made for one machine, the
// entry names it in its address, so the Studio knows which machine a
// session that starts there is on.
func bridgePaste(url, machine string) string {
	if pwcode.IsRouteID(machine) {
		url += bridgeMachineParam + machine
	}
	return "pw code mcp add --scope user --force " + studioMCPName + " -- sh -c " + bridgeQuote(bridgeShim) +
		" " + bridgeShimName + " " + bridgeQuote(url) + ` "$(command -v pw)"`
}

// bridgeMachineParam names the machine in an entry's address.
const bridgeMachineParam = "?machine="

// bridgeScriptPath is where the Studio serves bridgePaste as a script, for
// bridgeFetch.
const bridgeScriptPath = "/api/mcp/bridge/setup.sh"

// bridgeFetch is bridgePaste as one short line: it fetches the same command
// from the Studio, through the session proxy with the person's own pw
// sign-in on that machine, and runs it. The token goes to curl on its
// input (-H @-), never on a command line there. url is the Studio's MCP
// endpoint, as bridgeURL gives it. The line is one sh -c in single quotes
// (remote.Sh), so it pastes into csh and tcsh as into bash or zsh, and
// what it fetches runs only when the fetch worked.
//
// What fails before the setup arrives is said in plain words on stderr
// (mcpwhy.go): pw or curl missing, pw not signed in, the machine unable to
// open a secure connection to the Studio's host, and the Studio's own
// refusals. host is this deployment's platform host, for pw auth.
func bridgeFetch(url, machine, host string) string {
	at := strings.TrimSuffix(url, "/api/mcp") + bridgeScriptPath
	if pwcode.IsRouteID(machine) {
		at += bridgeMachineParam + machine
	}
	return remote.Sh(bridgeFetchScript, at, firstNonEmpty(host, "<your ACTIVATE host>"))
}

// bridgeFetchScript is bridgeFetch's script: $1 the setup's address, $2
// the platform host. It is one line with no ! in it, which pastes into
// csh and tcsh as into bash or zsh.
var bridgeFetchScript = strings.Join([]string{
	pickCurl,
	`t=$(pw auth token --print|tail -n1);r="Run pw auth $2, then this again."`,
	`[ -n "$t" ]||{ echo "studio: ` + fetchNoSignIn + `">&2;exit 1;}`,
	`f=$(mktemp)||exit 1;s=$(echo "Authorization: Bearer $t"|$cu -s -o "$f" -w %{http_code} -H @- "$1");x=$?;h=${1#*://};h=${h%%/*}`,
	`case $x:$s in 0:200)sh "$f";x=$?;rm -f "$f";exit $x;;` + fetchCase + `esac;rm -f "$f"`,
	// A curl that failed is named with its TLS library (curl -V's fifth
	// word), and so is a curl first on the PATH it passed over, or that
	// there is no system curl.
	`case $x in 0|127);;*)o=$(command -v curl);u=$(command -v $cu);w="$w Used $u, $($cu -V|head -n1|cut -d" " -f5)";[ $cu = curl ]&&w="$w, no /usr/bin/curl";[ -z "$o" ]||[ $o = $u ]||w="$w, not $o first on the PATH";w="$w.";;esac`,
	`echo "studio: $w">&2;exit 1`,
}, ";")

// bridgeScript is GET /api/mcp/bridge/setup.sh?machine=: bridgePaste for
// the person whose pw sign-in fetched it, to run once on that machine. It
// holds no key, and only a request through the session proxy gets it.
func (m *Module) bridgeScript(w http.ResponseWriter, r *http.Request) error {
	if bridgeCrossSite(r) {
		return pwErr(403, "Fetch this from a terminal, with your pw sign-in.")
	}
	url, why := m.bridgeReach(r)
	if why != "" {
		// Plain text: the paste command prints it as it is.
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(409)
		_, err := io.WriteString(w, why)
		return err
	}
	if toolsEntry(url) == relayEntry {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(409)
		_, err := io.WriteString(w, "This Studio adds its tools to your machines itself. Use Add in its machine menu.")
		return err
	}
	machine := r.URL.Query().Get("machine")
	if machine != "" && !pwcode.IsRouteID(machine) {
		return pwErr(400, "machine: one of your machines")
	}
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, err := io.WriteString(w, "command -v pw >/dev/null 2>&1 || { echo \"studio: "+whyNoPW+"\" >&2; exit 1; }\n"+
		setupCurlCheck+" || { echo \"studio: "+whyNoCurl+"\" >&2; exit 1; }\n"+
		bridgePaste(url, machine)+" && echo \"piko here has this Studio's tools from its next session.\"\n")
	return err
}

// setupCurlCheck is the setup script's test that a curl is there.
var setupCurlCheck = "[ -x /usr/bin/curl ] || command -v curl >/dev/null 2>&1"

// bridgeUnpaste is the command that takes bridgePaste's entry out again.
const bridgeUnpaste = "pw code mcp remove --scope user " + studioMCPName

// bridgeQuote is s in single quotes for a POSIX shell.
func bridgeQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// bridgeTry sends one tools/list through the shim, as a session would.
const bridgeTry = `printf '%s\n' "$1" | sh -c "$2" ` + bridgeShimName + ` "$3" "$4" "$5"`

// bridgeName is a machine or owner name pw ssh takes as it is.
var bridgeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// bridgeRunner runs argv on site with key (remote.Pool.Run; a test seam).
type bridgeRunner func(ctx context.Context, site, key string, argv []string, timeout time.Duration) (remote.Result, error)

// bridgeMach is one of the viewer's machines as the platform lists it to
// them: what pw ssh needs to name it, and whether its pw code daemon
// attaches a server to a live session (sessionMCPAttach).
type bridgeMach struct {
	ID, Kind, Name, Owner string
	// Status is the machine's state in the platform's pw code listing, the
	// one the Code page shows: connected when it is on and its pw code
	// answers ACTIVATE.
	Status string
	Attach bool
	// Create: its pw code takes the Studio's tools in the request that makes
	// a session (sessionMCPCreate, asked for of ACTIVATE).
	Create bool
}

// gives: a session started on it from here is given the Studio's tools as
// it starts, with nothing set up on the machine.
func (b bridgeMach) gives() bool { return b.Attach || b.Create }

func machOf(o *jsonv.Object) bridgeMach {
	attach, _ := jsonv.Path(o, "sessionMCPAttach").(bool)
	create, _ := jsonv.Path(o, "sessionMCPCreate").(bool)
	return bridgeMach{ID: jsonv.String(jsonv.Path(o, "id")), Kind: jsonv.String(jsonv.Path(o, "kind")),
		Name: jsonv.String(jsonv.Path(o, "name")), Owner: jsonv.String(jsonv.Path(o, "owner")),
		Status: jsonv.String(jsonv.Path(o, "status")), Attach: attach, Create: create}
}

// bridgeOnline is whether mach is online as the Code page says it is: on,
// with its pw code connected to ACTIVATE. The Studio neither offers its
// tools on a machine that is not, nor opens pw ssh to one to add them.
func bridgeOnline(mach bridgeMach) error {
	switch {
	case mach.Status == "connected":
		return nil
	case mach.Kind == machineWorkspace && mach.Status == "starting":
		return pwErr(409, "Your user workspace is starting. Add the tools once it is on.")
	case mach.Kind == machineWorkspace:
		return pwErr(409, "Your user workspace is not running. Start it, then add the tools.")
	}
	return pwErr(409, firstNonEmpty(mach.Name, mach.ID)+" is not connected. Start it, then add the tools.")
}

// machineWorkspace is the kind, and the id, the platform's pw code listing
// gives the viewer's own user workspace, and the name pw ssh knows it by.
const machineWorkspace = "workspace"

// bridgeMachineFn is the viewer's machine as the platform lists it to them
// (a test seam).
type bridgeMachineFn func(r *http.Request, id string) (bridgeMach, error)

// bridgeMachinesFn is every machine the platform lists to the viewer (a
// test seam).
type bridgeMachinesFn func(r *http.Request) ([]bridgeMach, error)

// bridgeAttachFn attaches the Studio to one live session on machine,
// through the platform's relay as the viewer with key (a test seam).
type bridgeAttachFn func(r *http.Request, key, machine, session, url string) error

func (m *Module) bridgeRun() bridgeRunner {
	if m.bridgeRunFn != nil {
		return m.bridgeRunFn
	}
	return func(ctx context.Context, site, key string, argv []string, timeout time.Duration) (remote.Result, error) {
		pool, _ := libraries.SharedRemote(m.A)
		return pool.Run(ctx, site, key, argv, timeout)
	}
}

func (m *Module) bridgeMachine(r *http.Request, id string) (bridgeMach, error) {
	if m.bridgeMachineFn != nil {
		return m.bridgeMachineFn(r, id)
	}
	o, err := codesessions.PlatformMachine(r, m.pf, id)
	if err != nil {
		return bridgeMach{}, err
	}
	return machOf(o), nil
}

func (m *Module) bridgeMachines(r *http.Request) ([]bridgeMach, error) {
	if m.bridgeMachinesFn != nil {
		return m.bridgeMachinesFn(r)
	}
	// A resource whose host runs a pw code daemon of its own is that
	// daemon's machine, set up through the resource (codesessions.MergeTwins).
	machines, _, alias, err := codesessions.MergedListing(r, m.pf)
	if err != nil {
		return nil, err
	}
	m.twinPrefs(r, alias)
	out := make([]bridgeMach, 0, len(machines))
	for _, o := range machines {
		out = append(out, machOf(o))
	}
	return out, nil
}

// relayByHand is why the Studio has no way to mach for a relay: a machine
// it cannot reach by pw ssh has none, and no command there makes one.
func relayByHand(mach bridgeMach) string {
	name := firstNonEmpty(mach.Name, mach.ID)
	switch {
	case bridgeByHand(mach) == "":
		return ""
	case mach.Kind == "local":
		return name + " is a computer that connected itself to ACTIVATE. The Studio's tools go over pw ssh, which reaches your clusters and your workspace, so a session on " + name + " does not have them. Start it on one of those."
	}
	return "The Studio's tools go over pw ssh, which does not reach " + name + ", so a session there does not have them. Start it on one of your clusters or your workspace."
}

// bridgeCheck is whether the viewer may have the Studio set up pw code on
// mach, and their own ACTIVATE credential to do it with: never the
// Studio's account, and only on a machine of theirs (an existing cluster
// they log in to, though an administrator shared it with them).
func (m *Module) bridgeCheck(r *http.Request, mach bridgeMach) (key string, err error) {
	name := firstNonEmpty(mach.Name, mach.ID)
	if u := user(r); m.A.Cfg.AuthEnabled() && (u == nil || u.Username == "") {
		return "", pwErr(401, "Sign in to set up piko.")
	}
	why := bridgeByHand(mach)
	if m.relayOnly(r) {
		why = relayByHand(mach)
	}
	if why != "" {
		return "", pwErr(409, why)
	}
	if mach.Kind != "existing" {
		// (With sign-in off, ACTIVATE may not say who the owner is: pw ssh
		// as them is what holds then.)
		me := m.toolsName(r)
		if (me != "" || m.A.Cfg.AuthEnabled()) && !strings.EqualFold(mach.Owner, me) {
			return "", pwErr(403, name+" is "+firstNonEmpty(mach.Owner, "someone else")+"'s, not yours: only its owner sets up piko there.")
		}
	}
	key = m.toolsKey(r)
	if key == "" {
		return "", pwErr(409, "The Studio reaches "+name+" with your own ACTIVATE sign-in, and has none for you: sign in with ACTIVATE under Settings, Accounts, or do it yourself.")
	}
	return key, nil
}

// bridgeByHand is why the Studio has no pw ssh to mach, whoever asks: the
// person adds the tools there with a command (bridgePaste) instead.
func bridgeByHand(mach bridgeMach) string {
	name := firstNonEmpty(mach.Name, mach.ID)
	switch {
	case mach.Kind == "local":
		return name + " is a computer that connected itself to ACTIVATE, and the Studio cannot open a terminal on it: do it yourself in a terminal there."
	case mach.Kind == machineWorkspace:
		// pw ssh names the viewer's own workspace by the word alone, and
		// the platform lists only the viewer's own (bridgeCheck holds the
		// owner to them).
		if mach.ID != machineWorkspace {
			return "The Studio cannot name " + name + " to pw ssh: do it yourself in a terminal there."
		}
		return ""
	case mach.Kind != "cloud" && mach.Kind != "instance" && mach.Kind != "existing":
		return "The Studio does not know how to reach " + name + " (an ACTIVATE machine of kind " + firstNonEmpty(mach.Kind, "unknown") + "): do it yourself in a terminal there."
	case mach.Name == "" || !bridgeName.MatchString(mach.Name) || mach.Owner != "" && !bridgeName.MatchString(mach.Owner):
		return "The Studio cannot name " + name + " to pw ssh: do it yourself in a terminal there."
	}
	return ""
}

// bridgeSite is the pw ssh site of the viewer's machine mach, and their own
// ACTIVATE credential. A resource's is always pw://<owner>/<name> (pw ssh
// finds no cluster by its bare name): an existing cluster's owner is the
// one the pw code listing gives; where it gives none, the one the viewer's
// own cluster listing gives for that name; and only then the viewer. The
// viewer's user workspace is the word workspace, which pw ssh takes for the
// workspace of the key's own user (pw://<owner>/workspace would be a
// cluster of that name), so with their key it can be no one else's.
func (m *Module) bridgeSite(r *http.Request, mach bridgeMach) (site, key string, err error) {
	key, err = m.bridgeCheck(r, mach)
	if err != nil {
		return "", "", err
	}
	if err := bridgeOnline(mach); err != nil {
		return "", "", err
	}
	if mach.Kind == machineWorkspace {
		return machineWorkspace, key, nil
	}
	owner := mach.Owner
	if owner == "" {
		if owner, err = m.bridgeOwner(r, key, mach.Name); err != nil {
			return "", "", err
		}
	}
	return "pw://" + owner + "/" + mach.Name, key, nil
}

// bridgeCluster is one cluster in the viewer's ACTIVATE cluster listing
// (/api/clusters): its owner is User, or the owner in its pw:// URI.
type bridgeCluster struct {
	Name, Type, User, URI string
}

// bridgeClustersFn is the clusters the platform lists to the viewer, asked
// with their own key (a test seam).
type bridgeClustersFn func(r *http.Request, key string) ([]bridgeCluster, error)

func (m *Module) bridgeClusters() bridgeClustersFn {
	if m.bridgeClustersFn != nil {
		return m.bridgeClustersFn
	}
	return func(r *http.Request, key string) ([]bridgeCluster, error) {
		res := m.pf.APIFetch(r.Context(), "/api/clusters", key, 30*time.Second)
		if res == nil || !res.OK {
			status := 0
			if res != nil {
				status = res.Status
			}
			return nil, fmt.Errorf("ACTIVATE did not list your clusters (HTTP %d)", status)
		}
		var raw []struct {
			Name string  `json:"name"`
			Type *string `json:"type"`
			User *string `json:"user"`
			URI  string  `json:"uri"`
		}
		if err := json.Unmarshal(res.Raw, &raw); err != nil {
			return nil, fmt.Errorf("ACTIVATE's cluster listing was not one: %w", err)
		}
		out := make([]bridgeCluster, 0, len(raw))
		for _, c := range raw {
			out = append(out, bridgeCluster{Name: c.Name, Type: deref(c.Type), User: deref(c.User), URI: c.URI})
		}
		return out, nil
	}
}

// bridgeOwner is the owner of the existing cluster named name, as the
// viewer's own cluster listing gives it: the one cluster of that name, or,
// where there is none or the listing cannot be read, the viewer. Two or
// more of that name are not guessed between.
func (m *Module) bridgeOwner(r *http.Request, key, name string) (string, error) {
	me := m.toolsName(r)
	cs, err := m.bridgeClusters()(r, key)
	if err != nil && me == "" {
		return "", pwErr(502, "ACTIVATE did not list your clusters, so the Studio does not know whose "+name+" is. Try again in a moment.")
	}
	if err != nil {
		m.A.Log.Warn("mcp setup: the owner of an existing cluster is taken to be the viewer", "machine", name, "err", err.Error())
		return me, nil
	}
	var owners []string
	for _, c := range cs {
		if c.Name != name || c.Type != "" && c.Type != "existing" {
			continue
		}
		o := c.User
		if o == "" {
			if rest, ok := strings.CutPrefix(c.URI, "pw://"); ok {
				if who, n, ok := strings.Cut(rest, "/"); ok && n == name {
					o = who
				}
			}
		}
		if o != "" && bridgeName.MatchString(o) && !slices.Contains(owners, o) {
			owners = append(owners, o)
		}
	}
	switch len(owners) {
	case 0:
		if me == "" {
			return "", pwErr(409, "ACTIVATE does not list a cluster named "+name+" to you.")
		}
		return me, nil
	case 1:
		return owners[0], nil
	}
	sites := make([]string, len(owners))
	for i, o := range owners {
		sites[i] = "pw://" + o + "/" + name
	}
	return "", pwErr(409, "ACTIVATE lists more than one cluster named "+name+" to you ("+strings.Join(sites, ", ")+"), and the Studio does not guess which one this is: do it yourself in a terminal there.")
}

// bridgeChat is the viewer's own relayed chat id and its machine.
func (m *Module) bridgeChat(r *http.Request, id string) (*conversations.PWCodeLink, bridgeMach, error) {
	c, err := m.ownPWChat(r, id)
	if err != nil {
		return nil, bridgeMach{}, err
	}
	if c.PWCode == nil || !c.PWCode.Relay || c.PWCode.Machine == "" {
		return nil, bridgeMach{}, pwErr(409, "This chat's session is one the Studio reaches itself, and it has the Studio's tools already.")
	}
	mach, err := m.bridgeListed(r, c.PWCode.Machine, c.PWCode.MachineName)
	return c.PWCode, mach, err
}

// bridgeListed is machine id as the platform lists it to the viewer.
func (m *Module) bridgeListed(r *http.Request, id, name string) (bridgeMach, error) {
	if m.toolsKey(r) == "" {
		return bridgeMach{ID: id, Name: name}, pwErr(409, "The Studio reaches "+firstNonEmpty(name, id)+" with your own ACTIVATE sign-in, and has none for you: sign in with ACTIVATE under Settings, Accounts, or do it yourself.")
	}
	mach, err := m.bridgeMachine(r, id)
	if err != nil {
		return bridgeMach{ID: id, Name: name}, pwErr(409, "ACTIVATE did not list "+firstNonEmpty(name, id)+" as one of your machines ("+apiMessage(err)+").")
	}
	return mach, nil
}

// bridgeOfferT is what the Studio says of its tools on a machine for the
// viewer: set (pw code there has this Studio, as the Studio last found
// it), declined (they said not to add it there), offer, command (the
// Studio cannot reach it, and the person can with a command), or
// unavailable, with why.
type bridgeOfferT struct {
	State     string `json:"state"`
	Machine   string `json:"machine"`
	MachineID string `json:"machineId"`
	Why       string `json:"why,omitempty"`
	// Available is whether the Studio can set it up there (the card).
	Available bool `json:"available"`
	// Allows is the tools pw code there would run without asking.
	Allows []string `json:"allows,omitempty"`
	// Attach: the machine takes the Studio's tools into a session as it
	// starts, so one started from here has them without a setup.
	Attach bool `json:"attach,omitempty"`
	// Chosen: the person has said to add them there, so a session started
	// there adds them with no question.
	Chosen bool `json:"chosen,omitempty"`
	// Held: what kept the Studio from adding them as a session started
	// there; it does not try again until the person says to.
	Held string `json:"held,omitempty"`
	// Reach is whether the machine reached the Studio's address over
	// HTTPS when last asked (mcpreach.go); absent when not asked lately.
	Reach *bridgeReachT `json:"reach,omitempty"`
	// Relay: the tools there come over a connection the Studio opens
	// (toolsrelay.go); RelayDown is why it is not up now.
	Relay     bool   `json:"relay,omitempty"`
	RelayDown string `json:"relayDown,omitempty"`
	// Command adds the tools in a terminal on a machine the Studio does not
	// reach, and Uncommand takes them out.
	Command   string `json:"command,omitempty"`
	Uncommand string `json:"uncommand,omitempty"`
}

func (m *Module) bridgeOffer(r *http.Request, mach bridgeMach) bridgeOfferT {
	o := bridgeOfferT{Machine: firstNonEmpty(mach.Name, mach.ID), MachineID: mach.ID}
	url, why := m.bridgeReach(r)
	if why != "" {
		o.State, o.Why = "unavailable", why
		return o
	}
	who, only := m.toolsWho(r), toolsEntry(url) == relayEntry
	p := m.bridgePrefs().get(who, mach.ID)
	set := p.URL != "" && p.URL == url
	o.Relay = only || set && p.Relay
	if o.Relay && set {
		if t := m.toolsRelayOf(who, mach.ID); t != nil {
			if state, why := t.said(); state == "down" {
				o.RelayDown = firstNonEmpty(why, "its connection dropped")
			}
		}
	}
	if a, ok := m.bridgeReaches().kept(who, mach.ID, url); ok && !o.Relay {
		o.Reach = &a
	}
	o.Attach = mach.gives() && !only && m.toolsKey(r) != ""
	o.Chosen, o.Held = p.Add, p.Held
	if _, err := m.bridgeCheck(r, mach); err != nil {
		why = apiMessage(err)
	}
	if why != "" && !o.Attach {
		o.State, o.Why = "unavailable", why
		if only || bridgeByHand(mach) == "" || m.toolsWho(r) == "" || m.toolsKey(r) == "" {
			return o
		}
		o.State, o.Command, o.Uncommand = "command", bridgeFetch(url, mach.ID, m.authHost()), bridgeUnpaste
		if set {
			o.State = "set"
		}
		return o
	}
	if set {
		// Set up already: so it stays while the machine is off, though it
		// is not checked again until it is on.
		o.State, o.Available, o.Allows = "set", why == "" && bridgeOnline(mach) == nil, m.bridgeAllows(r)
		if why != "" && !only && bridgeByHand(mach) != "" {
			o.Command, o.Uncommand = bridgeFetch(url, mach.ID, m.authHost()), bridgeUnpaste
		}
		return o
	}
	// Offered, declined or not, only on a machine that is on with its pw
	// code connected: one that comes on later is offered then.
	if err := bridgeOnline(mach); err != nil {
		o.State, o.Why = "unavailable", apiMessage(err)
		return o
	}
	o.Available, o.Allows = why == "", m.bridgeAllows(r)
	switch {
	case p.Declined:
		o.State = "declined"
	default:
		o.State = "offer"
	}
	return o
}

// bridgeSetupOffer is the card's offer for chat id.
func (m *Module) bridgeSetupOffer(r *http.Request, id string) bridgeOfferT {
	_, mach, err := m.bridgeChat(r, id)
	if err != nil {
		return bridgeOfferT{State: "unavailable", Why: apiMessage(err), Machine: firstNonEmpty(mach.Name, mach.ID), MachineID: mach.ID}
	}
	return m.bridgeOffer(r, mach)
}

// bridgeCrossSite is a request sent by a page of another site: a browser
// names the page's origin on every POST, so one that is not the Studio's
// does not open a terminal on someone's machine.
func bridgeCrossSite(r *http.Request) bool {
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		return true
	}
	return r.Header.Get("Origin") != "" && !sessions.SameOrigin(r)
}

// bridgeEntry is how the person's pw code settings hold the studio entry.
type bridgeEntry struct {
	Config struct {
		Type    string            `json:"type"`
		Command string            `json:"command"`
		Args    []string          `json:"args"`
		URL     string            `json:"url"`
		Headers map[string]string `json:"headers"`
	} `json:"config"`
}

// target is where the entry sends the Studio's tools, and whether the
// Studio wrote it (the shim, with the shim as it is now).
func (e *bridgeEntry) target() (url string, ours, current bool) {
	c := e.Config
	if c.Command == "sh" && len(c.Args) >= 6 && c.Args[0] == "-c" && c.Args[2] == bridgeShimName && strings.HasPrefix(c.Args[3], relayScheme) && c.Args[5] != "" {
		// Over a relay, with the Studio's address beside it.
		return c.Args[5], true, strings.TrimRight(c.Args[1], "\n") == strings.TrimRight(bridgeShim, "\n")
	}
	if c.Command == "sh" && len(c.Args) >= 4 && c.Args[0] == "-c" && c.Args[2] == bridgeShimName {
		at, _, _ := strings.Cut(c.Args[3], bridgeMachineParam)
		// An entry made through the session loop has lost the shim's
		// final newline.
		return at, true, strings.TrimRight(c.Args[1], "\n") == strings.TrimRight(bridgeShim, "\n")
	}
	if c.URL != "" {
		return c.URL, false, false
	}
	return strings.TrimSpace(c.Command + " " + strings.Join(c.Args, " ")), false, false
}

// entryFor is the address of an entry as the person is told it: one of a
// relay names no place they know.
func entryFor(at string) string {
	if strings.HasPrefix(at, relayScheme) {
		return "another Studio"
	}
	return at
}

// relay is the address of the relay the entry's tools come over, "" for
// one that reaches the Studio over HTTPS.
func (e *bridgeEntry) relay() string {
	if a := e.Config.Args; e.Config.Command == "sh" && len(a) >= 4 && a[2] == bridgeShimName && strings.HasPrefix(a[3], relayScheme) {
		return a[3]
	}
	return ""
}

// bridgeLooked is what bridgeLook found on the machine.
type bridgeLooked struct {
	pw, who string
	// whoErr is what pw auth whoami said when it failed.
	whoErr string
	curl   bool
	entry  *bridgeEntry
}

func parseBridgeLook(out string) bridgeLooked {
	var l bridgeLooked
	for _, line := range strings.Split(out, "\n") {
		k, v, _ := strings.Cut(strings.TrimRight(line, "\r"), "=")
		switch k {
		case "pw":
			l.pw = v
		case "curl":
			l.curl = v == "1"
		case "who":
			l.who = strings.TrimSpace(v)
		case "whoerr":
			l.whoErr = strings.TrimSpace(v)
		case "entry":
			var e bridgeEntry
			if strings.TrimSpace(v) != "" && json.Unmarshal([]byte(v), &e) == nil {
				l.entry = &e
			}
		}
	}
	return l
}

// bridgeSetup is POST /api/mcp/bridge/setup {conversationId | machineId,
// replace}: the Studio adds itself to pw code on the machine, as the
// person, tries the entry, and, for a chat whose machine attaches servers
// to a live session, gives the session in front of them the tools too. An
// entry for another Studio is replaced only when the person said to
// (replace); one for this Studio is left as it is.
func (m *Module) bridgeSetup(w http.ResponseWriter, r *http.Request) error {
	if bridgeCrossSite(r) {
		return pwErr(403, "Set up piko from this Studio's own pages.")
	}
	rb, err := reqbody.Read(r)
	if err != nil {
		return err
	}
	replace, _ := rb.Get("replace").(bool)
	url, why := m.bridgeReach(r)
	if why != "" {
		return pwErr(409, why)
	}
	var link *conversations.PWCodeLink
	var mach bridgeMach
	if id := rb.Str("conversationId"); id != "" {
		link, mach, err = m.bridgeChat(r, id)
	} else {
		mach, err = m.bridgeListed(r, rb.Str("machineId"), "")
	}
	if err != nil {
		return err
	}
	site, key, err := m.bridgeSite(r, mach)
	if err != nil {
		return err
	}
	who := m.toolsWho(r)
	// What it sets up is kept there: not while that cannot be read.
	if err := m.bridgePrefs().readable(); err != nil {
		return err
	}
	release, err := m.bridgeClaim(r)
	if err != nil {
		return err
	}
	defer release()

	// A machine the Studio set up, or found set up, for this Studio is not
	// opened again unless the person asks to check it.
	check, _ := rb.Get("check").(bool)
	var out map[string]any
	if p := m.bridgePrefs().get(who, mach.ID); p.URL == url && !p.Relay && !check && !replace {
		out = map[string]any{"done": true, "changed": false, "already": true, "machine": firstNonEmpty(mach.Name, mach.ID),
			"tools": len(m.personTools(r, m.personCtx(r))), "worked": true, "why": ""}
	} else {
		out, err = m.bridgeInstall(r, site, key, mach, url, replace)
	}
	if err != nil || out["ask"] == true {
		if err != nil {
			return err
		}
		return reqbody.OK(w, out)
	}
	if out["worked"] == true {
		m.bridgePrefs().set(who, mach.ID, setPref(out, url, site, mach))
	}
	// The session in front of them: pw code reads its servers when a
	// session starts, and a daemon that attaches one to a live session
	// (sessionMCPAttach) takes this Studio's at once.
	live := "next"
	if link != nil && link.Session != "" && mach.Attach && out["worked"] == true {
		if err := m.bridgeAttach()(r, key, mach.ID, link.Session, url); err != nil {
			m.A.Log.Warn("mcp setup: the session in front could not take the Studio's tools", "machine", mach.Name, "err", err.Error())
			out["liveWhy"] = firstLine(apiMessage(err), 300)
		} else {
			live = "now"
		}
	}
	out["live"] = live
	return reqbody.OK(w, out)
}

// bridgeClaim is the one setup or removal a person runs at a time; the
// answer ends it.
func (m *Module) bridgeClaim(r *http.Request) (func(), error) {
	who := m.toolsWho(r)
	m.bridgeMu.Lock()
	defer m.bridgeMu.Unlock()
	if m.bridgeBusy == nil {
		m.bridgeBusy = map[string]bool{}
	}
	if m.bridgeBusy[who] {
		return nil, pwErr(409, "The Studio is already setting up piko for you; wait for it to finish.")
	}
	m.bridgeBusy[who] = true
	return func() { m.bridgeMu.Lock(); delete(m.bridgeBusy, who); m.bridgeMu.Unlock() }, nil
}

func bridgeUnreached(machine, site string, err error) error {
	return pwErr(502, "The Studio could not reach "+machine+" with pw ssh as you, at "+site+" ("+firstLine(apiMessage(err), 300)+"). Do it yourself in a terminal there.")
}

// bridgeLookAt is bridgeLook's answer from the machine, for the entry of
// the Studio at url.
func (m *Module) bridgeLookAt(r *http.Request, site, key, machine, url string) (bridgeLooked, error) {
	res, err := m.bridgeRun()(r.Context(), site, key, []string{"sh", "-c", bridgeLook, "studio-look", toolsEntry(url)}, 90*time.Second)
	if err != nil {
		return bridgeLooked{}, bridgeUnreached(machine, site, err)
	}
	return parseBridgeLook(res.Stdout), nil
}

// bridgeInstall looks at pw code on the machine, adds the entry where it is
// missing or out of date, and tries it.
func (m *Module) bridgeInstall(r *http.Request, site, key string, mach bridgeMach, url string, replace bool) (map[string]any, error) {
	run := m.bridgeRun()
	ctx := r.Context()
	machine := firstNonEmpty(mach.Name, mach.ID)
	who := m.toolsWho(r)
	look, err := m.bridgeLookAt(r, site, key, machine, url)
	if err != nil {
		return nil, err
	}
	entry, only := toolsEntry(url), toolsEntry(url) == relayEntry
	// relay is the address of the relay the tools come over, "" over HTTPS.
	relay := ""
	if only {
		relay = url
	}
	me := m.toolsName(r)
	switch {
	case look.pw == "":
		return nil, pwErr(409, "pw is not installed on "+machine+" for your account, or not on the PATH there, and the Studio's tools need its sign-in. Install the pw CLI there, then press Set up for me again.")
	case only:
		// A relay needs no curl there, and no sign-in of pw's.
	case !look.curl:
		return nil, pwErr(409, "curl is not installed on "+machine+", and the Studio's tools are reached with it. Install curl there, then press Set up for me again.")
	case look.who == "":
		_, expired := pwcode.SignInFailure(look.whoErr)
		expired = expired || strings.Contains(strings.ToLower(look.whoErr), "expired")
		return nil, pwErr(409, pwcode.SignInMessageThen(machine, m.authHost(), expired, "Press Set up for me again."))
	case !strings.EqualFold(look.who, me):
		return nil, pwErr(409, "pw on "+machine+" is signed in as "+look.who+", not as you ("+me+"), and the Studio's tools there use its sign-in. In a terminal there, run pw auth "+firstNonEmpty(m.authHost(), "with your ACTIVATE host")+" as yourself, then press Set up for me again.")
	}
	// The machine must reach the Studio's address over HTTPS, as the
	// entry does, before anything is written there; where it does not, the
	// tools go over a relay.
	if !only {
		a, err := m.bridgeReachOn(ctx, site, key, who, mach, url)
		if err != nil {
			return nil, err
		}
		if !a.OK {
			relay = m.relayAddress(r)
			if up, why := m.toolsRelayTry(r, site, key, mach, relay); !up {
				return nil, pwErr(409, machine+" cannot reach this Studio: "+strings.TrimSuffix(a.Why, ".")+". Nor could the Studio carry its tools there over pw ssh: "+why)
			}
		}
	} else if up, why := m.toolsRelayTry(r, site, key, mach, relay); !up {
		return nil, pwErr(502, "The Studio could not open its connection to "+machine+" for the tools: "+strings.TrimSuffix(why, ".")+".")
	}
	if relay == "" {
		m.toolsRelayDrop(who, mach.ID)
	}
	changed, replaced := false, ""
	if e := look.entry; e != nil {
		at, ours, current := e.target()
		if at == url && ours && e.relay() != relay {
			current = false
		}
		switch {
		case at == url && (current || !ours && relay == ""):
			// This Studio's already: the Studio's own form, or one added by hand.
		case at == url:
			changed = true
		case !replace:
			return map[string]any{"done": false, "ask": true, "machine": machine, "current": at,
				"why": "piko on " + machine + " already has a " + entry + " entry, for " + entryFor(at) + ". Replace it with this Studio's?"}, nil
		default:
			changed, replaced = true, at
		}
	} else {
		changed = true
	}
	if changed {
		add := []string{look.pw, "code", "mcp", "add", "--scope", "user", "--force", entry, "--", "sh", "-c", bridgeShim, bridgeShimName, firstNonEmpty(relay, url), look.pw}
		if relay != "" && !only {
			add = append(add, url)
		}
		res, err := run(ctx, site, key, add, 90*time.Second)
		if err != nil {
			return nil, bridgeUnreached(machine, site, err)
		}
		if res.Code != 0 {
			return nil, pwErr(502, "piko on "+machine+" did not take the entry: "+firstLine(strings.TrimSpace(res.Stderr+" "+res.Stdout), 300))
		}
		m.A.Log.Info("mcp setup: the Studio's tools added to piko", "user", who, "machine", machine, "replaced", replaced != "")
	}
	// The tools that only read run there without asking (mcpallow.go). A
	// machine whose settings cannot take that still gets the entry.
	allows := m.bridgeAllows(r)
	added, allowWhy := bridgeRulesRun(ctx, run, site, key, "add", machineRules(entry, allows))
	if added > 0 {
		m.A.Log.Info("mcp setup: the Studio's tools that read are allowed in piko", "user", who, "machine", machine, "rules", added)
	}
	// Try it as a session there would: one tools/list through the shim,
	// which the Studio records as this person's when it arrives.
	start := time.Now()
	tries := []string{"sh", "-c", bridgeTry, "studio-try", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, bridgeShim, firstNonEmpty(relay, url), look.pw}
	tools, why := 0, ""
	if res, err := run(ctx, site, key, tries, 90*time.Second); err != nil {
		why = "The Studio could not try it on " + machine + ": " + firstLine(apiMessage(err), 300)
	} else {
		var answer struct {
			Result struct {
				Tools []json.RawMessage `json:"tools"`
			} `json:"result"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal([]byte(strings.TrimSpace(res.Stdout)), &answer)
		tools = len(answer.Result.Tools)
		m.bridgeMu.Lock()
		v, ok := m.bridgeVisits[who]
		m.bridgeMu.Unlock()
		seen := ok && !v.At.Before(start.Add(-time.Second))
		switch {
		case answer.Error != nil:
			why = answer.Error.Message
		case tools == 0 || !seen:
			why = "The entry is there, but trying it on " + machine + " did not reach this Studio as you."
		}
	}
	return map[string]any{"done": true, "changed": changed, "replaced": replaced != "", "machine": machine,
		"tools": tools, "worked": why == "", "why": why, "allows": allows, "allowed": added, "allowWhy": allowWhy, "relay": relay != ""}, nil
}

// toolsRelayTry opens the viewer's relay to mach and is whether it came up,
// and why not. It closes one that did not.
func (m *Module) toolsRelayTry(r *http.Request, site, key string, mach bridgeMach, address string) (bool, string) {
	if _, err := m.toolsRelayPin(key); err != nil && m.toolsRelaySpawnFn == nil {
		return false, apiMessage(err)
	}
	t := m.toolsRelayHold(r, mach.ID, mach.Name, site, address)
	if t == nil {
		return false, "it could not keep an id of its own"
	}
	up, why := t.live(r.Context(), 30*time.Second)
	if !up && !m.bridgePrefs().get(m.toolsWho(r), mach.ID).Relay {
		m.toolsRelayDrop(m.toolsWho(r), mach.ID)
	}
	return up, why
}

// setPref is what is kept of a machine set up at url, as bridgeInstall
// answered (out).
func setPref(out map[string]any, url, site string, mach bridgeMach) bridgePref {
	p := bridgePref{URL: url, Add: true}
	if out["relay"] == true {
		p.Relay, p.Site, p.Name = true, site, mach.Name
	}
	return p
}

// bridgeAttach is the live attach: POST /api/code/machines/{machine}/
// sessions/{id}/mcp through the platform as the viewer, asking the
// machine to send the Studio its own platform credential (platformAuth),
// which the session proxy takes off before the request reaches the Studio.
func (m *Module) bridgeAttach() bridgeAttachFn {
	if m.bridgeAttachFn != nil {
		return m.bridgeAttachFn
	}
	return func(r *http.Request, key, machine, session, url string) error {
		origin := strings.TrimRight(m.pf.Origin(), "/")
		if origin == "" {
			return pwErr(409, "This Studio is not connected to an ACTIVATE platform.")
		}
		body, _ := json.Marshal(map[string]any{"name": studioMCPName, "url": url, "platformAuth": true})
		req, err := http.NewRequestWithContext(r.Context(), http.MethodPost,
			origin+"/api/code/machines/"+platform.EncodeURIComponent(machine)+"/sessions/"+platform.EncodeURIComponent(session)+"/mcp", bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		res, err := platform.HTTPClient.Do(req)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode/100 != 2 {
			b, _ := io.ReadAll(io.LimitReader(res.Body, 2000))
			var e struct {
				Detail, Message string
			}
			_ = json.Unmarshal(b, &e)
			return pwErr(res.StatusCode, firstNonEmpty(e.Detail, e.Message, "ACTIVATE answered "+res.Status))
		}
		return nil
	}
}

// bridgeChoose keeps whether the person wants the Studio's tools on machine.
func (m *Module) bridgeChoose(who, machine string, add bool) error {
	if err := m.bridgePrefs().readable(); err != nil {
		return err
	}
	p := m.bridgePrefs().get(who, machine)
	if p.Add != add || p.Declined == add {
		p.Add, p.Declined, p.Held = add, !add, ""
		return m.bridgePrefs().set(who, machine, p)
	}
	return nil
}

// bridgeStartWait is the most a session's start waits for the Studio's
// tools to be added on its machine first.
const bridgeStartWait = 45 * time.Second

// bridgeAtStart adds the Studio's tools to pw code on mach before a session
// starts there, since pw code reads its servers as one starts. chose is the
// person's choice with this start, nil for the one they made before: with
// none, or where they said not to, nothing is done. Where the tools could
// not be added, why says so, and the session starts without them. What will
// not change by itself (another Studio's entry, pw signed in as someone
// else) is kept, so the next start does not wait for the same answer.
func (m *Module) bridgeAtStart(r *http.Request, mach bridgeMach, url string, chose *bool) (has bool, why string) {
	who := m.toolsWho(r)
	if chose != nil {
		// Not kept while the store cannot be read, where get says so.
		_ = m.bridgeChoose(who, mach.ID, *chose)
	}
	p := m.bridgePrefs().get(who, mach.ID)
	switch {
	case p.URL == url:
		return true, ""
	case p.Held == bridgeUnread:
		return false, p.Held
	case !p.Add || p.Declined:
		return false, ""
	case p.Held != "":
		return false, p.Held
	}
	if bridgeByHand(mach) != "" {
		return false, ""
	}
	ctx, cancel := context.WithTimeout(r.Context(), bridgeStartWait)
	defer cancel()
	// A request of its own: resolving the viewer writes to the request.
	r = r.WithContext(ctx)
	site, key, err := m.bridgeSite(r, mach)
	if err != nil {
		return false, apiMessage(err)
	}
	release, err := m.bridgeClaim(r)
	if err != nil {
		return false, apiMessage(err)
	}
	defer release()
	out, err := m.bridgeInstall(r, site, key, mach, url, false)
	var refused *apierr.Error
	switch {
	case errors.As(err, &refused) && refused.Status == http.StatusConflict:
		p.Held = apiMessage(err)
	case err != nil:
		why = apiMessage(err)
	case out["ask"] == true:
		at, _ := out["current"].(string)
		p.Held = "piko there has a " + toolsEntry(url) + " entry for " + entryFor(at) + ", which the Studio does not replace by itself."
	case out["worked"] != true:
		why, _ = out["why"].(string)
	default:
		p = setPref(out, url, site, mach)
	}
	if p.Held == "" && p.URL != url {
		m.A.Log.Warn("mcp setup: a session starts without the Studio's tools", "user", who, "machine", mach.Name, "why", why)
		return false, firstLine(why, 300)
	}
	m.bridgePrefs().set(who, mach.ID, p)
	return p.URL == url, firstLine(p.Held, 300)
}

// bridgeMachineSeen keeps that a machine's pw code has this Studio, when a
// session that starts there reaches the tools through an entry that names
// the machine (bridgePaste): how the Studio knows it of one it cannot open.
func (m *Module) bridgeMachineSeen(r *http.Request) {
	machine, who := r.URL.Query().Get("machine"), userID(r)
	if who == "" || relayGranted(r) || !pwcode.IsRouteID(machine) {
		return
	}
	url, why := m.bridgeReach(r)
	if why != "" {
		return
	}
	prefs := m.bridgePrefs()
	if p := prefs.get(who, machine); p.URL == url || p.URL == "" && prefs.count(who) >= bridgeMachinesMost {
		return
	}
	prefs.set(who, machine, bridgePref{URL: url, Add: true})
	// A session just started there from here is the one that reached them.
	for _, c := range m.Conv.List() {
		if l := c.PWCode; l != nil && l.Relay && l.Picked && !l.HasTools && l.Machine == machine && deref(c.Owner) == user(r).Username && m.bridgeJustMade(l) {
			m.changeLink(c, func(l *conversations.PWCodeLink) { l.HasTools, l.ToolsError = true, "" })
		}
	}
}

// bridgeJustMade is whether l's session was started within the last minutes.
func (m *Module) bridgeJustMade(l *conversations.PWCodeLink) bool {
	at, err := time.Parse(time.RFC3339, l.CreatedAt)
	return err == nil && time.Since(at) < 5*time.Minute
}

// bridgeMachinesMost is the most machines kept for one person.
const bridgeMachinesMost = 500

// bridgeDecline is POST /api/mcp/bridge/prefs {machineId, add | forget}:
// whether the person wants the Studio's tools added on that machine. Not
// wanting them there keeps the Studio from offering them again for it until
// they choose them; forget is neither, for a machine they took them out of.
func (m *Module) bridgeDecline(w http.ResponseWriter, r *http.Request) error {
	if bridgeCrossSite(r) {
		return pwErr(403, "Change this from this Studio's own pages.")
	}
	rb, err := reqbody.Read(r)
	if err != nil {
		return err
	}
	id := rb.Str("machineId")
	add, _ := rb.Get("add").(bool)
	who := m.toolsWho(r)
	if who == "" || id == "" || len(id) > 128 {
		return pwErr(400, "machineId: one of your machines")
	}
	if _, err := m.bridgeListed(r, id, ""); err != nil {
		return err
	}
	if forget, _ := rb.Get("forget").(bool); forget {
		// The person takes them out themselves, where the Studio cannot.
		if err := m.bridgePrefs().set(who, id, bridgePref{}); err != nil {
			return err
		}
		return reqbody.OK(w, reqbody.O("ok", true))
	}
	if err := m.bridgeChoose(who, id, add); err != nil {
		return err
	}
	return reqbody.OK(w, reqbody.O("ok", true))
}

// bridgeMachinesRoute is GET /api/mcp/bridge/machines: the Studio's tools
// on each of the viewer's machines (bridgeOffer), for the Code page.
func (m *Module) bridgeMachinesRoute(w http.ResponseWriter, r *http.Request) error {
	if _, why := m.bridgeReach(r); why != "" {
		return reqbody.OK(w, reqbody.O("available", false, "why", why, "machines", []any{}))
	}
	if m.toolsKey(r) == "" {
		return reqbody.OK(w, reqbody.O("available", false, "why", "Sign in with ACTIVATE under Settings, Accounts, so the Studio can reach your machines as you.", "machines", []any{}))
	}
	machines, err := m.bridgeMachines(r)
	if err != nil {
		return err
	}
	out := make([]bridgeOfferT, 0, len(machines))
	for _, mach := range machines {
		out = append(out, m.bridgeOffer(r, mach))
	}
	return reqbody.OK(w, reqbody.O("available", true, "machines", out))
}

// bridgePref is what the Studio keeps of one person's machine: the Studio
// URL pw code there was last found or set up to reach, whether they said to
// add the tools there or not to, and what kept the Studio from adding them.
type bridgePref struct {
	URL      string `json:"url,omitempty"`
	Add      bool   `json:"add,omitempty"`
	Declined bool   `json:"declined,omitempty"`
	Held     string `json:"held,omitempty"`
	At       string `json:"at,omitempty"`
	// Relay: the tools there come over a relay (toolsrelay.go), which the
	// Studio opens to Site, the machine's pw ssh site; Name is the
	// machine's name, and Used when a session there was last started or
	// went on from here.
	Relay bool   `json:"relay,omitempty"`
	Site  string `json:"site,omitempty"`
	Name  string `json:"name,omitempty"`
	Used  string `json:"used,omitempty"`
}

// bridgePrefStore keeps bridgePrefs per person and machine in
// INDEX_BASE/studio-tools-machines.json. Where it is there but cannot be
// read, or is not JSON, err is why: the choices in it, a machine the person
// said not to add the tools on among them, are not known, so the tools are
// added on none (get), nothing is written over it (set), and it is read
// again at the next try. A file not JSON is not moved aside, since a new
// one would lose those choices.
type bridgePrefStore struct {
	indexBase, file string
	mu              sync.Mutex
	all             map[string]map[string]bridgePref
	err             error
}

// bridgeUnread is a bridgePref's Held while the store cannot be read.
const bridgeUnread = "The Studio's record of where its tools are added on your machines could not be read, so they are not added on any machine until an administrator puts it right."

// bridgePrefsKind is what studio-tools-machines.json holds.
func bridgePrefsKind(b []byte) bool {
	var v map[string]map[string]bridgePref
	return json.Unmarshal(b, &v) == nil
}

func (m *Module) bridgePrefs() *bridgePrefStore {
	m.bridgeMu.Lock()
	defer m.bridgeMu.Unlock()
	if m.bridgePrefStore == nil {
		m.bridgePrefStore = &bridgePrefStore{indexBase: m.A.Cfg.IndexBase, file: filepath.Join(m.A.Cfg.IndexBase, "studio-tools-machines.json")}
	}
	return m.bridgePrefStore
}

// load reads the store once it reads (s.all), else keeps why in s.err.
// Held under s.mu.
func (s *bridgePrefStore) load() error {
	if s.all != nil {
		return nil
	}
	b, err := unread.Read(s.indexBase, s.file, true, bridgePrefsKind)
	if s.err = err; err != nil {
		return err
	}
	var all map[string]map[string]bridgePref
	if b != nil {
		_ = json.Unmarshal(b, &all)
	}
	if all == nil {
		// None, or a file holding null.
		all = map[string]map[string]bridgePref{}
	}
	s.all = all
	return nil
}

// readable is the refusal of a change on a machine that ends in a write,
// before it is made, while the store cannot be read.
func (s *bridgePrefStore) readable() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load()
}

// get is what is kept of user's machine: while the store cannot be read,
// declined, Held bridgeUnread.
func (s *bridgePrefStore) get(user, machine string) bridgePref {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.load() != nil {
		return bridgePref{Declined: true, Held: bridgeUnread}
	}
	return s.all[user][machine]
}

// count is how many of user's machines are kept: while the store cannot be
// read, as many as are kept at most, so none is added.
func (s *bridgePrefStore) count(user string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.load() != nil {
		return bridgeMachinesMost
	}
	return len(s.all[user])
}

// machines is a copy of what is kept of user's machines.
func (s *bridgePrefStore) machines(user string) map[string]bridgePref {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.load() != nil {
		return nil
	}
	return maps.Clone(s.all[user])
}

// used keeps that user's tools on machine were used now, at most once an
// hour.
func (s *bridgePrefStore) used(user, machine string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.load() != nil {
		return
	}
	p, ok := s.all[user][machine]
	if !ok {
		return
	}
	if at, err := time.Parse(time.RFC3339, p.Used); err == nil && time.Since(at) < time.Hour {
		return
	}
	p.Used = time.Now().UTC().Format(time.RFC3339)
	s.all[user][machine] = p
	s.save()
}

// set keeps p for user's machine, or answers why it cannot (load).
func (s *bridgePrefStore) set(user, machine string, p bridgePref) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.load(); err != nil {
		return err
	}
	if s.all[user] == nil {
		s.all[user] = map[string]bridgePref{}
	}
	p.At = time.Now().UTC().Format(time.RFC3339)
	s.all[user][machine] = p
	s.save()
	return nil
}

// save writes the store. Held under s.mu.
func (s *bridgePrefStore) save() {
	b, _ := json.MarshalIndent(s.all, "", "  ")
	tmp := s.file + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		_ = os.Rename(tmp, s.file)
	}
}
