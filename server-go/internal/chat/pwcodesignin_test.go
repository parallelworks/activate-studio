package chat

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode/pwcodetest"
)

// clusterWhoami is what `pw auth whoami` on the cluster answers, over pw ssh.
type clusterWhoami struct {
	mu    sync.Mutex
	said  string
	code  int
	asked int
}

func (w *clusterWhoami) set(said string, code int) {
	w.mu.Lock()
	w.said, w.code = said, code
	w.mu.Unlock()
}

// unsignedCluster is a Studio with sign-in whose cluster's pw code is the
// fake f, reached over a bridge, and whose pw CLI there answers whoami as
// w says. cy's own library is on the cluster, so no folder is made.
func unsignedCluster(t *testing.T, f *fakePW, w *clusterWhoami) *Module {
	t.Helper()
	m := signInStudio(t, f)
	sock := pwcodetest.Socket(t, f)
	d := pwSites().Daemon
	d.SetBridgeSpawn(func(resource, key string) *exec.Cmd {
		cmd := exec.Command(os.Args[0], "-test.run=TestStartBridgeHelper")
		cmd.Env = append(os.Environ(), "START_BRIDGE_SOCK="+sock)
		return cmd
	})
	// The command says what w says now.
	d.SetSignInSpawn(func(resource, key string) *exec.Cmd {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.asked++
		cmd := exec.Command("sh", "-c", `printf '%s\n' "$SAID"; echo "@@studio-whoami $CODE"`)
		cmd.Env = append(os.Environ(), "SAID="+w.said, "CODE="+strconv.Itoa(w.code))
		return cmd
	})
	prev := m.A.Providers.SpaceFolder
	m.A.Providers.SpaceFolder = func(owner string) (string, string) { return "pw://cy/testcluster", "/home/" + owner + "/studio" }
	t.Cleanup(func() { m.A.Providers.SpaceFolder = prev })
	return m
}

const noSignIn = "2026-12-02T01:00:31Z [ERROR] no context configured; use 'pw auth' to authenticate"

// A cluster whose pw code is not signed in to ACTIVATE is said before the
// message goes, with the steps; the message is not sent there, where it
// would retry for minutes and fail. Check again asks the cluster afresh,
// and once it is signed in the message goes.
func TestUnsignedPWCodeIsSaidBeforeTheMessageGoes(t *testing.T) {
	f := &fakePW{script: helloTurn, status: map[string]any{"machineId": "d9", "hostname": "login1"}}
	w := &clusterWhoami{said: noSignIn, code: 1}
	m := unsignedCluster(t, f, w)
	c := m.Conv.CreateWith(nil, "cy", nil, nil)

	sse := sendAs(t, m, "cy", c.ID, "u1", "", "")
	for _, want := range []string{"event: error", "pw code on testcluster is not signed in to ACTIVATE", "Open a terminal on testcluster", "pw auth --with-api-key", "Press Check again", `"signIn":{"state":"signed_out","machine":"testcluster"`} {
		if !strings.Contains(sse, want) {
			t.Errorf("missing %q in\n%s", want, sse)
		}
	}
	if strings.Contains(sse, "unsupported protocol scheme") {
		t.Errorf("the raw error reached the chat:\n%s", sse)
	}
	f.mu.Lock()
	sent := len(f.messages)
	f.mu.Unlock()
	if sent != 0 {
		t.Fatalf("the message went to a pw code that is not signed in: %d", sent)
	}

	// The status panel lists it.
	rec := httptest.NewRecorder()
	if err := m.signInRoutesHandler(t, "GET /api/chat/pwcode/signin")(rec, as("cy", http.MethodGet, "/api/chat/pwcode/signin", "")); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rec.Body.String(), `"state":"signed_out"`) || !strings.Contains(rec.Body.String(), `"label":"pw code not signed in to ACTIVATE"`) {
		t.Errorf("listing: %s", rec.Body.String())
	}

	// Signed in at the cluster's terminal; Check again finds it.
	w.set("cy", 0)
	rec = httptest.NewRecorder()
	if err := m.signInRoutesHandler(t, "POST /api/chat/pwcode/signin/check")(rec, as("cy", http.MethodPost, "/api/chat/pwcode/signin/check", `{"machine":"studio"}`)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rec.Body.String(), `"state":"signed_in"`) || !strings.Contains(rec.Body.String(), `"user":"cy"`) {
		t.Fatalf("check again: %s", rec.Body.String())
	}
	sse = sendAs(t, m, "cy", c.ID, "u2", "", "")
	if !strings.Contains(sse, "event: done") || strings.Contains(sse, "not signed in") {
		t.Errorf("after the sign-in:\n%s", sse)
	}
	f.mu.Lock()
	sent = len(f.messages)
	f.mu.Unlock()
	if sent != 1 {
		t.Errorf("sent after the sign-in: %d", sent)
	}
}

// A sign-in made at the machine's terminal is found by sending again at
// once, without Check again: a message is never refused on a kept answer.
func TestASignInMadeAtTheTerminalIsFoundBySendingAgain(t *testing.T) {
	f := &fakePW{script: helloTurn, status: map[string]any{"machineId": "d9", "hostname": "login1"}}
	w := &clusterWhoami{said: noSignIn, code: 1}
	m := unsignedCluster(t, f, w)
	c := m.Conv.CreateWith(nil, "cy", nil, nil)
	if sse := sendAs(t, m, "cy", c.ID, "u1", "", ""); !strings.Contains(sse, "is not signed in to ACTIVATE") {
		t.Fatalf("first:\n%s", sse)
	}
	w.set("cy", 0)
	sse := sendAs(t, m, "cy", c.ID, "u2", "", "")
	if !strings.Contains(sse, "event: done") || strings.Contains(sse, "not signed in") {
		t.Errorf("sent again at once, after the sign-in:\n%s", sse)
	}
	w.mu.Lock()
	asked := w.asked
	w.mu.Unlock()
	if asked != 2 {
		t.Errorf("whoami asked %d times", asked)
	}
}

// signInRoutesHandler is the handler pwcodeSignInRoutes gives pattern.
func (m *Module) signInRoutesHandler(t *testing.T, pattern string) func(http.ResponseWriter, *http.Request) error {
	t.Helper()
	var fn func(http.ResponseWriter, *http.Request) error
	m.pwcodeSignInRoutes(func(p string, f func(http.ResponseWriter, *http.Request) error) {
		if p == pattern {
			fn = f
		}
	})
	m.pwcodeDeviceRoutes(func(p string, f func(http.ResponseWriter, *http.Request) error) {
		if p == pattern {
			fn = f
		}
	})
	if fn == nil {
		t.Fatalf("no route %s", pattern)
	}
	return fn
}

func replyOf(m *Module, id string) conversations.Message {
	c := m.Conv.Get(id)
	return c.Messages[len(c.Messages)-1]
}

// A turn that fails because pw code there has no sign-in, or one the
// platform refuses, gets the same message, naming the machine, with what
// pw code said behind the details toggle; a turn found retrying for want
// of it is stopped at once.
func TestATurnThatFailsForWantOfASignInSaysSo(t *testing.T) {
	scheme := `stream error: executing request: Post "/api/openai/v1/chat/completions": unsupported protocol scheme ""`
	for _, tc := range []struct {
		name    string
		script  []map[string]any
		expired bool
		said    string
		stopped bool
	}{
		{"no platform address", []map[string]any{{"type": "error", "content": scheme}}, false, "unsupported protocol scheme", false},
		{"expired key", []map[string]any{{"type": "error", "content": `authentication expired or invalid (run /auth to sign in again): API error 401 Unauthorized: {"error":"the API key has expired"}`}}, true, "401 Unauthorized", false},
		{"retrying, then stopped", []map[string]any{
			{"type": "notice", "content": "Connection interrupted (executing request: Post \"/api/openai/v1/chat/completions\": unsupported protocol scheme \"\").\nRetrying in about 1s… (attempt 1/10)"},
			{"type": "error", "content": "stream error: context canceled"},
		}, false, "Connection interrupted", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakePW{script: tc.script, status: map[string]any{"machineId": "d9", "hostname": "login1"}}
			// The machine said it was signed in when last asked.
			w := &clusterWhoami{said: "cy", code: 0}
			m := unsignedCluster(t, f, w)
			c := m.Conv.CreateWith(nil, "cy", nil, nil)
			sse := sendAs(t, m, "cy", c.ID, "u1", "", "")
			got := replyOf(m, c.ID)
			body := deref(got.Content)
			want := "pw code on testcluster is not signed in to ACTIVATE"
			if tc.expired {
				want = "pw code on testcluster has an ACTIVATE sign-in that expired or was revoked"
			}
			if !strings.Contains(body, want) || !strings.Contains(body, "Press Check again") {
				t.Errorf("reply: %q", body)
			}
			if strings.Contains(body, "did not finish") || strings.Contains(body, "context canceled") || strings.Contains(body, "protocol scheme") {
				t.Errorf("the raw error is the reply: %q", body)
			}
			if !strings.Contains(got.Reasoning, "What pw code on testcluster said: ") || !strings.Contains(got.Reasoning, tc.said) {
				t.Errorf("details: %q", got.Reasoning)
			}
			if !strings.Contains(sse, "event: pwcode_signin") {
				t.Errorf("no sign-in event:\n%s", sse)
			}
			// The stop is posted alongside the turn, which can end first.
			if tc.stopped {
				waitFor(t, func() bool {
					f.mu.Lock()
					defer f.mu.Unlock()
					return f.interrupts > 0
				})
			}
			// What the turn showed is kept: the next message is not sent.
			if si, ok := pwSites().Daemon.CachedSignIn("testcluster", "cy-own-key"); !ok || !si.Blocks() {
				t.Errorf("kept: %+v %v", si, ok)
			}
		})
	}
}

// A turn cancelled where the Studio did not stop it (Stop in the session's
// view) on a signed-in machine is stopped, not failed with "context
// canceled".
func TestATurnStoppedInTheSessionViewIsNotAFailure(t *testing.T) {
	f := &fakePW{script: []map[string]any{{"type": "error", "content": "stream error: context canceled"}}, status: map[string]any{"machineId": "d9", "hostname": "login1"}}
	w := &clusterWhoami{said: "cy", code: 0}
	m := unsignedCluster(t, f, w)
	c := m.Conv.CreateWith(nil, "cy", nil, nil)
	sendAs(t, m, "cy", c.ID, "u1", "", "")
	if body := deref(replyOf(m, c.ID).Content); body != "Stopped." {
		t.Errorf("reply: %q", body)
	}
}

func TestWhoamiIsReadByWhatTheMachineSaid(t *testing.T) {
	for _, tc := range []struct{ out, errOut, state, user string }{
		{"cy\n@@studio-whoami 0\n", "", pwcode.SignedIn, "cy"},
		{noSignIn + "\n@@studio-whoami 1\n", "", pwcode.SignedOut, ""},
		{"2026-12-02T01:33:06Z [ERROR] Authentication has expired. Please authenticate again using 'pw auth'.\n@@studio-whoami 1\n", "", pwcode.SignInExpired, ""},
		{"sh: 1: pw: not found\n@@studio-whoami 127\n", "", pwcode.SignInUnknown, ""},
		// pw ssh did not get there: its own expired key is not the machine's.
		{"", "[ERROR] Authentication has expired. Please authenticate again using 'pw auth'.", pwcode.SignInUnknown, ""},
	} {
		state, user, _ := pwcode.ReadWhoami(tc.out, tc.errOut)
		if state != tc.state || user != tc.user {
			t.Errorf("%q %q: %s %q", tc.out, tc.errOut, state, user)
		}
	}
}
