package server

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
)

// TestTheConfigSaysTheAssistantDoesNotReadTheSharedLibrary: while a chat
// message that reads the shared library would be refused, the config's
// shared library carries the line the empty chat shows before anything is
// typed, the refusal's own subject; other libraries carry none, and with
// the setting off nothing is added.
func TestTheConfigSaysTheAssistantDoesNotReadTheSharedLibrary(t *testing.T) {
	s := gateServerWith(t, false)
	why := func() map[string]string {
		t.Helper()
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest("GET", "/api/config", nil))
		var cfg struct {
			Libraries []map[string]any `json:"libraries"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &cfg); err != nil || len(cfg.Libraries) == 0 {
			t.Fatalf("config: %d %s", w.Code, w.Body)
		}
		out := map[string]string{}
		for _, l := range cfg.Libraries {
			id, _ := l["id"].(string)
			if v, ok := l["assistantWhy"]; ok {
				out[id], _ = v.(string)
			}
		}
		return out
	}
	if got := why(); len(got) != 0 {
		t.Fatalf("with the setting off: %v", got)
	}
	s.App.SetFolderState(app.FoldersOn)
	got := why()
	// Without sign-in the one person administers the Studio; the shared
	// library is their only one.
	if want := foldergate.AssistantWhy(true, false, true, true); want == "" || got[foldergate.SharedID] != want || len(got) != 1 {
		t.Fatalf("with the setting on: %v, want only %s: %q", got, foldergate.SharedID, want)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest("POST", "/api/chat/stream", strings.NewReader(`{"messages":[{"role":"user","content":"hi"}]}`)))
	if w.Code != 403 || !gateRefused(w) {
		t.Fatalf("a send while the line shows: %d %s", w.Code, w.Body)
	}
	s.App.SetFolderState(app.FoldersOff)
	if got := why(); len(got) != 0 {
		t.Fatalf("off again: %v", got)
	}
}
