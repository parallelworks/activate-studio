package chat

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode/pwcodetest"
)

// keyedPikoModule is a Studio without sign-in on a platform's gateway, with
// no key in its environment and pw signed in to nothing, whose pw starts
// nothing.
func keyedPikoModule(t *testing.T) (*Module, string, string) {
	t.Helper()
	dir := t.TempDir()
	// A start of the daemon says where, and whether a key and which
	// platform reached it, never the key. (The platform is named to pw
	// on TLS platforms only: this one is a plain address.)
	pw, started := filepath.Join(dir, "pw"), filepath.Join(dir, "started")
	script := "#!/bin/sh\ncase \"$*\" in *daemon\\ start*) mkdir -p \"$XDG_STATE_HOME/pw\"; echo \"$XDG_STATE_HOME key=${PW_API_KEY:+set} host=$PW_PLATFORM_HOST\" >> " + started + ";; *) echo 'pw version v8.6.0';; esac\n"
	if err := os.WriteFile(pw, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	// A short state folder: the own daemon's socket is in it.
	state, err := os.MkdirTemp("", "pwk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(state) })
	f := &fakePW{script: helloTurn}
	m, base := pwModule(t, f, map[string]string{"PW_API_KEY": "", "PW_CODE_SOCKET": "",
		"PW_GATEWAY_URL": "{gateway}/api/openai/v1", "PW_CLI": pw, "PW_CREDENTIALS_DIR": dir, "XDG_STATE_HOME": state})
	m.setAccess(&Access{GatewayBase: m.access.GatewayBase})
	// The Studio's own daemon has a folder only where the daemon's
	// platform is checked.
	pwcode.TestPlatformCheck(true)
	t.Cleanup(func() { pwcode.TestPlatformCheck(false) })
	// The own daemon, once pw was asked to start it, on the Studio's
	// platform.
	stop, done := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(stop); <-done })
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
			}
			b, _ := os.ReadFile(started)
			if at, _, ok := strings.Cut(string(b), " "); ok {
				pwcodetest.Listen(t, filepath.Join(at, "pw", "code-"+pwcode.HostKey()+".sock"), onHost{f, m.pf.StudioHost()})
				return
			}
		}
	}()
	return m, base, started
}

// onHost is h with a status that names host as its platform.
type onHost struct {
	h    http.Handler
	host string
}

func (o onHost) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/v1/status" {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"protocolVersion": 2, "version": "v", "pid": os.Getpid(), "platformHost": o.host})
		return
	}
	o.h.ServeHTTP(w, r)
}

func keyNaming(host string) string {
	return "pwt_" + base64.RawURLEncoding.EncodeToString([]byte(host)) + ".made-up-secret-1234"
}

// On a Studio without sign-in, with no key in its environment and pw not
// signed in, an ACTIVATE key saved under Settings, Accounts for the
// Studio's platform turns piko on, as Accounts says it does.
func TestAnActivateKeySavedInAccountsTurnsPikoOn(t *testing.T) {
	m, base, started := keyedPikoModule(t)
	if menu := get(t, base+"/api/chat/engine"); menu["pwcode"] != false {
		t.Fatalf("before the key: %v", menu)
	}
	if code, out, _ := send(t, http.MethodPut, base+"/api/me/model-key", `{"key":"`+keyNaming(m.pf.StudioHost())+`"}`); code != 200 {
		t.Fatalf("saving the key: %d %v", code, out)
	}
	if menu := get(t, base+"/api/chat/engine"); menu["pwcode"] != true {
		t.Errorf("after the key: %v", menu)
	}
	b, _ := os.ReadFile(started)
	if got := string(b); !strings.Contains(got, " key=set ") || strings.Contains(got, "made-up") {
		t.Errorf("started: %q", got)
	}
}

// A key for another platform leaves piko off, and the message says which
// platform it is for and which the Studio uses.
func TestAnActivateKeyForAnotherPlatformSaysSo(t *testing.T) {
	m, base, _ := keyedPikoModule(t)
	if code, out, _ := send(t, http.MethodPut, base+"/api/me/model-key", `{"key":"`+keyNaming("other.example")+`"}`); code != 200 {
		t.Fatalf("saving the key: %d %v", code, out)
	}
	menu := get(t, base+"/api/chat/engine")
	if menu["pwcode"] != false {
		t.Fatalf("on with another platform's key: %v", menu)
	}
	b, _ := json.Marshal(menu)
	if got := string(b); !strings.Contains(got, "is for other.example, and this Studio uses "+m.pf.StudioHost()) {
		t.Errorf("said %s", got)
	}
}
