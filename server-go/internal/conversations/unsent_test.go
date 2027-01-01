package conversations

import "testing"

// That a message was not sent is kept with the chat, through a restart,
// until the message is sent again.
func TestUnsentIsKeptUntilTheMessageIsSentAgain(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, dir, Hooks{})
	s.RecordUserTurn("c1", "u1", "hello", nil, "cy")
	s.MarkUnsent("c1", "u1")
	again := New(dir, dir, Hooks{})
	if c := again.Get("c1"); c == nil || len(c.Messages) != 1 || !c.Messages[0].Unsent || c.Messages[0].Text() != "hello" {
		t.Fatalf("after a restart: %+v", c)
	}
	again.RecordUserTurn("c1", "u1", "hello", nil, "cy")
	if c := again.Get("c1"); len(c.Messages) != 1 || c.Messages[0].Unsent {
		t.Errorf("sent again: %+v", c.Messages)
	}
}
