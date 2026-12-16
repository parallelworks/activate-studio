package voice

import (
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"golang.org/x/net/websocket"

	"github.com/parallelworks/activate-studio/server-go/internal/outbound"
	"github.com/parallelworks/activate-studio/server-go/internal/settings"
)

// fakeService is a Speakrail service's live API as far as the relay sees
// it: a bearer token, checked before anything else, an Origin that must be
// its own, and a socket that answers each event with what it got.
type fakeService struct {
	srv   *httptest.Server
	token string
	mu    sync.Mutex
	req   *http.Request
}

func newFakeService(t *testing.T, token string) *fakeService {
	f := &fakeService{token: token}
	ws := websocket.Server{
		Handshake: func(_ *websocket.Config, r *http.Request) error {
			f.mu.Lock()
			f.req = r
			f.mu.Unlock()
			return nil
		},
		Handler: func(c *websocket.Conn) {
			websocket.Message.Send(c, `{"type":"hello"}`)
			for {
				var s string
				if err := websocket.Message.Receive(c, &s); err != nil {
					return
				}
				b, _ := json.Marshal(map[string]string{"type": "got", "event": s})
				websocket.Message.Send(c, string(b))
			}
		},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+livePath, func(w http.ResponseWriter, r *http.Request) {
		if f.token != "" && r.Header.Get("Authorization") != "Bearer "+f.token {
			http.Error(w, "a valid Authorization: Bearer token is required", 401)
			return
		}
		if o := r.Header.Get("Origin"); o != "" && strings.SplitN(o, "://", 2)[1] != r.Host {
			http.Error(w, "this origin may not use the API", 403)
			return
		}
		if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			http.Error(w, "No WebSocket UPGRADE hdr", 400)
			return
		}
		ws.ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("<html></html>")) })
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

// studio is a Studio's voice routes with the given settings, tokens, and
// whether the person administers it and may chat.
func studio(t *testing.T, eff settings.Effective, admin, talks bool, tokens ...string) *httptest.Server {
	m := &Module{
		log:         slog.New(slog.DiscardHandler),
		settings:    func() settings.Effective { return eff },
		administers: func(*http.Request) (bool, string) { return admin, "Only administrators change this." },
		mayTalk:     func(*http.Request) bool { return talks },
		tokens:      func(string) []string { return append(tokens, "") },
		out:         &outbound.Outbound{},
		transport:   newTransport(),
	}
	mux := http.NewServeMux()
	m.Routes(mux)
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

func dial(s *httptest.Server, origin string) (*websocket.Conn, error) {
	cfg, err := websocket.NewConfig("ws"+strings.TrimPrefix(s.URL, "http")+"/api/voice/ws", origin)
	if err != nil {
		return nil, err
	}
	cfg.Header.Set("Cookie", "studio_session=secret")
	cfg.Header.Set("Authorization", "Bearer browser")
	return websocket.DialConfig(cfg)
}

func get(t *testing.T, s *httptest.Server, path string, headers ...string) (int, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest("GET", s.URL+path, nil)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var body map[string]any
	json.NewDecoder(res.Body).Decode(&body)
	return res.StatusCode, body
}

func upgrade(s *httptest.Server) []string {
	return []string{"Connection", "Upgrade", "Upgrade", "websocket", "Sec-WebSocket-Version", "13", "Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==", "Origin", s.URL}
}

// The conversation is relayed both ways to the service's live API, with
// the token it takes and none of the browser's credentials, and a
// session.start keeps only the options a page may ask for.
func TestRelaysTheConversation(t *testing.T) {
	f := newFakeService(t, "good")
	s := studio(t, settings.Effective{VoicePreview: true, VoiceService: f.srv.URL + "/"}, false, true, "stale", "good")
	c, err := dial(s, s.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var msg string
	if err := websocket.Message.Receive(c, &msg); err != nil || msg != `{"type":"hello"}` {
		t.Fatalf("first message %q %v", msg, err)
	}
	start := `{"type":"session.start","session":{"model":"m","instructions":"hi","speakrail":{"events":true,"default_tools":true,"async_tools":["ask_assistant"],"playback_ack":true}}}`
	if err := websocket.Message.Send(c, start); err != nil {
		t.Fatal(err)
	}
	if err := websocket.Message.Receive(c, &msg); err != nil {
		t.Fatal(err)
	}
	var got struct{ Event string }
	json.Unmarshal([]byte(msg), &got)
	var ev struct {
		Session struct {
			Instructions string
			Speakrail    map[string]any
		}
	}
	json.Unmarshal([]byte(got.Event), &ev)
	if ev.Session.Instructions != "hi" || ev.Session.Speakrail["events"] != true || ev.Session.Speakrail["playback_ack"] != true {
		t.Errorf("session.start as relayed: %s", got.Event)
	}
	if _, on := ev.Session.Speakrail["default_tools"]; on {
		t.Errorf("the service's own tools were asked for: %s", got.Event)
	}
	if a, _ := ev.Session.Speakrail["async_tools"].([]any); len(a) != 1 || a[0] != "ask_assistant" {
		t.Errorf("async_tools: %v", ev.Session.Speakrail["async_tools"])
	}
	audio := `{"type":"session.input_audio.append","audio":"AAAA"}`
	websocket.Message.Send(c, audio)
	if err := websocket.Message.Receive(c, &msg); err != nil || !strings.Contains(msg, `input_audio.append`) {
		t.Fatalf("audio event %q %v", msg, err)
	}
	f.mu.Lock()
	r := f.req
	f.mu.Unlock()
	if r.URL.Path != livePath || r.Header.Get("Authorization") != "Bearer good" {
		t.Errorf("relayed to %s with %q", r.URL.Path, r.Header.Get("Authorization"))
	}
	if v := r.Header.Get("Cookie"); v != "" {
		t.Errorf("the service got the browser's cookie: %q", v)
	}
}

func TestCleanStart(t *testing.T) {
	for in, want := range map[string]string{
		`{"type":"session.start","session":{"model":"m","speakrail":{"default_tools":true}}}`: `{"session":{"model":"m","speakrail":{}},"type":"session.start"}`,
		`{"type":"session.start","session":{"model":"m"}}`:                                    `{"session":{"model":"m","speakrail":{}},"type":"session.start"}`,
		`{"type":"session.close"}`:                                                            `{"type":"session.close"}`,
	} {
		got, err := cleanStart(in)
		if err != nil || got != want {
			t.Errorf("%s: %s %v", in, got, err)
		}
	}
	if _, err := cleanStart(`not json "session.start"`); err == nil {
		t.Error("not JSON was passed on")
	}
}

func TestRefusals(t *testing.T) {
	f := newFakeService(t, "good")
	on := settings.Effective{VoicePreview: true, VoiceService: f.srv.URL}

	// Another site's page.
	if _, err := dial(studio(t, on, true, true, "good"), "https://elsewhere.example"); err == nil {
		t.Error("a cross-site page opened a conversation")
	}
	// Not a WebSocket.
	s := studio(t, on, true, true, "good")
	if code, _ := get(t, s, "/api/voice/ws"); code != 400 {
		t.Errorf("plain GET: %d", code)
	}
	// Someone who may not chat here.
	s = studio(t, on, false, false, "good")
	if code, body := get(t, s, "/api/voice/ws", upgrade(s)...); code != 403 || !strings.Contains(body["error"].(string), "Sign in") {
		t.Errorf("not signed in: %d %v", code, body)
	}
	// The preview off, or no address.
	for _, c := range []struct {
		eff  settings.Effective
		want int
	}{{settings.Effective{VoiceService: f.srv.URL}, 404}, {settings.Effective{VoicePreview: true}, 503}} {
		s := studio(t, c.eff, true, true, "good")
		if code, _ := get(t, s, "/api/voice/ws", upgrade(s)...); code != c.want {
			t.Errorf("preview %v, address %q: %d", c.eff.VoicePreview, c.eff.VoiceService, code)
		}
	}
	// No token the service takes.
	s = studio(t, on, true, true, "stale")
	if code, body := get(t, s, "/api/voice/ws", upgrade(s)...); code != 502 || !strings.Contains(body["error"].(string), "VOICE_SERVICE_TOKEN") {
		t.Errorf("refused token: %d %v", code, body)
	}
	// A service that does not answer.
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	gone := "http://" + l.Addr().String()
	l.Close()
	s = studio(t, settings.Effective{VoicePreview: true, VoiceService: gone}, true, true)
	if code, body := get(t, s, "/api/voice/ws", upgrade(s)...); code != 503 || !strings.Contains(body["error"].(string), "not answering") {
		t.Errorf("stopped service: %d %v", code, body)
	}
}

func TestStatus(t *testing.T) {
	f := newFakeService(t, "good")
	on := settings.Effective{VoicePreview: true, VoiceService: f.srv.URL}
	if code, body := get(t, studio(t, on, true, true, "good"), "/api/voice/status"); code != 200 || body["answers"] != true || body["detail"] != "The voice service answers, and takes its own access token." {
		t.Errorf("answering service: %d %v", code, body)
	}
	if code, body := get(t, studio(t, on, true, true, "stale"), "/api/voice/status"); code != 200 || body["answers"] != false || !strings.Contains(body["detail"].(string), "access token") {
		t.Errorf("refused token: %d %v", code, body)
	}
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	gone := "http://" + l.Addr().String()
	l.Close()
	if code, body := get(t, studio(t, settings.Effective{VoicePreview: true, VoiceService: gone}, true, true), "/api/voice/status"); code != 200 || body["answers"] != false || !strings.Contains(body["detail"].(string), "Nothing answers") {
		t.Errorf("stopped service: %d %v", code, body)
	}
	// Someone who may talk but not change the settings is told why it does
	// not answer, without the address.
	if code, body := get(t, studio(t, on, false, true, "good"), "/api/voice/status"); code != 200 || body["answers"] != true || body["service"] != nil {
		t.Errorf("not an administrator: %d %v", code, body)
	}
	if code, _ := get(t, studio(t, on, false, false, "good"), "/api/voice/status"); code != 403 {
		t.Errorf("not signed in: %d", code)
	}
}

// The tokens tried: VOICE_SERVICE_TOKEN, then for a service on this
// computer the Speakrail install's own, then none.
func TestServiceTokens(t *testing.T) {
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, "config"), 0o755)
	os.WriteFile(filepath.Join(home, "config", "api_token"), []byte("from-file\n"), 0o600)
	t.Setenv("SPEAKRAIL_HOME", home)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("VOICE_SERVICE_TOKEN", "")
	if got := strings.Join(serviceTokens("127.0.0.1:8770"), ","); got != "from-file," {
		t.Errorf("loopback: %q", got)
	}
	if got := strings.Join(serviceTokens("voice.example:443"), ","); got != "" {
		t.Errorf("another host is not given this computer's token: %q", got)
	}
	t.Setenv("VOICE_SERVICE_TOKEN", "set")
	if got := strings.Join(serviceTokens("localhost:8770"), ","); got != "set,from-file," {
		t.Errorf("with VOICE_SERVICE_TOKEN: %q", got)
	}
}
