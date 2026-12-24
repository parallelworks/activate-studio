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
