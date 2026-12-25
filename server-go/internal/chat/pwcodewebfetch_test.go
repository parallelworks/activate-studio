package chat

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// A chat on the endpoint daemon starts without WebFetch, its subagents
// too: piko fetches a page without asking, in every mode, and that chat was
// told it goes to its endpoint and nowhere else. A chat in the account's
// daemon keeps it, on ACTIVATE's models and on an entry the person made
// alike, as before the Studio had a daemon for endpoints.
func TestAnEndpointChatStartsWithoutWebFetch(t *testing.T) {
	f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn}
	m, base, cfg := endpointModuleAt(t, f, e)
	addEntry(t, cfg, "stand", map[string]any{"url": "https://stand.example.org/v1", "apiKeyFile": "/home/me/.stand-key"})
	if !m.chatSignedIn(httptest.NewRequest("GET", "/", nil)) {
		t.Fatal("the bed is not signed in to ACTIVATE")
	}
	account := 0
	for _, c := range []struct {
		model    string
		endpoint bool
	}{
		{"inference-server/lab/coder-32b", true},
		{"inference-server/stand/bed-coder", false},
		{"me:openai/gpt-5", false},
		{"", false},
	} {
		conv := m.Conv.Create(nil, "")
		chose := map[string]any{}
		if c.model != "" {
			chose["pwcodeModel"] = c.model
		}
		startMessage(t, base, conv.ID, "u1", chose)
		var a string
		if c.endpoint {
			a = startAgents(e, 0)
		} else {
			a = startAgents(f, account)
			account++
		}
		if a == "" {
			t.Fatalf("%q: no session on the daemon it goes to", c.model)
		}
		if got := strings.Contains(a, `"disallowedTools":["WebFetch"]`); got != c.endpoint {
			t.Errorf("%q: WebFetch off %v, want %v: %s", c.model, got, c.endpoint, a)
		}
	}
}
