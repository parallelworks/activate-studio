// Package voice relays the voice conversations preview. The chat's Voice
// panel opens a WebSocket on this Studio, and the server relays it to the
// voice service Settings name (voiceService), a Speakrail harness:
//
//	GET /api/voice/ws       the conversation: 16 kHz microphone audio up,
//	                        24 kHz speech and JSON events down
//	GET /api/voice/status   whether the service answers (Settings)
//
// The service listens where this server reaches it, usually on this host's
// loopback, so the browser never talks to it directly and the Studio's
// sign-in covers it. The service answers questions about this Studio with
// access of its own, not the person's, so where people sign in only the
// Studio's administrators are offered it.
package voice

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/mainlib"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/route"
	"github.com/parallelworks/activate-studio/server-go/internal/sessions"
	"github.com/parallelworks/activate-studio/server-go/internal/settings"
)

// Module answers the voice routes.
type Module struct {
	log      *slog.Logger
	settings func() settings.Effective
	// administers is mainlib.Administers for the person r is from.
	administers func(r *http.Request) (bool, string)
	// transport reaches the service; tests replace it.
	transport http.RoundTripper
}

// Register adds the voice routes.
func Register(mux route.Mux, a *app.App) {
	m := &Module{
		log:         a.Log,
		settings:    a.Settings.Effective,
		administers: func(r *http.Request) (bool, string) { return mainlib.Administers(mainlib.Of(a, r)) },
		transport:   newTransport(),
	}
	m.Routes(mux)
}

// Routes registers the two routes.
func (m *Module) Routes(mux route.Mux) {
	mux.HandleFunc("GET /api/voice/ws", m.socket)
	mux.HandleFunc("GET /api/voice/status", m.status)
}

// Offered says whether the person r is from gets the Voice button: the
// preview is on, a service is set, and they administer this Studio, which
// everyone does on a Studio without sign-in.
func Offered(a *app.App, r *http.Request) bool {
	e := a.Settings.Effective()
	if !e.VoicePreview || e.VoiceService == "" {
		return false
	}
	ok, _ := mainlib.Administers(mainlib.Of(a, r))
	return ok
}

// service is the voice service's address, or an error that says why there
// is none.
func (m *Module) service() (*url.URL, error) {
	e := m.settings()
	if !e.VoicePreview {
		return nil, platform.KbError(404, "Voice conversations are off (Settings, Feature previews).")
	}
	u, err := url.Parse(strings.TrimRight(e.VoiceService, "/"))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, platform.KbError(503, "No voice service address is set (Settings, Feature previews).")
	}
	return u, nil
}

// barges are the service's ways of taking a person who talks over a reply.
var barges = map[string]bool{"off": true, "duck": true, "word": true, "head": true}

// query is what the panel may choose for a conversation; anything else in
// the request stays here.
func query(in url.Values) string {
	out := url.Values{}
	if b := in.Get("barge"); barges[b] {
		out.Set("barge", b)
	}
	if in.Get("search") == "off" {
		out.Set("search", "off")
	}
	return out.Encode()
}

// sendHeaders are the request headers the socket carries to the service.
// The Studio's cookies, sign-in headers and the page's Origin stay here:
// the service takes a request without an Origin as one from a program,
// not from a page of another site.
var sendHeaders = []string{"Sec-Websocket-Key", "Sec-Websocket-Version", "Sec-Websocket-Extensions", "Upgrade", "Connection"}

// answerHeaders are the service's handshake headers the browser gets.
var answerHeaders = []string{"Upgrade", "Connection", "Sec-Websocket-Accept", "Sec-Websocket-Extensions"}

type upstreamError struct {
	status int
	msg    string
}

func (e *upstreamError) Error() string { return e.msg }

// socket is GET /api/voice/ws.
func (m *Module) socket(w http.ResponseWriter, r *http.Request) {
	if !sessions.IsWebSocket(r) {
		apierr.Write(w, m.log, platform.KbError(400, "This address takes a WebSocket from the Studio's voice panel."))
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
	if ok, _ := m.administers(r); !ok {
		apierr.Write(w, m.log, platform.KbError(403, "Voice conversations on this Studio are its administrators'."))
		return
	}
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL = &url.URL{Scheme: target.Scheme, Host: target.Host, Path: target.Path + "/ws", RawQuery: query(r.URL.Query())}
			pr.Out.Host = target.Host
			keep := http.Header{}
			for _, h := range sendHeaders {
				if vs := pr.Out.Header.Values(h); len(vs) > 0 {
					keep[h] = vs
				}
			}
			keep.Set("User-Agent", "activate-studio")
			pr.Out.Header = keep
		},
		Transport: m.transport,
		ModifyResponse: func(res *http.Response) error {
			if res.StatusCode == http.StatusSwitchingProtocols {
				keep := http.Header{}
				for _, h := range answerHeaders {
					if vs := res.Header.Values(h); len(vs) > 0 {
						keep[h] = vs
					}
				}
				res.Header = keep
				return nil
			}
			return &upstreamError{502, "The voice service did not open a conversation (HTTP " + strconv.Itoa(res.StatusCode) + "). Check that the address in Settings, Feature previews is a Speakrail voice service."}
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			var ue *upstreamError
			if errors.As(err, &ue) {
				apierr.Write(w, m.log, platform.KbError(ue.status, ue.msg))
				return
			}
			if errors.Is(err, context.Canceled) {
				return
			}
			apierr.Write(w, m.log, platform.KbError(503, "The voice service is not answering at "+target.Host+". It may be stopped or still starting."))
		},
	}
	rp.ServeHTTP(w, r)
}

// Status is what GET /api/voice/status answers.
type Status struct {
	Service string `json:"service"`
	Answers bool   `json:"answers"`
	Detail  string `json:"detail,omitempty"`
}

// status is GET /api/voice/status: whether the service's page answers, for
// Settings. Only those who may change Settings ask.
func (m *Module) status(w http.ResponseWriter, r *http.Request) {
	if ok, why := m.administers(r); !ok {
		apierr.Write(w, m.log, platform.KbError(403, why))
		return
	}
	target, err := m.service()
	if err != nil {
		apierr.Write(w, m.log, err)
		return
	}
	st := Status{Service: target.String()}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", target.String()+"/", nil)
	req.Header.Set("User-Agent", "activate-studio")
	res, err := (&http.Client{Transport: m.transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	switch {
	case err != nil:
		st.Detail = "Nothing answers at " + target.Host + ". Start the voice service, or check the address."
	case res.StatusCode == 200:
		st.Answers = true
	default:
		st.Detail = "The address answers with HTTP " + strconv.Itoa(res.StatusCode) + ", not a voice service's page."
	}
	if res != nil {
		res.Body.Close()
	}
	writeJSON(w, st)
}

func writeJSON(w http.ResponseWriter, v any) {
	apierr.JSON(w, 200, v)
}

// newTransport reaches the service: no proxy for a loopback address (Go
// skips one for localhost and loopback addresses itself), a short dial.
func newTransport() http.RoundTripper {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	return t
}
