package chat

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
)

// Whether a machine reaches the Studio's address over HTTPS, as the
// Studio's tools there must: curl on the machine, over pw ssh as the
// person, with a short timeout, and no credential (any HTTP answer, a 401
// from the session proxy among them, means the way there and TLS work).
// It is asked where the tools are offered, and before Set up for me
// writes anything, and kept per person and machine (bridgeReachKept).

// bridgeReachProbe is the probe: $1 the Studio's MCP address. It prints
// one line: "@@reach <curl exit> <HTTP status> <curl's message>".
var bridgeReachProbe = pickCurl + `
command -v "$cu" >/dev/null 2>&1 || { echo '@@reach 127 000'; exit 0; }
f=$(mktemp 2>/dev/null) || f=/tmp/studio-reach.$$
s=$("$cu" -sS -o /dev/null --connect-timeout 8 --max-time 15 -w '%{http_code}' "$1" 2>"$f"); x=$?
e=$(grep . "$f" | tail -n 1 | tr '\r\t' '  ' | cut -c1-300); rm -f "$f"
printf '@@reach %s %s %s\n' "$x" "${s:-000}" "$e"
printf '@@curl %s|%s|%s\n' "$(command -v "$cu")" "$("$cu" -V 2>/dev/null|head -n1|` + curlTLS + `)" "$(command -v curl)"
`

// bridgeReachT is what the probe found.
type bridgeReachT struct {
	OK        bool      `json:"ok"`
	Exit      int       `json:"exit"`
	Status    int       `json:"status,omitempty"`
	Why       string    `json:"why,omitempty"`
	CheckedAt time.Time `json:"checkedAt"`
}

// How long an answer is kept: one that worked longer, one that did not
// briefly, so a fix is found soon.
const (
	reachKeepOK   = 10 * time.Minute
	reachKeepFail = 2 * time.Minute
)

type bridgeReachKept struct {
	mu  sync.Mutex
	got map[string]bridgeReachT
}

func (m *Module) bridgeReaches() *bridgeReachKept {
	m.bridgeMu.Lock()
	defer m.bridgeMu.Unlock()
	if m.bridgeReachK == nil {
		m.bridgeReachK = &bridgeReachKept{got: map[string]bridgeReachT{}}
	}
	return m.bridgeReachK
}

func reachKey(who, machine, url string) string { return who + "\x00" + machine + "\x00" + url }

// kept is the answer kept for who on machine, if still fresh.
func (k *bridgeReachKept) kept(who, machine, url string) (bridgeReachT, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	a, ok := k.got[reachKey(who, machine, url)]
	if !ok {
		return a, false
	}
	keep := reachKeepFail
	if a.OK {
		keep = reachKeepOK
	}
	if time.Since(a.CheckedAt) > keep {
		delete(k.got, reachKey(who, machine, url))
		return a, false
	}
	return a, true
}

func (k *bridgeReachKept) keep(who, machine, url string, a bridgeReachT) {
	k.mu.Lock()
	k.got[reachKey(who, machine, url)] = a
	k.mu.Unlock()
}

// readReach reads the probe's line for the Studio at url.
func readReach(out, url string) bridgeReachT {
	a := bridgeReachT{Exit: -1, CheckedAt: time.Now()}
	host := hostOf(url)
	// Which curl the probe used (pickCurl): "@@curl <path>|<TLS>|<PATH's>".
	used := ""
	for _, line := range strings.Split(out, "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimRight(line, "\r"), "@@curl "); ok {
			f := strings.SplitN(rest, "|", 3)
			for len(f) < 3 {
				f = append(f, "")
			}
			used = curlUsed(strings.TrimSpace(f[0]), strings.TrimSpace(f[1]), strings.TrimSpace(f[2]))
		}
	}
	for _, line := range strings.Split(out, "\n") {
		rest, ok := strings.CutPrefix(strings.TrimRight(line, "\r"), "@@reach ")
		if !ok {
			continue
		}
		f := strings.SplitN(rest, " ", 3)
		if len(f) < 2 {
			break
		}
		a.Exit, _ = strconv.Atoi(f[0])
		a.Status, _ = strconv.Atoi(f[1])
		msg := ""
		if len(f) == 3 {
			msg = strings.TrimSpace(f[2])
		}
		switch {
		case a.Exit == 127:
			a.Why = whyNoCurl
		case a.Exit != 0:
			a.Why = curlWhy(a.Exit, msg, host) + "."
			if msg != "" {
				a.Why += " curl exit " + f[0] + ": " + msg
			}
			if used != "" {
				a.Why = strings.TrimSuffix(a.Why, ".") + ". " + used
			}
		case a.Status == 404:
			a.Why = "Nothing answers at " + url + " (HTTP 404): the Studio may be stopped, or at another address."
		case a.Status >= 500:
			a.Why = "ACTIVATE reached no Studio at " + url + " (HTTP " + f[1] + "): it may be stopped or still starting."
		default:
			a.OK = true
		}
		return a
	}
	a.Why = "The Studio could not tell whether this machine reaches it: the check gave no answer."
	return a
}

// bridgeReachOn asks the machine at site whether it reaches url, keeping
// the answer for who.
func (m *Module) bridgeReachOn(ctx context.Context, site, key, who string, mach bridgeMach, url string) (bridgeReachT, error) {
	res, err := m.bridgeRun()(ctx, site, key, []string{"sh", "-c", bridgeReachProbe, "studio-reach", url}, 45*time.Second)
	if err != nil {
		return bridgeReachT{}, bridgeUnreached(firstNonEmpty(mach.Name, mach.ID), site, err)
	}
	a := readReach(res.Stdout, url)
	m.bridgeReaches().keep(who, mach.ID, url, a)
	return a, nil
}

// bridgeReachRoute is POST /api/mcp/bridge/reach {machineId, fresh}:
// whether the machine reaches this Studio over HTTPS, kept or asked.
func (m *Module) bridgeReachRoute(w http.ResponseWriter, r *http.Request) error {
	if bridgeCrossSite(r) {
		return pwErr(403, "Check from this Studio's own pages.")
	}
	rb, err := reqbody.Read(r)
	if err != nil {
		return err
	}
	url, why := m.bridgeReach(r)
	if why != "" {
		return pwErr(409, why)
	}
	if toolsEntry(url) == relayEntry {
		return pwErr(409, "This Studio's tools go over pw ssh, and need no address the machine reaches.")
	}
	mach, err := m.bridgeListed(r, rb.Str("machineId"), "")
	if err != nil {
		return err
	}
	who := m.toolsWho(r)
	if fresh, _ := rb.Get("fresh").(bool); !fresh {
		if a, ok := m.bridgeReaches().kept(who, mach.ID, url); ok {
			return reqbody.OK(w, a)
		}
	}
	site, key, err := m.bridgeSite(r, mach)
	if err != nil {
		return err
	}
	a, err := m.bridgeReachOn(r.Context(), site, key, who, mach, url)
	if err != nil {
		return err
	}
	return reqbody.OK(w, a)
}
