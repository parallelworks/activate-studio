package libapi

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/mainlib"
)

// On a Studio with sign-in, a library added on the Studio's computer is
// the deployment's: its administrators remove it, and anyone else is told
// why they cannot, in Settings' list and when they try.
func TestTheDeploymentsLibrariesAreRemovedByItsAdministrators(t *testing.T) {
	dir := t.TempDir()
	idx := filepath.Join(dir, "site-index")
	os.MkdirAll(idx, 0o755)
	os.WriteFile(filepath.Join(idx, "db.db"), nil, 0o644)
	os.MkdirAll(filepath.Join(dir, "kb"), 0o755)
	env := map[string]string{"KB_ROOT": filepath.Join(dir, "kb"), "INDEX_BASE": filepath.Join(dir, "ix"), "STUDIO_NODE": "off", "SWEEP_INTERVAL_SEC": "0",
		"PW_USER": "owner"}
	defer func(g func(string) string) { mainlib.Getenv = g }(mainlib.Getenv)
	mainlib.Getenv = func(k string) string { return env[k] }
	serve := func() *http.ServeMux {
		cfg, err := config.Load(func(k string) string { return env[k] })
		if err != nil {
			t.Fatal(err)
		}
		mux := http.NewServeMux()
		a := app.New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil)
		Register(mux, a)
		t.Cleanup(func() { a.Drain("test", 0) })
		return mux
	}
	// Added before sign-in was turned on.
	w := httptest.NewRecorder()
	add := httptest.NewRequest("POST", "/api/libraries", bytes.NewBufferString(`{"id":"site","indexRoot":"`+idx+`"}`))
	add.Header.Set("Content-Type", "application/json")
	serve().ServeHTTP(w, add)
	if w.Code != 200 {
		t.Fatalf("add: %d %s", w.Code, w.Body.String())
	}
	env["AUTH_JWKS_URL"] = "http://127.0.0.1:1/jwks"
	mux := serve()
	eve, owner := &auth.User{ID: "e1", Username: "eve"}, &auth.User{ID: "o1", Username: "owner"}
	listed := func(u *auth.User) map[string]string {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, auth.WithUser(httptest.NewRequest("GET", "/api/libraries", nil), u))
		var b struct {
			Libraries []struct {
				ID        string `json:"id"`
				RemoveWhy string `json:"removeWhy"`
			} `json:"libraries"`
		}
		json.Unmarshal(w.Body.Bytes(), &b)
		out := map[string]string{}
		for _, l := range b.Libraries {
			out[l.ID] = l.RemoveWhy
		}
		return out
	}
	if why, ok := listed(eve)["site"]; !ok || why != removeOthers {
		t.Fatalf("eve sees %q", why)
	}
	if why, ok := listed(owner)["site"]; !ok || why != "" {
		t.Fatalf("the owner sees %q", why)
	}
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, auth.WithUser(httptest.NewRequest("DELETE", "/api/libraries/site", nil), eve))
	if w.Code != 403 {
		t.Fatalf("eve removed it: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, auth.WithUser(httptest.NewRequest("DELETE", "/api/libraries/site", nil), owner))
	if w.Code != 200 {
		t.Fatalf("the owner could not remove it: %d %s", w.Code, w.Body.String())
	}
	if _, ok := listed(owner)["site"]; ok {
		t.Fatal("still listed")
	}
	if _, err := os.Stat(filepath.Join(idx, "db.db")); err != nil {
		t.Fatal("removing an index connected as it is deleted it")
	}
}
