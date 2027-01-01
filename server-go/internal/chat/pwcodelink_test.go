package chat

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/agentsites"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// What a chat keeps of its pw code session is written by its turns, its
// view's requests and its messages, which run at once: each changes its own
// part, and leaves what another has changed since it read the link.

// openTurn is helloTurn without its end: the turn runs until endTurn.
var openTurn = helloTurn[:len(helloTurn)-1]

// endTurn ends the turns f ran, and waits until the Studio has kept their
// replies; it answers the last one's id.
func endTurn(t *testing.T, m *Module, f *fakePW, conv string) string {
	t.Helper()
	if !m.following(conv) {
		t.Fatal("no turn is followed")
	}
	f.mu.Lock()
	for i := range f.turn {
		f.add(map[string]any{"type": "done", "content": "Hello", "turn": map[string]any{"model": "m1"}, "turnId": "tn" + strconv.Itoa(i+1)})
	}
	f.mu.Unlock()
	until(t, "the turn to end", func() bool { return !m.following(conv) })
	last := ""
	for _, mm := range m.Conv.Get(conv).Messages {
		if strings.HasPrefix(mm.ID, "pwc-") {
			last = mm.ID
		}
	}
	if last == "" {
		t.Fatal("no reply kept")
	}
	return last
}

// during runs do as f gets its next request for route, before it answers.
func during(f *fakePW, route string, do func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.routes == nil {
		f.routes = map[string]http.HandlerFunc{}
	}
	was := f.routes[route]
	f.routes[route] = func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		delete(f.routes, route)
		if was != nil {
			f.routes[route] = was
		}
		f.mu.Unlock()
		do()
		f.ServeHTTP(w, r)
	}
}

// relink changes the chat's link as another request would.
func relink(m *Module, conv string, change func(l *conversations.PWCodeLink)) {
	l := *m.Conv.Get(conv).PWCode
	change(&l)
	m.Conv.SetPWCode(conv, &l)
}

// say sends text to session s1 of machine from its view.
func say(t *testing.T, base, machine, text string) {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"text": text})
	if code, out, _ := send(t, http.MethodPost, base+"/api/code/machines/"+machine+"/sessions/s1/messages", string(b)); code != 200 {
		t.Fatalf("%q: %d %v", text, code, out)
	}
}

// owing is a chat with turns and a scope its session, which a command
// started, has not been told of.
func owing(t *testing.T, m *Module, base string) string {
	t.Helper()
	c := m.Conv.Create(nil, "")
	m.Conv.RecordUserTurn(c.ID, "u0", "What is the budget?", nil, "")
	m.Conv.RecordAssistantTurn(c.ID, conversations.Message{ID: "a0", Role: "assistant", Content: sp("Nine."), ParentID: sp("u0")})
	post(t, base, first(c.ID, "/plan spend it", true, "parentMessageId", "a0", "engine", "pwcode", "labelScope", []string{"tides"}))
	if l := m.Conv.Get(c.ID).PWCode; l == nil || l.Owed == nil || l.ScopeNote != "" {
		t.Fatalf("link %+v", l)
	}
	return c.ID
}

// A message sent while a turn runs takes the earlier turns and the scope
// with it. The turn's end put both back, and the next message took them
// again.
func TestATurnsEndKeepsWhatAMessageChanged(t *testing.T) {
	f := &fakePW{script: openTurn}
	m, base := pwModule(t, f, nil)
	id := owing(t, m, base)
	say(t, base, directMachine, "/diagnose-run 7")
	say(t, base, directMachine, "spend it")
	if l := m.Conv.Get(id).PWCode; l.Owed != nil || l.ScopeNote == "" {
		t.Fatalf("after the message: %+v", l)
	}
	reply := endTurn(t, m, f, id)
	if l := m.Conv.Get(id).PWCode; l.Owed != nil || l.ScopeNote == "" || l.LastMessage != reply {
		t.Errorf("after the turn: %+v", l)
	}
	say(t, base, directMachine, "and more")
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.messages) != 3 || !strings.Contains(f.messages[1], "What is the budget?") || !strings.Contains(f.messages[1], "tides") || f.messages[2] != "and more" {
		t.Errorf("sent %q", f.messages)
	}
}

// A chat whose session was cleared went back to the old session when a turn
// from before ended.
func TestATurnsEndLeavesAClearedSessionBehind(t *testing.T) {
	remote := &fakePW{script: openTurn, detail: map[string]any{"workspace": "/home/me/repo"}, routes: map[string]http.HandlerFunc{
		"GET /v1/sessions/s2": serveAs("application/json", `{"id":"s2","workspace":"/home/me/repo","status":"idle"}`),
	}}
	m, base, _, _ := relayModule(t, &fakePW{}, remote)
	id := relayedChat(t, base)
	say(t, base, "m2", "go on")
	before := m.Conv.Get(id).PWCode.LastMessage
	if code, out, _ := send(t, http.MethodPost, base+"/api/chat/pwcode/"+id+"/follow", `{"session":"s2"}`); code != 200 {
		t.Fatalf("follow: %d %v", code, out)
	}
	endTurn(t, m, remote, id)
	// Nor is the reply one the new session gave.
	if l := m.Conv.Get(id).PWCode; l.Session != "s2" || l.LastMessage != before {
		t.Errorf("link %+v", l)
	}
}

// So did one that moved to the pw code that has its session open.
func TestATurnsEndLeavesAChatWhereItMoved(t *testing.T) {
	resource := &fakePW{script: openTurn, detail: map[string]any{"status": "live_elsewhere", "liveHost": "login-4.example.org"}}
	heldRows(resource, "login-4.example.org")
	m, base, _ := hostModule(t, resource, &fakePW{script: openTurn})
	id := relayedOn(m, "m2").ID
	say(t, base, "m2", "go on")
	if code, _, h := send(t, http.MethodGet, base+"/api/code/machines/m2/sessions/s1", ""); code != 200 || h.Get("X-Studio-Chat-Moved") != id {
		t.Fatalf("read: %d %v", code, h)
	}
	reply := endTurn(t, m, resource, id)
	if l := m.Conv.Get(id).PWCode; l.Machine != "m3" || l.Site != pwcode.RelaySite("m3") || l.HostOf != "m2" || l.LastMessage != reply {
		t.Errorf("link %+v", l)
	}
}

// Why a session lacks the Studio's tools was lost to what the same message
// wrote after it, and to the turn's end.
func TestWhyASessionLacksToolsIsKept(t *testing.T) {
	f := &fakePW{script: openTurn}
	m, base := pwModule(t, f, nil)
	id := owing(t, m, base)
	f.mu.Lock()
	f.mcp = "fail"
	f.mu.Unlock()
	say(t, base, directMachine, "spend it")
	if l := m.Conv.Get(id).PWCode; l.ToolsError == "" || l.ScopeNote == "" || l.Owed != nil {
		t.Errorf("after the message: %+v", l)
	}
	endTurn(t, m, f, id)
	if l := m.Conv.Get(id).PWCode; l.ToolsError == "" {
		t.Errorf("after the turn: %+v", l)
	}
	f.mu.Lock()
	f.mcp = "ok"
	f.mu.Unlock()
	say(t, base, directMachine, "and more")
	if l := m.Conv.Get(id).PWCode; l.ToolsError != "" {
		t.Errorf("with them again: %+v", l)
	}
}

// What another request changes while pw code answers this one stays.
func TestARequestKeepsWhatChangedMeanwhile(t *testing.T) {
	more := func(id string) map[string]any {
		return map[string]any{"conversationId": id, "userMessageId": "u9", "labelScope": []string{"winds"},
			"messages": []any{map[string]any{"role": "user", "content": "and more"}}}
	}
	for _, c := range []struct {
		name, route string
		do          func(t *testing.T, base, id string)
		want        func(l *conversations.PWCodeLink) bool
	}{
		{"a message from the view", "POST /v1/sessions/s1/messages",
			func(t *testing.T, base, _ string) { say(t, base, directMachine, "spend it") },
			func(l *conversations.PWCodeLink) bool { return l.Owed == nil && l.ScopeNote != "" }},
		{"its check of the tools", "GET /v1/sessions/s1/mcp",
			func(t *testing.T, base, _ string) { say(t, base, directMachine, "spend it") },
			func(l *conversations.PWCodeLink) bool { return l.ToolsError != "" }},
		{"a message through the Studio, as its session is read", "GET /v1/sessions/s1",
			func(t *testing.T, base, id string) { post(t, base, more(id)) },
			func(l *conversations.PWCodeLink) bool {
				return l.Owed == nil && strings.Contains(l.ScopeNote, "winds") && len(l.LabelScope) == 1 && l.LabelScope[0] == "winds"
			}},
		{"and as it is sent", "POST /v1/sessions/s1/messages",
			func(t *testing.T, base, id string) { post(t, base, more(id)) },
			func(l *conversations.PWCodeLink) bool { return l.Owed == nil && l.LastMessage != "" }},
		{"a cleared session", "GET /v1/sessions/s2",
			func(t *testing.T, base, id string) {
				if code, out, _ := send(t, http.MethodPost, base+"/api/chat/pwcode/"+id+"/follow", `{"session":"s2"}`); code != 200 {
					t.Fatalf("follow: %d %v", code, out)
				}
			},
			func(l *conversations.PWCodeLink) bool { return l.Session == "s2" && l.Owed == nil }},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &fakePW{script: helloTurn}
			m, base := pwModule(t, f, nil)
			id := owing(t, m, base)
			f.mu.Lock()
			f.detail = map[string]any{"workspace": "/w"}
			f.routes = map[string]http.HandlerFunc{"GET /v1/sessions/s2": serveAs("application/json", `{"id":"s2","workspace":"/w","status":"idle"}`)}
			if c.route == "GET /v1/sessions/s1/mcp" {
				f.mcp = "fail"
			}
			f.mu.Unlock()
			during(f, c.route, func() {
				relink(m, id, func(l *conversations.PWCodeLink) { l.HeldOn = "login-9" })
			})
			c.do(t, base, id)
			until(t, "the turn to end", func() bool { return !m.following(id) })
			if l := m.Conv.Get(id).PWCode; l.HeldOn != "login-9" || !c.want(l) {
				t.Errorf("link %+v", l)
			}
		})
	}
}

// A session found gone is not put back on a chat that has another by then.
func TestAGoneSessionDoesNotReplaceTheNext(t *testing.T) {
	f := &fakePW{script: helloTurn}
	m, base := pwModule(t, f, nil)
	c := m.Conv.Create(nil, "")
	m.Conv.SetPWCode(c.ID, &conversations.PWCodeLink{Site: agentsites.Local, Session: "gone-1", Workspace: t.TempDir(), CreatedAt: time.Now().Format(time.RFC3339Nano)})
	during(f, "GET /v1/sessions/gone-1", func() {
		relink(m, c.ID, func(l *conversations.PWCodeLink) { l.Session = "s1" })
	})
	if code, _, _ := send(t, http.MethodGet, base+"/api/code/machines/"+directMachine+"/sessions/gone-1", ""); code != 409 {
		t.Errorf("view: %d", code)
	}
	if l := m.Conv.Get(c.ID).PWCode; l.Session != "s1" || l.Gone != "" {
		t.Errorf("link %+v", l)
	}
}

// The chat is read (its list, its view) as its message is sent.
func TestAChatIsReadAsItsMessageIsSent(t *testing.T) {
	f := &fakePW{script: helloTurn}
	m, base := pwModule(t, f, nil)
	id := owing(t, m, base)
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				m.Conv.Get(id)
			}
		}
	}()
	post(t, base, first(id, "and more", false, "userMessageId", "u9"))
	close(stop)
	<-done
}

// A message whose chat is cleared as it is sent does not go to the session
// the chat has left.
func TestAMessageDoesNotGoToASessionTheChatLeft(t *testing.T) {
	f := &fakePW{script: helloTurn}
	m, base := pwModule(t, f, nil)
	c := m.Conv.Create(nil, "")
	post(t, base, first(c.ID, "hello", false))
	during(f, "GET /v1/sessions/s1", func() {
		relink(m, c.ID, func(l *conversations.PWCodeLink) { l.Session = "s2" })
	})
	out := post(t, base, first(c.ID, "and more", false, "userMessageId", "u9"))
	f.mu.Lock()
	defer f.mu.Unlock()
	if l := m.Conv.Get(c.ID).PWCode; l.Session != "s2" || len(f.messages) != 1 || !strings.Contains(out, "event: error") || !strings.Contains(out, "Send it again.") {
		t.Errorf("sent %q, link %+v: %s", f.messages, l, out)
	}
}
