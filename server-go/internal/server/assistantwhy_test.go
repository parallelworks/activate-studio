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
	// A message about the shared library is refused as the line says; one
	// that names no library goes on without it.
	send := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/api/chat/stream", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		s.ServeHTTP(w, r)
		return w
	}
	w := send(`{"library":"kb","messages":[{"role":"user","content":"hi"}]}`)
	if w.Code != 403 || !gateRefused(w) {
		t.Fatalf("a send about the shared library while the line shows: %d %s", w.Code, w.Body)
	}
	w = send(`{"messages":[{"role":"user","content":"hi"}]}`)
	if w.Code != 200 || gateRefused(w) {
		t.Fatalf("a send that names no library: %d %s", w.Code, w.Body)
	}
	s.App.SetFolderState(app.FoldersOff)
	if got := why(); len(got) != 0 {
		t.Fatalf("off again: %v", got)
	}
}

// TestTheConfigSaysWhatThePagesWouldBeTold: while the setting is on, the
// config's shared library carries what Query, the meaning map, the Stats
// page and attachments say before anything is tried, the same words their
// requests are refused with; with the setting off nothing is added.
func TestTheConfigSaysWhatThePagesWouldBeTold(t *testing.T) {
	s := gateServerWith(t, false)
	closed := func() map[string]any {
		t.Helper()
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest("GET", "/api/config", nil))
		var cfg struct {
			Libraries []map[string]any `json:"libraries"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &cfg); err != nil || len(cfg.Libraries) == 0 {
			t.Fatalf("config: %d %s", w.Code, w.Body)
		}
		for _, l := range cfg.Libraries {
			if l["id"] == foldergate.SharedID {
				c, _ := l["closedWhy"].(map[string]any)
				return c
			}
		}
		return nil
	}
	if got := closed(); got != nil {
		t.Fatalf("with the setting off: %v", got)
	}
	s.App.SetFolderState(app.FoldersOn)
	got := closed()
	// Without sign-in the one person administers the Studio and has no
	// My library: their attachments would go into the shared library.
	if len(got) != 4 {
		t.Fatalf("with the setting on: %v", got)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest("POST", "/api/query", strings.NewReader(`{"canned":"largest","n":8}`)))
	var body struct {
		Error string `json:"error"`
	}
	json.Unmarshal(w.Body.Bytes(), &body)
	if w.Code != 403 || body.Error != got["query"] {
		t.Fatalf("a query: %d %s, said before %q", w.Code, w.Body, got["query"])
	}
	s.App.SetFolderState(app.FoldersOff)
	if got := closed(); got != nil {
		t.Fatalf("off again: %v", got)
	}
}
