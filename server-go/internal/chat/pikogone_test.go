//go:build !windows

package chat

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/pwcode"
)

// A piko chat on this computer once pw is gone from it (Remove piko, or by
// hand), here one on the account's daemon with an ACTIVATE sign-in: its
// session read and its next message each say PikoGone, flagged pikoGone
// for the chat's own line (web pwcode/pikoGone.tsx), never what starting
// piko said ("spawn ... ENOENT") nor that piko does not answer.
func TestAPikoChatWithPWGoneSaysSo(t *testing.T) {
	dir := t.TempDir()
	m, base, _ := pwModuleOn(t, http.NotFoundHandler(), map[string]string{
		"PW_CODE_SOCKET": filepath.Join(dir, "none.sock"),
		"PW_CLI":         filepath.Join(dir, "pw"),
	})
	conv := m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Site: "local", Session: "s-1", Workspace: dir, Model: "stand/model-a"}).ID

	body := `{"conversationId":"` + conv + `","userMessageId":"u1","engine":"pwcode","model":"m","messages":[{"role":"user","content":"hello after remove"}]}`
	rec := httptest.NewRecorder()
	if err := m.stream(rec, as("", "POST", "/api/chat/stream", body)); err != nil {
		t.Fatal(err)
	}
	var said map[string]any
	for _, block := range strings.Split(rec.Body.String(), "\n\n") {
		if strings.HasPrefix(block, "event: error\ndata: ") {
			json.Unmarshal([]byte(strings.TrimPrefix(block, "event: error\ndata: ")), &said)
		}
	}
	if said["message"] != pwcode.PikoGone || said["pikoGone"] != true {
		t.Errorf("the message's error: %v in\n%s", said, rec.Body.String())
	}
	if s := rec.Body.String(); strings.Contains(s, "spawn") || strings.Contains(s, "ENOENT") {
		t.Errorf("the spawn said:\n%s", s)
	}

	// Once a start found pw gone, the session's read says so too.
	code, out, _ := send(t, http.MethodGet, base+"/api/code/machines/"+directMachine+"/sessions/s-1/transcript", "")
	if code != http.StatusServiceUnavailable || out["detail"] != pwcode.PikoGone || out["pikoGone"] != true {
		t.Errorf("the session's read: %d %v", code, out)
	}

	// The chat's menu reads the session for its tools line: piko gone is
	// said as such, not an internal error.
	code, out, _ = send(t, http.MethodGet, base+"/api/chat/pwcode/"+conv, "")
	if code != http.StatusServiceUnavailable || out["error"] != pwcode.PikoGone {
		t.Errorf("the menu's read: %d %v", code, out)
	}
	// The way on without piko is the menu's Studio, and piko is refused
	// with the same line, not an internal error.
	if code, out, _ = send(t, http.MethodPut, base+"/api/chat/conversations/"+conv+"/engine", `{"engine":"studio"}`); code != http.StatusOK {
		t.Errorf("Studio takes the chat: %d %v", code, out)
	}
	if code, out, _ = send(t, http.MethodPut, base+"/api/chat/conversations/"+conv+"/engine", `{"engine":"pwcode"}`); code != http.StatusConflict || out["error"] != pwcode.PikoGone {
		t.Errorf("piko again: %d %v", code, out)
	}
}

// An ACTIVATE chat open as pw goes and its daemon ends: the next message,
// sent from the session's view with no start of piko made since, says
// PikoGone, flagged pikoGone so the chat's line offers Install piko, as an
// endpoint chat's does; not that piko did not start here. A pw that is
// there and whose daemon does not answer keeps today's words, and so does
// a computer pw was never found on, from which nothing has gone.
func TestAMessageFromTheSessionsViewWithPWGoneSaysSo(t *testing.T) {
	for _, pw := range []string{"gone", "there", "never"} {
		// A short folder: a socket's path past 104 characters (t.TempDir
		// on a Mac) fails to dial with an invalid argument, neither
		// refused nor missing.
		dir, err := os.MkdirTemp("", "pwg")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(dir) })
		cli := filepath.Join(dir, "pw")
		if pw != "never" {
			// pw is there as the Studio starts; its daemon is not running.
			cli = startsPW(t, dir, 1)
		}
		m, base, _ := pwModuleOn(t, http.NotFoundHandler(), map[string]string{
			"PW_CODE_SOCKET": filepath.Join(dir, "none.sock"),
			"PW_CLI":         cli,
		})
		if pw == "gone" {
			// Then it goes, as its daemon ended.
			os.Remove(cli)
		}
		conv := m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Site: "local", Session: "s-1", Workspace: dir, Model: "stand/model-a"}).ID
		code, out, _ := send(t, http.MethodPost, base+"/api/code/machines/"+directMachine+"/sessions/s-1/messages", `{"text":"here is the pump curve"}`)
		switch {
		case pw == "gone" && (code != http.StatusServiceUnavailable || out["detail"] != pwcode.PikoGone || out["pikoGone"] != true):
			t.Errorf("pw gone, the message: %d %v", code, out)
		case pw == "gone" && m.Conv.Get(conv).PWCode.ToolsError != "":
			// The chat's line says piko is gone, with Install: the
			// session's tools, which no piko can take now, say nothing more.
			t.Errorf("pw gone, a note on the tools as well: %q", m.Conv.Get(conv).PWCode.ToolsError)
		case pw == "there" && (code != http.StatusServiceUnavailable || out["detail"] != pikoNotStartedForSend || out["code"] != notRunningCode || out["pikoGone"] != nil):
			// A start was made for the message, and pw did not start its
			// daemon: the message was not sent, and says so.
			t.Errorf("pw %s, the message: %d %v", pw, code, out)
		case pw == "never" && (code != http.StatusBadGateway || out["detail"] != pikoNotStartedHere || out["pikoGone"] != nil):
			t.Errorf("pw %s, the message: %d %v", pw, code, out)
		}
		// The session's read as before: a read starts nothing.
		code, out, _ = send(t, http.MethodGet, base+"/api/code/machines/"+directMachine+"/sessions/s-1", "")
		if gone := out["pikoGone"] == true; gone != (pw == "gone") || (pw != "gone" && code != http.StatusBadGateway) {
			t.Errorf("pw %s, the session's read: %d %v", pw, code, out)
		}
	}
}

// A Stop in a piko chat on this computer once pw is gone from it says
// that piko is not there, so nothing is running, flagged pikoGone for the
// chat's own line: not that the reply may still run and to press Stop
// again, nor that piko said it.
func TestAStopWithPWGoneSaysNothingIsRunning(t *testing.T) {
	dir := t.TempDir()
	m, base, _ := pwModuleOn(t, http.NotFoundHandler(), map[string]string{
		"PW_CODE_SOCKET": filepath.Join(dir, "none.sock"),
		"PW_CLI":         filepath.Join(dir, "pw"),
	})
	conv := m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Site: "local", Session: "s-1", Workspace: dir, Model: "stand/model-a"}).ID
	// A message first: its start finds pw gone.
	body := `{"conversationId":"` + conv + `","userMessageId":"u1","engine":"pwcode","model":"m","messages":[{"role":"user","content":"hello after remove"}]}`
	if err := m.stream(httptest.NewRecorder(), as("", "POST", "/api/chat/stream", body)); err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"/stop", "/subagents/a1/stop", "/subagents/stop-all"} {
		code, out, _ := send(t, http.MethodPost, base+"/api/code/machines/"+directMachine+"/sessions/s-1"+route, `{}`)
		if code != http.StatusServiceUnavailable || out["detail"] != "piko is not on this computer any more, so nothing is running." || out["pikoGone"] != true {
			t.Errorf("%s: %d %v", route, code, out)
		}
	}
}
