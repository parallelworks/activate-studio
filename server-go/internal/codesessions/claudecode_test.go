package codesessions

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// withRule sets the rule for Claude Code accounts for one test, as a Studio
// the platform deployed has it.
func withRule(t *testing.T, mode string) {
	t.Helper()
	was := pwcode.ClaudeCode
	pwcode.ClaudeCode = pwcode.NewClaudeCodePolicy(t.TempDir(), func() string { return mode }, func() bool { return false })
	t.Cleanup(func() { pwcode.ClaudeCode = was })
}

// Where the rule leaves Claude Code accounts to who already has some, those
// on any machine of the person's count, not only those where the Studio's
// own pw code runs.
func TestClaudeCodeAccountsOnAnotherMachineAreFound(t *testing.T) {
	const listing = `{"machines":[
		{"id":"m-none","status":"connected","claudeInstalled":false,"claudeCodeAllowed":true},
		{"id":"m-gone","status":"disconnected","claudeInstalled":true,"claudeCodeAllowed":true},
		{"id":"m-two","status":"connected","claudeInstalled":true,"claudeCodeAllowed":true}],"sessions":[]}`
	for _, c := range []struct {
		name, mode, accounts string
		allowed              bool
		asks                 int32
	}{
		{"an account there", "auto", `[{"name":"work"}]`, true, 1},
		{"no account there", "auto", `[]`, false, 1},
		{"turned off", "off", `[{"name":"work"}]`, false, 0},
		{"turned on", "on", `[]`, true, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			var asks atomic.Int32
			plat := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.URL.Path == "/api/code/sessions":
					w.Write([]byte(listing))
				case r.URL.Path == "/api/code/machines/m-two/claude-code/accounts" && r.URL.Query().Get("namesOnly") == "true":
					asks.Add(1)
					w.Write([]byte(c.accounts))
				case strings.Contains(r.URL.Path, "/claude-code/"):
					t.Errorf("asked %s", r.URL)
				default:
					w.WriteHeader(404)
				}
			}))
			t.Cleanup(plat.Close)
			withRule(t, c.mode)
			env := map[string]string{"PW_GATEWAY_URL": plat.URL + "/api/openai/v1", "PW_API_KEY": "key"}
			p := platform.New(platform.Options{IndexBase: filepath.Join(t.TempDir(), "ix"), Home: t.TempDir(), LookupEnv: func(k string) (string, bool) { v, ok := env[k]; return v, ok }})
			// Listed twice: the machine is asked once in ten minutes.
			for range 2 {
				r := httptest.NewRequest("GET", "/", nil)
				ms, _, err := PlatformListing(r, p)
				if err != nil || len(ms) != 3 {
					t.Fatalf("%v %v", ms, err)
				}
				if got := jsonv.Path(ClaudeCodeShown(r, ms[2]), "claudeCodeAllowed") == true; got != c.allowed {
					t.Errorf("allowed %v, want %v", got, c.allowed)
				}
			}
			if asks.Load() != c.asks {
				t.Errorf("asked %d times, want %d", asks.Load(), c.asks)
			}
		})
	}
}

// A machine whose pw code takes a send's id does not say so to the page,
// so piko's client sends nothing again under one id the chat's record does
// not know.
func TestAMachineDoesNotSayItTakesSendIDs(t *testing.T) {
	withRule(t, "on")
	r := httptest.NewRequest(http.MethodGet, "/api/code/sessions", nil)
	mach := jsonv.NewObject("id", "m1", "status", "connected", "sendIds", true)
	shown := ClaudeCodeShown(r, mach)
	if shown.Has("sendIds") {
		t.Fatalf("machine still says sendIds: %v", shown)
	}
	if jsonv.String(jsonv.Path(shown, "id")) != "m1" {
		t.Fatalf("machine lost its id: %v", shown)
	}
	if ClaudeCodeShown(r, nil) != nil {
		t.Fatal("no machine came back as one")
	}
}

// The platform's listing passed on to the page says no machine takes a
// send's id either, whichever way the accounts rule is set.
func TestThePlatformsListingDoesNotSaySendIDs(t *testing.T) {
	for _, mode := range []string{"on", "off"} {
		t.Run(mode, func(t *testing.T) {
			withRule(t, mode)
			r := httptest.NewRequest(http.MethodGet, "/api/code/sessions", nil)
			raw := []byte(`{"machines":[{"id":"m1","status":"connected","sendIds":true},{"id":"m2"}],"sessions":[{"id":"s1","machineId":"m1"}]}`)
			out := claudeCodeListing(r, raw)
			if strings.Contains(string(out), "sendIds") {
				t.Fatalf("listing still says sendIds: %s", out)
			}
			v, err := jsonv.Decode(out)
			if err != nil || len(jsonv.Arr(jsonv.Path(v, "machines"))) != 2 || len(jsonv.Arr(jsonv.Path(v, "sessions"))) != 1 {
				t.Fatalf("listing changed beyond sendIds: %s (%v)", out, err)
			}
		})
	}
}
