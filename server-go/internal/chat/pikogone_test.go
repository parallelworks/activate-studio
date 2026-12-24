//go:build !windows

package chat

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
