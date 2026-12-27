package chat

import (
	"testing"
	"time"
)

// lastTurnOf is the last turn of the bed's chat, as its list says it.
func (b *feedBed) lastTurnOf(t *testing.T) time.Time {
	t.Helper()
	for _, c := range b.m.Conv.List() {
		if c.PWCode != nil && c.PWCode.Session == "s1" {
			at, err := time.Parse(time.RFC3339Nano, c.LastTurn())
			if err != nil {
				t.Fatal(err)
			}
			return at
		}
	}
	t.Fatal("the bed has no chat")
	return time.Time{}
}

// A message typed into the chat's session in a terminal, which the page
// following the chat shows from the session's feed, moves the chat's last
// turn, so the list says it as well. Frames of a reply alone, and words
// that only name a message, do not.
func TestAMessageOnTheFeedMovesTheChatsLastTurn(t *testing.T) {
	f := &fakePW{}
	f.mu.Lock()
	f.add(map[string]any{"type": "chunk", "content": `"user_message"`, "turnId": "tn0"})
	f.add(map[string]any{"type": "done", "content": "hi", "turnId": "tn0"})
	f.mu.Unlock()
	b := newFeedBed(t, f)
	before := b.lastTurnOf(t)
	time.Sleep(20 * time.Millisecond)
	if got := b.open(t, "p1", "0"); len(got) != 2 {
		t.Fatalf("frames %v", got)
	}
	if at := b.lastTurnOf(t); !at.Equal(before) {
		t.Fatalf("a reply's frames moved the last turn from %s to %s", before, at)
	}
	f.mu.Lock()
	f.add(map[string]any{"type": "user_message", "content": "from the terminal", "turnId": "tn1"})
	f.add(map[string]any{"type": "done", "content": "hello", "turnId": "tn1"})
	f.mu.Unlock()
	if got := b.open(t, "p1", "2"); len(got) != 2 {
		t.Fatalf("frames %v", got)
	}
	if at := b.lastTurnOf(t); !at.After(before) {
		t.Errorf("the last turn is %s, as before the message (%s)", at, before)
	}
}
