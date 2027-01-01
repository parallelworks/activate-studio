package chat

import (
	"context"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// A pw code chat session's tool call is the person's act while a turn
// their message started runs in that chat, made as the turn began; before
// it, after it, and in another chat it is a call the Studio makes by
// itself (a scheduled task, a subagent's later work).
func TestAToolCallInAPersonsTurnIsTheirAct(t *testing.T) {
	m := &Module{}
	if _, ok := remote.ActOf(m.toolCallContext(context.Background(), "c1")); ok {
		t.Fatal("a tool call with no turn running is an act")
	}
	began := time.Now().Add(-time.Minute)
	turn := &pwTurn{m: m, convID: "c1", started: began, done: make(chan struct{})}
	m.follow(turn)
	at, ok := remote.ActOf(m.toolCallContext(context.Background(), "c1"))
	if !ok || !at.Equal(began) {
		t.Fatalf("a tool call in the person's turn: act %v %v, want %v", at, ok, began)
	}
	if _, ok := remote.ActOf(m.toolCallContext(context.Background(), "c2")); ok {
		t.Fatal("a tool call in another chat is an act")
	}
	// A second message waits behind the first: the turn that runs counts.
	m.follow(&pwTurn{m: m, convID: "c1", started: time.Now(), done: make(chan struct{})})
	if at, _ := remote.ActOf(m.toolCallContext(context.Background(), "c1")); !at.Equal(began) {
		t.Fatalf("act %v, want the running turn's %v", at, began)
	}
	m.unfollow(turn)
	m.pw.mu.Lock()
	m.pw.turns = nil
	m.pw.mu.Unlock()
	if _, ok := remote.ActOf(m.toolCallContext(context.Background(), "c1")); ok {
		t.Fatal("a tool call after the turn ended is an act")
	}
}
