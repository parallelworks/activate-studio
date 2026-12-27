package codesessions

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/agentsites"
	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode/pwcodetest"
)

// pwForkAnswer is what pw v8.6.0 answers a fork with: the copy's id, and no
// machine.
const pwForkAnswer = `{"$schema":"https://daemon/schemas/ForkResponse.json","id":"20261227-041000-b76c60b2","output":"⑂ Forked this conversation into a new session in this same checkout, since it isn't in a git repository. The copy ends with the last reply, without the turn still running here."}`

// A fork of one of this computer's sessions answers the page with the
// copy's machine, which pw's answer leaves out: the page opens the copy
// there.
func TestAForkOnThisComputerNamesTheCopysMachine(t *testing.T) {
	sock := pwcodetest.Socket(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/status":
			json.NewEncoder(w).Encode(map[string]any{"protocolVersion": pwcode.ProtocolVersion, "machineId": "mach1", "hostname": "box.example", "forkMidTurn": true})
		case "/v1/sessions/" + pageSid + "/fork":
			w.Write([]byte(pwForkAnswer))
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
	code, out := send(t, "POST", srv.URL+pagePrefix+"/machines/mach1/sessions/"+pageSid+"/fork?requireIdle=true", "", nil)
	if code != 200 || out["id"] != "20261227-041000-b76c60b2" || out["machineId"] != "mach1" {
		t.Fatalf("fork: %d %v", code, out)
	}
}

// A fork of a session on one of the platform's machines does the same.
func TestAForkOnAPlatformMachineNamesTheCopysMachine(t *testing.T) {
	plat := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/code/machines/m1/sessions/"+pageSid+"/fork" {
			w.Write([]byte(pwForkAnswer))
			return
		}
		w.Write([]byte(`{}`))
	}))
	defer plat.Close()
	v := &platform.Viewer{AuthEnabled: true, User: &platform.User{ID: "alex-id", Username: "alex"}, Cred: &platform.Cred{Key: "alex-own-key"}}
	base := signedInServer(t, map[string]string{"PW_GATEWAY_URL": plat.URL + "/api/openai/v1", "PW_API_KEY": "deployment-key"}, false,
		func() *platform.Viewer { return v }, nil).URL + pagePrefix
	code, out := send(t, "POST", base+"/machines/m1/sessions/"+pageSid+"/fork", "", nil)
	if code != 200 || out["id"] != "20261227-041000-b76c60b2" || out["machineId"] != "m1" {
		t.Fatalf("fork: %d %v", code, out)
	}
}
