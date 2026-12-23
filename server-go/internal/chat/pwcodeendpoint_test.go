package chat

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/pwcode/pwcodetest"
)

// endpointModule is a Studio of one with piko's install on: its
// account's daemon is f, its endpoint daemon e.
func endpointModule(t *testing.T, f, e *fakePW) (*Module, string) {
	m, base, _ := endpointModuleAt(t, f, e)
	return m, base
}

// endpointModuleAt is endpointModule and its piko list's config folder.
func endpointModuleAt(t *testing.T, f, e *fakePW) (*Module, string, string) {
	t.Helper()
	cfg := t.TempDir()
	os.MkdirAll(filepath.Join(cfg, "pw"), 0o700)
	os.WriteFile(filepath.Join(cfg, "pw", "inference-servers.json"), []byte(`{"lab": {"url": "https://lab.example.org/v1"}}`), 0o600)
	m, base := pwModule(t, f, map[string]string{"STUDIO_PIKO_SETUP": "on", "XDG_CONFIG_HOME": cfg})
	e.status = map[string]any{"pid": 4242}
	pwSites().Daemon.TestEndpointSocket(pwcodetest.Socket(t, e))
	return m, base, cfg
}

// A chat on an endpoint starts in the endpoint daemon and stays there:
// signed in to ACTIVATE or not, with the Studio's default model changed,
// nothing goes to the account's daemon; once its model is not the
// endpoint's, it is sent nothing more.
func TestAnEndpointChatStaysOnItsEndpoint(t *testing.T) {
	f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder"}
	m, base := endpointModule(t, f, e)
	c := m.Conv.Create(nil, "")
	say := func(id, text string, more map[string]any) string {
		b := map[string]any{"conversationId": c.ID, "userMessageId": id, "messages": []any{map[string]any{"role": "user", "content": text}}}
		for k, v := range more {
			b[k] = v
		}
		return post(t, base, b)
	}
	sse := say("u1", "Hello", map[string]any{"pwcodeModel": "inference-server/lab/coder"})
	if len(e.created) != 1 || len(f.created) != 0 || !strings.Contains(sse, `"content":"Hello"`) {
		t.Fatalf("made %d on the endpoint's, %d on the account's\n%s", len(e.created), len(f.created), sse)
	}
	if e.created[0]["model"] != "inference-server/lab/coder" || e.created[0]["remoteControl"] != false || !strings.Contains(e.created[0]["agentsJson"].(string), `"disallowedTools":["WebFetch"]`) {
		t.Errorf("made %v", e.created[0])
	}
	if l := m.Conv.Get(c.ID).PWCode; l == nil || l.Endpoint != "lab" || l.Model != "inference-server/lab/coder" {
		t.Fatalf("link %+v", l)
	}
	// Signed in to ACTIVATE (the module's platform is), the default model
	// now ACTIVATE's: the chat goes on where it is.
	m.A.Providers.PlatformAvailable = func(*http.Request, string) bool { return true }
	say("u2", "And then?", map[string]any{"pwcodeModel": "me:openai/gpt-5"})
	if len(e.created) != 1 || len(e.messages) != 2 || len(f.created) != 0 || len(f.messages) != 0 {
		t.Fatalf("endpoint: %d made, %d sent; account: %d made, %d sent", len(e.created), len(e.messages), len(f.created), len(f.messages))
	}
	// Without the platform: still answered there, not by the Studio.
	m.A.Providers.PlatformAvailable = func(*http.Request, string) bool { return false }
	sse = say("u3", "Once more", nil)
	if len(e.messages) != 3 || strings.Contains(sse, "the Studio answered") {
		t.Fatalf("without the platform: %d sent\n%s", len(e.messages), sse)
	}
	// Moved to an ACTIVATE model in a terminal: nothing more is sent, and
	// the chat says why.
	e.mu.Lock()
	e.model = "platform/gpt-5"
	e.mu.Unlock()
	sse = say("u4", "secret", nil)
	if len(e.messages) != 3 || len(f.messages) != 0 || !strings.Contains(sse, "platform/gpt-5") {
		t.Fatalf("after the move: %d sent\n%s", len(e.messages), sse)
	}
}

// The endpoint's address is kept with the chat: where it changed in piko's
// list, the next message stops and names the new host, and the chat goes on
// there only once the person continues.
func TestAnEndpointChatStopsAtANewAddress(t *testing.T) {
	f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder"}
	m, base, cfg := endpointModuleAt(t, f, e)
	c := m.Conv.Create(nil, "")
	say := func(id, text string) string {
		return post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": id, "pwcodeModel": "inference-server/lab/coder",
			"messages": []any{map[string]any{"role": "user", "content": text}}})
	}
	say("u1", "Hello")
	if l := m.Conv.Get(c.ID).PWCode; l == nil || l.EndpointURL != "https://lab.example.org/v1" {
		t.Fatalf("link %+v", l)
	}
	os.WriteFile(filepath.Join(cfg, "pw", "inference-servers.json"), []byte(`{"lab": {"url": "https://lab.elsewhere.example/v1"}}`), 0o600)
	sse := say("u2", "secret")
	if len(e.messages) != 1 || !strings.Contains(sse, `"endpoint":{`) || !strings.Contains(sse, `"now":"lab.elsewhere.example"`) || !strings.Contains(sse, `"was":"lab.example.org"`) {
		t.Fatalf("at the new address: %d sent\n%s", len(e.messages), sse)
	}
	code, out, _ := send(t, "POST", base+"/api/chat/pwcode/"+c.ID+"/endpoint/continue", `{}`)
	if code != 200 || out["host"] != "lab.elsewhere.example" {
		t.Fatalf("continue: %d %v", code, out)
	}
	if l := m.Conv.Get(c.ID).PWCode; l.EndpointURL != "https://lab.elsewhere.example/v1" {
		t.Fatalf("link after continue %+v", l)
	}
	say("u3", "Go on")
	if len(e.messages) != 2 || len(f.messages) != 0 {
		t.Fatalf("after continue: %d sent", len(e.messages))
	}
}
