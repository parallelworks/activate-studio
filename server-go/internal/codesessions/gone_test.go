package codesessions

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/agentsites"
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode/pwcodetest"
)

// pw code's refusal of a folder that is not there, or of a session it does
// not have, reaches the Code page as the one line Gone has for it; any
// other refusal as it came.
func TestTheCodePageSaysWhatIsGone(t *testing.T) {
	sock := pwcodetest.Socket(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		problem := func(status int, detail string) {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(status)
			json.NewEncoder(w).Encode(map[string]any{"status": status, "detail": detail, "code": "x"})
		}
		switch r.URL.Path {
		case "/v1/status":
			json.NewEncoder(w).Encode(map[string]any{"protocolVersion": pwcode.ProtocolVersion, "machineId": "mach1", "hostname": "box.example"})
		case "/v1/directories":
			problem(422, `directory "`+r.URL.Query().Get("path")+`" does not exist`)
		case "/v1/sessions/20261121-120000-aaaaaa/fork":
			problem(422, `this session's workspace "/home/ann/studio-chat" no longer exists; pick the session from /resume in pw code to continue it in another directory`)
		default:
			problem(404, "session not found")
		}
	}))
	dir := t.TempDir()
	env := map[string]string{"INDEX_BASE": filepath.Join(dir, "ix"), "KB_ROOT": filepath.Join(dir, "kb"), "STUDIO_WEB_DIST": filepath.Join(dir, "web"), "PW_CODE_SOCKET": sock,
		"PW_API_KEY": "owner-key", "OPENAI_BASE_URL": "http://127.0.0.1:11434/v1"}
	cfg, err := config.Load(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	a := app.New(cfg, slog.New(slog.DiscardHandler), nil, nil)
	p := platform.New(platform.Options{IndexBase: env["INDEX_BASE"], Home: t.TempDir(), LookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok }})
	was := agentsites.Current()
	agentsites.SetCurrent(&agentsites.Sites{P: p, Daemon: pwcode.New(p)})
	t.Cleanup(func() { agentsites.SetCurrent(was) })
	prev := Gone
	var asked []string
	Gone = func(_ *http.Request, machine, name, folder, session string) string {
		asked = append(asked, machine+"|"+name+"|"+folder+"|"+session)
		if session == "20261121-120000-bbbbbb" {
			return "This pw code session is no longer on box."
		}
		if folder != "" {
			return folder + " on box is gone."
		}
		return ""
	}
	t.Cleanup(func() { Gone = prev })
	mux := http.NewServeMux()
	Register(mux, a, p)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	get := func(method, path string) (int, string) {
		t.Helper()
		var body io.Reader
		if method == "POST" {
			body = strings.NewReader("{}")
		}
		req, _ := http.NewRequest(method, srv.URL+path, body)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", srv.URL)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var b struct{ Detail string }
		json.NewDecoder(res.Body).Decode(&b)
		return res.StatusCode, b.Detail
	}
	if st, d := get("GET", "/api/code-page/machines/mach1/directories?path=/home/ann/old"); st != 409 || d != "/home/ann/old on box is gone." {
		t.Errorf("folders: %d %q", st, d)
	}
	if st, d := get("POST", "/api/code-page/machines/mach1/sessions/20261121-120000-aaaaaa/fork"); st != 409 || d != "/home/ann/studio-chat on box is gone." {
		t.Errorf("fork: %d %q", st, d)
	}
	if st, d := get("GET", "/api/code-page/machines/mach1/sessions/20261121-120000-bbbbbb"); st != 409 || d != "This pw code session is no longer on box." {
		t.Errorf("a session the Studio opened: %d %q", st, d)
	}
	// One it did not open: as pw code said.
	if st, d := get("GET", "/api/code-page/machines/mach1/sessions/20261121-120000-cccccc"); st != 404 || d != "session not found" {
		t.Errorf("another session: %d %q", st, d)
	}
	if len(asked) == 0 || asked[0] != "mach1|This computer|/home/ann/old|" {
		t.Errorf("asked %q", asked)
	}
}
