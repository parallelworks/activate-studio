//go:build !windows

package chat

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/pikoinstall"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode/pwcodetest"
)

// A message the Studio refuses before it keeps the turn (piko cannot
// start, sign-in is needed, an outside harness will not take it) is kept
// as not sent, with the messages its turn brings and their files, so that
// the chat has it, with Retry, after the person leaves it or closes the
// window. What the page is told is as before, and the chat's engine is
// not decided by the refusal.

var (
	earlyFile = encodeAttachID(attachDir + "/early.txt")
	alphaFile = encodeAttachID(attachDir + "/alpha.txt")
)

// early is the id of a message the page held while a chat was made.
const early = "7f1c2b9e-0000-4000-8000-0000000000e0"

// refusedBody is a new chat's first message, alpha one (u1), with a file,
// brought with one the page held while the chat was made (early zero), with
// a file too, which alpha one follows.
func refusedBody(conv string, extra map[string]any) map[string]any {
	body := map[string]any{"conversationId": conv, "userMessageId": "u1", "parentMessageId": early, "model": "test-model", "messages": []any{
		map[string]any{"role": "user", "id": early, "content": "early zero", "attachment_ids": []string{earlyFile}},
		map[string]any{"role": "user", "content": "alpha one", "attachment_ids": []string{alphaFile}},
	}}
	for k, v := range extra {
		body[k] = v
	}
	return body
}

// keptRefused checks the chat holds the refused turn: early zero, then
// alpha one, each once, not sent, with its file, as the page reads it:
// alpha one, the turn's own, with what the stream sse said of it.
func keptRefused(t *testing.T, m *Module, base, conv, sse string) {
	t.Helper()
	if got := order(m, conv); strings.Join(got, "|") != "user:early zero*|user:alpha one*" {
		t.Fatalf("the chat: %v", got)
	}
	files := map[string]string{early: earlyFile, "u1": alphaFile}
	for _, mm := range m.Conv.Get(conv).Messages {
		var got []map[string]any
		_ = json.Unmarshal(mm.Attachments, &got)
		if len(got) != 1 || got[0]["id"] != files[mm.ID] {
			t.Errorf("%s keeps %s", mm.ID, mm.Attachments)
		}
	}
	for _, mm := range reloaded(t, base, conv) {
		want := conversations.NotSentNote
		if mm["id"] == "u1" {
			want, _ = sseError(sse)["message"].(string)
		}
		if mm["error"] != want {
			t.Errorf("%q reads %q", mm["content"], mm["error"])
		}
	}
}

// pikoCannotStart is a Studio whose piko refuses to start: a new chat's
// first message for piko fails before its turn is kept.
func pikoCannotStart(t *testing.T) (*Module, string) {
	t.Helper()
	cli, _ := brokenPW(t)
	f := &fakePW{script: helloTurn}
	sock := pwcodetest.Socket(t, f)
	m, base, _ := pwModuleGW(t, f, map[string]string{"PW_CODE_SOCKET": sock, "PW_CLI": cli})
	os.Remove(sock)
	return m, base
}

// noCredential is a Studio with no model credential: the Studio assistant
// refuses every message.
func noCredential(t *testing.T) (*Module, string, *fakeGateway) {
	t.Helper()
	m, srv, gw, _ := newTestModule(t, map[string]string{"PW_API_KEY": ""})
	return m, srv.URL, gw
}

// withKey gives the Studio its model credential back.
func withKey(t *testing.T, m *Module) {
	t.Setenv("PW_API_KEY", "k")
	m.refreshAccess(httptest.NewRequest("GET", "/", nil), 0)
}

func TestAMessagePikoCannotStartForIsKeptAsNotSent(t *testing.T) {
	m, base := pikoCannotStart(t)
	c := m.Conv.Create(nil, "")
	sse := post(t, base, refusedBody(c.ID, map[string]any{"newChatEngine": enginePWCode}))
	if !strings.Contains(sse, "event: error") || !strings.Contains(sse, `"kind":"pwcode"`) || strings.Contains(sse, "fallback") {
		t.Fatalf("not refused as before: %s", sse)
	}
	keptRefused(t, m, base, c.ID, sse)
	if got := m.Conv.Get(c.ID); conversationEngine(got) != "" || got.PWCode != nil {
		t.Errorf("the refusal chose the engine: %q %+v", conversationEngine(got), got.PWCode)
	}
}

func TestAMessageWithNoModelCredentialIsKeptAsNotSent(t *testing.T) {
	m, base, gw := noCredential(t)
	c := m.Conv.Create(nil, "")
	sse := post(t, base, refusedBody(c.ID, nil))
	if !strings.Contains(sse, "No model credential.") || !strings.Contains(sse, `"kind":"credential"`) {
		t.Fatalf("not refused as before: %s", sse)
	}
	keptRefused(t, m, base, c.ID, sse)
	if len(gw.requests) != 0 {
		t.Error("a model was called")
	}
}

func TestAMessageThatNeedsASignInFirstIsKeptAsNotSent(t *testing.T) {
	m, srv, _, _ := newTestModule(t, map[string]string{"AUTH_JWKS_URL": "http://127.0.0.1:9/jwks", "REQUIRE_PERSONAL_KEY": "1", "PW_PLATFORM_HOST": "platform.example.com"})
	c := m.Conv.Create(nil, "ada")
	b, _ := json.Marshal(refusedBody(c.ID, nil))
	rec := httptest.NewRecorder()
	if err := m.stream(rec, as("ada", "POST", "/api/chat/stream", string(b))); err != nil {
		t.Fatal(err)
	}
	if sse := rec.Body.String(); !strings.Contains(sse, "Sign in with ACTIVATE first") {
		t.Fatalf("not refused as before: %s", sse)
	}
	if got := order(m, c.ID); strings.Join(got, "|") != "user:early zero*|user:alpha one*" {
		t.Fatalf("the chat: %v", got)
	}
	_ = srv
}

func TestAMessageAnOutsideHarnessRefusesIsKeptAsNotSent(t *testing.T) {
	t.Run("it asks for a model", func(t *testing.T) {
		m, base, _ := withHarness(t, &fakeHarness{relays: true, run: says("hi")})
		c := m.Conv.Create(nil, "")
		sse := post(t, base, refusedBody(c.ID, map[string]any{"engine": "ursa", "model": ""}))
		if !strings.Contains(sse, "Choose a model under the message box") {
			t.Fatalf("not refused as before: %s", sse)
		}
		keptRefused(t, m, base, c.ID, sse)
	})
	t.Run("it is not this person's", func(t *testing.T) {
		m, base, _ := withHarness(t, &fakeHarness{run: says("hi")})
		signInOn(t, m, "Olivia.Example")
		c := m.Conv.Create(nil, "bob")
		b, _ := json.Marshal(refusedBody(c.ID, map[string]any{"engine": "ursa"}))
		rec := httptest.NewRecorder()
		if err := m.stream(rec, as("bob", "POST", "/api/chat/stream", string(b))); err != nil {
			t.Fatal(err)
		}
		if sse := rec.Body.String(); !strings.Contains(sse, "event: error") || !strings.Contains(sse, `"kind":"harness"`) {
			t.Fatalf("not refused as before: %s", sse)
		}
		if got := order(m, c.ID); strings.Join(got, "|") != "user:early zero*|user:alpha one*" {
			t.Fatalf("the chat: %v", got)
		}
		_ = base
	})
}

// Retry while the cause is still there keeps one copy; once it is gone,
// Retry sends the message once and leaves no card.
func TestRetryOfARefusedMessage(t *testing.T) {
	m, base, gw := noCredential(t)
	c := m.Conv.Create(nil, "")
	one := func(extra map[string]any) map[string]any {
		body := map[string]any{"conversationId": c.ID, "userMessageId": "u1", "model": "test-model",
			"messages": []any{map[string]any{"role": "user", "content": "alpha one"}}}
		for k, v := range extra {
			body[k] = v
		}
		return body
	}
	// cards is how many of the person's messages the page reads with an
	// error, which it offers Retry on.
	cards := func() (n int) {
		for _, mm := range reloaded(t, base, c.ID) {
			if e, _ := mm["error"].(string); mm["role"] == "user" && e != "" && mm["notSent"] != true {
				n++
			}
		}
		return n
	}
	post(t, base, one(nil))
	if got := order(m, c.ID); strings.Join(got, "|") != "user:alpha one*" || cards() != 1 {
		t.Fatalf("after the refusal: %v, %d cards", got, cards())
	}
	// ui's Retry of the chat's last message sends it again in its place,
	// with its id.
	post(t, base, one(nil))
	if got := order(m, c.ID); strings.Join(got, "|") != "user:alpha one*" || cards() != 1 {
		t.Fatalf("after a Retry refused again: %v, %d cards", got, cards())
	}
	withKey(t, m)
	gw.load([]reply{text("Hello.")})
	sse := post(t, base, one(nil))
	if !strings.Contains(sse, "Hello.") {
		t.Fatalf("not answered: %s", sse)
	}
	if got := order(m, c.ID); strings.Join(got, "|") != "user:alpha one|assistant:Hello." {
		t.Errorf("the chat: %v", got)
	}
	for _, mm := range reloaded(t, base, c.ID) {
		if mm["error"] != nil && mm["error"] != "" {
			t.Errorf("%q reads %q", mm["content"], mm["error"])
		}
	}
	gw.mu.Lock()
	last := string(gw.requests[len(gw.requests)-1])
	gw.mu.Unlock()
	if n := strings.Count(last, "alpha one"); n != 1 {
		t.Errorf("the model was told alpha one %d times", n)
	}
}

// A message held behind a refused one is kept after it: the chat has the
// refused one now, and the page's word follows it.
func TestAMessageHeldBehindARefusedOneIsKeptAfterIt(t *testing.T) {
	m, base := pikoCannotStart(t)
	c := m.Conv.Create(nil, "")
	post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "newChatEngine": enginePWCode,
		"messages": []any{map[string]any{"role": "user", "content": "alpha one"}}})
	b, _ := json.Marshal(map[string]any{"conversationId": c.ID, "id": "q1", "text": "bravo two", "unsent": true, "after": "u1", "afterText": "alpha one"})
	if code, out, _ := send(t, "POST", base+"/api/chat/steer", string(b)); code != 200 || out["kept"] != true {
		t.Fatalf("keep: %d %v", code, out)
	}
	heldCards(t, m, base, c.ID, "bravo two")
}

// A resumed approval brings no message, and a message to a chat that is
// not the person's is refused before anything: neither keeps anything.
func TestNothingIsKeptForAResumeOrAnotherPersonsChat(t *testing.T) {
	t.Run("a resumed approval", func(t *testing.T) {
		m, base, _ := noCredential(t)
		c := m.Conv.Create(nil, "")
		post(t, base, refusedBody(c.ID, map[string]any{"resume": map[string]any{"toolCallId": "t1", "messageId": "a1", "allowed": true}}))
		if n := len(m.Conv.Get(c.ID).Messages); n != 0 {
			t.Errorf("the chat has %d messages", n)
		}
	})
	t.Run("another person's chat", func(t *testing.T) {
		m, srv, _, _ := newTestModule(t, map[string]string{"AUTH_JWKS_URL": "http://127.0.0.1:9/jwks", "PW_API_KEY": ""})
		do := asWho(t, srv)
		c := m.Conv.Create(nil, "ada")
		b, _ := json.Marshal(refusedBody(c.ID, nil))
		do("bob", "POST", "/api/chat/stream", string(b))
		if n := len(m.Conv.Get(c.ID).Messages); n != 0 {
			t.Errorf("the chat has %d messages", n)
		}
	})
}

// beginFails is the Studio's tools failing as a turn begins.
type beginFails struct{ fakeTools }

func (beginFails) Begin(*http.Request, map[string]any) (*Begin, error) {
	return nil, errors.New("the tools did not begin")
}

// A turn whose tools fail to begin was asked of no model: it is kept as
// not sent, and a message held behind it is kept after it.
func TestATurnWhoseToolsFailToBeginIsKeptAsNotSent(t *testing.T) {
	m, srv, gw, _ := newTestModule(t, nil)
	m.Tools = beginFails{m.Tools.(fakeTools)}
	c := m.Conv.Create(nil, "")
	sse := post(t, srv.URL, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "model": "test-model",
		"messages": []any{map[string]any{"role": "user", "content": "alpha one"}}})
	if !strings.Contains(sse, "The reply failed with an internal error") {
		t.Fatalf("not refused as before: %s", sse)
	}
	if !unsent(m, c.ID, "u1") {
		t.Fatalf("the chat: %v", order(m, c.ID))
	}
	keepPost(t, srv.URL, c.ID, "q1", "bravo two", "u1")
	heldCards(t, m, srv.URL, c.ID, "bravo two")
	if len(gw.requests) != 0 {
		t.Error("a model was called")
	}
}

// A refused message keeps the words its card had: read again (the chat
// left and opened, the window closed), the turn's own message says why it
// was refused, flagged install where piko is gone from this computer, so
// the chat offers Install piko; not that it was stopped or interrupted.
// Those its turn brought say they were not sent. Once Retry sends it,
// the words go with the card.
func TestARefusedMessageKeepsItsWords(t *testing.T) {
	ownReads := func(t *testing.T, base, conv, want string, gone bool) {
		t.Helper()
		for _, mm := range reloaded(t, base, conv) {
			switch mm["id"] {
			case early:
				if mm["error"] != conversations.NotSentNote || mm["install"] != nil {
					t.Errorf("early zero reads %q %v", mm["error"], mm["install"])
				}
			case "u1":
				if mm["error"] != want || (mm["install"] == true) != gone {
					t.Errorf("alpha one reads %q, install %v; want %q", mm["error"], mm["install"], want)
				}
			}
		}
	}
	one := func(conv string, extra map[string]any) map[string]any {
		body := map[string]any{"conversationId": conv, "userMessageId": "u1", "model": "test-model",
			"messages": []any{map[string]any{"role": "user", "content": "alpha one"}}}
		for k, v := range extra {
			body[k] = v
		}
		return body
	}
	t.Run("piko gone", func(t *testing.T) {
		dir := t.TempDir()
		m, base, _ := pwModuleOn(t, http.NotFoundHandler(), map[string]string{
			"PW_CODE_SOCKET": dir + "/none.sock",
			"PW_CLI":         dir + "/pw",
		})
		for _, body := range []func(string) map[string]any{
			func(c string) map[string]any { return one(c, map[string]any{"newChatEngine": enginePWCode}) },
			func(c string) map[string]any { return refusedBody(c, map[string]any{"newChatEngine": enginePWCode}) },
		} {
			c := m.Conv.Create(nil, "")
			if sse := post(t, base, body(c.ID)); !strings.Contains(sse, `"pikoGone":true`) || !strings.Contains(sse, `"install":true`) {
				t.Fatalf("not refused as before: %s", sse)
			}
			ownReads(t, base, c.ID, pwcode.PikoGone, true)
		}
	})
	t.Run("piko not installed", func(t *testing.T) {
		f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder"}
		m, base, _, _ := endpointOnlyBed(t, f, e, "", true)
		pk := pikoinstall.Of(m.A)
		pk.FindPW = func() string { return "" }
		pk.Choose = nil
		m.forgetPWCodeAvailability("")
		c := m.Conv.Create(nil, "")
		sse := post(t, base, one(c.ID, map[string]any{"engine": "pwcode", "model": "m"}))
		said, _ := sseError(sse)["message"].(string)
		if !strings.Contains(said, pikoNotInstalled) || !strings.Contains(sse, `"install":true`) {
			t.Fatalf("not refused as before: %s", sse)
		}
		ownReads(t, base, c.ID, said, true)
	})
	t.Run("no model credential", func(t *testing.T) {
		m, base, gw := noCredential(t)
		c := m.Conv.Create(nil, "")
		sse := post(t, base, one(c.ID, nil))
		said, _ := sseError(sse)["message"].(string)
		if !strings.HasPrefix(said, "No model credential.") {
			t.Fatalf("not refused as before: %s", sse)
		}
		ownReads(t, base, c.ID, said, false)
		withKey(t, m)
		gw.load([]reply{text("Hello.")})
		post(t, base, one(c.ID, nil))
		for _, mm := range reloaded(t, base, c.ID) {
			if mm["error"] != nil || mm["install"] != nil {
				t.Errorf("%q reads %q after Retry", mm["content"], mm["error"])
			}
		}
	})
}

// sseError is a stream's error event, nil for none.
func sseError(sse string) map[string]any {
	for _, block := range strings.Split(sse, "\n\n") {
		if d, ok := strings.CutPrefix(block, "event: error\ndata: "); ok {
			var out map[string]any
			_ = json.Unmarshal([]byte(d), &out)
			return out
		}
	}
	return nil
}
