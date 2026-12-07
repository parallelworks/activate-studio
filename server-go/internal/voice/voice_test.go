package voice

import (
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"golang.org/x/net/websocket"

	"github.com/parallelworks/activate-studio/server-go/internal/settings"
)

// fakeService is a voice service: it records the handshake, answers each
// binary frame with a text and a binary one, and serves a page at /.
type fakeService struct {
	srv *httptest.Server
	mu  sync.Mutex
	req *http.Request
}

func newFakeService(t *testing.T) *fakeService {
	f := &fakeService{}
	ws := websocket.Server{
		// The service takes a request without an Origin; record it.
		Handshake: func(_ *websocket.Config, r *http.Request) error {
			f.mu.Lock()
			f.req = r
			f.mu.Unlock()
			return nil
		},
		Handler: func(c *websocket.Conn) {
			websocket.Message.Send(c, `{"type":"ready"}`)
			for {
				var b []byte
				if err := websocket.Message.Receive(c, &b); err != nil {
					return
				}
				websocket.Message.Send(c, `{"type":"heard","n":`+itoa(len(b))+`}`)
				websocket.Message.Send(c, append([]byte{1, 0, 0, 0}, b...))
			}
		},
	}
	mux := http.NewServeMux()
	mux.Handle("GET /ws", ws)
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "<html></html>") })
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

// studio is a Studio's voice routes with the given settings and whether
// the person administers it.
func studio(t *testing.T, eff settings.Effective, admin bool) *httptest.Server {
	m := &Module{
		log:         slog.New(slog.DiscardHandler),
		settings:    func() settings.Effective { return eff },
		administers: func(*http.Request) (bool, string) { return admin, "Only administrators change this." },
		transport:   newTransport(),
	}
	mux := http.NewServeMux()
	m.Routes(mux)
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

func dial(s *httptest.Server, path, origin string) (*websocket.Conn, error) {
	cfg, err := websocket.NewConfig("ws"+strings.TrimPrefix(s.URL, "http")+path, origin)
	if err != nil {
		return nil, err
	}
	cfg.Header.Set("Cookie", "studio_session=secret")
	cfg.Header.Set("Authorization", "Bearer secret")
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

// The conversation is relayed both ways, to the service's /ws, with only
// the options the panel may choose and none of the browser's credentials.
func TestRelaysTheConversation(t *testing.T) {
	f := newFakeService(t)
	s := studio(t, settings.Effective{VoicePreview: true, VoiceService: f.srv.URL + "/"}, true)
	c, err := dial(s, "/api/voice/ws?barge=duck&search=off&ck=key&silence_ms=1", s.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var msg string
	if err := websocket.Message.Receive(c, &msg); err != nil || msg != `{"type":"ready"}` {
		t.Fatalf("first message %q %v", msg, err)
	}
	if err := websocket.Message.Send(c, []byte{9, 8, 7}); err != nil {
		t.Fatal(err)
	}
	if err := websocket.Message.Receive(c, &msg); err != nil || msg != `{"type":"heard","n":3}` {
		t.Fatalf("text %q %v", msg, err)
	}
	var pcm []byte
	if err := websocket.Message.Receive(c, &pcm); err != nil || string(pcm) != string([]byte{1, 0, 0, 0, 9, 8, 7}) {
		t.Fatalf("binary %v %v", pcm, err)
	}
	f.mu.Lock()
	r := f.req
	f.mu.Unlock()
	if r.URL.Path != "/ws" || r.URL.RawQuery != "barge=duck&search=off" {
		t.Errorf("relayed to %s?%s", r.URL.Path, r.URL.RawQuery)
	}
	for _, h := range []string{"Origin", "Cookie", "Authorization"} {
		if v := r.Header.Get(h); v != "" {
			t.Errorf("the service got %s: %q", h, v)
		}
	}
}

func TestRefusals(t *testing.T) {
	f := newFakeService(t)
	on := settings.Effective{VoicePreview: true, VoiceService: f.srv.URL}

	// Another site's page.
	if _, err := dial(studio(t, on, true), "/api/voice/ws", "https://elsewhere.example"); err == nil {
		t.Error("a cross-site page opened a conversation")
	}
	// Not a WebSocket.
	s := studio(t, on, true)
	if code, _ := get(t, s, "/api/voice/ws"); code != 400 {
		t.Errorf("plain GET: %d", code)
	}
	upgrade := func(s *httptest.Server) []string {
		return []string{"Connection", "Upgrade", "Upgrade", "websocket", "Sec-WebSocket-Version", "13", "Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==", "Origin", s.URL}
	}
	// Someone who does not administer this Studio.
	s = studio(t, on, false)
	if code, body := get(t, s, "/api/voice/ws", upgrade(s)...); code != 403 || !strings.Contains(body["error"].(string), "administrators") {
		t.Errorf("not an administrator: %d %v", code, body)
	}
	// The preview off, or no address.
	for _, c := range []struct {
		eff  settings.Effective
		want int
	}{{settings.Effective{VoiceService: f.srv.URL}, 404}, {settings.Effective{VoicePreview: true}, 503}} {
		s := studio(t, c.eff, true)
		if code, _ := get(t, s, "/api/voice/ws", upgrade(s)...); code != c.want {
			t.Errorf("preview %v, address %q: %d", c.eff.VoicePreview, c.eff.VoiceService, code)
		}
	}
	// A service that does not answer.
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	gone := "http://" + l.Addr().String()
	l.Close()
	s = studio(t, settings.Effective{VoicePreview: true, VoiceService: gone}, true)
	if code, body := get(t, s, "/api/voice/ws", upgrade(s)...); code != 503 || !strings.Contains(body["error"].(string), "not answering") {
		t.Errorf("stopped service: %d %v", code, body)
	}
}

func TestStatus(t *testing.T) {
	f := newFakeService(t)
	if code, body := get(t, studio(t, settings.Effective{VoicePreview: true, VoiceService: f.srv.URL}, true), "/api/voice/status"); code != 200 || body["answers"] != true {
		t.Errorf("answering service: %d %v", code, body)
	}
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	gone := "http://" + l.Addr().String()
	l.Close()
	if code, body := get(t, studio(t, settings.Effective{VoicePreview: true, VoiceService: gone}, true), "/api/voice/status"); code != 200 || body["answers"] != false || body["detail"] == "" {
		t.Errorf("stopped service: %d %v", code, body)
	}
	if code, _ := get(t, studio(t, settings.Effective{VoicePreview: true, VoiceService: f.srv.URL}, false), "/api/voice/status"); code != 403 {
		t.Errorf("not an administrator: %d", code)
	}
}
