package chat

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/sessions"
)

// monitorNet is the platform (platform.test) and the session hosts the
// Status Monitor tests reach, by host:port; each request is kept with the
// Authorization it carried.
type monitorNet struct {
	mu   sync.Mutex
	h    map[string]http.HandlerFunc
	seen []string // "host path auth"
}

func (n *monitorNet) RoundTrip(req *http.Request) (*http.Response, error) {
	n.mu.Lock()
	n.seen = append(n.seen, req.URL.Host+" "+req.URL.Path+" "+req.Header.Get("Authorization"))
	f := n.h[req.URL.Host]
	n.mu.Unlock()
	rec := httptest.NewRecorder()
	if f == nil {
		http.Error(rec, "no such host", http.StatusBadGateway)
	} else {
		f(rec, req)
	}
	res := rec.Result()
	res.Request = req
	return res, nil
}

// at is what reached host, and with which Authorization.
func (n *monitorNet) at(host string) []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	var out []string
	for _, s := range n.seen {
		if strings.HasPrefix(s, host+" ") {
			out = append(out, s)
		}
	}
	return out
}

func (n *monitorNet) reset() {
	n.mu.Lock()
	n.seen = nil
	n.mu.Unlock()
}

// A monitor's answer: JSON with the bearer it took, or the session proxy's
// redirect to its sign-in where it took none.
func monitorAnswers(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") == "" {
		http.Redirect(w, r, "https://platform.test/login?sessionRedirect="+r.URL.Path, http.StatusFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write([]byte(`{"monitor":"` + r.Host + `","path":"` + r.URL.Path + `"}`))
}

// The platform: whoami and the session list by key. ada and bob each run a
// monitor; bob shares his with ada, so her list has it too.
func monitorPlatform(n *monitorNet) {
	accounts := map[string]string{"Bearer ada-key": "ada", "Bearer bob-key": "bob"}
	ada := `{"name":"ada-status","user":"ada","status":"running","externalHref":"https://ada-mon.sessions.test/","domainName":"ada-mon.sessions.test"}`
	bob := `{"name":"bob-status","user":"bob","status":"running","externalHref":"https://bob-mon.sessions.test/","domainName":"bob-mon.sessions.test"}`
	lists := map[string]string{
		"ada": "[" + ada + "," + bob + "]",
		"bob": "[" + bob + "]",
	}
	n.h["platform.test"] = func(w http.ResponseWriter, r *http.Request) {
		who, ok := accounts[r.Header.Get("Authorization")]
		if !ok {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/auth/whoami":
			w.Write([]byte("user:" + who))
		case "/api/sessions":
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(lists[who]))
		default:
			http.NotFound(w, r)
		}
	}
	for _, h := range []string{"ada-mon.sessions.test", "bob-mon.sessions.test", "unlisted.example", "ada-mon.sessions.test:8443", "127.0.0.1:9100"} {
		n.h[h] = monitorAnswers
	}
	n.h["plain.example"] = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"plain":true}`))
	}
}

func monitorModule(t *testing.T, env map[string]string) (*Module, *monitorNet) {
	t.Helper()
	sessions.ResetCache()
	t.Cleanup(sessions.ResetCache)
	n := &monitorNet{h: map[string]http.HandlerFunc{}}
	monitorPlatform(n)
	saved := platform.HTTPClient
	platform.HTTPClient = &http.Client{Transport: n}
	t.Cleanup(func() { platform.HTTPClient = saved })
	e := map[string]string{"PW_GATEWAY_URL": "https://platform.test/api/openai/v1"}
	for k, v := range env {
		e[k] = v
	}
	m, _, _, _ := newTestModule(t, e)
	return m, n
}

// hpcStatus runs the tool as person, with key.
func hpcStatus(t *testing.T, m *Module, person, key string) string {
	t.Helper()
	r := auth.WithUser(httptest.NewRequest(http.MethodPost, "/", nil), &auth.User{ID: person, Username: person})
	out, err := goExecutors["hpc_status"](m, r, map[string]any{}, ToolCtx{UserKey: &key})
	if err != nil {
		return err.Error()
	}
	return out.Result
}

// Each person finds the monitor among their own sessions, with their own
// key, and keeps it for themselves: the second person never reaches the
// first's address, and nobody probes a session only shared with them.
func TestStatusMonitorIsEachPersonsOwn(t *testing.T) {
	m, n := monitorModule(t, nil)
	if out := hpcStatus(t, m, "ada", "ada-key"); !strings.Contains(out, `"monitor":"ada-mon.sessions.test"`) {
		t.Fatalf("ada: %s", out)
	}
	for _, s := range n.at("ada-mon.sessions.test") {
		if !strings.HasSuffix(s, " Bearer ada-key") {
			t.Errorf("ada's monitor asked as %q", s)
		}
	}
	if s := n.at("bob-mon.sessions.test"); len(s) != 0 {
		t.Errorf("bob's monitor, shared with ada, was probed for her: %q", s)
	}
	n.reset()
	if out := hpcStatus(t, m, "bob", "bob-key"); !strings.Contains(out, `"monitor":"bob-mon.sessions.test"`) {
		t.Fatalf("bob: %s", out)
	}
	if s := n.at("ada-mon.sessions.test"); len(s) != 0 {
		t.Errorf("bob reached ada's monitor: %q", s)
	}
	for _, s := range n.at("bob-mon.sessions.test") {
		if !strings.HasSuffix(s, " Bearer bob-key") {
			t.Errorf("bob's monitor asked as %q", s)
		}
	}
	// Each keeps their own, asked again with their own key.
	n.reset()
	if out := hpcStatus(t, m, "ada", "ada-key"); !strings.Contains(out, "ada-mon.sessions.test") {
		t.Errorf("ada again: %s", out)
	}
	if s := n.at("bob-mon.sessions.test"); len(s) != 0 {
		t.Errorf("ada was given bob's: %q", s)
	}
}

// The address in Settings gets the person's key only where the platform
// lists that exact address among their sessions, https and not this
// computer. Elsewhere it is asked without one, and an address that answers
// without one still works; one that asks for a sign-in is said plainly.
// No redirect is followed.
func TestStatusMonitorInSettingsGetsTheKeyOnlyWhereListed(t *testing.T) {
	for _, c := range []struct {
		name, url string
		host      string
		keyed     bool
		says      string
	}{
		{"listed", "https://ada-mon.sessions.test", "ada-mon.sessions.test", true, `"monitor":"ada-mon.sessions.test"`},
		{"shared with her", "https://bob-mon.sessions.test", "bob-mon.sessions.test", true, `"monitor":"bob-mon.sessions.test"`},
		{"not listed", "https://unlisted.example", "unlisted.example", false, "does not list for you, so this Studio does not send it your sign-in"},
		{"another port", "https://ada-mon.sessions.test:8443", "ada-mon.sessions.test:8443", false, "does not list for you, so this Studio does not send it your sign-in"},
		{"plain http", "http://ada-mon.sessions.test", "ada-mon.sessions.test", false, "did not answer"},
		{"this computer", "https://127.0.0.1:9100", "127.0.0.1:9100", false, "did not answer"},
		{"answers without a key", "http://plain.example", "plain.example", false, `{"plain":true}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, n := monitorModule(t, map[string]string{"HPC_STATUS_URL": c.url})
			out := hpcStatus(t, m, "ada", "ada-key")
			if !strings.Contains(out, c.says) {
				t.Errorf("said %q, want %q", out, c.says)
			}
			seen := n.at(c.host)
			if len(seen) != 1 {
				t.Fatalf("asked %q, want once (no redirect followed)", seen)
			}
			if got := strings.HasSuffix(seen[0], " Bearer ada-key"); got != c.keyed {
				t.Errorf("asked as %q, keyed %v", seen[0], c.keyed)
			}
			if s := n.at("platform.test"); len(s) > 0 && !c.keyed {
				for _, x := range s {
					if strings.Contains(x, "/login") {
						t.Errorf("the redirect was followed: %q", x)
					}
				}
			}
		})
	}
}

// A redirect from a listed monitor to the same host at another port is the
// answer: the key does not follow it, and nothing is read there.
func TestStatusMonitorRedirectIsNotFollowed(t *testing.T) {
	m, n := monitorModule(t, map[string]string{"HPC_STATUS_URL": "https://ada-mon.sessions.test"})
	n.h["ada-mon.sessions.test"] = func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://ada-mon.sessions.test:8443"+r.URL.Path, http.StatusFound)
	}
	out := hpcStatus(t, m, "ada", "ada-key")
	if s := n.at("ada-mon.sessions.test:8443"); len(s) != 0 {
		t.Errorf("the redirect was followed: %q", s)
	}
	if !strings.Contains(out, "did not answer") {
		t.Errorf("said %q", out)
	}
}

// Without a key there is nothing to find a monitor with, and none is asked.
func TestStatusMonitorWithoutAKey(t *testing.T) {
	m, n := monitorModule(t, map[string]string{"AUTH_JWKS_URL": "http://127.0.0.1:9/jwks"})
	if out := hpcStatus(t, m, "ada", ""); !strings.Contains(out, "No Status Monitor") {
		t.Errorf("said %q", out)
	}
	if s := n.at("ada-mon.sessions.test"); len(s) != 0 {
		t.Errorf("asked %q", s)
	}
}

// A listed monitor that asks for a sign-in the person does not have here
// (no key of theirs) says so, and names connecting ACTIVATE.
func TestStatusMonitorAsksForASignIn(t *testing.T) {
	m, _ := monitorModule(t, map[string]string{"HPC_STATUS_URL": "https://ada-mon.sessions.test", "AUTH_JWKS_URL": "http://127.0.0.1:9/jwks"})
	out := hpcStatus(t, m, "ada", "")
	if !strings.Contains(out, "asks for a sign-in this Studio does not have for you") || !strings.Contains(out, "Connect ACTIVATE") {
		t.Errorf("said %q", out)
	}
}
