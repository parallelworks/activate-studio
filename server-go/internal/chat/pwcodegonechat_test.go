package chat

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
)

// viewSend is a request of who's chat session view to the session of chat
// (named in chatHeader, "" for none), as the page sends it.
func (b *goneBed) viewSend(who, chat, method, rest, body string) (int, map[string]any, string) {
	b.t.Helper()
	r := httptest.NewRequest(method, "/api/code/machines/studio/sessions/s1"+rest, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if chat != "" {
		r.Header.Set(chatHeader, chat)
	}
	r = auth.WithUser(r, &auth.User{ID: who, Username: who})
	w := httptest.NewRecorder()
	b.srv.Config.Handler.ServeHTTP(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out, w.Body.String()
}

// sessionChat is a piko chat of who's whose session is s1.
func sessionChat(m *Module, who string) *conversations.Conversation {
	ask, said := "a question", "piko's answer"
	return m.Conv.CreateWith(nil, who, []conversations.Message{
		{ID: "u1", Role: "user", Content: &ask},
		{ID: "pwc-1", Role: "assistant", Content: &said, ParentID: sp("u1")},
	}, &conversations.PWCodeLink{Session: "s1", Site: "testcluster"})
}

func deleteChat(m *Module, id string) {
	m.Conv.Delete(map[string]bool{id: true}, func(*conversations.Conversation) bool { return true })
}

// TestAMessageFromASessionViewToAChatNoLongerThereIsKept: a message sent
// from a piko chat's session view, the chat deleted in another tab, is
// kept as the stream keeps one: in a new piko chat with no session, titled
// from it, not sent, with the same sentence. A send again, a steer and a
// send by the stream to the same chat all go to that one new chat.
func TestAMessageFromASessionViewToAChatNoLongerThereIsKept(t *testing.T) {
	b := newGoneBed(t)
	c := sessionChat(b.m, "ada")
	deleteChat(b.m, c.ID)

	code, out, raw := b.viewSend("ada", c.ID, "POST", "/messages", `{"text":"where is the **budget**?","sendId":"snd-1"}`)
	keptIn, _ := out["keptIn"].(string)
	if code != http.StatusNotFound || out["detail"] != goneKeptSaid || out["error"] != goneKeptSaid || keptIn == "" || keptIn == c.ID {
		t.Fatalf("answered %d %s", code, raw)
	}
	k := b.m.Conv.Get(keptIn)
	if k == nil || k.OwnerName() != "ada" || k.PWCode != nil || deref(k.Title) != "where is the budget?" {
		t.Fatalf("the new chat is %+v", k)
	}
	if k.Engine != engineStudio && k.Engine != enginePWCode {
		t.Errorf("the new chat's engine is %q", k.Engine)
	}
	if len(k.Messages) != 1 || k.Messages[0].ID != "snd-1" || !k.Messages[0].Unsent || k.Messages[0].Refused != goneKeptWhy {
		t.Fatalf("the new chat holds %+v", k.Messages)
	}
	if b.m.Conv.Get(c.ID) != nil {
		t.Error("the chat was made again under its id")
	}

	// The same send again (the view tries again under its name): nothing
	// more.
	if _, again, _ := b.viewSend("ada", c.ID, "POST", "/messages", `{"text":"where is the **budget**?","sendId":"snd-1"}`); again["keptIn"] != keptIn {
		t.Errorf("sent again: %v", again)
	}
	// A steer, with a picture, joins it, and says the picture was not kept.
	_, steer, _ := b.viewSend("ada", c.ID, "POST", "/direction", `{"text":"and the fan?","sendId":"snd-2","images":[{"ref":"img-1"}]}`)
	if steer["keptIn"] != keptIn || !strings.Contains(steer["detail"].(string), "Its pictures were not kept; attach them again.") {
		t.Errorf("the steer: %v", steer)
	}
	// A send by the stream to the same chat goes there too.
	_, a, sraw := b.send("ada", c.ID, "u9", "and the third?", nil, nil)
	if a.KeptIn != keptIn {
		t.Errorf("the stream's send: %s", sraw)
	}
	if got := b.userTexts(keptIn); strings.Join(got, "|") != "where is the **budget**?|and the fan?|and the third?" {
		t.Errorf("the new chat holds %q", got)
	}
	if n := len(b.chatsOf("ada")); n != 1 {
		t.Errorf("ada has %d chats", n)
	}
	if len(b.gw.requests) != 0 {
		t.Errorf("a model was asked %d times", len(b.gw.requests))
	}
}

// TestOtherRequestsOfASessionViewToAChatNoLongerThere: approving a call,
// answering a question and a command are refused with the one sentence;
// stop, a deny and withdrawing go on as before; so does every request that
// names no chat. None makes a chat.
func TestOtherRequestsOfASessionViewToAChatNoLongerThere(t *testing.T) {
	b := newGoneBed(t)
	c := sessionChat(b.m, "ada")
	deleteChat(b.m, c.ID)
	refused := []struct{ method, rest, body string }{
		{"POST", "/approvals/ap-1", `{"allowed":true}`},
		{"POST", "/approvals/ap-2", `{"answers":[{"picked":["yes"]}]}`},
		{"POST", "/commands", `{"name":"compact"}`},
		{"PATCH", "/settings", `{"model":"m2"}`},
	}
	for _, q := range refused {
		if code, out, raw := b.viewSend("ada", c.ID, q.method, q.rest, q.body); code != http.StatusNotFound || out["detail"] != chatGoneSaid || out["keptIn"] != nil {
			t.Errorf("%s %s: %d %s", q.method, q.rest, code, raw)
		}
	}
	goesOn := []struct{ method, rest, body string }{
		{"POST", "/approvals/ap-3", `{"allowed":false}`},
		{"POST", "/stop", `{}`},
		{"POST", "/interrupt", `{}`},
		{"POST", "/direction/withdraw", `{}`},
		{"GET", "", ""},
	}
	for _, q := range goesOn {
		if _, out, raw := b.viewSend("ada", c.ID, q.method, q.rest, q.body); out["detail"] == chatGoneSaid || out["keptIn"] != nil {
			t.Errorf("%s %s was answered as for a chat not there: %s", q.method, q.rest, raw)
		}
	}
	// No chat named: as before.
	if _, out, raw := b.viewSend("ada", "", "POST", "/messages", `{"text":"hello","sendId":"snd-9"}`); out["keptIn"] != nil || out["detail"] == chatGoneSaid {
		t.Errorf("a send naming no chat: %s", raw)
	}
	if n := len(b.chatsOf("ada")); n != 0 {
		t.Errorf("ada has %d chats", n)
	}
}

// TestASessionViewSendToSomeoneElsesChatIsKeptAsForOneNotThere: bob's send
// naming ada's chat is answered as for a chat not there, in a new chat of
// his; ada's chat is unchanged.
func TestASessionViewSendToSomeoneElsesChatIsKeptAsForOneNotThere(t *testing.T) {
	b := newGoneBed(t)
	c := sessionChat(b.m, "ada")
	code, out, raw := b.viewSend("bob", c.ID, "POST", "/messages", `{"text":"mine","sendId":"snd-1"}`)
	if code != http.StatusNotFound || out["detail"] != goneKeptSaid || out["keptIn"] == nil {
		t.Fatalf("answered %d %s", code, raw)
	}
	if got := b.userTexts(c.ID); strings.Join(got, "|") != "a question" {
		t.Errorf("ada's chat holds %q", got)
	}
	if k := b.m.Conv.Get(out["keptIn"].(string)); k == nil || k.OwnerName() != "bob" {
		t.Errorf("the new chat is %+v", k)
	}
}

// TestWhileTheChatsFileIsNotReadASessionViewSend: a message is kept as
// the stream keeps one; an approval goes on, as the turn already runs.
func TestWhileTheChatsFileIsNotReadASessionViewSend(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}
	b := newGoneBed(t)
	file := filepath.Join(b.m.A.Cfg.IndexBase, "conversations.json")
	if err := os.WriteFile(file, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	gone := "0d3c5a10-0000-4000-8000-0000000000bb"
	if b.m.Conv.AllRead() {
		t.Fatal("the chats file is read")
	}
	if _, out, raw := b.viewSend("ada", gone, "POST", "/approvals/ap-1", `{"allowed":true}`); out["detail"] == chatGoneSaid {
		t.Errorf("an approval was refused while the chats file is not read: %s", raw)
	}
	if _, out, raw := b.viewSend("ada", gone, "POST", "/messages", `{"text":"kept?","sendId":"snd-1"}`); out["detail"] != goneKeptSaid || out["keptIn"] == nil {
		t.Errorf("the message: %s", raw)
	}
}

// TestWithoutSignInASessionViewSendMakesTheChatAgain: on a Studio without
// sign-in, as the stream makes a chat deleted in another tab again under
// its id, a message from its session view does: the chat is there again
// with its session, and the message goes to piko and is kept in it.
func TestWithoutSignInASessionViewSendMakesTheChatAgain(t *testing.T) {
	f := &fakePW{script: helloTurn}
	m, base := pwModule(t, f, nil)
	c := m.Conv.Create(nil, "")
	post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "model": "m",
		"messages": []any{map[string]any{"role": "user", "content": "Hello"}}})
	link := m.Conv.Get(c.ID).PWCode
	if link == nil || link.Session != "s1" {
		t.Fatalf("no session: %+v", link)
	}
	deleteChat(m, c.ID)
	req, _ := http.NewRequest(http.MethodPost, base+"/api/code/machines/studio/sessions/s1/messages", strings.NewReader(`{"text":"after the delete","sendId":"snd-1"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(chatHeader, c.ID)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("answered %d", res.StatusCode)
	}
	again := m.Conv.Get(c.ID)
	if again == nil || again.PWCode == nil || again.PWCode.Session != "s1" {
		t.Fatalf("the chat is %+v", again)
	}
	if deref(again.Title) != "after the delete" {
		t.Errorf("titled %q", deref(again.Title))
	}
	f.mu.Lock()
	sent := strings.Join(f.messages, "|")
	f.mu.Unlock()
	if !strings.Contains(sent, "after the delete") {
		t.Errorf("piko got %q", sent)
	}
}
