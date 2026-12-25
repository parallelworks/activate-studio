package conversations

import (
	"fmt"
	"testing"
)

// The messages a turn took after its first follow it in order, and what
// followed the first (the reply) follows them; given again, nothing is kept
// twice. A message that began another turn takes none of this one's.
func TestFillPikoTurn(t *testing.T) {
	s := New(t.TempDir(), t.TempDir(), Hooks{})
	c := s.Create(nil, "")
	s.RecordUserTurn(c.ID, "pwu-1", "one", nil, "")
	s.RecordReply(c.ID, Message{ID: "pwc-1", Role: "assistant", Content: strp("Done."), ParentID: strp("pwu-1")})
	add := []Message{{ID: "pwm-a", Content: strp("two")}, {ID: "pwm-b", Content: strp("two")}}
	for range 2 {
		if last, ok := s.FillPikoTurn(c.ID, "pwu-1", PikoMark{Turn: "tn-1"}, add); !ok || last != "pwm-b" {
			t.Fatalf("filled to %q, %v", last, ok)
		}
	}
	if _, ok := s.FillPikoTurn(c.ID, "pwu-1", PikoMark{Turn: "tn-2"}, []Message{{ID: "pwm-x", Content: strp("three")}}); ok {
		t.Error("filled at another turn's message")
	}
	got := s.Get(c.ID)
	var order []string
	for at := got.ActiveBranchID; at != nil; {
		var m *Message
		for i := range got.Messages {
			if got.Messages[i].ID == *at {
				m = &got.Messages[i]
			}
		}
		order = append([]string{m.ID + ":" + m.PikoTurn}, order...)
		at = m.ParentID
	}
	if want := "[pwu-1:tn-1 pwm-a:tn-1 pwm-b:tn-1 pwc-1:]"; len(got.Messages) != 4 || fmt.Sprint(order) != want {
		t.Errorf("chat %v, want %s", order, want)
	}
}

// A read of a session's history with many turns keeps them all with one
// write of the chats file, each turn's messages after its first and before
// its reply.
func TestFillPikoTurnsWritesOnce(t *testing.T) {
	s := New(t.TempDir(), t.TempDir(), Hooks{})
	c := s.Create(nil, "")
	var fills []PikoFill
	parent := (*string)(nil)
	for i := range 100 {
		u, r := fmt.Sprintf("pwu-%d", i), fmt.Sprintf("pwc-%d", i)
		s.RecordUserTurn(c.ID, u, fmt.Sprintf("ask %d", i), parent, "")
		s.RecordReply(c.ID, Message{ID: r, Role: "assistant", Content: strp("Done."), ParentID: strp(u)})
		parent = strp(r)
		fills = append(fills, PikoFill{First: u, Mark: PikoMark{Message: fmt.Sprintf("msg_%d", i)}, Add: []Message{{ID: fmt.Sprintf("pwm-%d", i), Content: strp(fmt.Sprintf("steered %d", i))}}})
	}
	before := s.writes
	got := s.FillPikoTurns(c.ID, fills)
	if s.writes-before != 1 {
		t.Errorf("%d writes for 100 turns", s.writes-before)
	}
	if !got[99].OK || got[99].Last != "pwm-99" {
		t.Errorf("last turn: %+v", got[99])
	}
	m := s.Get(c.ID).Messages
	if len(m) != 300 || m[3].ID != "pwu-1" || m[4].ID != "pwm-1" || m[5].ID != "pwc-1" || *m[5].ParentID != "pwm-1" {
		t.Errorf("%d messages, turn 1: %s %s %s", len(m), m[3].ID, m[4].ID, m[5].ID)
	}
	before = s.writes
	s.FillPikoTurns(c.ID, fills)
	if s.writes != before {
		t.Errorf("read again: %d writes", s.writes-before)
	}
}

// A read that found every turn of the chat's session ended marks the chat
// filled, in the write of what it kept, and once: the mark holds until the
// chat has another message, and is not the mark of another session.
func TestAChatIsMarkedFilledUntilItsNextMessage(t *testing.T) {
	s := New(t.TempDir(), t.TempDir(), Hooks{})
	c := s.Create(nil, "")
	s.SetPWCode(c.ID, &PWCodeLink{Session: "s1"})
	s.RecordUserTurn(c.ID, "pwu-1", "ask", nil, "")
	s.RecordReply(c.ID, Message{ID: "pwc-1", Role: "assistant", Content: strp("Done."), ParentID: strp("pwu-1")})
	fill := []PikoFill{{First: "pwu-1", Mark: PikoMark{Message: "msg_1"}, Add: []Message{{ID: "pwm-1", Content: strp("steered")}}}}
	if s.FillPikoChat(c.ID, "s2", nil); s.Get(c.ID).PikoFilled() {
		t.Fatal("marked from another session")
	}
	before := s.writes
	s.FillPikoChat(c.ID, "s1", fill)
	if got := s.Get(c.ID); !got.PikoFilled() || len(got.Messages) != 3 || s.writes-before != 1 {
		t.Fatalf("filled %v, %d messages, %d writes", got.PikoFilled(), len(got.Messages), s.writes-before)
	}
	before = s.writes
	s.FillPikoChat(c.ID, "s1", fill)
	if s.writes != before {
		t.Errorf("marked again: %d writes", s.writes-before)
	}
	s.RecordUserTurn(c.ID, "pwu-2", "and then", strp("pwc-1"), "")
	if s.Get(c.ID).PikoFilled() {
		t.Error("still marked after the chat's next message")
	}
}
