package chat

import (
	"net/http"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/codesessions"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// A session another pw code has open. pw code lets one process at a time
// run a session: the daemon that has it open holds a lease on it in the
// session store, and any other answers it as live_elsewhere, with the
// holder's host, and shows nothing new ("open in another pw code").
//
// One host can have two pw code daemons for one person, which share the
// session store in their home directory: the one ACTIVATE reaches through
// a resource's pw agent, and one that connected itself as a computer. The
// Studio lists such a resource as the computer (codesessions.MergeTwins),
// so a chat starts on the daemon already running there. A chat that
// started on the resource before, and finds its session open in the
// computer's daemon on the same host, moves to that computer, which then
// takes its messages. Where no machine of the person's is the holder, the
// chat keeps HeldOn and says what to run on that host to see and close it.
// The Studio never stops a process on a machine itself.

// heldCheckEvery is how often one chat's session is checked for a holder
// as its view reads it.
const heldCheckEvery = 30 * time.Second

// twinPrefs gives each computer a resource is listed as the Studio's tools
// choice the person made for the resource, where they made none for it:
// the setup is the same entry in the same home directory.
func (m *Module) twinPrefs(r *http.Request, alias map[string]string) {
	who := m.toolsWho(r)
	for res, comp := range alias {
		if m.bridgePrefs().get(who, comp) != (bridgePref{}) {
			continue
		}
		if p := m.bridgePrefs().get(who, res); p != (bridgePref{}) {
			m.bridgePrefs().set(who, comp, p)
		}
	}
}

// heldDue reports whether c's session is due a holder check, and marks it.
func (m *Module) heldDue(convID string) bool {
	m.pw.mu.Lock()
	defer m.pw.mu.Unlock()
	if m.pw.held == nil {
		m.pw.held = map[string]time.Time{}
	}
	if at, ok := m.pw.held[convID]; ok && time.Since(at) < heldCheckEvery {
		return false
	}
	m.pw.held[convID] = time.Now()
	return true
}

// holderCheck is followHolder for a relayed chat as its view reads the
// session: the session's status on the chat's machine, from the platform's
// listing of that machine, at most every heldCheckEvery. It answers the
// target to use when the chat moved.
func (m *Module) holderCheck(r *http.Request, c *conversations.Conversation, t *pwTarget) (*pwTarget, bool) {
	l := c.PWCode
	if l == nil || !l.Relay || t == nil || !t.relay || c.ID == "" || l.Session == "" || !m.heldDue(c.ID) {
		return nil, false
	}
	rows, err := codesessions.MachineSessions(r, m.pf, l.Machine)
	if err != nil {
		return nil, false
	}
	for _, s := range rows {
		if jsonv.String(jsonv.Path(s, "id")) == l.Session {
			return m.followHolder(r, c, jsonv.String(jsonv.Path(s, "status")), jsonv.String(jsonv.Path(s, "liveHost")))
		}
	}
	return nil, false
}

// followHolder moves a relayed chat whose session another pw code holds on
// liveHost to the person's computer there, when the platform lists exactly
// one, and answers its target. Where none is listed it keeps HeldOn, for
// the chat to say so; a session no longer held clears it.
func (m *Module) followHolder(r *http.Request, c *conversations.Conversation, status, liveHost string) (*pwTarget, bool) {
	l := c.PWCode
	if l == nil || !l.Relay || c.ID == "" {
		return nil, false
	}
	if status != "live_elsewhere" {
		if l.HeldOn != "" {
			m.changeLink(c, func(l *conversations.PWCodeLink) { l.HeldOn = "" })
		}
		return nil, false
	}
	to := ""
	if liveHost != "" {
		if ms, _, err := codesessions.PlatformListing(r, m.pf); err == nil {
			n := 0
			for _, o := range ms {
				str := func(k string) string { return jsonv.String(jsonv.Path(o, k)) }
				if str("kind") == "local" && str("status") == "connected" && str("id") != l.Machine && codesessions.SameHost(str("hostname"), liveHost) {
					to = str("id")
					n++
				}
			}
			if n != 1 {
				to = ""
			}
		}
	}
	if to == "" {
		host := firstNonEmpty(liveHost, "another host")
		if l.HeldOn == host || !m.changeLink(c, func(l *conversations.PWCodeLink) { l.HeldOn = host }) {
			return nil, false
		}
		m.A.Log.Warn("pw code chat: the session is open in another pw code", "conversation", c.ID, "session", l.Session, "host", liveHost)
		return nil, false
	}
	move := func(l *conversations.PWCodeLink) {
		l.HostOf = firstNonEmpty(l.HostOf, l.Machine)
		l.Machine, l.Site, l.HeldOn = to, pwcode.RelaySite(to), ""
	}
	nl := *l
	move(&nl)
	t, err := m.relayTarget(r, &nl)
	if err != nil || !m.changeLink(c, move) {
		return nil, false
	}
	m.A.Log.Info("pw code chat: moved to the pw code that has its session open", "conversation", c.ID, "session", l.Session, "from", nl.HostOf, "to", to)
	return t, true
}

// heldWhy is what the Studio says of a session another pw code has open on
// host, which it cannot drive or take: where, how to see that process, and
// how to close it there. It stops nothing itself.
func heldWhy(host string) string {
	if host == "" {
		host = "another host"
	}
	return "This session is open in another pw code on " + host + ", and pw code lets only one run it at a time, so the Studio cannot drive it until that one lets it go. " +
		"To see it, run pw code daemon status in a terminal on " + host + " (it names the pid; ps -o pid,etime,args -p <pid> shows what it is). " +
		"If no turn of yours is running there, pw code daemon stop on " + host + " closes it; the session stays saved, and this chat goes on from your next message. The Studio does not stop it for you."
}

// movedFrom reports whether machine is where c's chat was before it moved
// to the pw code that has its session open, so an open view's requests
// still reach it.
func movedFrom(c *conversations.Conversation, machine string) bool {
	return c != nil && c.PWCode != nil && c.PWCode.HostOf != "" && c.PWCode.HostOf == machine
}

// chatOfLink is the viewer's own chat whose session l is.
func (m *Module) chatOfLink(r *http.Request, l *conversations.PWCodeLink) *conversations.Conversation {
	if l == nil || l.Session == "" {
		return nil
	}
	return m.ownChats(r)[l.Session]
}
