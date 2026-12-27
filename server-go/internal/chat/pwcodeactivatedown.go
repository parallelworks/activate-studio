package chat

import (
	"context"
	"net/http"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/pikoinstall"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// A Studio of one signed in to ACTIVATE that also gave piko its own
// endpoint (an entry the Studio made: Install and use my endpoint, or
// Settings, piko). Where the account's daemon does not answer (refused,
// silent, the sign-in ended), piko goes on with the endpoint daemon, which
// needs nothing of the platform: a chat on the Studio's entry, begun or
// new, is answered there, and the endpoint daemon is started if it was not
// running. A chat on an ACTIVATE model, or one begun with the account's
// daemon, is sent nothing and moved nowhere: it says why (activateWhy).
// When the account's daemon answers again (checked again after failKeep),
// ACTIVATE's models are back and nothing of the endpoint's chats changes.
// A Studio with sign-in for several people has no endpoint daemon, so
// nothing here applies there.

// ourEndpointHere reports whether piko can answer here on an entry of its
// list the Studio made, with a sign-in: a Studio of one, piko's endpoint
// daemon on, piko offered to the viewer, and the Studio's entry handed.
func (m *Module) ourEndpointHere(r *http.Request) bool {
	if m.A.Cfg.AuthEnabled() || !m.chatSignedIn(r) {
		return false
	}
	s := pwSites()
	if s == nil || !s.Daemon.EndpointsOn() {
		return false
	}
	pk := pikoinstall.Of(m.A)
	if !pk.On() || !pk.ShownTo(r) {
		return false
	}
	name := pk.Handed()
	return name != "" && s.Daemon.EndpointOurs(name)
}

// endpointAnswer is whether the endpoint daemon answers now, started if it
// was not running: why "" where it does.
func (m *Module) endpointAnswer(ctx context.Context) pikoAnswer {
	s := pwSites()
	if s == nil {
		return pikoAnswer{why: "piko is not set up on this Studio."}
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if _, err := s.Daemon.EnsureEndpoint(cctx); err != nil {
		if pwcode.Stalled(err) || cctx.Err() != nil {
			m.A.Log.Warn("piko chat: piko for the endpoint did not answer", "err", err.Error())
			return pikoAnswer{why: m.notAnswering(""), stalled: true, endpoint: true}
		}
		return pikoAnswer{why: endpointStartWhy(err), endpoint: true}
	}
	return pikoAnswer{endpoint: true}
}

// endpointInstead is piko's answer where the account's daemon did not
// answer (a), on the Studio's own endpoint: ok where piko can answer there,
// with the line from a's reason as activateWhy and that reason as it is as
// accountWhy.
func (m *Module) endpointInstead(ctx context.Context, r *http.Request, a pikoAnswer) (pikoAnswer, bool) {
	if a.why == "" || ctx.Err() != nil || !m.ourEndpointHere(r) {
		return pikoAnswer{}, false
	}
	if e := m.endpointAnswer(ctx); e.why != "" {
		return pikoAnswer{}, false
	}
	return pikoAnswer{endpoint: true, activateWhy: activateDownWhy(a), accountWhy: a.why}, true
}

// activateDownWhy is the one line that says why ACTIVATE's models are not
// listed, where the account's daemon did not answer (a).
func activateDownWhy(a pikoAnswer) string {
	const head = "ACTIVATE's models are not available now: "
	const tail = " Your endpoint's models still answer."
	switch {
	case a.stalled:
		return head + "piko for your ACTIVATE account is not answering on this computer." + tail
	case a.why == pikoNotStartedHere:
		return head + "piko for your ACTIVATE account did not start on this computer; the Studio's log has what pw said." + tail
	}
	return head + a.why + tail
}

// onAccountDaemon reports whether c began with the account's daemon on
// this computer: a session that is neither an endpoint's nor another
// machine's.
func onAccountDaemon(c *conversations.Conversation) bool {
	return c != nil && c.PWCode != nil && c.PWCode.Session != "" && c.PWCode.Endpoint == "" && !c.PWCode.Relay
}

type endpointFirstKey struct{}

// withEndpointFirst marks ctx as a message whose session starts on the
// Studio's own endpoint (newEndpointModel): its answer is the endpoint
// daemon's, and the account's daemon is not asked.
func withEndpointFirst(ctx context.Context) context.Context {
	return context.WithValue(ctx, endpointFirstKey{}, true)
}

func endpointFirst(ctx context.Context) bool { return ctx.Value(endpointFirstKey{}) != nil }

// firstOnOurEndpoint reports whether the next message in c starts a session
// on the Studio's own endpoint, with a sign-in: picked (the composer's
// model), at machine, else the person's last, else Settings' default.
func (m *Module) firstOnOurEndpoint(r *http.Request, c *conversations.Conversation, picked, machine string) bool {
	if m.A.Cfg.AuthEnabled() || !m.chatSignedIn(r) {
		return false
	}
	var prior *conversations.PWCodeLink
	if c != nil {
		prior = c.PWCode
	}
	return m.newEndpointModel(r, prior, machine, picked, m.startModel(r).Model) != ""
}

// activateRefused is why a message for the account's daemon is sent
// nothing where only the Studio's endpoint answers (activateWhy): a new
// chat is told it can go on with one of the endpoint's models.
func activateRefused(activateWhy string, c *conversations.Conversation) string {
	if onAccountDaemon(c) {
		return activateWhy
	}
	return activateWhy + " Choose one of your endpoint's models to go on now."
}
