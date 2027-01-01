package codesessions

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/agentsites"
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// No key in the Studio, and pw signed in only to another platform: no
// daemon starts on this computer, and the Code page says why in the
// chat's words, not what the socket said.
func TestTheCodePageSaysWhyPikoDidNotStartHere(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "credentials"), []byte(`{"currentIdentity":"theirs","identities":{"theirs":{"server":"other.example","token":"pwt_x.y"}}}`), 0o600)
	pw := filepath.Join(dir, "pw")
	os.WriteFile(pw, []byte("#!/bin/sh\nexit 0\n"), 0o755)
	env := map[string]string{"INDEX_BASE": filepath.Join(dir, "ix"), "KB_ROOT": filepath.Join(dir, "kb"), "STUDIO_WEB_DIST": filepath.Join(dir, "web"),
		"PW_CODE_SOCKET": filepath.Join(dir, "none.sock"), "PW_CREDENTIALS_DIR": dir, "PW_CLI": pw,
		"PW_GATEWAY_URL": "https://studio.example/api/openai/v1"}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)
	p := platform.New(platform.Options{IndexBase: env["INDEX_BASE"], Home: t.TempDir(), LookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok }})
	was := agentsites.Current()
	agentsites.SetCurrent(&agentsites.Sites{P: p, Daemon: pwcode.New(p)})
	t.Cleanup(func() { agentsites.SetCurrent(was) })
	mux := http.NewServeMux()
	Register(mux, a, p)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	res, err := http.Get(srv.URL + "/api/code-page/sessions")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if got := string(b); res.StatusCode != 409 || !strings.Contains(got, "signed in to other.example; this Studio uses studio.example") || strings.Contains(got, "unreachable") {
		t.Fatalf("%d %s", res.StatusCode, got)
	}
}
