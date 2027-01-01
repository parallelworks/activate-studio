package chat

import (
	"errors"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/pwssh"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// When pw code cannot be reached on a machine, a person is told so in plain
// words, the same in the Library's New pw code chat here and when a chat's
// session cannot start: what ssh or the socket said goes to the log.

// unreached says whether err is pw code not being reached (its pipe or
// socket failed, or it did not answer in time) rather than an answer of
// its, and the machine's site where the error names one.
func unreached(err error) (site string, ok bool) {
	var de *pwcode.DaemonError
	if !errors.As(err, &de) || !de.Unreached {
		return "", false
	}
	return de.Site, true
}

// notAnswering is the reason pw code is not offered at site ("" for the
// machine the Studio drives for the viewer).
func (m *Module) notAnswering(site string) string {
	if (site == "" || site == m.pwSite()) && !m.A.Cfg.AuthEnabled() {
		// The person runs this Studio: nobody else is there to tell.
		return pikoNotAnsweringHere
	}
	if site == "" || site == m.pwSite() {
		return "piko does not answer for you on this Studio's machine now. Try again in a moment; if it goes on, tell the Studio's administrator."
	}
	return "piko on " + remote.ShortName(site) + " does not answer for you now. Check that it runs there, then try again."
}

// pikoNotAnsweringHere is notAnswering on a Studio a person runs for
// themselves, with what they can do. piko took the request and has not
// answered yet: a moment's wait is the cure, and restarting the computer
// is not said (Restart piko comes first where the page offers it).
const pikoNotAnsweringHere = "piko on this computer is not answering now. It may be busy, or the computer may have just woken up. Try again in a moment."

// notStarted is why piko is not offered where pw ran and its daemon did
// not start: nothing a moment's wait mends. On a Studio a person runs for
// themselves, what they can do; elsewhere notAnswering.
func (m *Module) notStarted() string {
	if !m.A.Cfg.AuthEnabled() {
		// Where the Studio starts none here, why, as the chat's box says.
		if why := m.notStartedHere(); why != "" {
			return why
		}
		return pikoNotStartedHere
	}
	return m.notAnswering("")
}

// notStartedHere is why the Studio starts no piko on this computer
// (pwcode.Service.NotStarted), "" where it would.
func (m *Module) notStartedHere() string {
	if s := pwSites(); s != nil && s.Daemon != nil {
		if why := s.Daemon.NotStarted(); why != nil {
			return why.Error()
		}
	}
	return ""
}

// pikoNotStartedHere is notStarted on a Studio a person runs for
// themselves.
const pikoNotStartedHere = "piko did not start on this computer. Check that pw runs in a terminal, then try again; the Studio's log has what pw said."

// plainReach is err, or the plain reason where it is pw code not being
// reached, which is logged as it was.
func (m *Module) plainReach(err error, what string) error {
	site, ok := unreached(err)
	if !ok {
		return err
	}
	m.A.Log.Warn("piko chat: "+what, "site", site, "err", err.Error())
	return pwErr(502, m.unreachedWords(site, err))
}

// unreachedWords is how err, piko at site not reached ("" for the machine
// the Studio drives for the viewer), is said: on this Studio's machine, a
// daemon that took the request and did not answer in time (a stall) is
// notAnswering, and any other (refused, or pw did not start its daemon,
// which no wait mends) notStarted. The same error has the same words in a
// chat, in the menu and from the routes (writeErr).
func (m *Module) unreachedWords(site string, err error) string {
	if (site == "" || site == m.pwSite()) && !pwcode.Stalled(err) {
		return m.notStarted()
	}
	return m.notAnswering(site)
}

// failure is a message's failure as the chat shows it, and what ssh said of
// it for the details. A connection dropped before the login is said as the
// machine's, not pw code's: nothing of the message went.
func (m *Module) failure(err error) (said, detail string) {
	if d := pwssh.Of(err); d != nil {
		m.A.Log.Warn("piko chat: the machine dropped the connection before the login, so the message was not sent", "site", d.Site, "err", d.Said)
		return remote.ShortName(d.Site) + " is not accepting connections now, so your message was not sent. Try again in a minute.", d.Said
	}
	var u *unreachedMachine
	if errors.As(err, &u) {
		m.A.Log.Warn("piko chat: the machine cannot be reached, so the message was not sent", "machine", u.name, "err", u.said)
		return u.Error(), u.said
	}
	return pwSaid(apiMessage(m.plainReach(err, "piko did not answer"))), ""
}

// sentUnsure is err for a message whose connection closed as it was sent:
// pw code may have it, so the chat does not say it was not sent, nor ask
// for it again. Any other err as it is.
func (m *Module) sentUnsure(err error, t *pwTarget) error {
	if _, ok := unreached(err); !ok || pwssh.Of(err) != nil {
		return err
	}
	m.A.Log.Warn("piko chat: the connection closed as a message was sent", "site", t.site, "err", err.Error())
	return pwErr(502, "The connection to "+siteWords(t.site)+" closed as your message was sent, so piko there may have it. Look at the chat's session before you send it again.")
}

// lostReply is why a reply ended where its events could not be followed to
// the end: the message went, and pw code may still be working on it.
func (t *pwTurn) lostReply(err error) string {
	if _, ok := unreached(err); !ok && pwssh.Of(err) == nil {
		return "lost the session's events: " + apiMessage(err)
	}
	t.m.A.Log.Warn("piko chat: the connection a reply was followed on closed", "session", t.link.Session, "err", err.Error())
	return "the connection to " + siteWords(t.link.Site) + " closed. piko may still be working there: look at the chat's session before you send this again."
}

// pwSaid is a pw code failure as a chat shows it: said as pw code's, once.
func pwSaid(msg string) string {
	// A piko from before the rename calls itself pw code.
	if strings.HasPrefix(msg, "piko ") || strings.HasPrefix(msg, "piko:") || strings.HasPrefix(msg, "pw code ") || strings.HasPrefix(msg, "pw code:") {
		return msg
	}
	return "piko: " + msg
}
