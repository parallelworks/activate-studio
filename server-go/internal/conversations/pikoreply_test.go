package conversations

import (
	"fmt"
	"testing"
)

// pikoChat is a chat on session s1: "one" (piko's msg-1) that has no reply,
// then "two" (msg-2) sent after it, answered.
func pikoChat(t *testing.T) (*Store, string) {
	t.Helper()
	s := New(t.TempDir(), t.TempDir(), Hooks{})
	msgs := []Message{
		{ID: "u1", Role: "user", Content: strp("one"), Timestamp: "2026-12-01T10:00:00.000Z", PikoMessage: "msg-1"},
		{ID: "u2", Role: "user", Content: strp("two"), ParentID: strp("u1"), Timestamp: "2026-12-01T10:05:00.000Z", PikoMessage: "msg-2"},
		{ID: "a2", Role: "assistant", Content: strp("second"), ParentID: strp("u2"), Timestamp: "2026-12-01T10:06:00.000Z"},
	}
	c := s.CreateWith(nil, "", msgs, &PWCodeLink{Site: "local", Session: "s1", CreatedAt: "2026-12-01T09:00:00.000Z"})
	return s, c.ID
}

func reply(id, text, at string) Message {
	return Message{ID: id, Content: strp(text), Timestamp: at}
}

// thread is the chat's thread as it shows it, first to last.
func thread(c *Conversation) string {
	var order []string
	byID := map[string]Message{}
	for _, m := range c.Messages {
		byID[m.ID] = m
	}
	for at := c.pikoTip(); at != ""; {
		m, ok := byID[at]
		if !ok {
			break
		}
		order = append([]string{m.ID}, order...)
		if m.ParentID == nil {
			break
		}
		at = *m.ParentID
	}
	return fmt.Sprint(order)
}

// The reply a message lacks is kept under it, before what followed it, once.
func TestAPikoReplyIsKeptOnceInOrder(t *testing.T) {
	s, id := pikoChat(t)
	r := PikoKept{To: "u1", Piko: "msg-1", Reply: reply("pwr-1", "first", "2026-12-01T10:01:00.000Z")}
	for n := range 2 {
		got := s.KeepPikoReplies(id, "s1", []PikoKept{r})
		if want := 1 - n; got != want {
			t.Fatalf("kept %d, want %d", got, want)
		}
	}
	c := s.Get(id)
	if got := thread(c); got != "[u1 pwr-1 u2 a2]" || len(c.Messages) != 4 {
		t.Fatalf("thread %s (%d messages)", got, len(c.Messages))
	}
	if *c.ActiveBranchID != "a2" {
		t.Errorf("the thread ends at %s", *c.ActiveBranchID)
	}
	if !IsRecoveredReply(c.Messages[1].ID) || c.Messages[1].Role != "assistant" || *c.Messages[1].ParentID != "u1" {
		t.Errorf("kept %+v", c.Messages[1])
	}
	// Under another id, for a message answered now, nothing either.
	if s.KeepPikoReplies(id, "s1", []PikoKept{{To: "u1", Piko: "msg-1", Reply: reply("pwr-2", "again", "")}}) != 0 {
		t.Error("a second reply kept")
	}
}

// Kept at the end of the thread, the thread ends at it, and the chat's
// time is the reply's where that is later (never moved back); a chat
// marked filled stays so.
func TestAPikoReplyAtTheEnd(t *testing.T) {
	s := New(t.TempDir(), t.TempDir(), Hooks{})
	c := s.CreateWith(nil, "", []Message{{ID: "u1", Role: "user", Content: strp("one"), Timestamp: "2026-12-01T10:00:00.000Z", PikoMessage: "msg-1"}},
		&PWCodeLink{Site: "local", Session: "s1"})
	s.FillPikoChat(c.ID, "s1", nil)
	s.mu.Lock()
	s.find(c.ID).UpdatedAt = "2026-12-01T10:00:00.000Z"
	s.mu.Unlock()
	if !s.Get(c.ID).PikoFilled() || !s.Get(c.ID).LacksPikoReply() {
		t.Fatal("set up")
	}
	if s.KeepPikoReplies(c.ID, "s1", []PikoKept{{To: "u1", Piko: "msg-1", Reply: reply("pwr-1", "first", "2026-12-01T10:01:00.000Z")}}) != 1 {
		t.Fatal("not kept")
	}
	got := s.Get(c.ID)
	if *got.ActiveBranchID != "pwr-1" || got.UpdatedAt != "2026-12-01T10:01:00.000Z" || !got.PikoFilled() || got.LacksPikoReply() {
		t.Errorf("tip %s, updated %s, filled %v, lacks %v", *got.ActiveBranchID, got.UpdatedAt, got.PikoFilled(), got.LacksPikoReply())
	}
	// A reply kept before the chat's time does not move it back.
	s2, id := pikoChat(t)
	was := s2.Get(id).UpdatedAt
	s2.KeepPikoReplies(id, "s1", []PikoKept{{To: "u1", Piko: "msg-1", Reply: reply("pwr-1", "first", "2026-12-01T10:01:00.000Z")}})
	if now := s2.Get(id).UpdatedAt; now != was {
		t.Errorf("updated %s, was %s", now, was)
	}
}

// Nothing is kept for a message not marked with that piko id, not the
// person's, Unsent, off the thread the chat shows (edited), gone
// (removed), or in a chat that has moved to another session; nor a reply
// whose id is not a recovered one.
func TestAPikoReplyIsNotKeptWhereItDoesNotBelong(t *testing.T) {
	for _, c := range []struct {
		name string
		set  func(s *Store, id string)
		r    PikoKept
	}{
		{"another piko id", nil, PikoKept{To: "u1", Piko: "msg-9", Reply: reply("pwr-1", "x", "")}},
		{"a reply's id", nil, PikoKept{To: "a2", Piko: "msg-1", Reply: reply("pwr-1", "x", "")}},
		{"not a recovered id", nil, PikoKept{To: "u1", Piko: "msg-1", Reply: reply("pwc-1", "x", "")}},
		{"removed", func(s *Store, id string) { s.WithdrawUserTurn(id, "u1") }, PikoKept{To: "u1", Piko: "msg-1", Reply: reply("pwr-1", "x", "")}},
		{"edited", func(s *Store, id string) {
			s.mu.Lock()
			c := s.find(id)
			c.Messages = append(c.Messages, Message{ID: "u1e", Role: "user", Content: strp("one, edited")})
			c.ActiveBranchID = strp("u1e")
			s.mu.Unlock()
		}, PikoKept{To: "u1", Piko: "msg-1", Reply: reply("pwr-1", "x", "")}},
		{"unsent", func(s *Store, id string) {
			s.mu.Lock()
			s.find(id).Messages[0].Unsent = true
			s.mu.Unlock()
		}, PikoKept{To: "u1", Piko: "msg-1", Reply: reply("pwr-1", "x", "")}},
		{"another session", func(s *Store, id string) {
			s.UpdatePWCode(id, "s1", func(l *PWCodeLink) { l.Session = "s2" })
		}, PikoKept{To: "u1", Piko: "msg-1", Reply: reply("pwr-1", "x", "")}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, id := pikoChat(t)
			if c.set != nil {
				c.set(s, id)
			}
			before := thread(s.Get(id))
			if n := s.KeepPikoReplies(id, "s1", []PikoKept{c.r}); n != 0 {
				t.Errorf("kept %d", n)
			}
			if after := thread(s.Get(id)); after != before {
				t.Errorf("thread %s, was %s", after, before)
			}
		})
	}
}

// The reply the Studio followed takes the place of one kept from the
// history for the same message: a message has one reply.
func TestAFollowedReplyTakesTheKeptOnesPlace(t *testing.T) {
	s, id := pikoChat(t)
	s.KeepPikoReplies(id, "s1", []PikoKept{{To: "u1", Piko: "msg-1", Reply: reply("pwr-1", "first", "2026-12-01T10:01:00.000Z")}})
	s.RecordReply(id, Message{ID: "pwc-1", Role: "assistant", Content: strp("first, whole"), ParentID: strp("u1"), Timestamp: "2026-12-01T10:07:00.000Z"})
	c := s.Get(id)
	n := 0
	for _, m := range c.Messages {
		if m.Role == "assistant" && m.ParentID != nil && *m.ParentID == "u1" {
			n++
		}
	}
	if n != 1 || thread(c) != "[u1 pwc-1 u2 a2]" {
		t.Errorf("%d replies, thread %s", n, thread(c))
	}
}

// A chat lacks a reply while a message of the person's with piko's id has
// none, until its session is read for it as of its last message.
func TestLacksPikoReplyUntilRead(t *testing.T) {
	s, id := pikoChat(t)
	if !s.Get(id).LacksPikoReply() {
		t.Fatal("the reply in the middle is not missed")
	}
	s.MarkRepliesRead(id, "s1")
	if s.Get(id).LacksPikoReply() {
		t.Error("read, still lacking")
	}
	s.RecordUserTurn(id, "u3", "three", nil, "")
	s.mu.Lock()
	s.find(id).Messages[len(s.find(id).Messages)-1].PikoMessage = "msg-3"
	s.mu.Unlock()
	if !s.Get(id).LacksPikoReply() {
		t.Error("a new last message is not read again")
	}
}

// A turn's reply follows the messages steered into it: the message that
// began it lacks nothing.
func TestASteeredTurnLacksNoReply(t *testing.T) {
	s := New(t.TempDir(), t.TempDir(), Hooks{})
	c := s.CreateWith(nil, "", []Message{
		{ID: "u1", Role: "user", Content: strp("one"), PikoMessage: "msg-1"},
		{ID: "pwm-msg-2", Role: "user", Content: strp("two"), ParentID: strp("u1")},
		{ID: "a1", Role: "assistant", Content: strp("Done."), ParentID: strp("pwm-msg-2")},
	}, &PWCodeLink{Site: "local", Session: "s1"})
	if s.Get(c.ID).LacksPikoReply() {
		t.Error("a steered turn lacks a reply")
	}
	s.RecordUserTurn(c.ID, "u3", "three", strp("a1"), "")
	s.MarkPikoTurn(c.ID, "u3", PikoMark{Message: "msg-3"})
	s.RecordUserTurn(c.ID, "pwm-msg-4", "four", strp("u3"), "")
	if !s.Get(c.ID).LacksPikoReply() {
		t.Error("a steered turn with no reply lacks none")
	}
}
