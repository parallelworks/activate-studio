package codesessions

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/agentsites"
	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode/pwcodetest"
)

// The page's own start of a session on this computer, where the chat makes
// none, is held to piko's limit by the chat's rules (HeldToLimit): a mode
// it refuses makes no session, and says why.
func TestThePagesOwnStartHereIsHeldToTheLimit(t *testing.T) {
	var mu sync.Mutex
	var made []string
	sock := pwcodetest.Socket(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/status":
			json.NewEncoder(w).Encode(map[string]any{"protocolVersion": pwcode.ProtocolVersion, "machineId": "mach1", "hostname": "box.example",
				"permissionModes": []string{"read-only", "accept-edits", "auto"}, "remoteMaxPermissionMode": "accept-edits"})
		case r.URL.Path == "/v1/sessions" && r.Method == http.MethodPost:
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			made = append(made, body["permissionMode"].(string))
			mu.Unlock()
			json.NewEncoder(w).Encode(map[string]any{"id": "s1", "status": "idle"})
		case r.URL.Path == "/v1/sessions":
			json.NewEncoder(w).Encode([]any{})
		default:
			w.WriteHeader(404)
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
	prevChat, prevHeld := StartInChat, HeldToLimit
	t.Cleanup(func() { StartInChat, HeldToLimit = prevChat, prevHeld })
	StartInChat = nil
	var asked []string
	HeldToLimit = func(r *http.Request, c pwcode.Client, mode string) error {
		if c == nil {
			t.Error("no daemon given")
		}
		asked = append(asked, mode)
		if mode == "auto" {
			return &apierr.Error{Status: http.StatusConflict, Message: "piko on this computer allows at most Accept edits from the Studio, so Auto was not used."}
		}
		return nil
	}
	mux := http.NewServeMux()
	Register(mux, a, p)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	code, out := send(t, "GET", srv.URL+pagePrefix+"/sessions", "", nil)
	machines, _ := out["machines"].([]any)
	if code != 200 || len(machines) != 1 {
		t.Fatalf("listing: %d %v", code, out)
	}
	id, _ := machines[0].(map[string]any)["id"].(string)
	url := srv.URL + pagePrefix + "/machines/" + id + "/sessions"
	if code, out := send(t, "POST", url, `{"workspace":"/w","permissionMode":"auto"}`, nil); code != http.StatusConflict || !strings.Contains(fmt.Sprint(out), "at most Accept edits") {
		t.Errorf("Auto: %d %v", code, out)
	}
	if code, out := send(t, "POST", url, `{"workspace":"/w","permissionMode":"accept-edits"}`, nil); code/100 != 2 {
		t.Errorf("Accept edits: %d %v", code, out)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(made) != 1 || made[0] != "accept-edits" || strings.Join(asked, ",") != "auto,accept-edits" {
		t.Errorf("made %v, asked %v", made, asked)
	}
}
