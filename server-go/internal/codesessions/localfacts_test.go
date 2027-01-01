package codesessions

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/agentsites"
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode/pwcodetest"
)

// localPageMachine is this computer's machine record as the Code page is
// sent it, with no platform, where its daemon's status is status.
func localPageMachine(t *testing.T, status map[string]any) map[string]any {
	t.Helper()
	sock := pwcodetest.Socket(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/status":
			json.NewEncoder(w).Encode(status)
		case "/v1/sessions":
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
	mux := http.NewServeMux()
	Register(mux, a, p)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	res, err := http.Get(srv.URL + pagePrefix + "/sessions")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var out struct {
		Machines []map[string]any `json:"machines"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil || len(out.Machines) != 1 {
		t.Fatalf("listing: %d %v %v", res.StatusCode, out, err)
	}
	return out.Machines[0]
}

// This computer's machine on the Code page offers Fork while a turn runs
// and Move to group as its pw says, from the status a real pw v8.6.0
// answers.
func TestThisComputerTakesForkMidTurnAndGroupsFromItsStatus(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "chat", "testdata", "pw-v8.6.0-status.json"))
	if err != nil {
		t.Fatal(err)
	}
	var status map[string]any
	if err := json.Unmarshal(b, &status); err != nil {
		t.Fatal(err)
	}
	m := localPageMachine(t, status)
	for _, k := range []string{"forkMidTurn", "sessionGroups"} {
		if m[k] != true {
			t.Errorf("%s = %v, want true: %v", k, m[k], m)
		}
	}
}

// A pw whose status says neither is offered neither: no Fork while a turn
// runs, and no Move to group it would refuse.
func TestThisComputerWithAnOlderPwIsOfferedNeither(t *testing.T) {
	m := localPageMachine(t, map[string]any{"protocolVersion": pwcode.ProtocolVersion, "machineId": "mach1", "hostname": "box.example", "permissionModes": []string{"read-only", "auto"}})
	for _, k := range []string{"forkMidTurn", "sessionGroups"} {
		if v, has := m[k]; has && v != false {
			t.Errorf("%s = %v, want none: %v", k, v, m)
		}
	}
}
