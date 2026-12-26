package chat

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The person's own endpoint refusing its key: the notice over the chat
// sends them where the key is put right, Settings, Accounts, as piko's
// install dialog does, and not to Model access, which has no key to
// change. A provider that gives an unlock link keeps Model access, which
// shows that link with a Re-check.
func TestARefusedEndpointKeyIsPutRightInAccounts(t *testing.T) {
	for _, c := range []struct {
		name, key, body, want string
	}{
		{"refused", "sk-wrong-1234", `{"error":"invalid api key"}`, "Your provider key is locked or rejected by HOST. Put the right key in Settings, Accounts."},
		{"unlock link", "sk-wrong-1234", `{"error":"key locked","unlock_url":"https://unlock.example.org/k/1"}`, "Your provider key is locked or rejected by HOST. Unlock it here and reload: https://unlock.example.org/k/1 The Settings, Model access page shows the same link and a Re-check."},
		// Saved with no key (the page's marker for an endpoint that takes
		// none), and the endpoint asks for one: none was refused.
		{"no key sent", "none", `{"error":"missing api key"}`, "HOST asks for a key, and none was sent. Type its key in Settings, Accounts and save again."},
	} {
		ep := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(c.body))
		}))
		_, srv, _, _ := newTestModule(t, nil)
		if code, out, _ := send(t, "POST", srv.URL+"/api/me/model-key", `{"key":"`+c.key+`","baseUrl":"`+ep.URL+`/v1"}`); code != 200 {
			t.Fatalf("%s: set: %d %v", c.name, code, out)
		}
		out := get(t, srv.URL+"/api/chat/models?refresh=1")
		want := strings.ReplaceAll(c.want, "HOST", strings.TrimPrefix(ep.URL, "http://"))
		if out["error"] != want {
			t.Errorf("%s: %q\nwant %q", c.name, out["error"], want)
		}
		ep.Close()
	}
}
