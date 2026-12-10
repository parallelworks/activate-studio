package voice

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"golang.org/x/net/websocket"

	"github.com/parallelworks/activate-studio/server-go/internal/outbound"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/sessions"
	"github.com/parallelworks/activate-studio/server-go/internal/settings"
)

// address is the voice service's.
const address = "https://example.com"

// endpointRig is a voice service as an ACTIVATE endpoint serves it, the
// platform that lists it, and a Studio that names it.
type endpointRig struct {
	proxy    *httptest.Server // the endpoint's address
	platform *httptest.Server
	p        *platform.Platform
	viewer   *platform.Viewer
	store    *outbound.Store
	dial     func(ctx context.Context, network, addr string) (net.Conn, error)

	mu     sync.Mutex
	listed []map[string]any
	takes  string // the key the session proxy accepts
	back   int    // what the service behind the proxy answers a plain request
	keys   []string
}

// newEndpointRig is a rig on a Studio of one whose ACTIVATE key is key,
// or, when auth, on one several people use, whose own key it is.
func newEndpointRig(t *testing.T, key string, auth bool) *endpointRig {
	t.Helper()
	sessions.ResetCache()
	e := &endpointRig{takes: "mine", back: http.StatusBadRequest, viewer: &platform.Viewer{AuthEnabled: auth}}
	ws := websocket.Server{Handler: func(c *websocket.Conn) { websocket.Message.Send(c, `{"type":"hello"}`) }}
	e.proxy = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.mu.Lock()
		defer e.mu.Unlock()
		given := r.Header.Get("Authorization")
		e.keys = append(e.keys, given)
		if given != "Bearer "+e.takes {
			http.Redirect(w, r, e.platform.URL+"?sessionRedirect="+r.Host, http.StatusTemporaryRedirect)
			return
		}
		if e.back == http.StatusBadRequest && strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			e.mu.Unlock()
			ws.ServeHTTP(w, r)
			e.mu.Lock()
			return
		}
		http.Error(w, "", e.back)
	}))
	t.Cleanup(e.proxy.Close)
	// The endpoint is at a name, since the Studio signs in to nothing at a
	// loopback address; its certificate is for example.com.
	e.dial = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, e.proxy.Listener.Addr().String())
	}
	e.proxy.Client().Transport.(*http.Transport).DialContext = e.dial
	e.platform = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/sessions" || !strings.HasSuffix(r.Header.Get("Authorization"), "mine") {
			http.Error(w, "", http.StatusUnauthorized)
			return
		}
		e.mu.Lock()
		defer e.mu.Unlock()
		json.NewEncoder(w).Encode(e.listed)
	}))
	t.Cleanup(e.platform.Close)
	e.listed = []map[string]any{{"name": "voice", "user": "alex", "type": "endpoint", "status": "running", "externalHref": address + "/", "domainName": "example.com"}}
	e.store = outbound.NewStore(t.TempDir())
	dir := t.TempDir()
	env := map[string]string{"PW_GATEWAY_URL": e.platform.URL + "/api/openai/v1", "PW_API_KEY": key, "PW_CLI": "/nonexistent/pw", "PW_CREDENTIALS_DIR": filepath.Join(dir, "creds")}
	e.p = platform.New(platform.Options{IndexBase: t.TempDir(), Home: dir, LookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok },
		AuthEnabled: func() bool { return auth }})
	return e
}

func (e *endpointRig) sent() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string{}, e.keys...)
}

// studio is a Studio with the voice service at address.
func (e *endpointRig) studio(t *testing.T, address string) *httptest.Server {
	tr := e.proxy.Client().Transport
	m := &Module{
		log:         slog.New(slog.DiscardHandler),
		settings:    func() settings.Effective { return settings.Effective{VoicePreview: true, VoiceService: address} },
		administers: func(*http.Request) (bool, string) { return true, "" },
		mayTalk:     func(*http.Request) bool { return true },
		tokens:      func(string) []string { return []string{""} },
		out:         &outbound.Outbound{P: e.p, Store: e.store},
		transport:   tr,
		dialTCP:     e.dial,
		tls:         &tls.Config{RootCAs: tr.(*http.Transport).TLSClientConfig.RootCAs},
	}
	mux := http.NewServeMux()
	m.Routes(mux)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mux.ServeHTTP(w, platform.WithViewer(r, e.viewer))
	}))
	t.Cleanup(s.Close)
	return s
}

// An ACTIVATE endpoint of the person's gets their ACTIVATE key, for the
// check and for the conversation.
func TestEndpointGetsTheKey(t *testing.T) {
	e := newEndpointRig(t, "mine", false)
	s := e.studio(t, address)
	if code, body := get(t, s, "/api/voice/status"); code != 200 || body["answers"] != true || body["detail"] != "The voice service answers, and takes your ACTIVATE sign-in." {
		t.Fatalf("check: %d %v", code, body)
	}
	c, err := dial(s, s.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var msg string
	if err := websocket.Message.Receive(c, &msg); err != nil || msg != `{"type":"hello"}` {
		t.Fatalf("first message %q %v", msg, err)
	}
	for _, k := range e.sent() {
		if k != "" && k != "Bearer mine" {
			t.Errorf("the endpoint got %q", k)
		}
	}
}

// Where people sign in, the endpoint gets the key of the person asking,
// never the Studio's own.
func TestEndpointOnASharedStudio(t *testing.T) {
	e := newEndpointRig(t, "deployment-mine", true)
	s := e.studio(t, address)
	_, body := get(t, s, "/api/voice/status")
	if d, _ := body["detail"].(string); body["answers"] != false || !strings.Contains(d, "no ACTIVATE sign-in") {
		t.Errorf("no key of their own: %v", body)
	}
	e.viewer.User = &platform.User{ID: "alex"}
	e.viewer.Cred = &platform.Cred{Key: "mine"}
	if _, body := get(t, s, "/api/voice/status"); body["answers"] != true {
		t.Errorf("their own key: %v", body)
	}
	for _, k := range e.sent() {
		if strings.Contains(k, "deployment") {
			t.Errorf("the Studio's key went to the endpoint")
		}
	}
}

// The check says why an address behind ACTIVATE's sign-in does not open,
// and the conversation is refused with the same words.
func TestEndpointRefusals(t *testing.T) {
	for _, c := range []struct {
		name, key, want string
		change          func(e *endpointRig)
		keySent, needs  bool
	}{
		{name: "no ACTIVATE key here", want: "no ACTIVATE sign-in", needs: true},
		{name: "not a session of theirs", key: "mine", want: "does not list for you", change: func(e *endpointRig) { e.listed = nil }},
		{name: "another host is", key: "mine", want: "does not list for you", change: func(e *endpointRig) {
			e.listed = []map[string]any{{"name": "voice", "externalHref": "https://elsewhere.example/", "domainName": "elsewhere.example"}}
		}},
		{name: "the platform refuses the key", key: "stale", want: "did not accept your sign-in", needs: true},
		{name: "the proxy refuses the key", key: "mine", want: "did not accept your sign-in", keySent: true, needs: true, change: func(e *endpointRig) { e.takes = "other" }},
		{name: "the service refuses the person", key: "mine", want: "answers only the person who started it", keySent: true, change: func(e *endpointRig) { e.back = 401 }},
		{name: "nothing behind the endpoint", key: "mine", want: "Nothing answers", keySent: true, change: func(e *endpointRig) { e.back = 502 }},
		{name: "another app behind the endpoint", key: "mine", want: "not as a Speakrail", keySent: true, change: func(e *endpointRig) { e.back = 200 }},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEndpointRig(t, c.key, false)
			if c.change != nil {
				c.change(e)
			}
			s := e.studio(t, address)
			_, body := get(t, s, "/api/voice/status")
			if d, _ := body["detail"].(string); body["answers"] != false || !strings.Contains(d, c.want) {
				t.Errorf("check: %v", body)
			}
			if (body["needs"] == "activate") != c.needs {
				t.Errorf("needs: %v", body)
			}
			if code, _ := get(t, s, "/api/voice/ws", upgrade(s)...); code < 500 {
				t.Errorf("conversation: %d", code)
			}
			sent := false
			for _, k := range e.sent() {
				sent = sent || k != ""
			}
			if sent != c.keySent {
				t.Errorf("the key was sent: %v", sent)
			}
		})
	}
}

// A service that is no ACTIVATE endpoint gets what Settings hold for its
// address, and never the person's ACTIVATE credential.
func TestStoredAccessToken(t *testing.T) {
	e := newEndpointRig(t, "mine", false)
	e.listed, e.takes = nil, "stored"
	u, _ := url.Parse(address)
	if err := e.store.Put(u, "stored"); err != nil {
		t.Fatal(err)
	}
	if _, body := get(t, e.studio(t, address), "/api/voice/status"); body["answers"] != true || body["detail"] != "The voice service answers, and takes the access token stored here." {
		t.Errorf("check: %v", body)
	}
	for _, k := range e.sent() {
		if k != "Bearer stored" {
			t.Errorf("it got %q", k)
		}
	}
	e.mu.Lock()
	e.takes, e.back = "stored", 401
	e.mu.Unlock()
	if _, body := get(t, e.studio(t, address), "/api/voice/status"); body["answers"] != false || !strings.Contains(body["detail"].(string), "stored in Settings") {
		t.Errorf("refused: %v", body)
	}
}

// An address over http gets nothing, though the platform lists its host.
func TestNothingOverHTTP(t *testing.T) {
	e := newEndpointRig(t, "mine", false)
	var got []string
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Header.Get("Authorization"))
		http.Redirect(w, r, e.platform.URL+"?sessionRedirect="+r.Host, http.StatusTemporaryRedirect)
	}))
	defer site.Close()
	e.proxy.Client().Transport.(*http.Transport).DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, site.Listener.Addr().String())
	}
	_, body := get(t, e.studio(t, "http://example.com"), "/api/voice/status")
	if d, _ := body["detail"].(string); body["answers"] != false || !strings.Contains(d, "https://") {
		t.Errorf("check: %v", body)
	}
	if len(got) != 1 || got[0] != "" {
		t.Errorf("the site got %q", got)
	}
}
