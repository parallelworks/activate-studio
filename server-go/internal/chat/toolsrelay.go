package chat

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// The Studio's tools carried over pw ssh: the tools relay.
//
// A pw code session on another machine reaches a Studio behind ACTIVATE's
// session proxy over HTTPS (mcpbridge.go). A Studio on a person's own
// computer (the desktop app, sign-in off) has no address that machine can
// reach, and neither has one signed in to by OIDC; and a machine may reach
// no Studio over HTTPS. There the Studio holds a
//
//	pw ssh <machine> sh -c <toolsRelayScript> studio-relay <address> <boot>
//
// opened as the viewer, with the viewer's own ACTIVATE credential, and the
// entry in pw code there (bridgeShim, whose address is "relay:<id>") talks
// to it. So the machine opens no connection to the Studio, and holds no
// token or key for it: what comes over the relay is the viewer's because
// the Studio opened it as them.
//
// On the machine the relay keeps a directory of the account's own,
// ~/.local/state/studio-mcp/<host>-<cksum of the address>, mode 0700,
// holding a FIFO, in, mode 0600. A shim puts a message in q.<id> and <id>
// in the FIFO, and waits on a FIFO of its own, w.<id>; the relay takes the
// message (q.<id> becomes p.<id>, until it is answered) and writes "<id>
// <message>" to the Studio, and the Studio's "<id> <answer>" goes to
// a.<id>, with a wake-up on w.<id>. Only the account can open the
// directory, so on a machine where several people share one Linux account
// it does not tell them apart, as an entry in that account's pw code never
// has.
//
// The Studio holds one relay per viewer and machine. It is opened when the
// tools are set up there, when a chat or session there starts or goes on,
// and, for a machine used in the last days, at the viewer's first request
// after the Studio starts; it opens again when its pw ssh drops, with a
// growing wait. The relay goes to the Studio's own ACTIVATE platform with
// the viewer's credential for it, whatever the pw CLI's current context is,
// or it is not opened (toolsRelayPin).

// toolsRelayScript runs on the machine: $1 is the entry's address, $2 the
// Studio's run. It prints "@@relay up" once it listens, "@@pong" for each
// "@@ping", and "@@relay no <why>" when it cannot listen. An older relay
// for the same address (a pw ssh that dropped and has not ended there yet)
// is stopped, and a message left there while none listened is taken up, with
// those the same run of the Studio was sent and has not answered, where its
// shim still waits: the Studio knows them by their id, and runs none twice
// (serve). The run is written before the first heartbeat: a shim reads it
// once it finds the relay up, and takes a message for lost when it changes
// after that. It ends when the Studio has sent nothing for 90 seconds, since
// a pw ssh whose own end went away (a computer that sleeps) leaves it there.
const toolsRelayScript = `umask 077
s=$HOME/.local/state/studio-mcp
d=$s/$(uname -n)-$(printf %s "$1" | cksum | cut -d' ' -f1)
no() { echo "@@relay no $1"; exit 1; }
mkdir -p "$d" && chmod 700 "$s" "$d" || no "cannot make $d"
if [ -L "$d" ] || [ ! -O "$d" ]; then no "$d is not this account's own"; fi
command -v mkfifo >/dev/null 2>&1 || no "mkfifo is not installed"
if [ -f "$d/pid" ]; then for o in $(cat "$d/pid"); do case $o in *[!0-9]*) ;; *) { cat "/proc/$o/cmdline" 2>/dev/null || ps -ww -o args= -p "$o" 2>/dev/null; } | grep -aq studio-relay && kill "$o" 2>/dev/null ;; esac; done; fi
find "$d" -name '[aptqw].*' -mmin +60 -exec rm -f {} + 2>/dev/null
if [ ! -p "$d/in" ]; then rm -f "$d/in"; mkfifo -m 600 "$d/in" || no "cannot make a FIFO in $d"; fi
if [ "$(cat "$d/boot" 2>/dev/null)" != "$2" ]; then rm -f "$d"/p.*; printf '%s\n' "$2" >"$d/boot"; fi
chmod 600 "$d/in"
exec 3<>"$d/in"
beat() { date +%s >"$d/alive.new" && mv -f "$d/alive.new" "$d/alive"; }
( while IFS= read -r i <&3; do
    case $i in @@ping) echo @@pong; continue ;; ''|*[!A-Za-z0-9._-]*) continue ;; esac
    kill -0 $$ 2>/dev/null || exit
    mv "$d/q.$i" "$d/p.$i" 2>/dev/null || [ -f "$d/p.$i" ] || continue
    printf '%s ' "$i"; tr -d '\r\n' <"$d/p.$i"; echo
  done ) &
r=$!
bye() { kill $r $w 2>/dev/null; case "$(cat "$d/pid" 2>/dev/null)" in "$$ $r "*) rm -f "$d/pid" "$d/alive" ;; esac; }
beat
( while sleep 15; do
    a=$(cat "$d/alive" 2>/dev/null); case $a in ''|*[!0-9]*) a=0 ;; esac
    n=$(date +%s); [ $((n - a)) -lt 90 ] || { bye; kill $$; exit; }
  done ) </dev/null >/dev/null 2>&1 3<&- &
w=$!
trap bye EXIT
echo "$$ $r $w" >"$d/pid"
echo "@@relay up"
for f in "$d"/[qp].*; do i=${f##*/}; i=${i#?.}; if [ -f "$f" ] && [ -p "$d/w.$i" ]; then echo "$i" >&3; fi; done
while IFS= read -r l; do
  i=${l%% *}
  case $i in @@ping) beat; echo @@ping >&3; continue ;; ''|*[!A-Za-z0-9._-]*) continue ;; esac
  if [ -p "$d/w.$i" ]; then
    printf '%s\n' "${l#* }" >"$d/a.$i.new" && mv -f "$d/a.$i.new" "$d/a.$i" && echo a 1<>"$d/w.$i"
  fi
  rm -f "$d/p.$i"
done
`

// toolsRelayMark is the relay's $0, by which an older one is known on the
// machine.
const toolsRelayMark = "studio-relay"

// relayScheme opens the address of an entry whose tools come over a relay.
const relayScheme = "relay:"

// relayEntry is the name in pw code of the entry for a Studio reached only
// over a relay. It is not studioMCPName, so the one person's Studio on
// their computer and the one they open through ACTIVATE each keep their
// own entry on a machine, and neither takes the other's place.
const relayEntry = "studio-relay"

// toolsEntry is the name in pw code of the entry for the Studio at url.
func toolsEntry(url string) string {
	if strings.HasPrefix(url, relayScheme) {
		return relayEntry
	}
	return studioMCPName
}

// toolPrefixes are what pw code puts before the names of the Studio's
// tools: an MCP tool is mcp__<entry>__<tool>.
var toolPrefixes = []string{studioToolPrefix, entryPrefix(relayEntry)}

func entryPrefix(entry string) string { return "mcp__" + entry + "__" }

// studioTool is name without the prefix of the Studio's entry, and whether
// it had one.
func studioTool(name string) (string, bool) {
	for _, p := range toolPrefixes {
		if n, ok := strings.CutPrefix(name, p); ok {
			return n, true
		}
	}
	return name, false
}

const (
	// toolsRelaysMost is the most relays one Studio holds, and
	// toolsRelaysEach the most for one viewer.
	toolsRelaysMost = 64
	toolsRelaysEach = 8
	// toolsRelayIdle closes a relay whose viewer has not used the Studio
	// for this long, so access withdrawn on ACTIVATE leaves none open.
	toolsRelayIdle = 24 * time.Hour
	// toolsRelayRecent is how long ago a machine was last used that has
	// its relay opened again when the Studio has started.
	toolsRelayRecent = 7 * 24 * time.Hour
	// toolsCallMost is the longest one message may take.
	toolsCallMost = 15 * time.Minute
	// toolsCallsMost is the most messages one relay answers at once.
	toolsCallsMost = 8
	// toolsRelayLine is the longest message the Studio reads from one.
	toolsRelayLine = 32 << 20
)

// How a relay is watched: pinged this often, taken as dropped when nothing
// came of it for this long, and given this long to come up. (Variables, for
// the tests.)
var (
	toolsRelayPing = 20 * time.Second
	toolsRelayLost = 70 * time.Second
	toolsRelayUp   = 60 * time.Second
)

// toolsRelayBackoff is how long a relay that dropped or could not open
// waits before the next try, by how many tries in a row failed.
var toolsRelayBackoff = []time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second, 30 * time.Second, time.Minute, time.Minute, 5 * time.Minute, 5 * time.Minute, 15 * time.Minute}

var toolsRelayID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,80}$`)

// toolsRelaySpawn makes the pw ssh that runs argv on site as the holder of
// key (a test seam).
type toolsRelaySpawn func(site, key string, argv []string) (*exec.Cmd, error)

// localViewer stands for the one person of a Studio with sign-in off, in
// what the Studio keeps of a viewer's machines and in its relays.
const localViewer = "local"

// toolsWho is who r's viewer is to the tools bridge: their user id, or
// localViewer on a Studio of one. "" is no one.
func (m *Module) toolsWho(r *http.Request) string {
	if id := userID(r); id != "" {
		return id
	}
	if !m.A.Cfg.AuthEnabled() {
		return localViewer
	}
	return ""
}

// toolsName is the viewer's name on ACTIVATE, "" where the Studio does not
// know it (sign-in off, and ACTIVATE did not say).
func (m *Module) toolsName(r *http.Request) string {
	if u := user(r); u != nil {
		return u.Username
	}
	if m.A.Cfg.AuthEnabled() {
		return ""
	}
	key, origin := m.toolsKey(r), platformOrigin(m)
	if key == "" || origin == "" {
		return ""
	}
	name, _, _ := m.platformAccountOf(r.Context(), origin, key)
	return name
}

// toolsKey is the ACTIVATE credential the tools bridge uses for r's viewer:
// their own; on a Studio of one, the owner's, which its other platform work
// uses (Platform.KeyFor). "" is none.
func (m *Module) toolsKey(r *http.Request) string {
	if m.A.Cfg.AuthEnabled() {
		return m.viewerPlatformKey(r)
	}
	if m.pf == nil {
		return ""
	}
	v, err := m.pf.ViewerOf(r)
	if err != nil {
		return ""
	}
	key, _ := m.pf.KeyFor(v)
	return key
}

// relayOnly is whether the Studio's tools reach r's viewer's machines only
// over a relay: sign-in is off, or the viewer signed in to the Studio
// itself, so ACTIVATE's session proxy vouches for no request from a machine.
func (m *Module) relayOnly(r *http.Request) bool {
	u := user(r)
	return !m.A.Cfg.AuthEnabled() || u != nil && u.Source == "oidc"
}

// relayAddress is the address of a relay entry of r's viewer's: this
// Studio's id, and a part that is the viewer's, so two people's entries
// differ where they share an account on a machine.
func (m *Module) relayAddress(r *http.Request) string {
	who, id := m.toolsWho(r), m.relayStudioID()
	if who == "" || id == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(id + "\x00" + who))
	return relayScheme + id + "-" + hex.EncodeToString(sum[:6])
}

// relayStudioID is this Studio's own id, made once and kept in
// INDEX_BASE/studio-tools-id; "" where it cannot be kept.
func (m *Module) relayStudioID() string {
	m.bridgeMu.Lock()
	defer m.bridgeMu.Unlock()
	if m.toolsStudioID != "" {
		return m.toolsStudioID
	}
	file := filepath.Join(m.A.Cfg.IndexBase, "studio-tools-id")
	if b, err := os.ReadFile(file); err == nil && relayIDRe.Match(bytes.TrimSpace(b)) {
		m.toolsStudioID = string(bytes.TrimSpace(b))
		return m.toolsStudioID
	}
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	id := hex.EncodeToString(b)
	if err := os.MkdirAll(m.A.Cfg.IndexBase, 0o755); err != nil {
		return ""
	}
	if err := os.WriteFile(file, []byte(id+"\n"), 0o600); err != nil {
		m.A.Log.Warn("Studio tools relay: the Studio's id could not be kept", "err", err.Error())
		return ""
	}
	m.toolsStudioID = id
	return id
}

var relayIDRe = regexp.MustCompile(`^[0-9a-f]{16}$`)

// toolsRelayPin is the host of the ACTIVATE platform a relay opened with
// key goes to: the Studio's. It refuses where the Studio uses none, or
// where the credential is another platform's.
func (m *Module) toolsRelayPin(key string) (string, error) {
	host := ""
	if m.pf != nil && m.pf.PlatformGateway() {
		host = m.pf.StudioHost()
	}
	if host == "" {
		return "", pwErr(409, "This Studio is not connected to an ACTIVATE platform. Connect it under Settings, Accounts.")
	}
	if key == "" {
		return "", pwErr(409, "The Studio reaches your machines with your own ACTIVATE sign-in, and has none for you: sign in with ACTIVATE under Settings, Accounts.")
	}
	if of := pwcode.KeyHost(key); of != "" && of != host {
		return "", pwErr(409, "Your ACTIVATE sign-in in this Studio is for "+of+", and the Studio uses "+host+", so it opens nothing on your machines with it. Sign in to "+host+" under Settings, Accounts.")
	}
	return host, nil
}

// toolsRelayCmd is the pw ssh that runs argv on site for the holder of key,
// on the Studio's own platform: its host and the credential are named in
// the call, which pw takes over its current context, PW_CONTEXT and
// PW_PLATFORM_HOST.
func (m *Module) toolsRelayCmd(site, key string, argv []string) (*exec.Cmd, error) {
	if m.toolsRelaySpawnFn != nil {
		return m.toolsRelaySpawnFn(site, key, argv)
	}
	host, err := m.toolsRelayPin(key)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(m.pf.CLI(), "ssh", "--platform-host", host, site, remote.DirectCommand(argv))
	cmd.Env = m.pf.Environ(map[string]string{"PW_API_KEY": key, "PW_PLATFORM_HOST": host, "PW_CONTEXT": ""})
	return cmd, nil
}

// toolsRelay is one viewer's relay to one machine.
type toolsRelay struct {
	m                      *Module
	id, who, machine, name string
	site, address          string
	calls                  chan struct{}
	backoff                []time.Duration
	stop, kick             chan struct{}
	wmu                    sync.Mutex
	mu                     sync.Mutex
	u                      *auth.User
	state, why             string
	// tries is how many times it did not come up, and fails how many of
	// them in a row.
	tries, fails           int
	used, seen, read, upAt time.Time
	in                     io.WriteCloser
	cmd                    *exec.Cmd
	stopped                bool
}

type toolsRelays struct {
	mu sync.Mutex
	m  map[string]*toolsRelay
	// touched is when each viewer's machines were last looked over.
	touched map[string]time.Time
	// checked is when a session's connection to the tools was last found
	// good, by session.
	checked map[string]time.Time
	// taken is each message a relay brought, by relay and id, so one
	// brought again after the relay dropped is not run again.
	taken map[string]*toolsCall
	// boot is this run of the Studio, so a shim knows its message went to
	// one that is gone.
	boot string
}

func (m *Module) toolsRelays() *toolsRelays {
	m.bridgeMu.Lock()
	defer m.bridgeMu.Unlock()
	if m.relays == nil {
		b := make([]byte, 8)
		_, _ = rand.Read(b)
		m.relays = &toolsRelays{m: map[string]*toolsRelay{}, touched: map[string]time.Time{}, checked: map[string]time.Time{}, taken: map[string]*toolsCall{}, boot: hex.EncodeToString(b)}
		m.A.OnStop("Studio tools relays", m.toolsRelaysClose)
	}
	return m.relays
}

// toolsRelayHold opens, or keeps, the viewer's relay to a machine: the
// viewer of r, the machine's id and name, its pw ssh site and the entry's
// address. It returns at once; wait waits for it.
func (m *Module) toolsRelayHold(r *http.Request, machine, name, site, address string) *toolsRelay {
	who := m.toolsWho(r)
	if who == "" || site == "" || address == "" {
		return nil
	}
	p := m.toolsRelays()
	id := who + "\x00" + machine
	now := time.Now()
	p.mu.Lock()
	t := p.m[id]
	if t != nil && (t.site != site || t.address != address) {
		delete(p.m, id)
		go t.close()
		t = nil
	}
	if t != nil {
		p.mu.Unlock()
		t.mu.Lock()
		t.u, t.seen, t.used = user(r), now, now
		down := t.state == "down"
		t.mu.Unlock()
		if down {
			select {
			case t.kick <- struct{}{}:
			default:
			}
		}
		return t
	}
	t = &toolsRelay{m: m, id: id, who: who, machine: machine, name: firstNonEmpty(name, machine), site: site, address: address,
		u: user(r), state: "starting", backoff: toolsRelayBackoff, calls: make(chan struct{}, toolsCallsMost), stop: make(chan struct{}), kick: make(chan struct{}, 1), used: now, seen: now}
	p.m[id] = t
	drop := append(p.over(who, toolsRelaysEach), p.over("", toolsRelaysMost)...)
	p.mu.Unlock()
	for _, d := range drop {
		m.A.Log.Info("Studio tools relay closed: too many held", "user", d.who, "machine", d.name)
		d.close()
	}
	go t.run(p.boot)
	return t
}

// over takes out of the pool, and returns, the relays past most for who
// ("" for all), those used longest ago first. Held under p.mu.
func (p *toolsRelays) over(who string, most int) []*toolsRelay {
	var mine []*toolsRelay
	for _, t := range p.m {
		if who == "" || t.who == who {
			mine = append(mine, t)
		}
	}
	if len(mine) <= most {
		return nil
	}
	sort.Slice(mine, func(i, j int) bool { return mine[i].lastUse().Before(mine[j].lastUse()) })
	out := mine[:len(mine)-most]
	for _, t := range out {
		delete(p.m, t.id)
	}
	return out
}

func (t *toolsRelay) lastUse() time.Time {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.used
}

// toolsRelayOf is the viewer's relay to machine, if one is held.
func (m *Module) toolsRelayOf(who, machine string) *toolsRelay {
	p := m.toolsRelays()
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.m[who+"\x00"+machine]
}

// toolsRelayDrop closes the viewer's relay to machine (the tools taken
// out).
func (m *Module) toolsRelayDrop(who, machine string) {
	p := m.toolsRelays()
	p.mu.Lock()
	t := p.m[who+"\x00"+machine]
	delete(p.m, who+"\x00"+machine)
	p.mu.Unlock()
	if t != nil {
		t.close()
	}
}

// toolsRelaysClose closes every relay (the Studio stops), and says how
// many.
func (m *Module) toolsRelaysClose() int {
	p := m.toolsRelays()
	p.mu.Lock()
	all := make([]*toolsRelay, 0, len(p.m))
	for id, t := range p.m {
		all = append(all, t)
		delete(p.m, id)
	}
	p.mu.Unlock()
	var wg sync.WaitGroup
	for _, t := range all {
		wg.Add(1)
		go func() { defer wg.Done(); t.close() }()
	}
	wg.Wait()
	return len(all)
}

// said is how the relay stands: starting, up, down (with why) or stopped.
func (t *toolsRelay) said() (state, why string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.state, t.why
}

// wait is whether the relay is up within d, and why not. It does not wait
// on past a try that failed.
func (t *toolsRelay) wait(ctx context.Context, d time.Duration) (bool, string) {
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	t.mu.Lock()
	from := t.tries
	t.mu.Unlock()
	for {
		t.mu.Lock()
		state, why, tries := t.state, t.why, t.tries
		t.mu.Unlock()
		switch {
		case state == "up":
			return true, ""
		case state == "stopped", state == "down" && tries > from:
			return false, firstNonEmpty(why, "its pw ssh ended")
		}
		select {
		case <-ctx.Done():
			return false, firstNonEmpty(why, "its pw ssh did not answer in time")
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// live is wait for a relay that may have dropped unseen (the computer
// slept): one quiet for a while is asked first, and opened again where it
// does not answer.
func (t *toolsRelay) live(ctx context.Context, d time.Duration) (bool, string) {
	t.mu.Lock()
	quiet := t.state == "up" && wallSince(t.read) > toolsRelayPing+10*time.Second
	was := t.read
	t.mu.Unlock()
	if quiet {
		go t.write("@@ping\n")
		until := time.Now().Add(4 * time.Second)
		for {
			t.mu.Lock()
			answered := t.read.After(was)
			t.mu.Unlock()
			if answered {
				break
			}
			if time.Now().After(until) || ctx.Err() != nil {
				t.drop("its connection stopped answering")
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	return t.wait(ctx, d)
}

// wallSince is the time since at by the clock on the wall, which goes on
// while a computer sleeps.
func wallSince(at time.Time) time.Duration { return time.Now().Round(0).Sub(at.Round(0)) }

// drop ends the relay's pw ssh, which run then opens again.
func (t *toolsRelay) drop(why string) {
	t.mu.Lock()
	cmd := t.cmd
	if t.state == "up" {
		t.state, t.why = "starting", why
	}
	t.mu.Unlock()
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

func (t *toolsRelay) close() {
	t.mu.Lock()
	if t.stopped {
		t.mu.Unlock()
		return
	}
	t.stopped, t.state = true, "stopped"
	close(t.stop)
	cmd, in := t.cmd, t.in
	t.mu.Unlock()
	if in == nil {
		if cmd != nil && cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		return
	}
	// The script there ends at the end of its input, which pw passes on;
	// killed first, pw would leave it there. once then ends pw.
	in.Close()
	if cmd != nil && cmd.Process != nil {
		time.AfterFunc(5*time.Second, func() { _ = cmd.Process.Kill() })
		for range 40 {
			t.mu.Lock()
			gone := t.cmd != cmd
			t.mu.Unlock()
			if gone {
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
	}
}

// run holds the relay open, opening it again after it drops, until it is
// closed or its viewer has been away for toolsRelayIdle.
func (t *toolsRelay) run(boot string) {
	for {
		t.mu.Lock()
		stopped, away := t.stopped, wallSince(t.seen) > toolsRelayIdle
		t.mu.Unlock()
		if stopped {
			return
		}
		if away {
			t.m.A.Log.Info("Studio tools relay closed: its viewer has not used the Studio lately", "user", t.who, "machine", t.name)
			p := t.m.toolsRelays()
			p.mu.Lock()
			if p.m[t.id] == t {
				delete(p.m, t.id)
			}
			p.mu.Unlock()
			t.close()
			return
		}
		up := t.once(boot)
		t.mu.Lock()
		if up {
			t.fails = 0
		} else {
			t.tries++
			t.fails++
		}
		wait := t.backoff[min(t.fails, len(t.backoff)-1)]
		if !t.stopped {
			t.state = "down"
		}
		t.mu.Unlock()
		select {
		case <-t.stop:
			return
		case <-t.kick:
		case <-time.After(wait):
		}
		t.mu.Lock()
		if !t.stopped {
			t.state = "starting"
		}
		t.mu.Unlock()
	}
}

// request is a request of the relay's viewer's to the Studio, as one the
// session proxy vouched for would be. It holds no cookie: the viewer's
// credential is what the Studio keeps for them now, so one they took back
// is not brought back by a relay.
func (t *toolsRelay) request(ctx context.Context) *http.Request {
	t.mu.Lock()
	u := t.u
	t.mu.Unlock()
	ctx = context.WithValue(ctx, relayGrant{}, true)
	if u != nil {
		ctx = auth.ContextWithUser(ctx, u)
	}
	r, _ := http.NewRequestWithContext(ctx, http.MethodPost, "http://studio/api/mcp", nil)
	return r
}

// relayGrant marks a request a relay made for its viewer.
type relayGrant struct{}

func relayGranted(r *http.Request) bool {
	on, _ := r.Context().Value(relayGrant{}).(bool)
	return on
}

// once opens the relay and serves it until it ends; it returns whether it
// came up.
func (t *toolsRelay) once(boot string) bool {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// The credential is looked up at each try, since one is renewed while
	// the relay lasts.
	key := t.m.toolsKey(t.request(ctx))
	if key == "" {
		t.failed("the Studio has no ACTIVATE sign-in of yours now: sign in with ACTIVATE under Settings, Accounts")
		return false
	}
	cmd, err := t.m.toolsRelayCmd(t.site, key, []string{"sh", "-c", toolsRelayScript, toolsRelayMark, t.address, boot})
	if err != nil {
		t.failed(firstLine(apiMessage(err), 300))
		return false
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		t.failed(err.Error())
		return false
	}
	out, outw := io.Pipe()
	cmd.Stdout = outw
	var stderr lastBytes
	cmd.Stderr = &stderr
	// A child of pw's that holds its output does not hold the relay up.
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		t.failed("pw could not be run: " + err.Error())
		return false
	}
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_ = cmd.Wait()
		outw.Close()
	}()
	t.mu.Lock()
	if t.stopped {
		t.mu.Unlock()
		out.Close()
		in.Close()
		_ = cmd.Process.Kill()
		<-ended
		return false
	}
	t.cmd, t.in, t.read = cmd, in, time.Now()
	t.mu.Unlock()
	go t.watch(ctx)
	up, no := false, ""
	rd := bufio.NewReaderSize(out, 64<<10)
	for {
		line, err := readLine(rd, toolsRelayLine)
		if err != nil {
			break
		}
		t.mu.Lock()
		t.read = time.Now()
		t.mu.Unlock()
		switch {
		case !up && line == "@@relay up":
			up = true
			t.mu.Lock()
			if !t.stopped {
				t.state, t.why, t.upAt = "up", "", time.Now()
			}
			t.mu.Unlock()
			t.m.A.Log.Info("Studio tools relay up", "user", t.who, "machine", t.name)
		case !up && strings.HasPrefix(line, "@@relay no "):
			no = strings.TrimPrefix(line, "@@relay no ")
		case up && line != "@@pong":
			go t.serve(line)
		}
	}
	out.Close()
	in.Close()
	_ = cmd.Process.Kill()
	<-ended
	t.mu.Lock()
	t.cmd, t.in = nil, nil
	stopped := t.stopped
	if !stopped {
		said := firstNonEmpty(no, lastSaid(stderr.String()))
		if !up || t.why == "" {
			t.why = firstNonEmpty(said, t.why, "the pw ssh to "+t.name+" ended")
		}
		t.state = "down"
	}
	why := t.why
	t.mu.Unlock()
	if !stopped {
		t.m.A.Log.Info("Studio tools relay down", "user", t.who, "machine", t.name, "up", up, "why", why)
	}
	return up
}

// watch pings the relay while ctx lasts, and ends its pw ssh when it goes
// quiet or does not come up.
func (t *toolsRelay) watch(ctx context.Context) {
	start := time.Now()
	every := time.NewTicker(toolsRelayPing)
	defer every.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-every.C:
		}
		t.mu.Lock()
		state, read := t.state, t.read
		t.mu.Unlock()
		switch {
		case state == "up" && wallSince(read) > toolsRelayLost:
			t.drop("its connection stopped answering")
			return
		case state == "up":
			go t.write("@@ping\n")
		case wallSince(start) > toolsRelayUp:
			t.mu.Lock()
			t.why = "its pw ssh did not answer in time"
			t.mu.Unlock()
			t.drop("")
			return
		}
	}
}

func (t *toolsRelay) failed(why string) {
	t.mu.Lock()
	if !t.stopped {
		t.state, t.why = "down", why
	}
	t.mu.Unlock()
}

// write sends s to the relay, if its pw ssh is there.
func (t *toolsRelay) write(s string) {
	t.wmu.Lock()
	defer t.wmu.Unlock()
	t.mu.Lock()
	in := t.in
	t.mu.Unlock()
	if in != nil {
		_, _ = io.WriteString(in, s)
	}
}

// serve answers one "<id> <message>" line from the machine as the relay's
// viewer, with "<id> <answer>": one line, or nothing after the id for a
// notification.
func (t *toolsRelay) serve(line string) {
	id, msg, _ := strings.Cut(line, " ")
	if !toolsRelayID.MatchString(id) {
		return
	}
	t.mu.Lock()
	t.used = time.Now()
	t.mu.Unlock()
	p := t.m.toolsRelays()
	c, again := p.take(t.id + "\x00" + id)
	if !again {
		t.calls <- struct{}{}
		c.answer = t.answer([]byte(msg))
		<-t.calls
		p.mu.Lock()
		c.at = time.Now()
		p.mu.Unlock()
		close(c.done)
	}
	<-c.done
	t.write(id + " " + c.answer + "\n")
}

// toolsCall is one message a relay brought: its answer, once done is
// closed.
type toolsCall struct {
	done   chan struct{}
	answer string
	at     time.Time
}

// take is the call of id, made unless it is one brought before (again).
// Calls answered are kept longer than a shim waits for a relay that
// dropped: two and a half minutes, 90 s of which it takes to see it.
func (p *toolsRelays) take(id string) (c *toolsCall, again bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	for k, x := range p.taken {
		select {
		case <-x.done:
			if now.Sub(x.at) > 5*time.Minute {
				delete(p.taken, k)
			}
		default:
		}
	}
	if c = p.taken[id]; c != nil {
		return c, true
	}
	c = &toolsCall{done: make(chan struct{}), at: now}
	p.taken[id] = c
	return c, false
}

// answer is what /api/mcp answers msg for the relay's viewer: one line of
// JSON, an error for the message where the Studio refused it, or "" for a
// notification.
func (t *toolsRelay) answer(msg []byte) string {
	var head struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	_ = json.Unmarshal(msg, &head)
	fail := func(why string) string {
		if len(head.ID) == 0 {
			return ""
		}
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": head.ID, "error": map[string]any{"code": -32000, "message": why}})
		return string(b)
	}
	ctx, cancel := context.WithTimeout(context.Background(), toolsCallMost)
	defer cancel()
	req := t.request(ctx)
	req.URL = &url.URL{Path: "/api/mcp"}
	req.Body = io.NopCloser(bytes.NewReader(msg))
	req.ContentLength = int64(len(msg))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "studio-mcp over pw ssh")
	if !t.m.known() {
		return fail("This Studio cannot tell whose session this is.")
	}
	if t.m.toolsKey(req) == "" {
		return fail("The Studio has no ACTIVATE sign-in of yours now: sign in with ACTIVATE under Settings, Accounts, then try again.")
	}
	w := &keptAnswer{h: http.Header{}}
	if err := t.m.mcpPost(w, req); err != nil {
		return fail(firstLine(apiMessage(err), 300))
	}
	body := bytes.TrimSpace(w.b.Bytes())
	switch {
	case w.code < 300 && len(body) == 0:
		return ""
	case w.code >= 300:
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(body, &e)
		return fail(firstNonEmpty(e.Error, "The Studio answered "+http.StatusText(w.code)+"."))
	}
	var out bytes.Buffer
	if json.Compact(&out, body) != nil {
		return fail("The Studio's answer was not JSON.")
	}
	return out.String()
}

// keptAnswer keeps what a handler answers.
type keptAnswer struct {
	h    http.Header
	code int
	b    bytes.Buffer
}

func (w *keptAnswer) Header() http.Header { return w.h }
func (w *keptAnswer) WriteHeader(code int) {
	if w.code == 0 {
		w.code = code
	}
}
func (w *keptAnswer) Write(p []byte) (int, error) {
	w.WriteHeader(http.StatusOK)
	return w.b.Write(p)
}

// toolsRelayTouch is a viewer at the Studio: the relays they have stay
// open, and those of the machines they used lately open again after the
// Studio started.
func (m *Module) toolsRelayTouch(r *http.Request) {
	if relayGranted(r) {
		return
	}
	who := m.toolsWho(r)
	if who == "" {
		return
	}
	p := m.toolsRelays()
	now := time.Now()
	p.mu.Lock()
	due := now.Sub(p.touched[who]) >= time.Minute
	if due {
		p.touched[who] = now
	}
	var held []*toolsRelay
	if due {
		for _, t := range p.m {
			if t.who == who {
				held = append(held, t)
			}
		}
	}
	p.mu.Unlock()
	if !due {
		return
	}
	for _, t := range held {
		t.mu.Lock()
		t.u, t.seen = user(r), now
		t.mu.Unlock()
	}
	for machine, pref := range m.bridgePrefs().machines(who) {
		at, err := time.Parse(time.RFC3339, firstNonEmpty(pref.Used, pref.At))
		if !pref.Relay || pref.Site == "" || err != nil || now.Sub(at) > toolsRelayRecent || m.toolsRelayOf(who, machine) != nil {
			continue
		}
		m.toolsRelayHold(r, machine, pref.Name, pref.Site, m.relayAddress(r))
	}
}

// toolsRelayReady has the viewer's relay to machine up, where pw code there
// has this Studio's tools over one, before a message goes to a session
// there: it waits a while for one that is opening. relayed is whether the
// tools there come over a relay at all.
func (m *Module) toolsRelayReady(ctx context.Context, r *http.Request, machine string, d time.Duration) (relayed, up bool, why string) {
	who := m.toolsWho(r)
	p := m.bridgePrefs().get(who, machine)
	if who == "" || !p.Relay || p.Site == "" {
		return false, false, ""
	}
	t := m.toolsRelayHold(r, machine, p.Name, p.Site, m.relayAddress(r))
	if t == nil {
		return true, false, "this Studio could not keep an id of its own"
	}
	m.bridgePrefs().used(who, machine)
	up, why = t.live(ctx, d)
	return true, up, why
}

// relayDownWhy is why a session on machine does not have the Studio's
// tools: the relay to it is not up, for why.
func relayDownWhy(machine, why string) string {
	return "the Studio's connection to " + machine + " is not up (" + strings.TrimSuffix(firstLine(why, 300), ".") + ")"
}

// relayedToolsReady has the Studio's tools in reach of a session on another
// machine before a message goes to it, where they come over a relay: the
// relay up, and pw code's connection to them tried again where it failed
// while the relay was down. It answers why they are not in reach.
func (m *Module) relayedToolsReady(ctx context.Context, r *http.Request, l *conversations.PWCodeLink) string {
	relayed, up, why := m.toolsRelayReady(ctx, r, l.Machine, 12*time.Second)
	switch {
	case !relayed:
		return ""
	case !up:
		return relayDownWhy(firstNonEmpty(l.MachineName, l.Machine), why)
	}
	t, s := m.toolsRelayOf(m.toolsWho(r), l.Machine), pwSites()
	if t == nil || s == nil {
		return ""
	}
	t.mu.Lock()
	upAt := t.upAt
	t.mu.Unlock()
	p := m.toolsRelays()
	p.mu.Lock()
	good := p.checked[l.Session].After(upAt)
	p.mu.Unlock()
	if good {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	// The platform does not pass a session's MCP state on: pw code there
	// is asked over pw ssh.
	c := s.Daemon.RemoteIfRunning(t.site, m.toolsKey(r))
	v, err := pwcode.SessionMCP(ctx, c, l.Session)
	if err != nil {
		// Not live, so pw code connects to them as it takes the message.
		return ""
	}
	for _, x := range mcpServersOf(v) {
		name := jsonv.String(jsonv.Path(x, "name"))
		if name != relayEntry && name != studioMCPName || jsonv.String(jsonv.Path(x, "err")) == "" {
			continue
		}
		if _, err := pwcode.ReconnectMCP(ctx, c, l.Session, name); err != nil {
			m.A.Log.Warn("Studio tools relay: piko did not connect to the tools again", "machine", t.name, "session", l.Session, "err", err.Error())
			return ""
		}
	}
	p.mu.Lock()
	if len(p.checked) > 2000 {
		clear(p.checked)
	}
	p.checked[l.Session] = time.Now()
	p.mu.Unlock()
	return ""
}

// lastBytes keeps the last 2,000 bytes written to it.
type lastBytes struct {
	mu sync.Mutex
	b  []byte
}

func (t *lastBytes) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > 2000 {
		t.b = append([]byte(nil), t.b[len(t.b)-2000:]...)
	}
	return len(p), nil
}

func (t *lastBytes) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.b)
}

// lastSaid is s's last line with anything on it, without ssh's notices.
func lastSaid(s string) string {
	lines := strings.Split(remote.QuietStderr(s), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			return firstLine(l, 300)
		}
	}
	return ""
}

// readLine reads one line, without its end; one longer than most is read
// to its end and dropped.
func readLine(rd *bufio.Reader, most int) (string, error) {
	var b []byte
	long := false
	for {
		part, more, err := rd.ReadLine()
		if err != nil {
			return "", err
		}
		if long = long || len(b)+len(part) > most; !long {
			b = append(b, part...)
		}
		if !more {
			if long {
				return "", nil
			}
			return string(b), nil
		}
	}
}
