package server

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/bridge"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/search"
)

func gufiVtServer(t *testing.T) *Server {
	t.Helper()
	cfg, _ := config.Load(func(k string) string {
		return map[string]string{"INDEX_BASE": t.TempDir(), "KB_ROOT": t.TempDir(), "STUDIO_WEB_DIST": t.TempDir()}[k]
	})
	return New(cfg, slog.New(slog.DiscardHandler), nil)
}

// gufi_vt's remote command reaches the server at /internal/gufi-vt: the
// front answers 404 to a client without the bridge secret.
func TestGufiVtIsBridgeOnly(t *testing.T) {
	s := gufiVtServer(t)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/internal/gufi-vt", nil))
	if w.Code != http.StatusNotFound {
		t.Errorf("without the bridge secret: %d", w.Code)
	}
}

// The Go server's own gufi-vt-remote subcommand carries the bridge secret,
// so it gets past the front to the route; there a wrong secret is 403, an
// unknown token 404 and another command 400.
func TestGufiVtSubcommandReachesTheGoRoute(t *testing.T) {
	s := gufiVtServer(t)
	post := func(secret, body string) (int, string) {
		r := httptest.NewRequest(http.MethodPost, "/internal/gufi-vt", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set(bridge.Header, bridge.Secret())
		r.Header.Set("X-Studio-Secret", secret)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		b, _ := io.ReadAll(w.Body)
		return w.Code, string(b)
	}
	if code, body := post("wrong", `{"token":"t","args":[]}`); code != 403 || body != "forbidden" {
		t.Errorf("wrong secret: %d %q", code, body)
	}
	if code, body := post(search.VtSecretForTests(), `{"token":"missing","args":["gufi_query","/i"]}`); code != 404 || body != "unknown location" {
		t.Errorf("unknown token: %d %q", code, body)
	}
	search.AddVtLocationForTests("front-t1", "cluster-a", "k", "/c/bin", []string{"/i"}, "p")
	if code, body := post(search.VtSecretForTests(), `{"token":"front-t1","args":["cat","/etc/passwd","/i"]}`); code != 400 || body != "not a gufi_query on this location" {
		t.Errorf("another command: %d %q", code, body)
	}
	// The subcommand itself, against this front.
	front := httptest.NewServer(s)
	defer front.Close()
	var out, errOut bytes.Buffer
	env := map[string]string{"STUDIO_GUFI_VT_URL": front.URL + "/internal/gufi-vt", "STUDIO_GUFI_VT_SECRET": search.VtSecretForTests()}
	search.VtRemoteMain([]string{"missing", "gufi_query /i"}, func(k string) string { return env[k] }, &out, &errOut)
	if !strings.Contains(errOut.String(), "unknown location") {
		t.Errorf("the subcommand: %q", errOut.String())
	}
}
