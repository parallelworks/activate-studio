package chat

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
)

// keepAs sends who's message to a chat no longer there, as the page sends
// it, with what answered that chat as the page knows it (chatEngine, ""
// for none), and answers the new chat it was kept in.
func keepAs(t *testing.T, m *Module, who, chatEngine, text string) *conversations.Conversation {
	t.Helper()
	body := map[string]any{
		"conversationId": goneID, "userMessageId": "u1", "model": "m",
		"messages": []any{map[string]any{"role": "user", "content": text, "id": "u1"}},
	}
	if chatEngine != "" {
		body["chatEngine"] = chatEngine
	}
	raw, _ := json.Marshal(body)
	rec := httptest.NewRecorder()
	if err := m.stream(rec, as(who, "POST", "/api/chat/stream", string(raw))); err != nil {
		t.Fatalf("%s's send: %v", who, err)
	}
	var a goneAnswer
	_ = json.Unmarshal(rec.Body.Bytes(), &a)
	c := m.Conv.Get(a.KeptIn)
	if rec.Code != http.StatusNotFound || c == nil {
		t.Fatalf("%s's send answered %d %s", who, rec.Code, rec.Body.String())
	}
	return c
}

// retryIn is Retry of the kept message in the new chat, as the page sends
// it with nothing chosen there first: no engine, no last choice.
func retryIn(t *testing.T, m *Module, who, id, text string) string {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{
		"conversationId": id, "userMessageId": "u1", "model": "m",
		"messages": []any{map[string]any{"role": "user", "content": text, "id": "u1"}},
	})
	rec := httptest.NewRecorder()
	if err := m.stream(rec, as(who, "POST", "/api/chat/stream", string(raw))); err != nil {
		t.Fatalf("Retry in the new chat: %v", err)
	}
	return rec.Body.String()
}

// engineOf is the chat bar's answer for chat id, as who reads it, from
// the Studio the test made last.
func engineOf(t *testing.T, who, id string) map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	lastTestServer.Config.Handler.ServeHTTP(rec, as(who, "GET", "/api/chat/engine?conversation="+id, ""))
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out
}

// TestAKeptChatIsAnsweredByWhatAnsweredTheChatItWasSentTo: a Studio
// assistant chat on a Studio whose new chats are piko's, and a piko chat
// on one whose new chats are the Studio's: the new chat each message is
// kept in is answered as the chat it was sent to, so Retry there sends,
// with nothing chosen first. Nothing of a piko session is taken over.
func TestAKeptChatIsAnsweredByWhatAnsweredTheChatItWasSentTo(t *testing.T) {
	t.Run("a Studio chat where new chats are piko's", func(t *testing.T) {
		f := &fakePW{script: helloTurn}
		m := signInStudio(t, f, "CHAT_ENGINE", "pwcode")
		// cy's model credential for the Studio assistant.
		m.accessMu.Lock()
		gw := m.access.GatewayBase
		m.accessMu.Unlock()
		if err := m.Keys.Set("cy", "sk-cys-endpoint", &gw, nil); err != nil {
			t.Fatal(err)
		}
		c := keepAs(t, m, "cy", engineStudio, "where is the budget?")
		if c.Engine != engineStudio {
			t.Errorf("the new chat is %q's", c.Engine)
		}
		if menu := engineOf(t, "cy", c.ID); menu["current"] != engineStudio || menu["answered"] != true {
			t.Errorf("the chat bar shows %v", menu)
		}
		out := retryIn(t, m, "cy", c.ID, "where is the budget?")
		if len(f.created) != 0 {
			t.Errorf("piko answered the Retry: %s", out)
		}
		now := m.Conv.Get(c.ID)
		if n := len(now.Messages); n < 2 || now.Messages[0].Unsent || now.Messages[n-1].Role != "assistant" || strings.HasPrefix(now.Messages[n-1].ID, "pwc-") {
			t.Errorf("after Retry the chat holds %+v (%s)", now.Messages, out)
		}
	})
	t.Run("a piko chat where new chats are the Studio's", func(t *testing.T) {
		f := &fakePW{script: helloTurn}
		m := signInStudio(t, f, "CHAT_ENGINE", "studio")
		c := keepAs(t, m, "cy", enginePWCode, "where is the budget?")
		if c.Engine != enginePWCode || c.PWCode != nil {
			t.Errorf("the new chat is %q's, with session %+v", c.Engine, c.PWCode)
		}
		if menu := engineOf(t, "cy", c.ID); menu["current"] != enginePWCode {
			t.Errorf("the chat bar shows %v", menu)
		}
		// Retry goes to piko, on the Studio's cluster as cy (this test
		// reaches no cluster for the session).
		if e, note, err := m.engineFor(as("cy", "POST", "/", ""), "", "", c.ID); e != enginePWCode || note != "" || err != nil {
			t.Errorf("Retry would go to %q %q %v", e, note, err)
		}
		out := retryIn(t, m, "cy", c.ID, "where is the budget?")
		if !strings.Contains(out, "piko: testcluster") || strings.Contains(out, "engine_fallback") || strings.Contains(out, "model first") {
			t.Errorf("Retry: %s", out)
		}
	})
}

// TestAKeptChatsEngineIsChosenAsForANewChat: what the page says answered
// the chat is taken only as a new chat's choice is: piko for a person it
// is not for, or a harness this Studio does not offer, gives what a new
// chat of theirs starts with; a page that does not say leaves the chat
// to the rule for a new chat, as before.
func TestAKeptChatsEngineIsChosenAsForANewChat(t *testing.T) {
	m := signInStudio(t, &fakePW{script: helloTurn}, "CHAT_ENGINE", "pwcode")
	if c := keepAs(t, m, "bob", enginePWCode, "for bob"); c.Engine != engineStudio {
		t.Errorf("piko not for bob: the new chat is %q's", c.Engine)
	}
	forgetKept(t, m, "bob", "for bob")
	if c := keepAs(t, m, "cy", "no-such-harness", "for cy"); c.Engine != enginePWCode {
		t.Errorf("a harness not offered: the new chat is %q's", c.Engine)
	}
	forgetKept(t, m, "cy", "for cy")
	if c := keepAs(t, m, "cy", "", "nothing said"); c.Engine != "" {
		t.Errorf("nothing said: the new chat is %q's", c.Engine)
	}
}

// TestAKeptChatIsTitledFromItsFirstMessage: the new chat is titled as the
// page titles a new chat from its first message, without a model.
func TestAKeptChatIsTitledFromItsFirstMessage(t *testing.T) {
	m := signInStudio(t, &fakePW{script: helloTurn})
	cases := map[string]string{
		"where is the **budget**?":             "where is the budget?",
		"  ":                                   "",
		"see `x := 1` and ```\ncode\n``` here": "see and here",
		strings.Repeat("word ", 20):            "word word word word word word word word word word...",
		strings.Repeat("x", 60):                strings.Repeat("x", 50) + "...",
	}
	for text, want := range cases {
		if got := chatTitleFrom(text); got != want {
			t.Errorf("%q is titled %q, not %q", text, got, want)
		}
	}
	c := keepAs(t, m, "cy", "", "where is the **budget**?")
	if c.Title == nil || *c.Title != "where is the budget?" {
		t.Errorf("the new chat is titled %v", c.Title)
	}
	if !conversations.IsDefaultTitle(*c.Title, c.FirstMessage()) {
		t.Error("the title is not taken as one given without anyone naming the chat")
	}
}
