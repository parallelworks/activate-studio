//go:build !windows

package chat

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode/pwcodetest"
	"github.com/parallelworks/activate-studio/server-go/internal/pwssh"
)

// dropLine is what a pw ssh prints whose connection the machine closed
// before the login.
const dropLine = "2026-12-15T18:02:11Z [ERROR] failed to start SSH connection: ssh: handshake failed: EOF"

// droppingCluster is unsignedCluster, signed in, whose machine drops the
// connections drops says (counted from 1), with the platform check on as in
// a running Studio. It returns the Studio and how many were made.
func droppingCluster(t *testing.T, f *fakePW, drops func(n int32) bool, helper string) (*Module, *atomic.Int32) {
	t.Helper()
	pwcode.TestPlatformCheck(true)
	t.Cleanup(func() { pwcode.TestPlatformCheck(false) })
	was := pwssh.Waits
	pwssh.Waits = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	m := unsignedCluster(t, f, &clusterWhoami{said: "cy", code: 0})
	t.Cleanup(func() { pwssh.Waits = was })
	f.mu.Lock()
	f.status["platformHost"] = m.pf.StudioHost()
	f.mu.Unlock()
	sock := pwcodetest.Socket(t, f)
	made := &atomic.Int32{}
	pwSites().Daemon.SetBridgeSpawn(func(resource, key string) *exec.Cmd {
		if drops(made.Add(1)) {
			return exec.Command("sh", "-c", "echo '"+dropLine+"' >&2; exit 1")
		}
		cmd := exec.Command(os.Args[0], "-test.run="+helper)
		cmd.Env = append(os.Environ(), "START_BRIDGE_SOCK="+sock)
		return cmd
	})
	return m, made
}

func sentTo(f *fakePW) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.messages)
}

// The machine drops the first connections in the handshake: the message
// goes all the same, once, and the chat says nothing of it.
func TestAMessageIsSentOnceThroughDroppedConnections(t *testing.T) {
	f := &fakePW{script: helloTurn, status: map[string]any{"machineId": "d9", "hostname": "login1"}}
	m, made := droppingCluster(t, f, func(n int32) bool { return n%3 != 0 }, "TestStartBridgeHelper")
	sse := sendAs(t, m, "cy", m.Conv.CreateWith(nil, "cy", nil, nil).ID, "u1", "", "")
	if !strings.Contains(sse, `"content":"Hello"`) || strings.Contains(sse, "event: error") || strings.Contains(sse, "SSH") {
		t.Errorf("%s", sse)
	}
	f.mu.Lock()
	sent, sessions := len(f.messages), len(f.created)
	f.mu.Unlock()
	if sent != 1 || sessions != 1 || made.Load() < 3 {
		t.Errorf("sent %d, sessions %d, connections %d", sent, sessions, made.Load())
	}
}

// A machine that goes on dropping them is named in plain words, with what
// ssh said as the detail.
func TestAMachineThatDropsEveryConnectionIsSaidPlainly(t *testing.T) {
	f := &fakePW{script: helloTurn, status: map[string]any{"machineId": "d9", "hostname": "login1"}}
	m, _ := droppingCluster(t, f, func(int32) bool { return true }, "")
	id := m.Conv.CreateWith(nil, "cy", nil, nil).ID
	sse := sendAs(t, m, "cy", id, "u1", "", "")
	want := `"message":"testcluster is not accepting connections now, so your message was not sent. Try again in a minute.","kind":"pwcode","detail":"failed to start SSH connection: ssh: handshake failed: EOF"`
	if !strings.Contains(sse, want) || strings.Contains(sse, "[ERROR]") || strings.Contains(sse, "2026-12-15") {
		t.Errorf("%s", sse)
	}
	if sentTo(f) != 0 {
		t.Error("sent")
	}
	if got := pwcodeContext(m.Conv.Get(id), true, "u2"); got != "" {
		t.Errorf("a message that was not sent is in the history: %q", got)
	}
}

// TestCutBridgeHelper is a bridge whose connection closes as soon as a
// message has gone down it, before the answer.
func TestCutBridgeHelper(t *testing.T) {
	sock := os.Getenv("START_BRIDGE_SOCK")
	if sock == "" {
		t.Skip("helper process")
	}
	c, err := net.Dial("unix", sock)
	if err != nil {
		os.Exit(1)
	}
	go io.Copy(os.Stdout, c)
	buf := make([]byte, 64<<10)
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil {
			os.Exit(0)
		}
		c.Write(buf[:n])
		if strings.Contains(string(buf[:n]), "POST /v1/sessions/s1/messages ") {
			time.Sleep(300 * time.Millisecond)
			os.Exit(255)
		}
	}
}

// The pipe breaks after the message went: it is not sent again, and the
// chat does not say it was not sent.
func TestAMessageWhosePipeBreaksIsNotSentAgain(t *testing.T) {
	f := &fakePW{script: helloTurn, status: map[string]any{"machineId": "d9", "hostname": "login1"}}
	// The daemon has the message, and its answer never comes.
	got := &atomic.Int32{}
	f.routes = map[string]http.HandlerFunc{"POST /v1/sessions/s1/messages": func(w http.ResponseWriter, r *http.Request) {
		got.Add(1)
		time.Sleep(2 * time.Second)
	}}
	m, _ := droppingCluster(t, f, func(int32) bool { return false }, "TestCutBridgeHelper")
	id := m.Conv.CreateWith(nil, "cy", nil, nil).ID
	sse := sendAs(t, m, "cy", id, "u1", "", "")
	if got.Load() != 1 {
		t.Errorf("sent %d times", got.Load())
	}
	// It may be there, so a later session is told of it.
	if c := m.Conv.Get(id); !strings.Contains(pwcodeContext(c, true, "u2"), "The person: hello") {
		t.Errorf("left out of the history: %+v", c.Messages)
	}
	if !strings.Contains(sse, "The connection to testcluster closed as your message was sent, so pw code there may have it.") || strings.Contains(sse, "was not sent") {
		t.Errorf("%s", sse)
	}
}

// signInNowOf is GET /api/chat/pwcode/signin/now for cy.
func signInNowOf(t *testing.T, m *Module) (state, code string, took time.Duration) {
	t.Helper()
	at := time.Now()
	rec := httptest.NewRecorder()
	if err := m.signInRoutesHandler(t, "GET /api/chat/pwcode/signin/now")(rec, as("cy", http.MethodGet, "/api/chat/pwcode/signin/now?machine=studio", "")); err != nil {
		t.Fatal(err)
	}
	var out struct {
		SignIn struct{ State string }
		Device struct{ Code string }
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err, rec.Body.String())
	}
	return out.SignIn.State, out.Device.Code, time.Since(at)
}

// Whether a page goes on to pw code's sign-in after the Studio's: only
// where pw code answers the person's new chats.
func TestPWCodesSignInIsOfferedOnlyWhereItAnswers(t *testing.T) {
	f := &fakePW{script: helloTurn, status: map[string]any{"machineId": "d9", "hostname": "login1"}}
	m := unsignedCluster(t, f, &clusterWhoami{said: noSignIn, code: 1})
	offered := func(who string) bool {
		rec := httptest.NewRecorder()
		if err := m.signInRoutesHandler(t, "GET /api/chat/pwcode/signin/now")(rec, as(who, http.MethodGet, "/api/chat/pwcode/signin/now", "")); err != nil {
			t.Fatal(err)
		}
		return strings.Contains(rec.Body.String(), `"offered":true`)
	}
	if !offered("cy") {
		t.Error("not offered to someone pw code answers")
	}
	if offered("bob") {
		t.Error("offered to someone with no ACTIVATE sign-in")
	}
	m.A.Settings.Update(map[string]any{"chatEngine": engineStudio})
	if offered("cy") {
		t.Error("offered where the Studio assistant answers")
	}
}

// A page that opens hears at once that the machine is being checked, then
// that pw code there is not signed in, and, opened again while a code waits
// for approval, the code.
func TestAPageThatOpensHearsHowTheSignInStands(t *testing.T) {
	f := &fakePW{script: helloTurn, status: map[string]any{"machineId": "d9", "hostname": "login1"}}
	m := unsignedCluster(t, f, &clusterWhoami{})
	asked := &atomic.Int32{}
	pwSites().Daemon.SetSignInSpawn(func(resource, key string) *exec.Cmd {
		asked.Add(1)
		return exec.Command("sh", "-c", "sleep 1; echo \"no context configured\"; echo \"@@studio-whoami 1\"")
	})
	state, _, took := signInNowOf(t, m)
	if state != pwcode.SignInChecking || took > 900*time.Millisecond {
		t.Fatalf("at first: %q after %s", state, took)
	}
	waitFor(t, func() bool { s, _, _ := signInNowOf(t, m); return s == pwcode.SignedOut })
	// The looks while it was asked started no more of them.
	if asked.Load() != 1 {
		t.Errorf("asked %d times", asked.Load())
	}
	newDeviceMachine(t, m, &clusterWhoami{})
	deviceCall(t, m, http.MethodPost, "/api/chat/pwcode/signin/device", `{"machine":"studio"}`)
	if st := waitDevice(t, m, pwcode.DeviceWaiting); st.Code == "" {
		t.Fatal(st)
	}
	if _, code, _ := signInNowOf(t, m); code != "WXYZ-1234" {
		t.Errorf("opened again: code %q", code)
	}
	pwSites().Daemon.CancelDeviceSignIn("testcluster", "cy-own-key")
}

// Where pw code is not signed in, or the machine cannot be reached, the
// chat says which, and nothing else is asked of the machine: no folder is
// made and no pw code started.
func TestTheSignInIsCheckedBeforeAnythingElse(t *testing.T) {
	for _, tc := range []struct{ name, whoami, want string }{
		{"not signed in", `echo "no context configured"; echo "@@studio-whoami 1"`, "pw code on testcluster is not signed in to ACTIVATE"},
		{"not reached", `echo "2026-12-15T18:02:11Z [ERROR] cluster is not running" >&2; exit 1`, `"message":"The Studio cannot reach testcluster now, so your message was not sent. Try again in a minute.","kind":"pwcode","detail":"cluster is not running"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			ran, cli := filepath.Join(dir, "ran"), filepath.Join(dir, "pw")
			os.WriteFile(cli, []byte("#!/bin/sh\necho \"$@\" >> "+ran+"\necho /home/cy/studio-chat\n"), 0o755)
			f := &fakePW{script: helloTurn, status: map[string]any{"machineId": "d9", "hostname": "login1"}}
			m := signInStudio(t, f, "PW_CLI", cli)
			// No library of their own there, so a folder is to be made.
			prev := m.A.Providers.SpaceFolder
			m.A.Providers.SpaceFolder = nil
			t.Cleanup(func() { m.A.Providers.SpaceFolder = prev })
			d := pwSites().Daemon
			d.SetSignInSpawn(func(resource, key string) *exec.Cmd { return exec.Command("sh", "-c", tc.whoami) })
			bridges := &atomic.Int32{}
			d.SetBridgeSpawn(func(resource, key string) *exec.Cmd { bridges.Add(1); return exec.Command("false") })
			sse := sendAs(t, m, "cy", m.Conv.CreateWith(nil, "cy", nil, nil).ID, "u1", "", "")
			if !strings.Contains(sse, tc.want) || strings.Contains(sse, "[ERROR]") {
				t.Errorf("%s", sse)
			}
			if b, _ := os.ReadFile(ran); len(b) > 0 || bridges.Load() != 0 || sentTo(f) != 0 {
				t.Errorf("ran %q, bridges %d", b, bridges.Load())
			}
		})
	}
}

// Asked while it cannot answer, pw code has not said that it has a model:
// the next page asks again, and hears that one is needed.
func TestAModelIsAskedForAgainOncePWCodeAnswers(t *testing.T) {
	f := &fakePW{status: map[string]any{"machineId": "d9", "hostname": "login1"}}
	f.routes = map[string]http.HandlerFunc{"POST /v1/sessions": func(w http.ResponseWriter, r *http.Request) { refuse(w, "model_invalid", tuiWords) }}
	var down atomic.Bool
	m, _ := droppingCluster(t, f, func(int32) bool { return down.Load() }, "TestStartBridgeHelper")
	r := as("cy", http.MethodGet, "/api/chat/pwcode/model", "")
	if _, err := m.pwcodeHereCached(r.Context(), r); err != nil {
		t.Fatal(err)
	}
	down.Store(true)
	pwSites().Daemon.CloseBridges()
	if m.pwcodeNeedsModel(r) {
		t.Error("a machine that does not answer said it needs a model")
	}
	down.Store(false)
	if !m.pwcodeNeedsModel(r) {
		t.Error("what it did not say was kept as having a model")
	}
}
