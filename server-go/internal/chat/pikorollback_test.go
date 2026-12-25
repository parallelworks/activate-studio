package chat

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonobj"
)

// droppedByV1236 rewrites the chats file as v1.236 writes it after a roll
// back: every piko link without endpoint and endpointUrl, which it does
// not know and does not keep.
func droppedByV1236(t *testing.T, m *Module) {
	t.Helper()
	file := filepath.Join(m.A.Cfg.IndexBase, "conversations.json")
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var all []json.RawMessage
	if err := json.Unmarshal(b, &all); err != nil {
		t.Fatal(err)
	}
	out := make([]any, 0, len(all))
	for _, raw := range all {
		o, _ := jsonobj.Parse(raw)
		if l, _ := jsonobj.Parse(o.Get("pwcode")); l != nil {
			l.Delete("endpoint")
			l.Delete("endpointUrl")
			lb, _ := jsonobj.Marshal(l)
			o.Set("pwcode", lb)
		}
		out = append(out, o)
	}
	nb, _ := jsonobj.Marshal(out)
	// A little longer than before, so the store sees a new file however
	// fast the test runs (its stamp is size, time and inode).
	nb = append(nb, '\n', '\n')
	if err := os.WriteFile(file, nb, 0o600); err != nil {
		t.Fatal(err)
	}
}

// Signed in to ACTIVATE, a piko chat on the endpoint the Studio gave piko,
// after a roll back to v1.236 that wrote the chats, and an update again:
// its next message goes to its endpoint and nowhere else. Before the fix
// the link had lost its endpoint, so the chat was the account's: its next
// message went to the account's daemon, on an ACTIVATE model.
func TestAnEndpointChatStaysOnItsEndpointAfterARollBack(t *testing.T) {
	f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder"}
	m, base := endpointModule(t, f, e)
	c := m.Conv.Create(nil, "")
	say := func(id, text string) string {
		return post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": id, "pwcodeModel": "inference-server/lab/coder",
			"messages": []any{map[string]any{"role": "user", "content": text}}})
	}
	say("u1", "Hello")
	if l := m.Conv.Get(c.ID).PWCode; l == nil || l.Endpoint != "lab" || len(e.created) != 1 {
		t.Fatalf("the chat did not start on its endpoint: %+v", l)
	}
	droppedByV1236(t, m)
	sse := say("u2", "And then?")
	f.mu.Lock()
	acc, accSent := len(f.created), len(f.messages)
	f.mu.Unlock()
	if acc != 0 || accSent != 0 {
		t.Fatalf("after the roll back the account's daemon made %d sessions and got %d messages\n%s", acc, accSent, sse)
	}
	if len(e.messages) != 2 || len(e.created) != 1 {
		t.Fatalf("the endpoint's daemon: %d made, %d sent\n%s", len(e.created), len(e.messages), sse)
	}
	if l := m.Conv.Get(c.ID).PWCode; l.Endpoint != "lab" || l.EndpointURL != "https://lab.example.org/v1" {
		t.Errorf("link after the roll back: %+v", l)
	}
}

// With no sign-in, a piko chat on the endpoint that the Studio answered on
// v1.236 (its engine the Studio's): back on this version the chat says
// piko answers it, the menu offers piko, and piko in it takes the chat on
// again, on its endpoint.
func TestAChatTheStudioAnsweredOnV1236GoesBackToPiko(t *testing.T) {
	f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder"}
	m, base := endpointModule(t, f, e)
	c := m.Conv.Create(nil, "")
	post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "pwcodeModel": "inference-server/lab/coder",
		"messages": []any{map[string]any{"role": "user", "content": "Hello"}}})
	if l := m.Conv.Get(c.ID).PWCode; l == nil || l.Endpoint != "lab" {
		t.Fatalf("the chat did not start on its endpoint: %+v", l)
	}
	m.A.Providers.PlatformAvailable = func(*http.Request, string) bool { return false }
	droppedByV1236(t, m)
	// v1.236 answered it with the Studio: the chat is the Studio's now.
	m.Conv.SetEngine(c.ID, engineStudio)
	m.forgetPWCodeAvailability("")
	out := get(t, base+"/api/chat/engine?conversation="+c.ID)
	if out["pwcode"] != true || out["current"] != engineStudio {
		t.Fatalf("engine for the chat: %v", out)
	}
	code, res, _ := send(t, http.MethodPut, base+"/api/chat/conversations/"+c.ID+"/engine", `{"engine":"pwcode"}`)
	if code != 200 {
		t.Fatalf("piko chosen in the menu: %d %v", code, res)
	}
	sse := post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u2", "messages": []any{map[string]any{"role": "user", "content": "And then?"}}})
	if len(e.messages) != 2 || len(f.created) != 0 || len(f.messages) != 0 || strings.Contains(sse, "Studio answered") {
		t.Fatalf("after piko was chosen again: endpoint %d sent; account %d made, %d sent\n%s", len(e.messages), len(f.created), len(f.messages), sse)
	}
}
