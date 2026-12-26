package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
)

// A message the folder gate refuses, in a chat the page made for it, is
// kept in that chat as not sent with the gate's reason, as a message
// refused once its reply began is: the chat is not left empty, and the
// words are there with Retry when it is opened again.
func TestAMessageTheFolderGateRefusesIsKeptInItsChat(t *testing.T) {
	s := gateServerWith(t, false)
	s.App.SetFolderState(app.FoldersOn)
	do := func(method, path, body string) (int, map[string]any) {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		s.ServeHTTP(w, r)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	words := "What files are in the shared library?"
	code, c := do(http.MethodPost, "/api/chat/conversations", `{"title":"`+words+`"}`)
	id, _ := c["id"].(string)
	if code != 200 || id == "" {
		t.Fatalf("the chat: %d %v", code, c)
	}
	body := `{"conversationId":"` + id + `","userMessageId":"u1","libraries":["kb"],"messages":[{"role":"user","content":"` + words + `"}]}`
	code, out := do(http.MethodPost, "/api/chat/stream?library=kb", body)
	if code != http.StatusForbidden {
		t.Fatalf("the send: %d %v", code, out)
	}
	why, _ := out["error"].(string)
	_, c = do(http.MethodGet, "/api/chat/conversations/"+id, "")
	msgs, _ := c["messages"].([]any)
	if len(msgs) != 1 {
		t.Fatalf("the chat holds %d messages: %v", len(msgs), c)
	}
	m, _ := msgs[0].(map[string]any)
	// Read again, it says why, as the page was told, with its Retry.
	if m["id"] != "u1" || m["content"] != words || m["unsent"] != true || m["refused"] != why || m["error"] != why || why == "" {
		t.Fatalf("kept as %v (refused with %q)", m, why)
	}
	// A chat the Studio does not have is not made by a refusal.
	do(http.MethodPost, "/api/chat/stream?library=kb", strings.Replace(body, id, "no-such-chat", 1))
	if code, _ := do(http.MethodGet, "/api/chat/conversations/no-such-chat", ""); code != http.StatusNotFound {
		t.Fatalf("a refusal made a chat: %d", code)
	}
	// Sent again and refused again: still one message.
	do(http.MethodPost, "/api/chat/stream?library=kb", body)
	_, c = do(http.MethodGet, "/api/chat/conversations/"+id, "")
	if msgs, _ := c["messages"].([]any); len(msgs) != 1 {
		t.Fatalf("after a second refusal: %v", c["messages"])
	}
}
