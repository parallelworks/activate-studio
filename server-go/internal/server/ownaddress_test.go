package server

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/bridge"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
)

// ownServer is a Studio with sign-in off in front of a stand-in Node that
// counts what reaches it.
func ownServer(t *testing.T, env map[string]string) (*Server, *atomic.Int32) {
	t.Helper()
	var reached atomic.Int32
	node := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)
		w.Write([]byte(`{}`))
	}))
	t.Cleanup(node.Close)
	base := map[string]string{"INDEX_BASE": t.TempDir(), "KB_ROOT": t.TempDir(), "STUDIO_WEB_DIST": t.TempDir()}
	for k, v := range env {
		base[k] = v
	}
	cfg, _ := config.Load(func(k string) string { return base[k] })
	s := New(cfg, slog.New(slog.DiscardHandler), nil, nil)
	u, _ := url.Parse(node.URL)
	s.AttachNode(u)
	return s, &reached
}

// With sign-in off, the Studio answers only at its own addresses, before
// any route, Go's or Node's; a health check, the version and the bridge's
// own calls are left alone.
func TestTheStudioAnswersOnlyAtItsOwnAddressesBeforeAnyRoute(t *testing.T) {
	t.Setenv("STUDIO_SELF_URL", "")
	t.Setenv("STUDIO_CLUSTER_PROVIDER", "")
	s, reached := ownServer(t, nil)
	send := func(method, path, host string, h map[string]string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader("{}"))
		r.Host = host
		for k, v := range h {
			r.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, r)
		return rec
	}
	for _, c := range []struct {
		method, path, host string
		h                  map[string]string
	}{
		{"GET", "/api/node-only", "studio.example.org:4080", nil},
		{"POST", "/api/node-only", "127.0.0.1:4080", map[string]string{"Origin": "http://other.example"}},
		{"GET", "/api/settings", "studio.example.org:4080", nil},
		{"POST", "/api/reindex", "127.0.0.1:4080", map[string]string{"Origin": "http://10.9.0.9:8001"}},
		{"GET", "/", "studio.example.org:4080", nil},
		{"GET", "/v1/models", "studio.example.org:4080", nil},
	} {
		rec := send(c.method, c.path, c.host, c.h)
		if rec.Code != 403 || !strings.Contains(rec.Body.String(), "answers only at its own addresses") {
			t.Errorf("%s %s at %s: %d %s", c.method, c.path, c.host, rec.Code, rec.Body.String())
		}
	}
	if n := reached.Load(); n != 0 {
		t.Fatalf("Node was reached %d times", n)
	}
	if rec := send("GET", "/", "studio.example.org:4080", nil); !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("a page load gets a page: %s", rec.Header().Get("Content-Type"))
	}
	for _, p := range []string{"/healthz", "/api/version"} {
		if rec := send("GET", p, "studio.example.org:4080", nil); rec.Code == 403 {
			t.Errorf("%s: %d", p, rec.Code)
		}
	}
	if rec := send("POST", "/api/node-only", "studio.example.org:4080", map[string]string{bridge.Header: bridge.Secret()}); rec.Code != 200 {
		t.Errorf("the bridge's own call: %d", rec.Code)
	}
	if rec := send("POST", "/api/node-only", "127.0.0.1:4080", map[string]string{"Origin": "http://127.0.0.1:4080"}); rec.Code != 200 {
		t.Errorf("its own page: %d %s", rec.Code, rec.Body.String())
	}
	if rec := send("POST", "/api/node-only", "127.0.0.1:4080", nil); rec.Code != 200 {
		t.Errorf("a caller with no browser: %d", rec.Code)
	}
}

// With sign-in on, the check is not made: the person's own session decides.
func TestWithSignInOnTheAddressIsNotChecked(t *testing.T) {
	s, reached := ownServer(t, map[string]string{"AUTH_JWKS_URL": "http://127.0.0.1:1/keys"})
	if s.own != nil {
		t.Fatal("the check is made with sign-in on")
	}
	r := httptest.NewRequest("GET", "/healthz", nil)
	r.Host = "studio.example.org"
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, r)
	if rec.Code != 200 || reached.Load() != 0 {
		t.Fatalf("%d", rec.Code)
	}
}

// A Studio the workflow started answers at an address it does not know as
// its own, whether it knows its address or not (a deployment only logs for
// now), and says nothing of it on its pages. A change another site's page
// sends is refused all the same.
func TestAWorkflowStudioAnswersWhereItWouldRefuse(t *testing.T) {
	t.Setenv("STUDIO_SELF_URL", "")
	t.Setenv("STUDIO_CLUSTER_PROVIDER", "slurm")
	run := t.TempDir()
	root := filepath.Join(run, "payload", "app")
	os.MkdirAll(root, 0o755)
	t.Setenv("STUDIO_PAYLOAD_ROOT", "")
	s, reached := ownServer(t, map[string]string{"STUDIO_PROJECT_ROOT": root})
	send := func(method, path, xfh string, h map[string]string) (int, map[string]any) {
		r := httptest.NewRequest(method, path, strings.NewReader("{}"))
		r.Host = "127.0.0.1:4080"
		r.Header.Set("X-Forwarded-Host", xfh)
		for k, v := range h {
			r.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, r)
		var m map[string]any
		json.Unmarshal(rec.Body.Bytes(), &m)
		return rec.Code, m
	}
	code, cfg := send("GET", "/api/config", "studio-1.sessions.example.net", nil)
	if _, said := cfg["addressNotice"]; code != 200 || said {
		t.Fatalf("knowing no address: %d %v", code, cfg)
	}
	os.WriteFile(filepath.Join(run, "endpoint.log"), []byte("https://studio-2.sessions.example.net\n"), 0o600)
	s, reached = ownServer(t, map[string]string{"STUDIO_PROJECT_ROOT": root})
	if code, _ := send("POST", "/api/node-only", "studio-1.sessions.example.net", map[string]string{"Origin": "https://studio-1.sessions.example.net"}); code != 200 {
		t.Fatalf("a name not its own, knowing its own: %d", code)
	}
	if code, _ := send("POST", "/api/node-only", "studio-2.sessions.example.net", map[string]string{"Origin": "https://studio-2.sessions.example.net"}); code != 200 {
		t.Fatalf("at its address: %d", code)
	}
	before := reached.Load()
	if code, _ := send("POST", "/api/node-only", "studio-2.sessions.example.net", map[string]string{"Origin": "https://other.example", "Sec-Fetch-Site": "cross-site"}); code != 403 || reached.Load() != before {
		t.Fatalf("another site's change: %d", code)
	}
}
