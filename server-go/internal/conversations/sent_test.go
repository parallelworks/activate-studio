package conversations

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// A message the person took back from the queue leaves the reply too,
// unless it has taken it in; the others keep their order.
func TestASteerTakenBackLeavesTheReply(t *testing.T) {
	s := New(t.TempDir(), t.TempDir(), Hooks{})
	end := s.BeginAnswer("c1")
	defer end()
	for _, id := range []string{"q2", "q3", "q4"} {
		s.QueueSteer("c1", id, "message "+id[1:])
	}
	if !s.WithdrawSteer("c1", "q3") || s.WithdrawSteer("c1", "q3") {
		t.Fatal("withdrawn once")
	}
	got := s.TakeSteers("c1")
	if len(got) != 2 || got[0].ID != "q2" || got[1].ID != "q4" {
		t.Errorf("taken: %v", got)
	}
	if s.WithdrawSteer("c1", "q2") {
		t.Error("withdrew one the reply took")
	}
}

// A message's attachments are kept, and read again as they were written.
func TestAMessagesAttachmentsAreKept(t *testing.T) {
	ix := t.TempDir()
	s := New(ix, t.TempDir(), Hooks{})
	att := json.RawMessage(`[{"id":"a1","filename":"notes.txt","contentType":"text/plain","size":5,"uploadedAt":"2026-12-23T00:00:00.000Z"}]`)
	s.RecordUserTurnWith("c1", "u1", "hello", nil, "", att)
	c := New(ix, t.TempDir(), Hooks{}).Get("c1")
	if c == nil || len(c.Messages) != 1 || compact(c.Messages[0].Attachments) != string(att) {
		t.Fatalf("read again: %+v", c)
	}
	b, _ := json.Marshal(c.Messages[0])
	if want := `"attachments":` + string(att); !strings.Contains(compact(b), want) {
		t.Errorf("written: %s", b)
	}
}

func compact(b []byte) string {
	var out bytes.Buffer
	_ = json.Compact(&out, b)
	return out.String()
}

// An unsent message keeps the turn it was in, after a reload too, and
// loses it when it is sent again.
func TestAnUnsentMessageKeepsItsTurn(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, dir, Hooks{})
	c := s.Create(nil, "")
	s.RecordUserTurn(c.ID, "u2", "two", nil, "")
	s.RecordUserTurn(c.ID, "u3", "three", strp("u2"), "")
	s.MarkUnsentIn(c.ID, "u2", "u3")
	s.MarkUnsent(c.ID, "u3")
	got := map[string]string{}
	for _, m := range New(dir, dir, Hooks{}).Get(c.ID).Messages {
		got[m.ID] = fmt.Sprint(m.Unsent, " ", m.UnsentIn)
	}
	if got["u2"] != "true u3" || got["u3"] != "true u3" {
		t.Fatalf("%v", got)
	}
	s.SentAgain(c.ID, []string{"u2"})
	if m := s.Get(c.ID).Messages[0]; m.Unsent || m.UnsentIn != "" {
		t.Errorf("%+v", m)
	}
}
