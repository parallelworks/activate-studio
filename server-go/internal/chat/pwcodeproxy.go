package chat

import (
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/websocket"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/codesessions"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/pwssh"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
	"github.com/parallelworks/activate-studio/server-go/internal/sessions"
)

// A pw code chat is shown with @parallelworks/piko's session view, the one
// PW Code on the web shows a session with: its transcript, its live feed,
// its approvals, asks and plans, and its composer with the session's mode,
// model and effort. That view calls the platform's own routes for the
// session (/api/code/machines/{machine}/sessions/{id}...) and opens its
// event feed. The Studio serves both at its own origin, for the viewer's
// own pw code chats only, and sends each on: through the platform's relay
// as the viewer for a session on another machine, or to the daemon the
// Studio reaches for a session it drives directly. The platform passes the
// daemon's bodies through unchanged, so the shapes are the same either way.
//
// What the view may send is pwcode.ProxyRoute's list. A change of the
// session's permission mode is the viewer's own, made with their own
// credential, logged, and held to the machine's remote ceiling for a
// relayed session; the Studio's own account never changes a mode.

// directMachine is the machine id the Studio's pages name a session it
// reaches directly with: its own daemon, or the person's on its cluster.
const directMachine = "studio"

// proxyMachine is the machine id a chat's session is shown under.
func proxyMachine(l *conversations.PWCodeLink) string {
	if l.Relay {
		return l.Machine
	}
	return directMachine
}

// The permission modes in order of authority. plan is not set this way.
var modeRank = map[string]int{"read-only": 0, "accept-edits": 1, "auto": 2, "bypass-permissions": 3}

// defaultRemoteCeiling is the ceiling a machine that names none holds a
// remote caller to (pw code's permissions.DefaultRemoteCeiling).
const defaultRemoteCeiling = "accept-edits"

// settingsFields are the session settings the Studio's view changes.
var settingsFields = map[string]bool{"permissionMode": true, "model": true, "effort": true}

// writeProblem answers as the platform does (application/problem+json), so
// the view's error words read it.
func writeProblem(w http.ResponseWriter, status int, msg string) error {
	return writeProblemWith(w, status, msg)
}

// writeProblemWith is writeProblem with more members, as NewObject has them.
func writeProblemWith(w http.ResponseWriter, status int, msg string, more ...any) error {
	if status < 400 {
		status = http.StatusBadGateway
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	b, _ := jsonv.Marshal(jsonv.NewObject(append([]any{"title", http.StatusText(status), "status", status, "detail", msg}, more...)...))
	_, _ = w.Write(b)
	return nil
}

// noPageSession is the answer for a session of the Code page's that is not
// the viewer's to see here: there is none, or another person's chat
// started it.
const noPageSession = "This Studio has no piko session of yours with that id."

// asPage is err as the Code page's session c answers it: a session the
// daemon does not have is answered as one in another person's chat is.
func asPage(c *conversations.Conversation, err error) error {
	if c.ID == "" {
		if status, _ := problemOf(err); status == http.StatusNotFound {
			return pwErr(404, noPageSession)
		}
	}
	return err
}

// proxyErr answers err from the session of chat c. A chat's own session
// pw code no longer has, asked of the session itself (a route an older pw
// code lacks is not found too), is said in one line (viewGone); the chat
// reads its link again (useChatLink) and shows its own thread with it.
func (m *Module) proxyErr(w http.ResponseWriter, r *http.Request, c *conversations.Conversation, t *pwTarget, err error) error {
	if c.ID != "" && !t.relay && pwcode.NotStored(err) {
		if _, gerr := pwcode.GetSession(r.Context(), t.client, c.PWCode.Session); pwcode.NotStored(gerr) {
			w.Header().Set("X-Studio-Chat-Moved", c.ID)
			return m.writeErr(w, m.viewGone(r.Context(), r, c, t))
		}
	}
	return m.writeErr(w, asPage(c, err))
}

// problemOf is an error's status and words for the reader.
func problemOf(err error) (int, string) {
	var de *pwcode.DaemonError
	if errors.As(err, &de) {
		return de.Status, strings.TrimPrefix(pwssh.Plain(de.Message), "piko daemon: ")
	}
	status := http.StatusBadGateway
	if s := apiStatus(err); s != 0 {
		status = s
	}
	return status, apiMessage(err)
}

// proxiedSession is the viewer's own chat with the session the path names,
// and its daemon reached as them. A session no chat of theirs holds is the
// Code page's (pageSession).
func (m *Module) proxiedSession(r *http.Request) (*conversations.Conversation, *pwTarget, error) {
	id := r.PathValue("id")
	c := m.ownChats(r)[id]
	if c == nil || c.PWCode == nil {
		return m.pageSession(r)
	}
	if m := r.PathValue("machine"); m != proxyMachine(c.PWCode) && !movedFrom(c, m) {
		return nil, nil, pwErr(404, "That piko session is not on this machine.")
	}
	if _, err := m.ownPWChat(r, c.ID); err != nil {
		return nil, nil, err
	}
	t, err := m.pwcodeTarget(r.Context(), r, c.PWCode)
	if err != nil {
		return nil, nil, err
	}
	if t.site != c.PWCode.Site {
		return nil, nil, pwErr(409, "This chat's piko session is on "+firstNonEmpty(c.PWCode.MachineName, c.PWCode.Site)+", which this Studio does not reach for you.")
	}
	return c, t, nil
}

// pageSession is a session the Code page shows in its own pane, which no
// chat of the viewer's holds: reached as the viewer, by the same two ways a
// chat is. "studio" is their own pw code where the Studio drives it
// (pwcodeDaemon: this computer's on a Studio one person uses, else their
// own daemon on its cluster, with their own sign-in or key); another
// machine's is reached through the platform with their credential, which
// answers for their sessions only. The Studio's account is never used. The
// conversation it stands under has no id, so nothing is kept of it here.
func (m *Module) pageSession(r *http.Request) (*conversations.Conversation, *pwTarget, error) {
	id, machine := r.PathValue("id"), r.PathValue("machine")
	if !pwcode.IsRouteID(id) || !pwcode.IsRouteID(machine) {
		return nil, nil, pwErr(404, "No such session.")
	}
	if codesessions.CrossSite(r) {
		return nil, nil, pwErr(403, "Sessions are directed from the Studio's own pages.")
	}
	link := &conversations.PWCodeLink{Session: id, Machine: machine, Continued: true}
	c := &conversations.Conversation{PWCode: link}
	if machine == directMachine {
		if why := m.pwcodeUnavailable(r.Context(), r); why != "" {
			if pe := m.lastRefused(r, why); pe != nil {
				return nil, nil, pe
			}
			return nil, nil, pwErr(409, why)
		}
		client, site, err := m.pwcodeDaemon(r)
		if err != nil {
			return nil, nil, err
		}
		link.Site = site
		return c, &pwTarget{client: client, site: site}, m.inAnothersChat(id)
	}
	link.Relay, link.Site = true, pwcode.RelaySite(machine)
	t, err := m.relayTarget(r, link)
	if err != nil {
		return nil, nil, err
	}
	return c, t, m.inAnothersChat(id)
}

// inAnothersChat refuses a session that a chat here started, for a viewer
// none of whose chats runs in it. One a chat only continued began outside
// the Studio, and the chat is no more its owner than the viewer is: pw code
// there, asked as the viewer, says whether it is theirs, as of any session
// (people who log in to a machine as one account share its sessions, and
// the first to continue one does not take it from the others). It is asked
// last, so the viewer who could not reach the session's machine is told so
// as of any session there.
func (m *Module) inAnothersChat(session string) error {
	for _, o := range m.Conv.List() {
		if l := o.PWCode; l != nil && l.Session == session && !l.BegunElsewhere() {
			m.A.Log.Info("piko: a session was not shown on the Code page: another person's chat started it", "session", session, "conversation", o.ID)
			return pwErr(404, noPageSession)
		}
	}
	return nil
}

// personsOwn is r marked as a person's own action where it is one: a
// request of a session's or a machine's that is not a GET (a message, a
// stop, an answer). What it asks of piko on this computer is asked even
// where piko is kept as not answering (pwcode.Asked), reads included.
func personsOwn(r *http.Request) *http.Request {
	if r.Method == http.MethodGet {
		return r
	}
	return r.WithContext(pwcode.Asked(r.Context()))
}

func (m *Module) pwcodeProxyRoutes(h func(pattern string, fn func(http.ResponseWriter, *http.Request) error)) {
	for _, method := range []string{"GET", "POST", "PATCH", "DELETE"} {
		h(method+" /api/code/machines/{machine}/sessions/{id}", m.codeProxy)
		h(method+" /api/code/machines/{machine}/sessions/{id}/{rest...}", m.codeProxy)
	}
	h("GET /api/pwcode-feed/machines/{machine}/sessions/{id}/events", m.codeFeed)
	h("GET /api/chat/pwcode/{id}/machine", m.codeMachine)
	h("GET /api/chat/pwcode/starting", m.pikoStarting)
	h("POST /api/chat/pwcode/starting/end", m.endSendWait)
	h("GET /api/chat/pwcode/{id}/sends", m.sendsKept)
	h("GET /api/code/sessions", m.codeListing)
	h("POST /api/chat/pwcode/{id}/follow", m.codeFollow)
	h("POST /api/chat/pwcode/names", m.codeNames)
	// Followed by an open page (internal/live), which reads with GET.
	h("GET /api/chat/pwcode/names", m.codeNames)
	h("GET /api/chat/pwcode/kept", m.endpointKept)
	for _, method := range []string{"GET", "POST", "DELETE"} {
		h(method+" /api/code/machines/{machine}/claude-code/{rest...}", m.codeAccounts)
	}
}

// machineTarget is the viewer's own pw code on a machine: directMachine is
// the one the Studio drives for them (this Studio's when no one signs in,
// else theirs on the cluster the Studio runs on, reached with their own
// key), and any other is one of their machines through ACTIVATE, which
// answers only for the person's own.
func (m *Module) machineTarget(r *http.Request, machine string) (pwcode.Client, error) {
	if machine != directMachine {
		if !pwcode.IsRouteID(machine) {
			return nil, pwErr(404, "Not a machine.")
		}
		return m.relayClient(r, machine)
	}
	c, _, err := m.pwcodeDaemon(r)
	return c, err
}

// codeAccounts sends the account panel's requests on to the viewer's own
// pw code on the machine: its Claude Code accounts, their models, signing
// one in, removing one and moving its sessions. A change is logged.
func (m *Module) codeAccounts(w http.ResponseWriter, r *http.Request) error {
	r = personsOwn(r)
	suffix := "/" + r.PathValue("rest")
	key := pwcode.MachineRoute(r.Method, suffix)
	if key == "" {
		return writeProblem(w, http.StatusNotFound, "The Studio does not send this to piko; do it in piko on the web or where piko runs.")
	}
	if why := pwcode.ClaudeCodeOff(r.Context()); why != "" {
		return writeProblem(w, http.StatusForbidden, why)
	}
	machine := r.PathValue("machine")
	client, err := m.machineTarget(r, machine)
	if err != nil {
		return m.writeErr(w, err)
	}
	var body any
	if r.Method == http.MethodPost {
		rb, err := reqbody.Read(r)
		if err != nil {
			return writeProblem(w, http.StatusBadRequest, apiMessage(err))
		}
		if rb.Present {
			if body, err = jsonv.Decode(rb.Raw); err != nil {
				return writeProblem(w, http.StatusBadRequest, "The body is not JSON.")
			}
		} else {
			body = jsonv.NewObject()
		}
	}
	route := "/v1/claude-code" + suffix
	if q := r.URL.RawQuery; q != "" {
		route += "?" + q
	}
	v, err := client.Call(r.Context(), r.Method, route, body, 0)
	if err != nil {
		return m.writeErr(w, err)
	}
	switch key {
	case "DELETE /accounts/{name}", "POST /accounts/{name}/move", "POST /logins":
		m.A.Log.Info("piko: Claude Code account change", "user", userID(r), "machine", machine, "action", key, "route", suffix)
	}
	if v == nil {
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	return reqbody.OK(w, v)
}

// imageTypes are what a session's image is served as: pictures only, never
// a page or an SVG, which could run script from the Studio's origin.
var imageTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

// maxImage is the largest image the Studio passes on.
const maxImage = 25 << 20

// imageBodyLimit is the largest image the session view saves with a
// session: pw code takes an image of up to 5 MiB, sent as base64 in JSON,
// which is a third larger. Under the 1 MiB every other request is held to,
// a screenshot past about 750 KB was refused and never reached the model.
const imageBodyLimit = 8 << 20

// codeImage passes one of the session's images on as the session's
// machine serves it.
func (m *Module) codeImage(w http.ResponseWriter, r *http.Request, c *conversations.Conversation, t *pwTarget, route string) error {
	g, ok := t.client.(pwcode.ByteGetter)
	if !ok {
		return writeProblem(w, http.StatusNotImplemented, "The Studio cannot read this session's images.")
	}
	b, err := g.GetBytes(r.Context(), route, maxImage)
	if err != nil {
		return m.writeErr(w, asPage(c, err))
	}
	typ, _, _ := strings.Cut(b.Type, ";")
	typ = strings.ToLower(strings.TrimSpace(typ))
	if !imageTypes[typ] {
		return writeProblem(w, http.StatusBadGateway, "The session's machine did not answer with a picture.")
	}
	w.Header().Set("Content-Type", typ)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	_, _ = w.Write(b.Body)
	return nil
}

// codeStream hands a session's transcript on as it arrives, so the end the
// daemon sends first is drawn while the rest is on its way: read whole, a
// long session's took seconds before anything showed. Only a JSON answer
// is passed on, with none of the machine's or platform's other headers;
// a refusal is the route's usual error. A daemon without the route (an
// older pw code) is read once whole here and answered in the same form,
// so the page does not ask twice, one after the other.
func (m *Module) codeStream(w http.ResponseWriter, r *http.Request, c *conversations.Conversation, t *pwTarget, g pwcode.StreamGetter, route string) error {
	s, err := g.GetStream(r.Context(), route)
	if err != nil {
		var de *pwcode.DaemonError
		if errors.As(err, &de) && (de.Status == http.StatusNotFound || de.Status == http.StatusMethodNotAllowed) {
			return m.transcriptFromDetail(w, r, c, t)
		}
		return m.writeErr(w, asPage(c, err))
	}
	defer s.Body.Close()
	typ, _, _ := strings.Cut(s.Type, ";")
	if strings.ToLower(strings.TrimSpace(typ)) != "application/json" {
		return writeProblem(w, http.StatusBadGateway, "The session's machine did not answer with a transcript.")
	}
	// The page opens a chat by its transcript: the chat is filled from its
	// session, read past this answer.
	m.fillOnTranscript(c, t.client)
	m.settleLostOnOpen(r.Context(), c, t.client)
	// The chat's last turn is read from the transcript on its way.
	turns := m.transcriptTurnEnd(c)
	defer turns.Close()
	writeStreamed(w, r, func(out io.Writer, flush func()) {
		// Without the Studio's words after what the person typed
		// (toldcut.go); the chat's last turn is read from it whole.
		cut := &toldStream{m: m, out: out}
		defer cut.Flush()
		buf := make([]byte, 32<<10)
		reading := true
		for {
			n, rerr := s.Body.Read(buf)
			if n > 0 {
				if _, werr := cut.Write(buf[:n]); werr != nil {
					return
				}
				flush()
				if reading {
					_, terr := turns.Write(buf[:n])
					reading = terr == nil
				}
			}
			if rerr != nil {
				// The status is sent: a transcript cut short is not JSON,
				// and the page reads it again.
				return
			}
		}
	})
	return nil
}

// transcriptTail is how many history items the end of a transcript built
// here holds when the page does not say: the daemon's own default.
const transcriptTail = 200

// transcriptFromDetail answers a transcript read from the session's whole
// detail, as a daemon with the route does: its end first, the earlier
// history after it.
func (m *Module) transcriptFromDetail(w http.ResponseWriter, r *http.Request, c *conversations.Conversation, t *pwTarget) error {
	route := "/v1/sessions/" + url.PathEscape(c.PWCode.Session)
	if p := r.URL.Query().Get("previews"); p != "" {
		route += "?" + url.Values{"previews": {p}}.Encode()
	}
	readAt := time.Now()
	v, err := t.client.Call(r.Context(), http.MethodGet, route, nil, 0)
	if err != nil {
		return m.proxyErr(w, r, c, t, err)
	}
	o := jsonv.Obj(v)
	if o == nil {
		return writeProblem(w, http.StatusBadGateway, "The session's machine did not answer with a transcript.")
	}
	// The chat opened is filled from what was read for it.
	m.keepTurnEnd(c, v)
	m.fillOnOpen(c, v)
	m.settleLost(c.ID, v, readAt)
	m.settleSteers(c.ID, v, readAt)
	// The page reads it without the Studio's words (toldcut.go).
	o = jsonv.Obj(m.cutToldOf(o))
	if !t.relay {
		o.Set("machineId", directMachine)
	}
	n := transcriptTail
	if q, err := strconv.Atoi(r.URL.Query().Get("tail")); err == nil && q > 0 && q < 10000 {
		n = q
	}
	history := jsonv.Arr(jsonv.Path(o, "history"))
	at := max(0, len(history)-n)
	tail := o.Clone()
	tail.Set("history", append([]any{}, history[at:]...))
	// Where the end begins, so the view keeps each message's row as the
	// earlier history arrives.
	if at > 0 {
		tail.Set("historyStart", at)
	}
	head, err := jsonv.Marshal(tail)
	if err != nil {
		return err
	}
	older, err := jsonv.Marshal(append([]any{}, history[:at]...))
	if err != nil {
		return err
	}
	writeStreamed(w, r, func(out io.Writer, flush func()) {
		_, _ = out.Write([]byte(`{"tail":`))
		_, _ = out.Write(head)
		flush()
		_, _ = out.Write([]byte(`,"older":`))
		_, _ = out.Write(older)
		_, _ = out.Write([]byte(`}`))
	})
	return nil
}

// writeStreamed answers 200 with JSON that write produces a part at a
// time, each part sent as it is flushed: gzipped for a browser that takes
// that, a part at a time, so the start still arrives first.
func writeStreamed(w http.ResponseWriter, r *http.Request, write func(out io.Writer, flush func())) {
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	h.Add("Vary", "Accept-Encoding")
	var out io.Writer = w
	var zw *gzip.Writer
	if acceptsGzip(r.Header.Get("Accept-Encoding")) {
		h.Set("Content-Encoding", "gzip")
		zw, _ = gzip.NewWriterLevel(w, gzip.BestSpeed)
		out = zw
	}
	w.WriteHeader(http.StatusOK)
	write(out, func() {
		if zw != nil {
			_ = zw.Flush()
		}
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	})
	if zw != nil {
		_ = zw.Close()
	}
}

// acceptsGzip reports whether an Accept-Encoding takes gzip.
func acceptsGzip(accept string) bool {
	for _, part := range strings.Split(accept, ",") {
		name, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		if !strings.EqualFold(strings.TrimSpace(name), "gzip") {
			continue
		}
		q := strings.ReplaceAll(strings.TrimSpace(params), " ", "")
		return q != "q=0" && q != "q=0.0" && q != "q=0.00" && q != "q=0.000"
	}
	return false
}

// changeLink changes what chat c keeps of its pw code session, as it is now
// (Store.UpdatePWCode), and c's own copy with it; false when the chat has
// gone on in another session, or is the Code page's own pane.
func (m *Module) changeLink(c *conversations.Conversation, change func(l *conversations.PWCodeLink)) bool {
	now := m.Conv.UpdatePWCode(c.ID, c.PWCode.Session, change)
	if now == nil {
		return false
	}
	c.PWCode = now
	return true
}

// codeFollow moves the viewer's chat to the session its session was
// cleared into (/clear makes a new one, here or wherever the session is
// directed from), so the chat goes on with it as PW Code on the web does.
// Only a session the chat's own target reaches, as the viewer, in the same
// workspace, is followed.
func (m *Module) codeFollow(w http.ResponseWriter, r *http.Request) error {
	c, t, err := m.ownPWCode(r)
	if err != nil {
		return err
	}
	rb, err := reqbody.Read(r)
	if err != nil {
		return err
	}
	v, _ := jsonv.Decode(rb.Raw)
	next := jsonv.String(jsonv.Path(v, "session"))
	if !pwcode.IsRouteID(next) {
		return pwErr(400, "Not a piko session id.")
	}
	if next == c.PWCode.Session {
		return reqbody.OK(w, reqbody.O("session", next))
	}
	ctx := r.Context()
	was, err := pwcode.GetSession(ctx, t.client, c.PWCode.Session)
	if err != nil {
		return err
	}
	now, err := pwcode.GetSession(ctx, t.client, next)
	if err != nil {
		return err
	}
	if ws := jsonv.String(jsonv.Path(was, "workspace")); ws == "" || ws != jsonv.String(jsonv.Path(now, "workspace")) {
		return pwErr(409, "That session is not this chat's session cleared: it works in another folder.")
	}
	// It is another session: at an address of its own, and told of neither
	// the chat's scope nor, on another machine, the Studio. The chat it was
	// cleared of is not given back to it.
	page := ""
	if t.relay {
		page = m.sessionPage(c.PWCode.Machine, next)
	} else if st, err := pwcode.SessionState(ctx, t.client, next); err == nil {
		page = jsonv.String(jsonv.Path(st, "remoteUrl"))
	}
	from := c.PWCode.Session
	if !m.changeLink(c, func(l *conversations.PWCodeLink) {
		l.Session, l.URL, l.Owed, l.ScopeNote, l.ScopeTold = next, page, nil, "", nil
		l.Untold = l.Untold || l.HasTools
	}) {
		// Another page of the chat may have followed it first.
		if now := m.Conv.Get(c.ID); now == nil || now.PWCode == nil || now.PWCode.Session != next {
			return pwErr(409, "This chat has gone on in another session. Reload it to go on there.")
		}
		return reqbody.OK(w, reqbody.O("session", next))
	}
	m.A.Log.Info("piko chat: followed a cleared session", "user", userID(r), "conversation", c.ID, "from", from, "to", next, "site", c.PWCode.Site)
	return reqbody.OK(w, reqbody.O("session", next))
}

// codeProxy sends one of the view's requests on to the session.
func (m *Module) codeProxy(w http.ResponseWriter, r *http.Request) error {
	r = personsOwn(r)
	suffix := ""
	if rest := r.PathValue("rest"); rest != "" {
		suffix = "/" + rest
	}
	key := pwcode.ProxyRoute(r.Method, suffix)
	if key == "" {
		return writeProblem(w, http.StatusNotFound, "The Studio does not send this to a piko session; do it in piko on the web or where the session runs.")
	}
	// A chat the page names that is not there for the person: held to the
	// stream's rule before anything reaches piko (pwcodegonechat.go).
	if done, err := m.goneChatSession(w, r, key); done {
		return err
	}
	c, t, err := m.proxiedSession(r)
	if err != nil {
		return m.writeErr(w, err)
	}
	ctx := r.Context()
	id := c.PWCode.Session
	if key == "GET /claude-code/accounts" {
		if why := pwcode.ClaudeCodeOff(ctx); why != "" {
			return writeProblem(w, http.StatusForbidden, why)
		}
	}
	var body any
	if r.Method == http.MethodPost || r.Method == http.MethodPatch {
		limit := reqbody.Limit
		if key == "POST /images" {
			limit = imageBodyLimit
		}
		rb, err := reqbody.ReadUpTo(r, limit)
		if err != nil {
			return writeProblem(w, http.StatusBadRequest, apiMessage(err))
		}
		if rb.Present {
			if body, err = jsonv.Decode(rb.Raw); err != nil {
				return writeProblem(w, http.StatusBadRequest, "The body is not JSON.")
			}
		} else {
			body = jsonv.NewObject()
		}
	}
	if f := misnamedField(body); f != "" {
		return writeProblem(w, http.StatusBadRequest, "Not a field of this request: "+f+".")
	}
	// The view's first reads: a relayed session another pw code has open
	// on the host of the chat's machine moves the chat there, and the page
	// reads the chat again (X-Studio-Chat-Moved).
	if key == "GET " || key == "GET /transcript" {
		if nt, moved := m.holderCheck(r, c, t); moved {
			t = nt
			w.Header().Set("X-Studio-Chat-Moved", c.ID)
		}
	}
	if key == "GET /images/{ref}" || key == "GET /github-images/{asset}" {
		route := "/v1/sessions/" + url.PathEscape(id) + suffix
		if q := r.URL.RawQuery; q != "" {
			route += "?" + q
		}
		return m.codeImage(w, r, c, t, route)
	}
	if key == "GET /transcript" {
		if g, ok := t.client.(pwcode.StreamGetter); ok {
			route := "/v1/sessions/" + url.PathEscape(id) + suffix
			if q := r.URL.RawQuery; q != "" {
				route += "?" + q
			}
			return m.codeStream(w, r, c, t, g, route)
		}
	}
	// A message or steer piko's view sends again under its name (sendId):
	// one at a time. Once the checks below pass, a repeat gets the answer
	// kept for the first; with none kept, a message the chat keeps already
	// (the Studio restarted between) goes as it is, for the daemon's answer
	// to the first, and is not kept again.
	waitAt := r.PathValue("machine") + "/" + id
	sendID, sendAt, again := "", "", false
	if key == "POST /messages" || key == "POST /direction" {
		if sendID = jsonv.String(jsonv.Path(body, "sendId")); sendID != "" {
			sendAt = sendKey(r, c, key, sendID)
			release, err := m.oneSend(ctx, sendAt)
			if err != nil {
				return err
			}
			defer release()
			again = key == "POST /messages" && m.sentBefore(c.ID, sendID)
		}
	}
	// A message or steer to this computer's piko whose daemon is not
	// running starts it, and waits, before anything is asked of it
	// (pwcodesendstart.go).
	if key == "POST /messages" && m.startsForSend(t) && m.tookHeldSteer(waitAt, jsonv.Str(jsonv.Path(body, "text"))) {
		// The steer whose wait was ended, sent on as a message by piko's
		// view: not sent either, once.
		return notRunningProblem(w, waitEndedWhy)
	}
	started := false
	if sendsWork(key) && m.startsForSend(t) && !m.daemonTakes(ctx, t) {
		if done, werr := m.startedForSend(ctx, w, c, key, waitAt, sendID, body); done {
			return werr
		}
		started = true
	}
	var lastSeq int64
	// What the message brings the session besides the person's text: the
	// turns it is owed, a scope it has not been told of, and the Studio's
	// instructions (told).
	sentText, owed, told := "", "", false
	// toldNow: the Scope the session is told of with the message, kept
	// on its link once the message is sent (ScopeTold).
	var toldNow *conversations.ScopeTold
	// The Scope the page had when the person sent it: the session's tool
	// calls run in it from now on (pwcodescope.go). A session over a relay
	// calls the tools as the person, with no chat's Scope. A send the
	// Studio has already (again, or an answer kept for it) takes none: it
	// carries the Scope it began with, and a change the person made since
	// is the one that holds.
	var sent *scopeSent
	var wasTold, nowHeld *conversations.ScopeTold
	if scopeTakers[key] && !t.relay && !again && !m.sentAlready(sendAt) {
		if sent = scopeOfRequest(r); sent != nil {
			wasTold, nowHeld = m.takeScope(r, c, sent)
		}
	}
	switch key {
	case "PATCH /settings":
		if err := m.checkSettings(r, c, t, body); err != nil {
			return m.writeErr(w, err)
		}
	case "POST /approvals/{approval}":
		// A plan's answer names the mode the session leaves plan mode
		// into: held to the same rules as a settings change.
		if o := jsonv.Obj(body); o != nil && o.Has("mode") {
			if err := m.checkMode(r, c, t, jsonv.String(jsonv.Path(o, "mode"))); err != nil {
				return m.writeErr(w, err)
			}
		}
	case "POST /commands":
		if err := m.checkCommand(r, c, t, body); err != nil {
			return m.writeErr(w, err)
		}
	case "POST /plan":
		// Plan mode is a mode too: a limit of Read only leaves it out.
		if _, err := m.limitNow(ctx, r, t, pwcode.PlanMode); err != nil {
			return m.writeErr(w, err)
		}
	case "POST /direction", "POST /subagents/{sub}/messages", "POST /subagents/{sub}/direction":
		steer := jsonv.String(jsonv.Path(body, "text"))
		if err := m.refusedLine(steer); err != nil {
			return m.writeErr(w, err)
		}
		// A steer into the chat's turn carries the paths of its @[...]
		// links in the Studio's words, as a message does: the page and the
		// chat have the person's words (noteSteer, cutToldOf).
		if o := jsonv.Obj(body); o != nil && key == "POST /direction" {
			if with := m.withStudioWords(steer, m.linkedWords(r, c.ID, steer)); with != steer {
				o.Set("text", with)
			}
		}
	case "POST /messages":
		sentText = jsonv.String(jsonv.Path(body, "text"))
		if err := m.refusedLine(sentText); err != nil {
			return m.writeErr(w, err)
		}
		if again {
			break
		}
		if o := jsonv.Obj(body); o != nil {
			var words []string
			if c.PWCode.Untold && strings.TrimSpace(sentText) != "" {
				told = true
				words = append(words, m.relayWords(r))
			} else if sent != nil {
				// What the session is told of the Scope is decided by id
				// (scopetold.go); a line pw code reads as a command is
				// sent as it is.
				if plain := strings.TrimSpace(sentText); plain != "" && !slashLine.MatchString(plain) {
					words = append(words, scopeLine(wasTold, nowHeld))
					if !sameTold(wasTold, nowHeld) {
						toldNow = nowHeld
					}
				}
			} else if scope := m.untoldScope(r, c, t, sentText); scope != "" {
				words = append(words, scope)
				toldNow = m.scopeHeld(r, c.PWCode.Library, c.PWCode.LabelScope, scope)
			}
			text := m.withStudioWords(sentText, append(words, m.linkedWords(r, c.ID, sentText))...)
			owed = owedContext(c, sentText)
			if text = owed + text; text != sentText {
				o.Set("text", text)
			}
		}
		m.studioToolsFor(ctx, r, c, t)
		// Where the session's events stand, which the reply is followed
		// from: its transcript's end, not the whole session.
		noTranscript := false
		if d, err := sessionTail(ctx, t.client, id, &noTranscript); err == nil {
			if n, ok := jsonv.Num(jsonv.Path(d, "lastSeq")); ok {
				lastSeq = int64(n)
			}
		}
	}
	if sendAt != "" {
		if v, ok := m.answerKept(sendAt); ok {
			return reqbody.OK(w, v)
		}
	}
	route := "/v1/sessions/" + url.PathEscape(id) + suffix
	if q := r.URL.RawQuery; q != "" {
		route += "?" + q
	}
	readAt := time.Now()
	if key == "POST /stop" && m.stopWaitingSend(waitAt) {
		// A message waits for piko to start: Stop ends the wait, and it is
		// not sent. No turn runs to stop.
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	v, err := t.client.Call(ctx, r.Method, route, body, 0)
	if err != nil && pwcode.NotSent(err) && sendsWork(key) && m.startsForSend(t) {
		// The daemon stopped since it was asked above: started once for
		// a message, which is sent once more (pwcodesendstart.go).
		if started {
			return notRunningProblem(w, startedAndStoppedWhy)
		}
		if done, werr := m.startedForSend(ctx, w, c, key, waitAt, sendID, body); done {
			return werr
		}
		if v, err = t.client.Call(ctx, r.Method, route, body, 0); err != nil && pwcode.NotSent(err) {
			return notRunningProblem(w, startedAndStoppedWhy)
		}
	}
	if err != nil && takesSessionUp(r.Method, key) && isNotLive(err) {
		// A saved session the daemon has not taken up yet (the chat was
		// just opened, or the daemon let it go while idle): the palette
		// a command needs, a settings change or anything sent to it takes
		// it up first, as PW Code on the web's server does. Reading it does
		// not. The platform does not relay attach.
		if !t.relay {
			if _, aerr := pwcode.AttachSession(ctx, t.client, id); aerr == nil {
				v, err = t.client.Call(ctx, r.Method, route, body, 0)
			}
		}
		if err != nil && isNotLive(err) {
			if key == "POST /stop" {
				// Not taken up: no reply of it runs to stop.
				w.WriteHeader(http.StatusNoContent)
				return nil
			}
			return writeProblem(w, http.StatusConflict, notLiveYet)
		}
	}
	if err != nil && stopped(key) != "" {
		return m.stopRefused(w, r, c, t, key, err)
	}
	if err != nil {
		return m.proxyErr(w, r, c, t, err)
	}
	switch key {
	case "GET ":
		if o := jsonv.Obj(v); o != nil && !t.relay {
			o.Set("machineId", directMachine)
		}
		m.sessionNamed(c, v)
		m.keepTurnEnd(c, v)
		m.fillOnOpen(c, v)
		m.settleLost(c.ID, v, readAt)
		m.settleSteers(c.ID, v, readAt)
	case "GET /transcript":
		// Read whole where the machine does not stream it.
		m.fillOnTranscript(c, t.client)
		tail := jsonv.Path(v, "tail")
		if tail == nil {
			tail = v
		}
		m.keepTurnEnd(c, tail)
		m.settleLost(c.ID, tail, readAt)
		m.settleSteers(c.ID, tail, readAt)
	case "PATCH /settings":
		if mode := jsonv.String(jsonv.Path(body, "permissionMode")); mode != "" {
			m.logModeChange(r, c, t, mode, "settings")
		}
		if o := jsonv.Obj(body); o != nil && o.Has("model") {
			alloc := jsonv.String(jsonv.Path(o, "allocation"))
			m.choseModel(r, jsonv.String(jsonv.Path(o, "model")), &alloc, t.relay)
		}
	case "POST /approvals/{approval}":
		if mode := jsonv.String(jsonv.Path(body, "mode")); mode != "" {
			m.logModeChange(r, c, t, mode, "plan answer")
		}
	case "POST /plan":
		// Plan mode is a mode too: the session plans until a plan's answer
		// moves it on.
		m.logModeChange(r, c, t, "plan", "command")
	case "POST /commands":
		if jsonv.String(jsonv.Path(body, "name")) == "permissions" {
			if mode := strings.TrimSpace(jsonv.String(jsonv.Path(body, "args"))); mode != "" {
				m.logModeChange(r, c, t, mode, "command")
			}
		}
	case "GET /palette":
		m.learnFrom(r, c.PWCode, v)
		if o := jsonv.Obj(v); o != nil {
			o.Set("notListed", notListed(jsonv.Arr(jsonv.Path(v, "commands"))))
		}
	case "POST /messages":
		if again {
			break
		}
		if toldNow != nil || owed != "" || told {
			m.changeLink(c, func(l *conversations.PWCodeLink) {
				if toldNow != nil {
					l.ScopeNote, l.ScopeTold = toldNow.Note, toldNow
				}
				if owed != "" {
					l.Owed = nil
				}
				if told {
					l.Untold = false
				}
			})
		}
		// The chat's earlier turns owed to a session that took it over go
		// with this message too.
		if (told || owed != "") && c.PWCode.LastMessage == "" {
			m.nameTold(r, c, t, sentText)
		}
		m.recordSent(r, c, t, sentText, sendID, lastSeq, v)
	case "DELETE /queued/{turn}":
		m.withdrawn(c.ID, r.PathValue("rest")[len("queued/"):])
	case "POST /direction":
		m.noteSteer(r, c, body, v)
	case "POST /direction/withdraw":
		m.steerWithdrawn(c, v)
	}
	// What the page reads of the session has none of the Studio's words
	// after what the person typed (toldcut.go); the readers above had it
	// whole, and keep what they took of it.
	v = m.cutToldOf(v)
	if sendAt != "" && v != nil {
		// Kept before release: a repeat waiting in oneSend finds it.
		m.keepAnswer(sendAt, v)
	}
	if v == nil {
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	return reqbody.OK(w, v)
}

// scopeTakers are the requests from piko's view that carry the chat's
// Scope as the person had it (scopeHeader): what they send starts or
// steers a turn.
var scopeTakers = map[string]bool{
	"POST /messages": true, "POST /direction": true, "POST /direction/now": true, "POST /commands": true, "POST /plan": true,
	"POST /subagents/{sub}/messages": true, "POST /subagents/{sub}/direction": true, "POST /subagents/{sub}/direction/now": true,
}

// notLiveYet is what the chat says when the session could not be taken up
// for a request that needs it live: the daemon's own "attach it first"
// names a step the person cannot take here.
const notLiveYet = "The Studio is still connecting to this session. Try again in a moment."

// takesSessionUp is whether a request needs the session live: the palette
// (read only when a command is typed) and everything that changes or is
// sent to the session.
func takesSessionUp(method, key string) bool {
	return key == "GET /palette" || method != http.MethodGet
}

// isNotLive is whether the daemon answered that the session is not live.
func isNotLive(err error) bool {
	var de *pwcode.DaemonError
	return errors.As(err, &de) && notLiveMessage(de.Message)
}

// checkSettings refuses a settings change the Studio does not make: a
// field other than mode, model (with the allocation that bills it) and
// effort, a mode it does not know, or,
// for a relayed session, a mode above what the machine takes from
// ACTIVATE.
func (m *Module) checkSettings(r *http.Request, c *conversations.Conversation, t *pwTarget, body any) error {
	o := jsonv.Obj(body)
	if o == nil || o.Len() == 0 {
		return pwErr(400, "Name the mode, model or effort to change.")
	}
	for _, k := range o.Keys() {
		// The allocation that bills a model comes with the model: the
		// session view's picker sends it with every pick ("" for a model
		// that bills none).
		if k == "allocation" && o.Has("model") {
			continue
		}
		if !settingsFields[k] {
			return pwErr(400, "The Studio changes a session's mode, model and effort only; change "+k+" where the session runs.")
		}
	}
	if err := pwcode.ClaudeCodeRefused(r.Context(), o); err != nil {
		return err
	}
	if !o.Has("permissionMode") {
		return nil
	}
	return m.checkMode(r, c, t, jsonv.String(jsonv.Path(o, "permissionMode")))
}

// checkMode refuses a permission mode the Studio does not know; for a
// session on this computer, one above piko's limit as piko gives it now
// (limitNow); for a relayed session, one above what the machine takes from
// ACTIVATE. For a relayed session it
// fails closed: when the platform's listing cannot be read, or names a
// ceiling the Studio does not rank, the machine is taken to allow
// read-only, and the refusal says why.
func (m *Module) checkMode(r *http.Request, c *conversations.Conversation, t *pwTarget, mode string) error {
	if _, ok := modeRank[mode]; !ok {
		return pwErr(400, "Not a permission mode: "+mode+".")
	}
	if !t.relay {
		_, err := m.limitNow(r.Context(), r, t, mode)
		return err
	}
	name := firstNonEmpty(c.PWCode.MachineName, c.PWCode.Machine)
	mach, err := codesessions.PlatformMachine(r, m.pf, c.PWCode.Machine)
	if err != nil {
		mach = nil
	} else {
		name = firstNonEmpty(jsonv.String(jsonv.Path(mach, "name")), name)
	}
	ceiling, why := remoteCeiling(mach)
	if modeRank[mode] > modeRank[ceiling] {
		return pwErr(403, name+" takes at most "+ceiling+" from ACTIVATE"+why+". A wider mode is set on the machine itself, in piko there.")
	}
	return nil
}

// checkCommand holds a slash command to the chat's rules: /permissions with
// a mode is a mode change (one without a mode it knows is pointed to the
// picker), held to the same check as the picker's (and
// logged once it succeeds); one that manages the session is refused.
func (m *Module) checkCommand(r *http.Request, c *conversations.Conversation, t *pwTarget, body any) error {
	o := jsonv.Obj(body)
	if o == nil {
		return pwErr(400, "Name the command.")
	}
	name, err := m.sentCommand(r.Context(), t, c.PWCode.Session, o)
	if err != nil {
		return err
	}
	// What is checked is what is sent.
	o.Set("name", name)
	args := strings.TrimSpace(jsonv.String(jsonv.Path(body, "args")))
	// Claude Code accounts, where they are off: neither the command that
	// manages them nor a switch to one of their models.
	if name == "claude-code" || (name == "model" && pwcode.IsClaudeModel(args)) {
		if why := pwcode.ClaudeCodeOff(r.Context()); why != "" {
			return pwErr(403, why)
		}
	}
	if name != "permissions" {
		return nil
	}
	if args == "" {
		return nil
	}
	if _, ok := modeRank[args]; !ok {
		return pwErr(400, "Change the session's mode with the permission picker under the message box.")
	}
	return m.checkMode(r, c, t, args)
}

// logModeChange records a permission mode change the Studio sent, and how.
func (m *Module) logModeChange(r *http.Request, c *conversations.Conversation, t *pwTarget, mode, via string) {
	m.A.Log.Info("piko chat: permission mode changed", "user", userID(r), "conversation", c.ID, "session", c.PWCode.Session,
		"site", c.PWCode.Site, "relay", t.relay, "mode", mode, "via", via)
}

// studioToolsFor makes sure, before a message, that a session the Studio
// drives directly has the Studio's tools: a session the daemon let go is
// taken up again (the daemon restarted, or evicted it while idle), and a
// studio server that is down is reconnected, once more after a wait. What
// failed is kept on the chat, where its note says so. A relayed session has
// them from pw code on its machine; where they come over a tools relay,
// that is up first (relayedToolsReady).
func (m *Module) studioToolsFor(ctx context.Context, r *http.Request, c *conversations.Conversation, t *pwTarget) {
	l := c.PWCode
	if t.relay {
		if why := m.relayedToolsReady(ctx, r, l); l.HasTools {
			m.setToolsNote(c, why)
		}
		return
	}
	if _, err := pwcode.SessionMCP(ctx, t.client, l.Session); err != nil {
		if pwcode.IsGone(err) {
			// piko is not on this computer: the message is refused with
			// that, and Install (pikoGone); its tools say nothing more.
			return
		}
		var de *pwcode.DaemonError
		if errors.As(err, &de) && notLiveMessage(de.Message) {
			if _, err := pwcode.AttachSession(ctx, t.client, l.Session); err != nil {
				m.setToolsNote(c, "piko did not take the session up again: "+apiMessage(err))
				return
			}
		}
	}
	s, err := studioMCPState(ctx, t.client, l.Session)
	if err == nil && s == nil {
		// One the Studio started without its tools keeps saying why.
		if l.Continued && l.Picked {
			return
		}
		if l.Continued {
			m.setToolsNote(c, "")
			return
		}
		m.setToolsNote(c, "the session has no studio MCP server")
		return
	}
	want := specNames(m.chatTools(r, true))
	ck := ensureStudioMCP(ctx, t.client, l.Session, want)
	if !ck.OK {
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
		ck = ensureStudioMCP(ctx, t.client, l.Session, want)
	}
	if !ck.OK {
		m.A.Log.Warn("piko chat: the session's studio server did not connect", "session", l.Session, "detail", ck.Detail)
		m.setToolsNote(c, ck.Detail)
		return
	}
	m.setToolsNote(c, "")
}

// setToolsNote keeps why the chat's session lacks the Studio's tools after
// a retry, or clears it.
func (m *Module) setToolsNote(c *conversations.Conversation, why string) {
	if c.PWCode != nil {
		m.changeLink(c, func(l *conversations.PWCodeLink) { l.ToolsError = why })
	}
}

// codeMachine is the chat's machine as the view reads it (an
// AgentMachine): the platform's for a relayed session, with its remote
// ceiling, or the Studio's own for one it drives directly.
func (m *Module) codeMachine(w http.ResponseWriter, r *http.Request) error {
	c, err := m.ownPWChat(r, r.PathValue("id"))
	if err != nil {
		return err
	}
	if c.PWCode == nil || c.PWCode.Session == "" {
		return pwErr(409, "This chat has no piko session.")
	}
	return m.writeMachine(w, r, c.PWCode)
}

// writeMachine answers the machine of a chat's session.
func (m *Module) writeMachine(w http.ResponseWriter, r *http.Request, l *conversations.PWCodeLink) error {
	if l.Relay {
		mach, err := codesessions.PlatformMachine(r, m.pf, l.Machine)
		if err != nil {
			return err
		}
		return reqbody.OK(w, codesessions.ClaudeCodeShown(r, mach))
	}
	// Its limits from the daemon the chat runs in (pwcodeownlimits.go).
	st, host := m.ownStatus(r, l.Endpoint != "")
	name := firstNonEmpty(l.MachineName, host)
	if name == "" {
		name, _ = os.Hostname()
	}
	return reqbody.OK(w, m.ownMachine(r, name, st))
}

// ownMachine is the machine record of the pw code the Studio drives for
// the viewer, from what its daemon reported (st, nil when it did not).
func (m *Module) ownMachine(r *http.Request, name string, st any) *jsonv.Object {
	owner := ""
	if u := user(r); u != nil {
		owner = u.Username
	}
	rec := jsonv.NewObject("id", directMachine, "name", firstNonEmpty(name, "this Studio's machine"), "kind", "local",
		"owner", owner, "status", "connected", codesessions.StudioHome, true)
	if owner != "" {
		rec.Set(codesessions.RunsAs, owner)
	}
	// What the session view offers follows what the daemon allows, as the
	// platform's machine record carries it: signing an account in, removing
	// one, and the Claude Code integration itself.
	for _, k := range slices.Concat(directFacts, pageFacts) {
		if v := jsonv.Path(st, k); v != nil {
			rec.Set(k, v)
		}
	}
	// Which of the viewer's machines it is, for its resource's name and icon:
	// its daemon's id, unless the name is of another host it was on before.
	if host := jsonv.String(jsonv.Path(st, "hostname")); name == "" || strings.EqualFold(name, host) {
		if id := jsonv.String(jsonv.Path(st, "machineId")); id != "" {
			rec.Set("daemonId", id)
		}
		if host != "" {
			rec.Set("hostname", host)
		}
	}
	// piko on this computer is kept as not answering: its row says so, and
	// whether the endpoint daemon answers meanwhile.
	if m.accountSilent() {
		rec.Set("notAnswering", true)
		rec.Set("endpointAnswers", m.endpointStatus(r) != nil)
	}
	return codesessions.ClaudeCodeShown(r, rec)
}

// accountSilent reports whether piko on this computer is kept as not
// answering (pwcode silent.go), on a Studio of one. It asks nothing.
func (m *Module) accountSilent() bool {
	s := pwSites()
	return s != nil && s.Daemon != nil && !m.A.Cfg.AuthEnabled() && s.Daemon.Silent(s.Daemon.Local())
}

// directFacts are the daemon's status fields the machine record passes on.
// permissionModes is the modes the daemon accepts: without it the package
// offers its older list, which has no auto. sendIds is whether it answers
// a send repeated under its name as it did the first (pwcodesendid.go).
var directFacts = []string{"claudeCodeAllowed", "claudeInstalled", "claudeLogin", "claudeAccountRemove", "remoteStart", "remoteMaxPermissionMode", "permissionModes", "sessionImages", "sendIds", "version"}

// pageFacts are the daemon's status fields the Code page asks of a machine
// for what it sends on (pwcode.PageRoute): Move to group (sessionGroups),
// and Fork while a turn runs (forkMidTurn).
var pageFacts = []string{"sessionGroups", "forkMidTurn"}

// feedHeartbeat is the frame the platform sends a feed that asked for a
// heartbeat; seq 0 keeps it out of the reader's cursor.
const feedHeartbeat = `{"type":"heartbeat","seq":0}`

// codeFeed is the session's event feed for the view, as the platform's
// /ws/code/machines/{machine}/sessions/{id}/events serves it: the daemon's
// own frames after ?after=, and a heartbeat every ?heartbeat= seconds.
func (m *Module) codeFeed(w http.ResponseWriter, r *http.Request) error {
	// A WebSocket is not bound by CORS: only the Studio's own pages open it.
	if !sessions.SameOrigin(r) {
		return writeProblem(w, http.StatusForbidden, "Only this Studio's pages open a session's events.")
	}
	c, t, err := m.proxiedSession(r)
	if err != nil {
		return m.writeErr(w, err)
	}
	q := r.URL.Query()
	after, err := strconv.ParseInt(firstNonEmpty(q.Get("after"), "0"), 10, 64)
	if err != nil || after < 0 {
		return writeProblem(w, http.StatusBadRequest, "Invalid after cursor")
	}
	beat := 0
	if s := q.Get("heartbeat"); s != "" {
		if beat, err = strconv.Atoi(s); err != nil || beat < 1 || beat > 60 {
			return writeProblem(w, http.StatusBadRequest, "Invalid heartbeat interval")
		}
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	// A cursor the daemon cannot replay from is said first, read beside the
	// feed's opening (pwcodefeedtold.go).
	var first chan string
	if after > 0 {
		first = make(chan string, 1)
		session, page := c.PWCode.Session, q.Get("page")
		go func() { first <- m.staleFeedFrame(ctx, t.client, session, page, after) }()
	}
	up, err := pwcode.OpenEvents(ctx, t.client, c.PWCode.Session, after)
	if err != nil {
		return m.writeErr(w, asPage(c, err))
	}
	defer up.Close()
	timed := pwcode.Heartbeats(t.client)
	// A turn of the session, from the page or typed into piko in a
	// terminal, moves the chat's last turn, as the page shows that turn
	// (feedTurns).
	took := newFeedTurns(m, c.ID, c.PWCode.Session).frame
	srv := websocket.Server{
		// The origin was checked above, against the host the page was sent from.
		Handshake: func(*websocket.Config, *http.Request) error { return nil },
		Handler: func(ws *websocket.Conn) {
			pipeFeed(ctx, ws, up, time.Duration(beat)*time.Second, timed, first, took, m.cutToldFrame)
		},
	}
	srv.ServeHTTP(hijacker{w}, r)
	return nil
}

// hijacker reaches the connection under the server's response wrappers
// (their Unwrap), which x/net/websocket asks for as an http.Hijacker.
type hijacker struct{ http.ResponseWriter }

func (h hijacker) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return http.NewResponseController(h.ResponseWriter).Hijack()
}

// pipeFeed passes up's frames to ws until either ends: up's own
// heartbeats are dropped and ws is sent its own every beat. With timed, an
// up that says nothing for three of its heartbeats is taken as lost, so the
// view reconnects. What first gives, where not "", is sent unless one of
// up's frames was sent before it (then the daemon holds the session).
// took, where not nil, is given each of up's frames before it is passed
// on, from one goroutine; each is passed on as cut leaves it.
func pipeFeed(ctx context.Context, ws, up *websocket.Conn, beat time.Duration, timed bool, first <-chan string, took func(frame string), cut func(frame string) string) {
	ws.PayloadType = websocket.TextFrame
	up.MaxPayloadBytes = 32 << 20
	ws.MaxPayloadBytes = 4 << 10
	done := make(chan struct{})
	var once sync.Once
	stop := func() {
		once.Do(func() {
			close(done)
			up.Close()
			ws.Close()
		})
	}
	defer stop()
	var wmu sync.Mutex
	upSent := false
	sendLocked := func(s string) error {
		_ = ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
		return websocket.Message.Send(ws, s)
	}
	send := func(s string) error {
		wmu.Lock()
		defer wmu.Unlock()
		return sendLocked(s)
	}
	sendUp := func(s string) error {
		wmu.Lock()
		defer wmu.Unlock()
		upSent = true
		return sendLocked(s)
	}
	if first != nil {
		go func() {
			select {
			case s := <-first:
				wmu.Lock()
				defer wmu.Unlock()
				if s != "" && !upSent && sendLocked(s) != nil {
					go stop()
				}
			case <-done:
			}
		}()
	}
	// The view sends nothing; a read ends when it goes.
	go func() {
		defer stop()
		var s string
		for websocket.Message.Receive(ws, &s) == nil {
		}
	}()
	go func() {
		defer stop()
		for {
			if timed {
				_ = up.SetReadDeadline(time.Now().Add(3 * 10 * time.Second))
			}
			var s string
			if err := websocket.Message.Receive(up, &s); err != nil {
				return
			}
			if len(s) < 64 && strings.Contains(s, `"heartbeat"`) {
				if v, err := jsonv.DecodeString(s); err == nil && jsonv.String(jsonv.Path(v, "type")) == "heartbeat" {
					continue
				}
			}
			if took != nil {
				took(s)
			}
			// The page never gets the Studio's words after what the
			// person typed (toldcut.go).
			if sendUp(cut(s)) != nil {
				return
			}
		}
	}()
	var tick <-chan time.Time
	if beat > 0 {
		t := time.NewTicker(beat)
		defer t.Stop()
		tick = t.C
	}
	for {
		select {
		case <-done:
			return
		case <-ctx.Done():
			return
		case <-tick:
			if send(feedHeartbeat) != nil {
				return
			}
		}
	}
}

// apiStatus is an apierr's status, or 0.
func apiStatus(err error) int {
	var ae *apierr.Error
	if errors.As(err, &ae) {
		return ae.Status
	}
	return 0
}

// writeErr is writeErr for a daemon request of this Studio's: piko on the
// Studio's machine not reached is said in the words a chat says it in
// (unreachedWords), never by the socket's error, which goes to the log.
func (m *Module) writeErr(w http.ResponseWriter, err error) error {
	// No piko started on this computer, and why: refused, not unanswered.
	if why := pwcode.NotStartedWhy(err); why != "" {
		return writeProblem(w, http.StatusConflict, why)
	}
	if site, ok := unreached(err); ok && site == "" && pwssh.Of(err) == nil {
		m.A.Log.Warn("piko: piko did not answer", "err", err.Error())
		return writeProblem(w, http.StatusBadGateway, m.unreachedWords("", err))
	}
	return writeErr(w, err)
}

// writeErr answers err as a problem.
func writeErr(w http.ResponseWriter, err error) error {
	status, msg := problemOf(err)
	if pe := pwcode.OnAnotherPlatform(err); pe != nil {
		return writeProblemWith(w, status, msg, "platform", pe.JSON())
	}
	if mv := pwcode.EndpointMoved(err); mv != nil {
		return writeProblemWith(w, http.StatusConflict, mv.Error(), "endpoint", mv.JSON())
	}
	// A mode refused at piko's limit on this computer: the page narrows its
	// list to the limit at once (web pwcode/pikoLimit.ts).
	if lr := limitRefusalOf(err); lr != nil {
		return writeProblemWith(w, status, msg, "pikoLimit", lr.ceiling)
	}
	if pwcode.IsGone(err) {
		// The chat says it in its own line, with Install piko, and asks
		// piko nothing more until it is back (web pwcode/pikoGone.tsx).
		return writeProblemWith(w, http.StatusServiceUnavailable, pwcode.PikoGone, "pikoGone", true)
	}
	return writeProblem(w, status, msg)
}

// codeListing is /api/code/sessions as the view polls it, for the viewer's
// own pw code chats, and the session the Code page has open (?open=
// machine/session): their machines (the platform's for relayed sessions,
// the Studio's own for the rest) and their sessions.
func (m *Module) codeListing(w http.ResponseWriter, r *http.Request) error {
	machines, rows := m.ownListing(r, true)
	// How pw code on each cluster stands with ACTIVATE, for the Code
	// page's machine menu.
	clusters := map[*jsonv.Object]string{}
	var objs []*jsonv.Object
	for _, v := range machines {
		if o := jsonv.Obj(v); o != nil {
			c := machineCluster(o)
			if jsonv.Path(o, codesessions.StudioHome) == true {
				c = m.ownCluster()
			}
			if c != "" {
				clusters[o] = c
				objs = append(objs, o)
			}
		}
	}
	m.annotateSignIns(r, objs, clusters, signInWait)
	return reqbody.OK(w, jsonv.NewObject("machines", machines, "sessions", rows))
}

// codeNames reads what the viewer's chats' sessions are called now, so the
// chats are called the same, and answers how many changed.
func (m *Module) codeNames(w http.ResponseWriter, r *http.Request) error {
	changed := 0
	if len(m.ownChats(r)) > 0 {
		before := m.Conv.Titles()
		m.ownListing(r, false)
		for id, was := range before {
			if c := m.Conv.Get(id); c != nil && deref(c.Title) != was {
				changed++
			}
		}
	}
	// turned: how many times a read moved a chat's last turn, which the
	// page reads its chats again for when it changes (pwcodelook.go).
	return reqbody.OK(w, reqbody.O("changed", changed, "turned", m.turnedFor(m.viewerTurnKey(r))))
}

// ownListing is the viewer's own machines and sessions codeListing answers;
// own machine included, when it is to be listed with no chat on it. Each
// part is read as the viewer, at the same time.
func (m *Module) ownListing(r *http.Request, ownMachine bool) (machines, rows []any) {
	ctx := r.Context()
	own := m.ownChats(r)
	machines, rows = []any{}, []any{}
	// direct: a chat of the viewer's runs in the account's daemon (or the
	// Studio's own beside it); a chat on an endpoint is the endpoint
	// daemon's, which is read on its own below, so with only those the
	// account's daemon is not asked. ours is such a chat's link.
	relayed, direct := map[string]bool{}, false
	var ours *conversations.PWCodeLink
	for _, c := range own {
		switch {
		case c.PWCode.Relay:
			relayed[c.PWCode.Machine] = true
		case onEndpoint(c):
			ours = c.PWCode
		default:
			direct = true
		}
	}
	openMachine, openID, _ := strings.Cut(r.URL.Query().Get("open"), "/")
	if openID != "" && openMachine != directMachine {
		relayed[openMachine] = true
	}
	// A session of this computer's the Code page has open is read where
	// it was before: beside a chat on an endpoint.
	direct = direct || ours != nil && openID != "" && openMachine == directMachine
	// shown is whether the row of a session on machine is listed: a chat of
	// the viewer's holds it there, or the Code page has it open.
	shown := func(s *jsonv.Object, relay bool, machine string) bool {
		id := jsonv.String(jsonv.Path(s, "id"))
		c := own[id]
		if c == nil {
			return id != "" && id == openID && machine == openMachine
		}
		return c.PWCode.Relay == relay && (!relay || c.PWCode.Machine == machine)
	}
	var wg sync.WaitGroup
	// Each with its own copy of the request: finding who it is from keeps
	// the answer on it.
	farReq, machineReq, rowsReq := r.WithContext(ctx), r.WithContext(ctx), r.WithContext(ctx)
	var farMachines, farRows, nearMachines, nearRows []any
	// The rows of chats' sessions each daemon listed, which are looked at
	// for turns that went on elsewhere (pwcodelook.go).
	var nearClient pwcode.Client
	var nearLook []*jsonv.Object
	if len(relayed) > 0 {
		wg.Go(func() {
			ms, ss, err := codesessions.PlatformListing(farReq, m.pf)
			if err != nil {
				return
			}
			for _, mach := range ms {
				if relayed[jsonv.String(jsonv.Path(mach, "id"))] {
					farMachines = append(farMachines, codesessions.ClaudeCodeShown(farReq, mach))
				}
			}
			for _, s := range ss {
				if shown(s, true, jsonv.String(jsonv.Path(s, "machineId"))) {
					farRows = append(farRows, s)
				}
			}
		})
	}
	// The Studio's own machine is listed whenever pw code is offered to
	// the person, chats or not: a new pw code chat's composer offers its
	// models before the first message makes a session there.
	direct = direct || ownMachine && m.pwcodeUnavailable(ctx, r) == ""
	if direct || ours != nil {
		// The machine, from the daemon its chats run in: the endpoint
		// daemon's where they are all on an endpoint.
		link := &conversations.PWCodeLink{}
		if !direct {
			link.Endpoint = ours.Endpoint
		}
		wg.Go(func() {
			rec := &bodyRecorder{header: http.Header{}}
			if m.writeMachine(rec, machineReq, link) == nil && rec.status < 400 {
				if v, err := jsonv.Decode(rec.body); err == nil && jsonv.Obj(v) != nil {
					nearMachines = append(nearMachines, v)
				}
			}
		})
	}
	if direct {
		wg.Go(func() {
			client, _, err := m.pwcodeDaemon(rowsReq)
			if err != nil {
				return
			}
			list, err := pwcode.ListSessions(ctx, client)
			if err != nil {
				return
			}
			for _, s := range sessionRows(list) {
				if o := jsonv.Obj(s); o != nil && shown(o, false, directMachine) && !onEndpoint(own[jsonv.String(jsonv.Path(o, "id"))]) {
					o.Set("machineId", directMachine)
					nearRows = append(nearRows, o)
					nearLook = append(nearLook, o)
				}
			}
			nearClient = client
		})
	}
	// The sessions of chats on an endpoint, from the endpoint daemon
	// (pwcodeendpointlist.go).
	onEndpoints := map[string]bool{}
	for id, c := range own {
		if onEndpoint(c) {
			onEndpoints[id] = true
		}
	}
	var endpointRead []*jsonv.Object
	if len(onEndpoints) > 0 {
		wg.Go(func() { endpointRead = endpointRows(ctx, onEndpoints) })
	}
	wg.Wait()
	m.lookAtSessions(own, nearClient, nearLook)
	if s := pwSites(); s != nil && len(endpointRead) > 0 {
		m.lookAtSessions(own, s.Daemon.Endpoint(), endpointRead)
	}
	machines = append(append(machines, farMachines...), nearMachines...)
	rows = append(append(rows, farRows...), nearRows...)
	for _, o := range endpointRead {
		rows = append(rows, o)
	}
	for _, s := range rows {
		m.sessionNamed(own[jsonv.String(jsonv.Path(s, "id"))], s)
	}
	// A session on this computer opens in a terminal here with the command
	// of the daemon it is in (pwcoderesume.go).
	if sites := pwSites(); sites != nil {
		for _, s := range rows {
			if o := jsonv.Obj(s); o != nil && jsonv.String(jsonv.Path(o, "machineId")) == directMachine {
				id := jsonv.String(jsonv.Path(o, "id"))
				o.Set("resumeCommand", resumeHere(sites, id))
				// The launcher's command, on a Studio of one only: it
				// refuses a Studio people sign in to.
				if open := openHere(sites, id); open != "" && !m.A.Cfg.AuthEnabled() {
					o.Set("openCommand", open)
				}
			}
		}
	}
	return machines, rows
}

// sessionRows is a daemon's list of sessions, in either form it has.
func sessionRows(list any) []any {
	if rows := jsonv.Arr(list); rows != nil {
		return rows
	}
	return jsonv.Arr(jsonv.Path(list, "sessions"))
}

// bodyRecorder keeps a handler's answer for another to use.
type bodyRecorder struct {
	header http.Header
	status int
	body   []byte
}

func (b *bodyRecorder) Header() http.Header { return b.header }
func (b *bodyRecorder) Write(p []byte) (int, error) {
	if b.status == 0 {
		b.status = 200
	}
	b.body = append(b.body, p...)
	return len(p), nil
}
func (b *bodyRecorder) WriteHeader(s int) { b.status = s }

// stopped is what a Stop the page sends a session stops ("" for another
// request): its reply, one subagent, or all of them.
func stopped(key string) string {
	switch key {
	case "POST /stop":
		return "The reply"
	case "POST /subagents/{sub}/stop":
		return "The subagent"
	case "POST /subagents/stop-all":
		return "The subagents"
	}
	return ""
}

// pikoGoneNothingRuns is what a Stop says where piko is gone from this
// computer: nothing of it runs to stop.
const pikoGoneNothingRuns = "piko is not on this computer any more, so nothing is running."

// stopRefused answers a Stop the session did not take. A reply that had
// just ended needed none, and that is no error. Where piko is gone from
// this computer nothing runs, and it says so (flagged pikoGone, for the
// chat's own line). Otherwise it says that what was to stop was not
// stopped and may still run, to press its Stop again, and then what piko
// said, or that it was not reached.
func (m *Module) stopRefused(w http.ResponseWriter, r *http.Request, c *conversations.Conversation, t *pwTarget, key string, err error) error {
	if pwcode.IsGone(err) {
		return writeProblemWith(w, http.StatusServiceUnavailable, pikoGoneNothingRuns, "pikoGone", true)
	}
	d, gerr := pwcode.GetSession(r.Context(), t.client, c.PWCode.Session)
	if pwcode.NotStored(gerr) {
		// The session is gone, as proxyErr then tells the page.
		return m.proxyErr(w, r, c, t, err)
	}
	if st := jsonv.String(jsonv.Path(d, "status")); key == "POST /stop" && gerr == nil && st != "" && st != "running" && st != "awaiting_approval" {
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	what, again := stopped(key), "Press Stop again."
	switch key {
	case "POST /subagents/{sub}/stop":
		again = "Press its Stop again."
	case "POST /subagents/stop-all":
		again = "Press Stop all again."
	}
	who := "piko"
	var de *pwcode.DaemonError
	if errors.As(err, &de) && de.Site != "" {
		who += " on " + de.Site
	}
	var why string
	switch {
	case errors.As(err, &de) && de.Unreached:
		why = who + " could not be reached or did not answer in time."
	case errors.As(err, &de):
		why = refusedBy(who, errors.New(strings.TrimPrefix(de.Message, "piko daemon: ")))
	default:
		why = refusedBy(who, err)
	}
	verb := "was"
	if key == "POST /subagents/stop-all" {
		verb = "were"
	}
	return writeProblem(w, http.StatusBadGateway, what+" "+verb+" not stopped and may still be running. "+again+" "+why)
}
