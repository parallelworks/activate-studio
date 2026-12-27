package server

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/bridge"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/nodeproc"
)

// TestNodeAnswersTheFrontOnly runs the built Node server as the Go server
// starts it (bridge.NodeEnv; STUDIO_TEST_NODE names node, and the
// repository's server/dist must be built). Node answers what the Go server
// hands on and its readiness probe, and nothing sent to it without the
// bridge secret.
func TestNodeAnswersTheFrontOnly(t *testing.T) {
	nodeBin := os.Getenv("STUDIO_TEST_NODE")
	if nodeBin == "" {
		t.Skip("STUDIO_TEST_NODE unset")
	}
	main, _ := filepath.Abs("../../../server/dist/main.js")
	if _, err := os.Stat(main); err != nil {
		t.Skip("server/dist not built")
	}
	dir := t.TempDir()
	cfg := config.Config{WebDist: webDist(t), GufiBin: t.TempDir(), GufiIndex: filepath.Join(dir, "none"), IndexBase: filepath.Join(dir, "ix"), FrontAuth: true}
	env := bridge.NodeEnv(map[string]string{
		"KB_ROOT": filepath.Join(dir, "kb"), "INDEX_BASE": cfg.IndexBase, "OIDC_ISSUER": "", "AUTH_JWKS_URL": "",
	}, "http://127.0.0.1:1")
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	// Started: its readiness probe carries the secret.
	proc, err := nodeproc.Start(t.Context(), log, nodeBin, main, 60*time.Second, env)
	if err != nil {
		t.Fatal(err)
	}
	defer proc.Stop(10 * time.Second)
	srv := httptest.NewServer(New(cfg, log, proc.URL, auth.NewFront(cfg, log, nil, nil)))
	defer srv.Close()

	get := func(base string, secret string) int {
		req, _ := http.NewRequest(http.MethodGet, base+"/api/index/status", nil)
		if secret != "" {
			req.Header.Set(bridge.Header, secret)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
		return res.StatusCode
	}
	if code := get(srv.URL, ""); code != 200 {
		t.Fatalf("through the Go server %d", code)
	}
	if code := get(proc.URL.String(), ""); code != 404 {
		t.Fatalf("straight to Node %d", code)
	}
	if code := get(proc.URL.String(), "not-the-secret"); code != 404 {
		t.Fatalf("straight to Node with another secret %d", code)
	}
	if code := get(proc.URL.String(), bridge.Secret()); code != 200 {
		t.Fatalf("straight to Node with the secret %d", code)
	}
}
