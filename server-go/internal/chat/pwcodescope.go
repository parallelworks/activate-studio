package chat

import (
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
)

// A pw code chat's tool calls run in the scope its link keeps (chatToolCtx):
// the libraries, labels and kinds of tools the person chose in the chat's
// Scope menu and under +, Tools. The chat stream sets it with every
// message it sends (pwScope). A running chat's messages go from piko's
// view straight to the session (codeProxy), so each carries the Scope the
// page had when the person sent it, in scopeHeader: the one that sends
// decides for its turn, as in a chat the Studio answers, and a page that
// only opens the chat, in another tab or browser, changes nothing. A
// change the person makes in the Scope menu while the chat is open counts
// at once, from the session's next tool call (POST .../scope): a library
// taken away is not searched in the rest of a running turn.
//
// The session is told of a change once, with its next message, after what
// the person typed (studioWords), so the chat shows their words
// as they typed them. A message typed in piko's own terminal has the
// chat's last scope.

// scopeHeader is the chat's Scope as the page had it when the person
// sent: JSON, URL-encoded, with the chat stream's fields library,
// labelScope and tools (tools left out where the page does not know them).
const scopeHeader = "X-Studio-Scope"

// scopeSent is a Scope the page sent: the chat stream's fields, and
// whether it named the tools.
type scopeSent struct {
	body  streamBody
	tools bool
}

// parseScope reads a Scope as the page sends it, nil for none or one that
// is not JSON.
func parseScope(raw []byte) *scopeSent {
	var o map[string]json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &o) != nil || o == nil {
		return nil
	}
	s := &scopeSent{}
	if json.Unmarshal(raw, &s.body) != nil {
		return nil
	}
	_, s.tools = o["tools"]
	return s
}

// scopeOfRequest is the Scope r carries in scopeHeader, nil for none.
func scopeOfRequest(r *http.Request) *scopeSent {
	h := r.Header.Get(scopeHeader)
	if h == "" {
		return nil
	}
	raw, err := url.QueryUnescape(h)
	if err != nil {
		return nil
	}
	return parseScope([]byte(raw))
}

// takeScope keeps s on the chat's link: its tool calls run in it from now
// on. It answers what the session was told last of its Scope (toldOf) and
// the Scope now, with what the session is to be told of it (scopeWords):
// scopeToTell says what it is told. A link from before ScopeTold keeps
// the Scope it had as the one the session was told of, for a change made
// before its next message.
func (m *Module) takeScope(r *http.Request, c *conversations.Conversation, s *scopeSent) (was, now *conversations.ScopeTold) {
	l := c.PWCode
	was = m.toldOf(r, l.Library, l.LabelScope, l.ScopeTold, l.ScopeNote)
	var next conversations.PWCodeLink
	said := m.pwScope(r, &s.body, &next)
	now = m.scopeHeld(r, next.Library, next.LabelScope, said)
	m.changeLink(c, func(l *conversations.PWCodeLink) {
		l.ScopeTold = toldKept(l.ScopeTold, l.ScopeNote, was)
		l.Library, l.LabelScope = next.Library, next.LabelScope
		if s.tools {
			l.Tools = next.Tools
		}
	})
	return was, now
}

// scopeChangeRule is what a session told of a narrower Scope is to do with
// what it found before.
const scopeChangeRule = "What came earlier in this chat from a library or label outside this scope is not to be used for this request unless the person asks for it, and do not read those libraries' folders in other ways (your own shell or file tools) either."

// scopeChanged is what a session is told of a Scope changed to said (what
// scopeWords says of it): "" is a Scope with no limit. lifted is a limit
// taken away from a Scope that keeps another (scopeLifted), said first.
func scopeChanged(said, lifted string) string {
	switch {
	case said == "":
		return "The person changed this chat's Scope: it no longer limits the libraries or labels, so the Studio's tools search every library the person may use again."
	case lifted != "":
		return "The person changed this chat's Scope: " + lifted + " " + said + " " + scopeChangeRule
	}
	return "The person changed this chat's Scope. " + said + " " + scopeChangeRule
}

// scopeRoutes: POST /api/chat/pwcode/{id}/scope, a change the person made
// in the open chat's Scope menu, or under +, Tools, which counts from the
// session's next tool call. The same for a chat an outside harness
// answers. A chat with neither, or one on another computer over a relay
// (its tools are the person's, not the chat's), is left as it is.
func (m *Module) scopeRoutes(h func(pattern string, fn func(http.ResponseWriter, *http.Request) error)) {
	h("POST /api/chat/pwcode/{id}/scope", func(w http.ResponseWriter, r *http.Request) error {
		c, err := m.ownPWChat(r, r.PathValue("id"))
		if err != nil {
			return err
		}
		rb, err := reqbody.Read(r)
		if err != nil {
			return writeProblem(w, http.StatusBadRequest, apiMessage(err))
		}
		s := parseScope(rb.Raw)
		if s == nil {
			return writeProblem(w, http.StatusBadRequest, "The body is not a Scope.")
		}
		took := false
		if l := c.PWCode; l != nil && l.Session != "" && !l.Relay {
			m.takeScope(r, c, s)
			took = true
		}
		if l := c.Harness; l != nil && l.ID != "" {
			was := m.toldOf(r, l.Library, l.LabelScope, l.ScopeTold, l.ScopeNote)
			var next conversations.HarnessLink
			m.harnessScope(r, &s.body, &next)
			m.Conv.UpdateHarness(c.ID, l.ID, func(l *conversations.HarnessLink) {
				l.ScopeTold = toldKept(l.ScopeTold, l.ScopeNote, was)
				l.Library, l.LabelScope = next.Library, next.LabelScope
				if s.tools {
					l.Tools = next.Tools
				}
			})
			took = true
		}
		return reqbody.OK(w, reqbody.O("took", took))
	})
}
