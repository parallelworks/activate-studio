// Package voice relays voice mode, a feature preview: the person talks in
// a chat in place of typing. The chat's page opens a WebSocket on this
// Studio, and the server relays it to the voice service Settings name
// (voiceService), a Speakrail service, at its live conversation API:
//
//	GET /api/voice/ws       the conversation, in Speakrail's form of the
//	                        GPT-Live protocol: JSON events both ways
//	GET /api/voice/status   whether the service answers (Settings)
//	GET /api/voice/local    the voice service this Studio can set up on its
//	                        own computer (local.go), and
//	POST /api/voice/local/{action}  to set it up, stop it or remove it
//
// The service does the speaking side: it hears the person, keeps the
// spoken turn-taking, and speaks. What they ask for goes back to the page as
// a call of its one tool, which the page answers by sending the person's
// words into the open chat through the chat's own path, as the person, and
// returning the reply for the service to speak (web/src/voice). The service
// gets no access of its own to the Studio: the relay turns off its own
// tools, whatever the page asks for. So voice mode is offered to everyone
// who may chat here.
//
// The service listens where this server reaches it, by default this host's
// loopback port 8770, where the speakrail workflow serves it. Its API takes
// a bearer token: VOICE_SERVICE_TOKEN, else, for a service on this host,
// the token Speakrail keeps in its install's config/api_token. At an
// ACTIVATE endpoint it is the person's ACTIVATE credential, and elsewhere
// one stored in Settings (internal/outbound).
package voice

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/websocket"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/mainlib"
	"github.com/parallelworks/activate-studio/server-go/internal/outbound"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/route"
	"github.com/parallelworks/activate-studio/server-go/internal/sessions"
	"github.com/parallelworks/activate-studio/server-go/internal/settings"
)

// livePath is the service's live conversation API.
const livePath = "/v1/live/sessions"

// Module answers the voice routes.
type Module struct {
	log      *slog.Logger
	settings func() settings.Effective
	// administers is mainlib.Administers for the person r is from.
	administers func(r *http.Request) (bool, string)
	// mayTalk says whether the person r is from may chat here.
	mayTalk func(r *http.Request) bool
	// tokens are the bearer tokens to try for a service at host, in order.
	tokens func(host string) []string
	// out signs in at an address elsewhere.
	out *outbound.Outbound
	// local is the Speakrail this Studio sets up on its own computer.
	local Local
	// transport reaches the service; tests replace it.
	transport http.RoundTripper
	// dialTCP and tls are the conversation socket's; tests set them.
	dialTCP func(ctx context.Context, network, addr string) (net.Conn, error)
	tls     *tls.Config
}

// Register adds the voice routes.
func Register(mux route.Mux, a *app.App) {
	m := &Module{
		log:         a.Log,
		settings:    a.Settings.Effective,
		administers: func(r *http.Request) (bool, string) { return mainlib.Administers(mainlib.Of(a, r)) },
		mayTalk:     func(r *http.Request) bool { return signedIn(a, r) },
		tokens:      serviceTokens,
		out:         outbound.Of(a),
		transport:   newTransport(),
		local:       localManager(a),
	}
	m.Routes(mux)
}

// Routes registers the routes.
func (m *Module) Routes(mux route.Mux) {
	mux.HandleFunc("GET /api/voice/ws", m.socket)
	mux.HandleFunc("GET /api/voice/status", m.status)
	mux.HandleFunc("GET /api/voice/local", m.localState)
	mux.HandleFunc("POST /api/voice/local/{action}", m.localAction)
}

// signedIn is whether the person r is from may chat: everyone on a Studio
// without sign-in, those signed in on one with it.
func signedIn(a *app.App, r *http.Request) bool {
	return !a.Cfg.AuthEnabled() || auth.UserOf(r) != nil
}

// Offered says whether the person r is from gets the Voice button: the
// preview is on and they may chat. Their words and the replies go through
// the chat as theirs, so nothing is theirs to be kept from.
func Offered(a *app.App, r *http.Request) bool {
	e := a.Settings.Effective()
	return e.VoicePreview && e.VoiceService != "" && signedIn(a, r)
}

// service is the voice service's address, or an error that says why there
// is none.
func (m *Module) service() (*url.URL, error) {
	e := m.settings()
	if !e.VoicePreview {
		return nil, platform.KbError(404, "Voice mode is off (Settings, Feature previews).")
	}
	u, err := url.Parse(strings.TrimRight(e.VoiceService, "/"))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, platform.KbError(503, "No voice service address is set (Settings, Feature previews).")
	}
	return u, nil
}

// serviceTokens are the tokens to try for a service at host:
// VOICE_SERVICE_TOKEN, then, for a service on this host, the ones in the
// Speakrail installs this account has (the workflow's, then Speakrail's
// own default), then none.
func serviceTokens(host string) []string {
	var out []string
	add := func(t string) {
		t = strings.TrimSpace(t)
		for _, x := range out {
			if x == t {
				return
			}
		}
		out = append(out, t)
	}
	if t := strings.TrimSpace(os.Getenv("VOICE_SERVICE_TOKEN")); t != "" {
		add(t)
	}
	if outbound.Loopback(host) {
		var homes []string
		if h := os.Getenv("SPEAKRAIL_HOME"); h != "" {
			homes = append(homes, h)
		}
		if h, err := os.UserHomeDir(); err == nil {
			homes = append(homes, filepath.Join(h, "pw", "software", "speakrail"), filepath.Join(h, ".speakrail"))
		}
		for _, h := range homes {
			if b, err := os.ReadFile(filepath.Join(h, "config", "api_token")); err == nil && len(b) < 512 {
				add(string(b))
			}
		}
	}
	add("")
	return out
}

// errRefused is a service that answers but takes none of the tokens.
var errRefused = errors.New("refused")

// signIn finds what to sign in with at the service, for the person r is
// from: their ACTIVATE credential at an ACTIVATE endpoint, what Settings
// hold for the address, or one of the tokens, the first the service takes.
func (m *Module) signIn(ctx context.Context, r *http.Request, target *url.URL) (outbound.Credential, error) {
	cred := m.out.For(r.WithContext(ctx), target)
	tries := []outbound.Credential{cred}
	if cred.Kind == outbound.None {
		tries = nil
		for _, tok := range m.tokens(target.Host) {
			c := cred
			if tok != "" {
				c.Header, c.Value = "Authorization", "Bearer "+tok
			}
			tries = append(tries, c)
		}
	}
	for _, c := range tries {
		res, err := m.ask(ctx, target, c)
		if err != nil {
			return c, err
		}
		if res.StatusCode >= 300 && res.StatusCode < 400 {
			return c, m.out.Redirected(target, c, res)
		}
		if res.StatusCode == http.StatusUnauthorized {
			continue
		}
		return c, refusal(res, target)
	}
	switch cred.Kind {
	case outbound.Activate:
		return cred, platform.KbError(502, "ACTIVATE let this Studio through to "+target.Host+", but the voice service there did not accept it: it answers only the person who started it, from a current speakrail workflow. If you started it, start it again.")
	case outbound.Stored:
		return cred, platform.KbError(502, "The voice service at "+target.Host+" did not accept the access token stored in Settings, Feature previews.")
	}
	return cred, errRefused
}

// ask makes a plain request of the service's live API, which it refuses
// for its token (401) before it looks for a WebSocket (400). The answer's
// body is closed, and a redirect is not followed.
func (m *Module) ask(ctx context.Context, target *url.URL, c outbound.Credential) (*http.Response, error) {
	client := &http.Client{Transport: m.transport, Timeout: 4 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, "GET", target.String()+livePath, nil)
	if err != nil {
		return nil, notAnswering(target)
	}
	req.Header.Set("User-Agent", "activate-studio")
	c.Set(req.Header)
	res, err := client.Do(req)
	if err != nil {
		return nil, notAnswering(target)
	}
	res.Body.Close()
	return res, nil
}

func notAnswering(target *url.URL) error {
	return platform.KbError(503, "The voice service is not answering at "+target.Host+". It may be stopped or still starting.")
}

// refusal says why res, the answer to a plain request, is not that of a
// live API that would open a conversation; nil when it is.
func refusal(res *http.Response, target *url.URL) error {
	switch {
	case res.StatusCode == http.StatusBadRequest, res.StatusCode == http.StatusUpgradeRequired:
		return nil
	case res.StatusCode == http.StatusForbidden:
		return platform.KbError(502, "The voice service refused this Studio's server.")
	case res.StatusCode >= 500:
		return notAnswering(target)
	}
	return platform.KbError(502, "The address in Settings, Feature previews answers, but not as a Speakrail voice service with its live conversation API.")
}

// refusedMessage says what to do when the service takes none of the tokens.
const refusedMessage = "The voice service asks for its access token (its config/api_token), and this Studio does not have it. Set VOICE_SERVICE_TOKEN to it, or, for an https address, store it in Settings, Feature previews."

// socket is GET /api/voice/ws.
func (m *Module) socket(w http.ResponseWriter, r *http.Request) {
	if !sessions.IsWebSocket(r) {
		apierr.Write(w, m.log, platform.KbError(400, "This address takes a WebSocket from the Studio's chat."))
		return
	}
	// A WebSocket is not bound by CORS: without this a page on another
	// site could open the microphone's conversation as this person.
	if !sessions.SameOrigin(r) {
		apierr.Write(w, m.log, platform.KbError(403, "A voice conversation opens only from the Studio's own pages."))
		return
	}
	target, err := m.service()
	if err != nil {
		apierr.Write(w, m.log, err)
		return
	}
	if !m.mayTalk(r) {
		apierr.Write(w, m.log, platform.KbError(403, "Sign in to talk with the assistant."))
		return
	}
	if m.here() {
		m.localSocket(w, r)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	cred, err := m.signIn(ctx, r, target)
	var needs *outbound.NeedsActivate
	switch {
	case errors.Is(err, errRefused):
		err = platform.KbError(502, refusedMessage)
	case errors.As(err, &needs):
		err = platform.KbError(502, needs.Message)
	}
	if err != nil {
		apierr.Write(w, m.log, err)
		return
	}
	up, err := m.dial(ctx, target, cred)
	if err != nil {
		apierr.Write(w, m.log, platform.KbError(502, "The voice service did not open a conversation: "+err.Error()))
		return
	}
	defer up.Close()
	srv := websocket.Server{
		// The origin was checked above, against the host the page came from.
		Handshake: func(*websocket.Config, *http.Request) error { return nil },
		Handler:   func(ws *websocket.Conn) { pipe(ctx, ws, up) },
	}
	srv.ServeHTTP(hijacker{w}, r)
}

// dial opens the service's live API. The Origin is the service's own,
// which it takes from a program; the browser's cookies, sign-in headers
// and Origin stay here.
func (m *Module) dial(ctx context.Context, target *url.URL, c outbound.Credential) (*websocket.Conn, error) {
	scheme := "ws"
	if target.Scheme == "https" {
		scheme = "wss"
	}
	u := url.URL{Scheme: scheme, Host: target.Host, Path: target.Path + livePath}
	cfg, err := websocket.NewConfig(u.String(), target.Scheme+"://"+target.Host)
	if err != nil {
		return nil, err
	}
	cfg.Header = http.Header{"User-Agent": {"activate-studio"}}
	c.Set(cfg.Header)
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	dialTCP := m.dialTCP
	if dialTCP == nil {
		dialTCP = (&net.Dialer{Timeout: 5 * time.Second}).DialContext
	}
	port := target.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[target.Scheme]
	}
	conn, err := dialTCP(ctx, "tcp", net.JoinHostPort(target.Hostname(), port))
	if err != nil {
		return nil, err
	}
	// The sign-in and the service's answer to it, then no limit.
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	if target.Scheme == "https" {
		tc := &tls.Config{}
		if m.tls != nil {
			tc = m.tls.Clone()
		}
		tc.ServerName = target.Hostname()
		conn = tls.Client(conn, tc)
	}
	ws, err := websocket.NewClient(cfg, conn)
	if err != nil {
		conn.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return ws, nil
}

// hijacker reaches the connection under the server's response wrappers
// (their Unwrap), which x/net/websocket asks for as an http.Hijacker.
type hijacker struct{ http.ResponseWriter }

func (h hijacker) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return http.NewResponseController(h.ResponseWriter).Hijack()
}

// pipe passes the page's events to the service and the service's to the
// page until either side ends. A session.start goes with the service's
// own tools off (cleanStart).
func pipe(ctx context.Context, ws, up *websocket.Conn) {
	ws.PayloadType = websocket.TextFrame
	ws.MaxPayloadBytes = 1 << 20
	up.MaxPayloadBytes = 8 << 20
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
	go func() {
		defer stop()
		for {
			var s string
			if err := websocket.Message.Receive(ws, &s); err != nil {
				return
			}
			if strings.Contains(s, `"session.start"`) {
				clean, err := cleanStart(s)
				if err != nil {
					continue
				}
				s = clean
			}
			_ = up.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if websocket.Message.Send(up, s) != nil {
				return
			}
		}
	}()
	go func() {
		defer stop()
		for {
			var s string
			if err := websocket.Message.Receive(up, &s); err != nil {
				return
			}
			_ = ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if websocket.Message.Send(ws, s) != nil {
				return
			}
		}
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// keptOptions are the Speakrail options a page may ask for: its events,
// playback acknowledgements and background tools. default_tools, the
// service's own tools (one of which can look things up in a Studio with
// the service's access), is never passed on.
var keptOptions = map[string]bool{"events": true, "playback_ack": true, "async_tools": true}

// cleanStart is the event s with, where it is a session.start, only the
// Speakrail options a page may ask for.
func cleanStart(s string) (string, error) {
	var ev map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &ev); err != nil {
		return "", err
	}
	var kind string
	_ = json.Unmarshal(ev["type"], &kind)
	if kind != "session.start" {
		return s, nil
	}
	var sess map[string]json.RawMessage
	if err := json.Unmarshal(ev["session"], &sess); err != nil || sess == nil {
		return s, nil
	}
	var opts map[string]json.RawMessage
	_ = json.Unmarshal(sess["speakrail"], &opts)
	kept := map[string]json.RawMessage{}
	for k, v := range opts {
		if keptOptions[k] {
			kept[k] = v
		}
	}
	b, _ := json.Marshal(kept)
	sess["speakrail"] = b
	if ev["session"], _ = json.Marshal(sess); ev["session"] == nil {
		return "", errors.New("session")
	}
	out, err := json.Marshal(ev)
	return string(out), err
}

// Status is what GET /api/voice/status answers.
type Status struct {
	// Service is the address, for those who may change it.
	Service string `json:"service,omitempty"`
	Answers bool   `json:"answers"`
	// Detail says in a sentence what the Studio signed in with, or what is
	// missing.
	Detail string `json:"detail,omitempty"`
	// Needs is "activate" where connecting ACTIVATE would help, and
	// Platform where.
	Needs    string `json:"needs,omitempty"`
	Platform string `json:"platform,omitempty"`
}

// status is GET /api/voice/status: whether the service answers and takes
// what this Studio signs in with for the person asking, for Settings and
// for a conversation that did not open.
func (m *Module) status(w http.ResponseWriter, r *http.Request) {
	admin, why := m.administers(r)
	if !admin && !m.mayTalk(r) {
		apierr.Write(w, m.log, platform.KbError(403, why))
		return
	}
	target, err := m.service()
	if err != nil {
		apierr.Write(w, m.log, err)
		return
	}
	if m.here() {
		// Whether or not it runs: it starts when someone talks.
		st := Status{Answers: true}
		if admin {
			st.Service = "this computer"
		}
		apierr.JSON(w, 200, st)
		return
	}
	var st Status
	if admin {
		st.Service = target.String()
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	cred, err := m.signIn(ctx, r, target)
	var ke *apierr.Error
	var needs *outbound.NeedsActivate
	switch {
	case err == nil:
		st.Answers, st.Detail = true, answered(cred)
	case errors.Is(err, errRefused):
		st.Detail = refusedMessage
	case errors.As(err, &needs):
		st.Detail, st.Needs, st.Platform = needs.Message, "activate", needs.Host
	case errors.As(err, &ke) && ke.Status == 503:
		st.Detail = "Nothing answers at " + target.Host + ". Start the voice service, or check the address."
	case errors.As(err, &ke):
		st.Detail = ke.Message
	default:
		st.Detail = err.Error()
	}
	apierr.JSON(w, 200, st)
}

// answered says what the service took.
func answered(c outbound.Credential) string {
	switch {
	case c.Kind == outbound.Activate:
		return "The voice service answers, and takes your ACTIVATE sign-in."
	case c.Kind == outbound.Stored:
		return "The voice service answers, and takes the access token stored here."
	case c.Header != "":
		return "The voice service answers, and takes its own access token."
	}
	return "The voice service answers, and asks for no sign-in."
}

// newTransport reaches the service: no proxy for a loopback address (Go
// skips one for localhost and loopback addresses itself), a short dial.
func newTransport() http.RoundTripper {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	return t
}
