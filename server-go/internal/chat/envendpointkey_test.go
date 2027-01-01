package chat

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/pwstand"
)

// A Studio of one whose model endpoint and its key are in its environment
// (OPENAI_API_KEY beside OPENAI_BASE_URL, an address that is not a
// platform's), on a computer whose pw is signed in to ACTIVATE. The
// Studio's gateway key is then the endpoint's, and only chatSignedIn
// keeps it from ACTIVATE: the platform's own gateway is not the Studio's
// (PlatformGateway), so the computer's sign-in does not make the Studio
// signed in for chat (PlatformAvailable). ACTIVATE is asked nothing, and
// the endpoint's key goes only to the endpoint's own routes.
func TestAnEndpointKeyFromTheEnvironmentAsksActivateNothing(t *testing.T) {
	var asks atomic.Int32
	activate := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asks.Add(1)
		http.NotFound(w, r)
	}))
	t.Cleanup(activate.Close)
	var mu sync.Mutex
	var seen []string
	ep := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.URL.Path+" "+r.Header.Get("Authorization"))
		mu.Unlock()
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, ownList)
	}))
	t.Cleanup(ep.Close)

	m, srv, _, _ := newTestModule(t, nil)
	home := t.TempDir()
	env := map[string]string{"HOME": home, "OPENAI_API_KEY": "sk-env-5678", "OPENAI_BASE_URL": ep.URL + "/v1"}
	// pw on this computer, signed in to ACTIVATE.
	if err := pwstand.WriteIdentity(func(k string) string { return env[k] }, "stand",
		pwstand.Identity{Server: strings.TrimPrefix(activate.URL, "http://"), APIKey: "pwt_cli.signed-in"}); err != nil {
		t.Fatal(err)
	}
	// The Studio as it runs: its platform read from that environment, its
	// access from that platform, and the platform's own answer to whether
	// it is signed in for chat (platformtrack).
	m.pf = platform.New(platform.Options{IndexBase: m.A.Cfg.IndexBase, Home: home, LookupEnv: func(k string) (string, bool) {
		v, ok := env[k]
		return v, ok
	}})
	m.Tools = goTools{m: m}
	m.A.Providers.PlatformAvailable = func(r *http.Request, _ string) bool {
		v, err := m.pf.ViewerOf(r)
		return err == nil && m.pf.PlatformAvailable(v)
	}
	r, _ := http.NewRequest(http.MethodGet, "http://studio.test/", nil)
	m.refreshAccess(r, 0)
	if !m.pf.HasActivate() {
		t.Fatal("pw on this computer is not signed in")
	}
	if m.GatewayKey() != "sk-env-5678" {
		t.Fatalf("the gateway key is %q, not the endpoint's", m.GatewayKey())
	}
	if m.pf.PlatformGateway() || m.chatSignedIn(r) {
		t.Fatalf("platform gateway %v, signed in for chat %v", m.pf.PlatformGateway(), m.chatSignedIn(r))
	}

	if ids := pikoIDs(t, get(t, srv.URL+"/api/chat/models?refresh=1")); len(ids) != 1 || ids[0] != "coder" {
		t.Fatalf("the assistant's list: %v", ids)
	}
	out := get(t, srv.URL+"/api/chat/models?for=piko&refresh=1")
	if ids := pikoIDs(t, out); len(ids) != 0 || out["activate"] != false {
		t.Fatalf("piko's ACTIVATE list: %v", out)
	}
	get(t, srv.URL+"/api/chat/engine")
	if n := asks.Load(); n != 0 {
		t.Errorf("ACTIVATE was asked %d times", n)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) == 0 {
		t.Fatal("the endpoint was not asked")
	}
	for _, s := range seen {
		if s != "/v1/models Bearer sk-env-5678" {
			t.Errorf("the endpoint was sent %q", s)
		}
	}
}
