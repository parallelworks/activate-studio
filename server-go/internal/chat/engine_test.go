package chat

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
)

// notOffered keeps "pw code is not offered here" for every viewer, as a
// minute-old read of this Studio's own pw code would.
func notOffered(m *Module, why string) {
	m.pw.mu.Lock()
	m.pw.avail = map[string]pwAvail{"": {why: why, at: time.Now(), ttl: time.Hour, cli: m.studioSignedIn(), pw: m.pwStamp()}}
	m.pw.mu.Unlock()
}

// The chat bar's menu judges the conversation it is in by the rule its
// next message is sent by: a relayed chat needs the relay, not this
// Studio's own pw code.
func TestTheMenuJudgesARelayedChatAsItsMessagesAre(t *testing.T) {
	local := &fakePW{script: helloTurn}
	remote := &fakePW{script: helloTurn, detail: map[string]any{"history": earlierTurns, "workspace": "/home/me/solver"}}
	m, base, _, _ := relayModule(t, local, remote)
	_, out, _ := send(t, http.MethodPost, base+"/api/chat/pwcode/continue", `{"machine":"m2","session":"s1","confirmed":true}`)
	id, _ := out["conversationId"].(string)
	if id == "" {
		t.Fatalf("continue: %v", out)
	}
	notOffered(m, "piko is not set up on this Studio.")
	menu := get(t, base+"/api/chat/engine?conversation="+id)
	if menu["pwcode"] != true || menu["current"] != "pwcode" || menu["reason"] != nil {
		t.Errorf("menu: %v", menu)
	}
	sse := post(t, base, map[string]any{"conversationId": id, "userMessageId": "u1",
		"messages": []any{map[string]any{"role": "user", "content": "go on"}}})
	if len(remote.messages) != 1 || strings.Contains(sse, "not set up") {
		t.Errorf("send: remote %q\n%s", remote.messages, sse)
	}
	// A new chat is judged by this Studio's own pw code.
	if menu := get(t, base+"/api/chat/engine"); menu["pwcode"] != false || menu["current"] != "studio" {
		t.Errorf("new chat: %v", menu)
	}
}

// An ACTIVATE sign-in changes whether pw code is offered: the next read
// asks again rather than keep the minute-old answer.
func TestASignInIsSeenByTheNextRead(t *testing.T) {
	m, base := pwModule(t, &fakePW{script: helloTurn}, nil)
	notOffered(m, "piko needs ACTIVATE: sign the pw CLI in.")
	if menu := get(t, base+"/api/chat/engine"); menu["pwcode"] != false {
		t.Fatalf("before: %v", menu)
	}
	if err := m.pf.AccessChanged(false); err != nil {
		t.Fatal(err)
	}
	if menu := get(t, base+"/api/chat/engine"); menu["pwcode"] != true || menu["default"] != "pwcode" {
		t.Errorf("after the Studio's sign-in: %v", menu)
	}
	// With sign-in on, a person's own sign-in clears only theirs.
	m.pw.mu.Lock()
	m.pw.avail = map[string]pwAvail{"u1": {why: "no", at: time.Now(), ttl: time.Hour}, "u2": {why: "no", at: time.Now(), ttl: time.Hour}}
	m.pw.mu.Unlock()
	m.A.Providers.ForgetCredential("u1")
	m.pw.mu.Lock()
	_, u1 := m.pw.avail["u1"]
	_, u2 := m.pw.avail["u2"]
	m.pw.mu.Unlock()
	if u1 || !u2 {
		t.Errorf("kept: u1 %v, u2 %v", u1, u2)
	}
}

// A chat answers with the engine that answered it last, from any browser,
// until the person switches it; the default and the last choice are for
// new chats.
func TestAChatKeepsTheEngineThatAnsweredIt(t *testing.T) {
	f := &fakePW{script: helloTurn}
	m, base := pwModule(t, f, nil)
	studio, pw := "Studio's answer", "piko's answer"
	ask := "a question"
	// An old Studio assistant chat, from before the engine was kept.
	old := m.Conv.CreateWith(nil, "", []conversations.Message{
		{ID: "u1", Role: "user", Content: &ask},
		{ID: "a1", Role: "assistant", Content: &studio, ParentID: sp("u1")},
	}, nil)
	if menu := get(t, base+"/api/chat/engine?conversation="+old.ID); menu["current"] != "studio" || menu["default"] != "pwcode" || menu["answered"] != true {
		t.Errorf("old Studio chat: %v", menu)
	}
	if c := get(t, base+"/api/chat/conversations/"+old.ID); c["engine"] != "studio" {
		t.Errorf("old Studio chat's record: %v", c["engine"])
	}
	post(t, base, map[string]any{"conversationId": old.ID, "userMessageId": "u2", "parentMessageId": "a1", "model": "m",
		"messages": []any{map[string]any{"role": "user", "content": "more"}}})
	if len(f.created) != 0 {
		t.Errorf("piko answered an old Studio assistant chat")
	}
	// An old pw code chat, where the Studio assistant is the default.
	f2 := &fakePW{script: helloTurn}
	m, base = pwModule(t, f2, map[string]string{"CHAT_ENGINE": "studio"})
	f = f2
	pwChat := m.Conv.CreateWith(nil, "", []conversations.Message{
		{ID: "u1", Role: "user", Content: &ask},
		{ID: "pwc-1", Role: "assistant", Content: &pw, ParentID: sp("u1")},
	}, nil)
	if menu := get(t, base+"/api/chat/engine?conversation="+pwChat.ID); menu["current"] != "pwcode" || menu["default"] != "studio" {
		t.Errorf("old piko chat: %v", menu)
	}
	post(t, base, map[string]any{"conversationId": pwChat.ID, "userMessageId": "u2", "parentMessageId": "pwc-1", "newChatEngine": "studio",
		"messages": []any{map[string]any{"role": "user", "content": "more"}}})
	if len(f.created) != 1 {
		t.Fatalf("the old piko chat was not answered by piko: %d sessions", len(f.created))
	}
	// A switch is the conversation's, and refused while a reply runs.
	done := m.Conv.BeginAnswer(pwChat.ID)
	if code, out, _ := send(t, http.MethodPut, base+"/api/chat/conversations/"+pwChat.ID+"/engine", `{"engine":"studio"}`); code != 409 || !strings.Contains(out["error"].(string), "switch when it ends") {
		t.Errorf("switch while answering: %d %v", code, out)
	}
	done()
	if code, _, _ := send(t, http.MethodPut, base+"/api/chat/conversations/"+pwChat.ID+"/engine", `{"engine":"studio"}`); code != 200 {
		t.Fatalf("switch: %d", code)
	}
	if menu := get(t, base+"/api/chat/engine?conversation="+pwChat.ID); menu["current"] != "studio" {
		t.Errorf("after the switch: %v", menu)
	}
}

// A new chat starts with the last choice made here, then keeps what
// answered it.
func TestANewChatStartsWithTheLastChoice(t *testing.T) {
	m, base := pwModule(t, &fakePW{script: helloTurn}, nil)
	if menu := get(t, base+"/api/chat/engine?last=studio"); menu["current"] != "studio" || menu["default"] != "studio" {
		t.Errorf("new chat: %v", menu)
	}
	fresh := m.Conv.Create(nil, "")
	post(t, base, map[string]any{"conversationId": fresh.ID, "userMessageId": "u1", "newChatEngine": "studio", "model": "m",
		"messages": []any{map[string]any{"role": "user", "content": "hi"}}})
	if c := m.Conv.Get(fresh.ID); c.Engine != engineStudio {
		t.Errorf("new chat kept %q", c.Engine)
	}
	if menu := get(t, base+"/api/chat/engine?conversation="+fresh.ID+"&last=pwcode"); menu["current"] != "studio" {
		t.Errorf("a chat the Studio assistant answered, with piko chosen last elsewhere: %v", menu)
	}
}

// pw code is told what it missed in the words that fit: what came before
// a new session, what came since its last reply for one that answered.
func TestPWCodeIsToldWhatCameSinceItsLastReply(t *testing.T) {
	q, a, q2, b := "first", "piko said", "second", "the Studio assistant said"
	pwm := "piko · m"
	c := &conversations.Conversation{Messages: []conversations.Message{
		{ID: "u1", Role: "user", Content: &q},
		{ID: "pwc-1", Role: "assistant", Content: &a, Model: &pwm},
		{ID: "u2", Role: "user", Content: &q2},
		{ID: "a2", Role: "assistant", Content: &b},
	}, PWCode: &conversations.PWCodeLink{Session: "s1", LastMessage: "pwc-1"}}
	got := pwcodeContext(c, false, "u3")
	if !strings.HasPrefix(got, "In this conversation since your last reply:") || strings.Contains(got, "piko said") || !strings.Contains(got, "The Studio: the Studio assistant said") {
		t.Errorf("since:\n%s", got)
	}
	if got := pwcodeContext(c, true, "u3"); !strings.HasPrefix(got, "Earlier in this conversation, before you joined it:") {
		t.Errorf("new session:\n%s", got)
	}
}

// A relayed chat moves to a new session on its machine, which has the
// tools pw code there has now, and its next message carries the chat over.
func TestARelayedChatStartsANewSessionThere(t *testing.T) {
	local := &fakePW{script: helloTurn}
	remote := &fakePW{script: helloTurn, detail: map[string]any{"history": earlierTurns, "workspace": "/home/me/solver", "permissionMode": "accept-edits"}}
	m, base, _, _ := relayModule(t, local, remote)
	_, out, _ := send(t, http.MethodPost, base+"/api/chat/pwcode/continue", `{"machine":"m2","session":"s1","confirmed":true}`)
	id, _ := out["conversationId"].(string)
	if st := get(t, base+"/api/chat/pwcode/"+id); st["tools"].(map[string]any)["machineHas"] != false {
		t.Errorf("tools: %v", st["tools"])
	}
	before := *m.Conv.Get(id).PWCode
	time.Sleep(2 * time.Millisecond)
	code, out, _ := send(t, http.MethodPost, base+"/api/chat/pwcode/"+id+"/new-session", `{}`)
	if code != 200 || len(remote.created) != 1 || len(local.created) != 0 {
		t.Fatalf("new session: %d %v, remote %d local %d", code, out, len(remote.created), len(local.created))
	}
	if mk := remote.created[0]; mk["workspace"] != "/home/me/solver" || mk["permissionMode"] != "accept-edits" {
		t.Errorf("made: %s", remote.created[0])
	}
	c := m.Conv.Get(id)
	// (The fake names every session it makes s1.)
	if c.PWCode.Session != out["session"] || !c.PWCode.Relay || c.PWCode.LastMessage != "" || before.LastMessage == "" || c.PWCode.CreatedAt == before.CreatedAt {
		t.Fatalf("link: %+v", c.PWCode)
	}
	if !before.BegunElsewhere() || c.PWCode.BegunElsewhere() {
		t.Errorf("the chat continued its first session and started this one: %+v, %+v", before, c.PWCode)
	}
	post(t, base, map[string]any{"conversationId": id, "userMessageId": "u9", "parentMessageId": c.Messages[len(c.Messages)-1].ID,
		"messages": []any{map[string]any{"role": "user", "content": "go on"}}})
	if len(remote.messages) != 1 || !strings.Contains(remote.messages[0], "before you joined it") || !strings.HasSuffix(remote.messages[0], "go on") {
		t.Errorf("message: %q", remote.messages)
	}
}

// A sign-in made outside the Studio, the pw CLI at a terminal, reaches
// the next read of what answers: nothing in the Studio says it changed,
// so the kept answer and the kept credential must not hide it. A sign-out
// there does too.
func TestATerminalSignInIsSeenByTheNextRead(t *testing.T) {
	creds := t.TempDir()
	m, base := pwModule(t, &fakePW{script: helloTurn}, map[string]string{"PW_API_KEY": "", "PW_CREDENTIALS_DIR": creds})
	// The credential is the Studio's own, read from the CLI as it runs.
	m.Tools = goTools{m}
	m.setAccess(&Access{GatewayBase: "http://127.0.0.1:9/v1"})
	if menu := get(t, base+"/api/chat/engine"); menu["pwcode"] != false || !strings.Contains(fmt.Sprint(menu["reason"]), "piko needs ACTIVATE") {
		t.Fatalf("before: %v", menu)
	}
	store := func(v any) {
		b, _ := json.Marshal(v)
		if err := os.WriteFile(filepath.Join(creds, ".credentials"), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	store(map[string]any{"currentIdentity": "a", "identities": map[string]any{
		"a": map[string]any{"server": "a.example", "apikey": "key-a"},
	}})
	if menu := get(t, base+"/api/chat/engine"); menu["pwcode"] != true || menu["default"] != "pwcode" {
		t.Errorf("after pw auth at a terminal: %v", menu)
	}
	store(map[string]any{"identities": map[string]any{}})
	if menu := get(t, base+"/api/chat/engine"); menu["pwcode"] != false {
		t.Errorf("after signing the pw CLI out: %v", menu)
	}
}

// The menu marks as default what a new chat starts with: the last choice
// made here, where it may answer, else the Studio's own default. A new
// chat's first message, sent with that last choice as the page sends it,
// is answered by the engine marked, with an ACTIVATE sign-in and with an
// endpoint and no sign-in.
func TestTheDefaultMarkIsWhatANewChatStartsWith(t *testing.T) {
	beds := map[string]func(t *testing.T) (*Module, string){
		"sign-in": func(t *testing.T) (*Module, string) {
			m, base := pwModule(t, &fakePW{script: helloTurn}, nil)
			return m, base
		},
		"endpoint": func(t *testing.T) (*Module, string) {
			m, base, _, _ := endpointOnlyBed(t, &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder"}, "", true)
			return m, base
		},
	}
	for name, bed := range beds {
		for _, last := range []string{"", enginePWCode, engineStudio} {
			t.Run(name+"/last="+last, func(t *testing.T) {
				m, base := bed(t)
				q := ""
				if last != "" {
					q = "?last=" + last
				}
				menu := get(t, base+"/api/chat/engine"+q)
				if menu["default"] != menu["current"] {
					t.Errorf("the menu marks %v default, and a new chat starts with %v", menu["default"], menu["current"])
				}
				c := m.Conv.Create(nil, "")
				body := hello(c.ID, map[string]any{"model": "m"})
				if last != "" {
					body["newChatEngine"] = last
				}
				post(t, base, body)
				if got := conversationEngine(m.Conv.Get(c.ID)); got != menu["default"] {
					t.Errorf("a new chat was answered by %q, the menu marks %v default", got, menu["default"])
				}
			})
		}
	}
}
