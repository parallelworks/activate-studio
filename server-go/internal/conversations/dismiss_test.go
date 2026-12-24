package conversations

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// A message that was not sent can be put away: the chat keeps the message
// in its record, still not sent, marked dismissed, after a reload too, so
// every browser leaves its card away. A message that was sent, or one of
// another person's chat, is not changed.
func TestANotSentMessagePutAwayStaysInTheRecord(t *testing.T) {
	conv := `[{"id":"c1","title":"c1","owner":"me","createdAt":"2026-12-01T00:00:00Z","updatedAt":"2026-12-01T00:00:00Z","activeBranchId":null,"messages":[` +
		`{"id":"f1","role":"user","content":"fail-me alpha","parentId":null,"timestamp":"2026-12-01T00:00:00Z","unsent":true,"attachments":[{"id":"a1","filename":"notes.txt"}]},` +
		`{"id":"b1","role":"user","content":"bravo","parentId":"f1","timestamp":"2026-12-01T00:00:01Z"}]},` +
		`{"id":"c2","title":"c2","owner":"someone-else","createdAt":"2026-12-01T00:00:00Z","updatedAt":"2026-12-01T00:00:00Z","activeBranchId":null,"messages":[` +
		`{"id":"g1","role":"user","content":"theirs","parentId":null,"timestamp":"2026-12-01T00:00:00Z","unsent":true}]}]`
	s, mux := serve(t, conv, true)

	if code, body := do(mux, "POST", "/api/chat/conversations/c1/messages/f1/dismiss", ""); code != 200 || body["dismissed"] != true {
		t.Fatalf("dismiss: %d %v", code, body)
	}
	// Put away again: the same answer, nothing more.
	if code, _ := do(mux, "POST", "/api/chat/conversations/c1/messages/f1/dismiss", ""); code != 200 {
		t.Errorf("again: %d", code)
	}
	if code, _ := do(mux, "POST", "/api/chat/conversations/c1/messages/b1/dismiss", ""); code != 409 {
		t.Errorf("a message that was sent: %d", code)
	}
	if code, _ := do(mux, "POST", "/api/chat/conversations/c1/messages/nope/dismiss", ""); code != 404 {
		t.Errorf("no such message: %d", code)
	}
	if code, _ := do(mux, "POST", "/api/chat/conversations/c2/messages/g1/dismiss", ""); code == 200 {
		t.Errorf("another person's chat: %d", code)
	}
	if m := s.Get("c2").Messages[0]; m.Dismissed {
		t.Error("another person's message was put away")
	}

	// The record, read again from disk and as the page reads it.
	c := New(filepath.Dir(s.file), t.TempDir(), Hooks{}).Get("c1")
	if c == nil || len(c.Messages) != 2 {
		t.Fatalf("read again: %+v", c)
	}
	f := c.Messages[0]
	if !f.Unsent || !f.Dismissed || f.Text() != "fail-me alpha" || len(f.Attachments) == 0 {
		t.Errorf("kept: %+v", f)
	}
	code, body := do(mux, "GET", "/api/chat/conversations/c1", "")
	if code != 200 {
		t.Fatal(code)
	}
	b, _ := json.Marshal(body["messages"])
	if !strings.Contains(string(b), `"dismissed":true`) || !strings.Contains(string(b), `"unsent":true`) {
		t.Errorf("as the page reads it: %s", b)
	}
}
