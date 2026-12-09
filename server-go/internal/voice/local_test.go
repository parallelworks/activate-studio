package voice

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/net/websocket"

	"github.com/parallelworks/activate-studio/server-go/internal/settings"
	"github.com/parallelworks/activate-studio/server-go/internal/speakrail"
)

// fakeLocal is this computer's Speakrail: set up when url is given.
type fakeLocal struct {
	here  bool
	url   string
	err   error
	did   []string
	talks atomic.Int32
}

func (f *fakeLocal) State(context.Context, bool) speakrail.State {
	return speakrail.State{State: speakrail.Ready, On: true}
}
func (f *fakeLocal) Here() bool { return f.here }
func (f *fakeLocal) Setup(_ context.Context, id string) error {
	f.did = append(f.did, "setup "+id)
	return f.err
}
func (f *fakeLocal) Cancel()                      { f.did = append(f.did, "cancel") }
func (f *fakeLocal) Start() error                 { f.did = append(f.did, "start"); return f.err }
func (f *fakeLocal) Stop(context.Context) error   { f.did = append(f.did, "stop"); return f.err }
func (f *fakeLocal) Remove(context.Context) error { f.did = append(f.did, "remove"); return f.err }
func (f *fakeLocal) Talking() func()              { f.talks.Add(1); return func() { f.talks.Add(-1) } }
func (f *fakeLocal) Ready(_ context.Context, say func(string)) (string, string, error) {
	say("Loading the voice models (1 of 3)")
	return f.url, "good", f.err
}

func localStudio(t *testing.T, service string, admin, talks bool, l *fakeLocal) *httptest.Server {
	m := &Module{
		log:         slog.New(slog.DiscardHandler),
		settings:    func() settings.Effective { return settings.Effective{VoicePreview: true, VoiceService: service} },
		administers: func(*http.Request) (bool, string) { return admin, "Only administrators change this." },
		mayTalk:     func(*http.Request) bool { return talks },
		tokens:      func(string) []string { return []string{"good"} },
		transport:   newTransport(),
		local:       l,
	}
	mux := http.NewServeMux()
	m.Routes(mux)
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

// Pressing Voice starts this computer's Speakrail, tells the page what it
// does meanwhile, and then is an ordinary conversation.
func TestTalksWithThisComputersSpeakrail(t *testing.T) {
	f := newFakeService(t, "good")
	l := &fakeLocal{here: true, url: f.srv.URL}
	s := localStudio(t, settings.DefaultVoiceService, false, true, l)
	c, err := dial(s, s.URL)
	if err != nil {
		t.Fatal(err)
	}
	// The page asks at once; it is answered once the service runs.
	websocket.Message.Send(c, `{"type":"session.start","session":{"speakrail":{"default_tools":true}}}`)
	var got []string
	for range 3 {
		var msg string
		if err := websocket.Message.Receive(c, &msg); err != nil {
			t.Fatalf("%v after %q", err, got)
		}
		got = append(got, msg)
	}
	if !strings.Contains(got[0], `"code":"loading"`) || !strings.Contains(got[0], "Loading the voice models (1 of 3)…") || got[1] != `{"type":"hello"}` ||
		!strings.Contains(got[2], "session.start") || strings.Contains(got[2], "default_tools") {
		t.Errorf("%q", got)
	}
	if l.talks.Load() != 1 {
		t.Error("the conversation is not counted")
	}
	c.Close()
	for i := 0; l.talks.Load() != 0; i++ {
		if i > 50 {
			t.Fatal("the conversation is still counted")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if code, st := get(t, s, "/api/voice/status"); code != 200 || st["answers"] != true || st["service"] != nil {
		t.Errorf("status to one who does not administer: %d %v", code, st)
	}
}

func TestSaysWhyThisComputersSpeakrailDoesNotStart(t *testing.T) {
	s := localStudio(t, settings.DefaultVoiceService, true, true, &fakeLocal{here: true, err: errors.New("Not enough memory: 2 GB is free.")})
	c, err := dial(s, s.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var msg string
	websocket.Message.Receive(c, &msg)
	if err := websocket.Message.Receive(c, &msg); err != nil || !strings.Contains(msg, `"type":"error"`) || !strings.Contains(msg, "Not enough memory") {
		t.Errorf("%q %v", msg, err)
	}
	if _, st := get(t, s, "/api/voice/status"); st["answers"] != true || st["service"] != "this computer" {
		t.Errorf("status: %v", st)
	}
}

// An address in Settings is used in place of this computer's, and one not
// set up is not used.
func TestAnotherAddressIsUsedInItsPlace(t *testing.T) {
	f := newFakeService(t, "good")
	s := localStudio(t, f.srv.URL, true, true, &fakeLocal{here: true, err: errors.New("not this one")})
	c, err := dial(s, s.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var msg string
	if websocket.Message.Receive(c, &msg); msg != `{"type":"hello"}` {
		t.Errorf("%q", msg)
	}
	m := &Module{settings: func() settings.Effective { return settings.Effective{VoiceService: settings.DefaultVoiceService} }, local: &fakeLocal{}}
	if m.here() {
		t.Error("uses one that is not set up")
	}
}

func TestLocalActions(t *testing.T) {
	l := &fakeLocal{}
	s := localStudio(t, settings.DefaultVoiceService, true, true, l)
	post := func(s *httptest.Server, action, body string, own bool) (int, string) {
		req, _ := http.NewRequest("POST", s.URL+"/api/voice/local/"+action, strings.NewReader(body))
		if own {
			req.Header.Set("X-Studio-Request", "1")
		} else {
			req.Header.Set("Sec-Fetch-Site", "cross-site")
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b := make([]byte, 500)
		n, _ := res.Body.Read(b)
		return res.StatusCode, string(b[:n])
	}
	for _, a := range []struct{ action, body string }{{"setup", `{"setup":"mac-e4b"}`}, {"cancel", ""}, {"start", "{}"}, {"stop", "{}"}, {"remove", "{}"}} {
		if code, b := post(s, a.action, a.body, true); code != 200 || !strings.Contains(b, `"state":"ready"`) {
			t.Errorf("%s: %d %s", a.action, code, b)
		}
	}
	if got := strings.Join(l.did, ", "); got != "setup mac-e4b, cancel, start, stop, remove" {
		t.Errorf("did %s", got)
	}
	l.did = nil
	l.err = &speakrail.Refusal{Message: "Voice is being set up already."}
	if code, b := post(s, "setup", "{}", true); code != 409 || !strings.Contains(b, "being set up already") {
		t.Errorf("refused: %d %s", code, b)
	}
	if code, _ := post(s, "format", "{}", true); code != 404 {
		t.Errorf("an action there is not: %d", code)
	}
	l.did = nil
	if code, _ := post(s, "remove", "{}", false); code != 403 {
		t.Errorf("from another site: %d", code)
	}
	other := localStudio(t, settings.DefaultVoiceService, false, true, l)
	if code, _ := post(other, "remove", "{}", true); code != 403 {
		t.Errorf("by one who does not administer: %d", code)
	}
	if code, _ := get(t, other, "/api/voice/local"); code != 403 {
		t.Errorf("state to one who does not administer: %d", code)
	}
	if len(l.did) > 0 {
		t.Errorf("refused, and did %v", l.did)
	}
}
