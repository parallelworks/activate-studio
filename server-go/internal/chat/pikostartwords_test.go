//go:build !windows

package chat

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/pwcode/pwcodetest"
)

// saysNotStarted fails t where sse is not piko's failure, with Retry, in
// the words of a pw that did not start its daemon on a Studio a person
// runs for themselves, or where the Studio took the message.
func saysNotStarted(t *testing.T, sse, what string) {
	t.Helper()
	if !strings.Contains(sse, `"message":"`+pikoNotStartedHere+`","kind":"pwcode"`) {
		t.Errorf("%s: not said as a start that failed:\n%s", what, sse)
	}
	for _, raw := range []string{pikoNotAnsweringHere, "restart the computer", "administrator", "libfoo", ".sock", "piko daemon"} {
		if strings.Contains(sse, raw) {
			t.Errorf("%s: says %q:\n%s", what, raw, sse)
		}
	}
	if strings.Contains(sse, "engine_fallback") || strings.Contains(sse, "pwcode_fallback") {
		t.Errorf("%s: the Studio took it:\n%s", what, sse)
	}
}

// piko answered and is kept as answering (a minute); then pw stops
// starting its daemon, exiting with an error. The first message of a new
// chat stays a Retry on piko, in the words of a failed start, not those
// of a stall.
func TestAStartThatFailsWhileKeptAsAnsweringIsSaidAsOne(t *testing.T) {
	cli, _ := brokenPW(t)
	f := &fakePW{script: helloTurn}
	sock := pwcodetest.Socket(t, f)
	m, base, gw := pwModuleGW(t, f, map[string]string{"PW_CODE_SOCKET": sock, "PW_CLI": cli})
	if out := get(t, base+"/api/chat/engine"); out["pwcode"] != true || out["default"] != enginePWCode {
		t.Fatalf("piko answering: %v", out)
	}
	os.Remove(sock)
	c := m.Conv.Create(nil, "")
	sse := post(t, base, hello(c.ID, map[string]any{"model": "m"}))
	saysNotStarted(t, sse, "signed in")
	if studioAsked(gw) != 0 {
		t.Errorf("the Studio was asked")
	}
	if !unsent(m, c.ID, "u1") {
		t.Errorf("the message is not kept for Retry")
	}
	// The same words where a chat is placed in a library folder.
	withLibraries(t, m, nil)
	os.MkdirAll(filepath.Join(m.A.Cfg.KBRoot, "runs"), 0o755)
	if code, out := askPlace(t, base, "kb", "runs"); code != 409 || out["detail"] != pikoNotStartedHere {
		t.Errorf("placed in a folder: %d %v", code, out)
	}
}

func TestAStartThatFailsForTheEndpointWhileKeptAsAnsweringIsSaidAsOne(t *testing.T) {
	cli, _ := brokenPW(t)
	f, e := &fakePW{script: helloTurn}, &fakePW{script: helloTurn, model: "inference-server/lab/coder"}
	m, base, gw, _ := endpointOnlyBed(t, f, e, "", true)
	t.Setenv("PW_CLI", cli)
	if out := get(t, base+"/api/chat/engine?last=pwcode"); out["pwcode"] != true {
		t.Fatalf("piko answering: %v", out)
	}
	pwSites().Daemon.TestEndpointSocket(filepath.Join(filepath.Dir(cli), "no.sock"))
	c := m.Conv.Create(nil, "")
	sse := post(t, base, hello(c.ID, map[string]any{"newChatEngine": "pwcode", "model": "m"}))
	saysNotStarted(t, sse, "endpoint")
	if studioAsked(gw) != 0 {
		t.Errorf("the Studio was asked")
	}
}
