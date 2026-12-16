package chat

import (
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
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
	sse := sendAs(t, m, "cy", m.Conv.CreateWith(nil, "cy", nil, nil).ID, "u1", "", "")
	want := `"message":"testcluster is not accepting connections now, so your message was not sent. Try again in a minute.","kind":"pwcode","detail":"failed to start SSH connection: ssh: handshake failed: EOF"`
	if !strings.Contains(sse, want) || strings.Contains(sse, "[ERROR]") || strings.Contains(sse, "2026-12-15") {
		t.Errorf("%s", sse)
	}
	if sentTo(f) != 0 {
		t.Error("sent")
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
	sse := sendAs(t, m, "cy", m.Conv.CreateWith(nil, "cy", nil, nil).ID, "u1", "", "")
	if got.Load() != 1 {
		t.Errorf("sent %d times", got.Load())
	}
	if !strings.Contains(sse, "The connection to testcluster closed as your message was sent, so pw code there may have it.") || strings.Contains(sse, "was not sent") {
		t.Errorf("%s", sse)
	}
}
