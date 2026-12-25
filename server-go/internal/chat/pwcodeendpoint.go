package chat

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/agentsites"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
)

// A chat on an endpoint of piko's list starts in the Studio's endpoint
// daemon (pwcode/endpointdaemon.go) only where the entry is one the Studio
// made, or no ACTIVATE sign-in lets the account's piko answer
// (endpointDaemonFor, pwcode/endpointwho.go); on an entry the person made,
// with a sign-in, it starts in the account's daemon as before. Either way
// it stays where it began, whatever the sign-in becomes. Nothing moves it
// but the person's own pick of another model in it.

// endpointDaemonFor reports whether a first message on model, an
// endpoint's, goes to the endpoint daemon: the entry is one the Studio made
// (Install and use my endpoint, or Settings, piko), whatever the sign-in;
// or there is no ACTIVATE sign-in that lets the account's piko answer.
func (m *Module) endpointDaemonFor(r *http.Request, model string) bool {
	name, ok := pwcode.EndpointModel(model)
	s := pwSites()
	if !ok || s == nil || !s.Daemon.EndpointsOn() {
		return false
	}
	return s.Daemon.EndpointOurs(name) || !m.chatSignedIn(r)
}

// endpointTarget is the target of a chat on model, an endpoint's: the
// endpoint daemon, in the chat's folder, for r.
func (m *Module) endpointTarget(r *http.Request, link *conversations.PWCodeLink, folder, model string) (*pwTarget, error) {
	s := pwSites()
	if s == nil {
		return nil, pwErr(409, "piko is not set up on this Studio.")
	}
	server, ok := pwcode.EndpointModel(model)
	if !ok {
		return nil, pwErr(409, "This chat's model, "+model+", is not one of your endpoints'.")
	}
	if !s.Daemon.EndpointsOn() {
		return nil, pwErr(409, "This chat is on your endpoint "+server+", and this Studio does not run piko for endpoints now, so it is sent nothing.")
	}
	// Its key in a variable: the endpoint daemon is not given the person's
	// variables, so the Studio says so, and piko is sent nothing.
	if env := s.Daemon.EndpointKeyEnv(server); env != "" {
		return nil, pwErr(409, pwcode.KeyInVariable(server, env))
	}
	// The session works in the shared library's folder as the Studio, as
	// pwcodeTargetIn's on a Studio of one: the same second line.
	if err := m.mainGate(r); err != nil {
		return nil, err
	}
	s.Daemon.SetLinkedEndpointURL(m.linkedEndpointURL)
	t := &pwTarget{client: s.Daemon.Endpoint(), site: agentsites.Local, workspace: m.A.Cfg.KBRoot, endpoint: server, endpointModel: model}
	switch {
	case link != nil && link.Workspace != "":
		t.workspace, t.folderPicked = link.Workspace, link.Picked
	case folder != "":
		t.workspace, t.folderPicked = folder, true
	}
	return t, nil
}

// newEndpointModel is the endpoint model a first message's session starts
// on in the endpoint daemon, "" where it starts as before: a chat with a
// session keeps its daemon, one on another machine is that machine's, only
// with the endpoint daemon on, and only where endpointDaemonFor says so.
// The model is the one the page shows before the first message: the pick,
// else the person's last, else Settings' default.
func (m *Module) newEndpointModel(r *http.Request, prior *conversations.PWCodeLink, machine, picked, last string) string {
	if prior != nil && prior.Session != "" || machine != "" && machine != directMachine {
		return ""
	}
	s := pwSites()
	if s == nil || !s.Daemon.EndpointsOn() {
		return ""
	}
	model := picked
	if model == "" && prior != nil {
		// A chat moved to an endpoint: the model it was moved to.
		model = prior.Model
	}
	if model == "" {
		model = last
	}
	if model == "" {
		model = m.eff().PWCodeModel
	}
	if !m.endpointDaemonFor(r, model) {
		return ""
	}
	return model
}

// endpointWhy is why a chat on an endpoint is not answered now, "" where
// it is.
func endpointWhy(l *conversations.PWCodeLink) string {
	if s := pwSites(); s == nil || !s.Daemon.EndpointsOn() {
		return "This chat is on your endpoint " + l.Endpoint + ", and this Studio does not run piko for endpoints now, so it is sent nothing."
	}
	return ""
}

// pwcodeEndpointRoutes: going on at an endpoint's new address, and starting
// the endpoint daemon again where a sign-in was left in its empty folder.
func (m *Module) pwcodeEndpointRoutes(h func(pattern string, fn func(http.ResponseWriter, *http.Request) error)) {
	h("POST /api/chat/pwcode/{id}/endpoint/continue", func(w http.ResponseWriter, r *http.Request) error {
		c, _, err := m.ownPWCode(r)
		if err != nil {
			return err
		}
		if c.PWCode.Endpoint == "" {
			return pwErr(409, "This chat is not on an endpoint of piko's.")
		}
		// The address the person was shown: only that one is gone on at.
		b, err := reqbody.Read(r)
		if err != nil {
			return pwErr(400, apiMessage(err))
		}
		to, _ := b.M()["to"].(string)
		if to == "" {
			return pwErr(400, "Which address? Send {\"to\": ...}, the address the person was shown.")
		}
		name, now, err := pwSites().Daemon.AcceptEndpointURL(r.Context(), c.PWCode.Session, to)
		if mv := pwcode.EndpointMoved(err); mv != nil {
			return writeProblemWith(w, http.StatusConflict, mv.Error(), "endpoint", mv.JSON())
		}
		if err != nil {
			return pwErr(409, err.Error())
		}
		m.Conv.UpdatePWCode(c.ID, c.PWCode.Session, func(l *conversations.PWCodeLink) { l.Endpoint, l.EndpointURL = name, now })
		m.A.Log.Info("piko chat: goes on at its endpoint's new address", "conversation", c.ID, "endpoint", name, "host", hostOf(now))
		return reqbody.OK(w, reqbody.O("endpoint", name, "host", hostOf(now)))
	})
	h("POST /api/chat/pwcode/{id}/move", m.pwcodeMove)
	h("POST /api/chat/pwcode/endpoint/start-again", func(w http.ResponseWriter, r *http.Request) error {
		if m.A.Cfg.AuthEnabled() {
			return pwErr(404, "Not on a Studio several people use.")
		}
		s := pwSites()
		if s == nil || !s.Daemon.EndpointsOn() {
			return pwErr(409, "This Studio runs no piko for endpoints.")
		}
		if _, err := s.Daemon.StartEndpointAgain(r.Context()); err != nil {
			return pwErr(409, err.Error())
		}
		m.A.Log.Info("piko: the endpoint daemon was started again with a new, empty sign-in folder")
		return reqbody.OK(w, reqbody.O("started", true))
	})
}

// MoveSentence is what a move sends, said before it: the chat so far goes
// to host.
func MoveSentence(host string) string { return "This sends the chat so far to " + host + "." }

// pwcodeMove moves a chat to a model of another owner: from its endpoint to
// ACTIVATE or another endpoint, or from ACTIVATE to an endpoint. Only once
// the person has been told what it sends (confirmed): without, it answers
// the sentence and moves nothing. The chat's session is left as it is; the
// next message makes one where the model is, and gives it the chat so far.
func (m *Module) pwcodeMove(w http.ResponseWriter, r *http.Request) error {
	c, _, err := m.ownPWCode(r)
	if err != nil {
		return err
	}
	b, err := reqbody.Read(r)
	if err != nil {
		return pwErr(400, apiMessage(err))
	}
	asked := b.M()
	model, _ := asked["model"].(string)
	model = strings.TrimSpace(model)
	if model == "" {
		return pwErr(400, "Which model? Send {\"model\": ..., \"confirmed\": true}.")
	}
	if m.Conv.Answering(c.ID) || m.following(c.ID) {
		return pwErr(409, "A reply is being written in this chat; move it when it ends.")
	}
	to, onEndpoint := pwcode.EndpointModel(model)
	from := c.PWCode.Endpoint
	if to == from {
		return pwErr(409, "This chat is there already: pick the model in its menu.")
	}
	s := pwSites()
	host, where := "ACTIVATE", "ACTIVATE"
	if onEndpoint && from == "" && s != nil && !s.Daemon.EndpointOurs(to) && m.chatSignedIn(r) {
		// The account's piko takes the person's own entry in the session
		// it has, as it did before the endpoint daemon.
		return pwErr(409, "This chat's piko takes the models of your endpoint "+to+" itself: pick the model in the chat's menu.")
	}
	if onEndpoint {
		if s == nil || !s.Daemon.EndpointsOn() {
			return pwErr(409, "This Studio runs no piko for endpoints.")
		}
		u := s.Daemon.EndpointURLNow(to)
		if u == "" {
			return pwErr(409, "piko's list has no endpoint "+to+".")
		}
		host, where = hostOf(u), withoutUser(u)
	}
	said := MoveSentence(host)
	// Moved only to where the sentence the person read said: "where" is
	// that address, which the confirmation sends back.
	shown, _ := asked["to"].(string)
	if confirmed, _ := asked["confirmed"].(bool); !confirmed || shown != where {
		return reqbody.JSON(w, http.StatusConflict, reqbody.O("error", said, "move", reqbody.O("to", where, "host", host, "sentence", said)))
	}
	// What goes is the link to the old session: its id, its page, and two
	// bookmarks into the chat for it, the last message it saw (LastMessage)
	// and the turns it was still owed (Owed: two message ids, no text).
	// The chat's messages, all the person typed, stay in its record; the
	// next message makes a session with none, which is given every one of
	// them from the start.
	m.Conv.UpdatePWCode(c.ID, c.PWCode.Session, func(l *conversations.PWCodeLink) {
		l.Session, l.LastMessage, l.Owed, l.URL = "", "", nil, ""
		l.Endpoint, l.EndpointURL, l.Model, l.ModelNote = to, "", model, ""
	})
	m.A.Log.Info("piko chat: moved to another model's owner; its next message carries the chat so far", "conversation", c.ID, "from", firstNonEmpty(from, "ACTIVATE"), "to", firstNonEmpty(to, "ACTIVATE"), "host", host)
	return reqbody.OK(w, reqbody.O("moved", true, "to", host, "model", model))
}

// withoutUser is u without a name and password.
func withoutUser(u string) string {
	p, err := url.Parse(u)
	if err != nil || p.User == nil {
		return u
	}
	p.User = nil
	return p.String()
}
