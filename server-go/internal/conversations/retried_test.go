package conversations

import (
	"encoding/json"
	"strings"
	"testing"
)

// RetriedAs names the copy on the message its Retry sent again, and on no
// other: not on one whose words or attachments differ, not on one a reply
// with words answers, not where the copy is not in the chat, and not over
// a copy named already.
func TestRetriedAsNamesTheCopyOnTheMessageRetriedOnly(t *testing.T) {
	file := json.RawMessage(`[{"id":"f1"}]`)
	for _, tc := range []struct {
		name  string
		setup func(s *Store)
		as    string
		want  string
	}{
		{"the message retried", func(s *Store) { s.RecordUserTurn("c1", "u4", "alpha", nil, "cy") }, "u4", "u4"},
		{"other words", func(s *Store) { s.RecordUserTurn("c1", "u4", "alpha edited", nil, "cy") }, "u4", ""},
		{"other attachments", func(s *Store) { s.RecordUserTurnWith("c1", "u4", "alpha", nil, "cy", file) }, "u4", ""},
		{"no such copy", func(s *Store) {}, "u9", ""},
		{"answered", func(s *Store) {
			p := "u2"
			s.RecordAssistantTurn("c1", Message{ID: "r2", Role: "assistant", Content: strp("alpha answered"), ParentID: &p})
			s.RecordUserTurn("c1", "u4", "alpha", nil, "cy")
		}, "u4", ""},
		{"answered by its steps", func(s *Store) {
			p := "u2"
			s.RecordAssistantTurn("c1", Message{ID: "r2", Role: "assistant", ParentID: &p, Parts: []Part{{Kind: "tool_call", ID: "t1", Name: "kb_write", Status: "done"}}})
			s.RecordUserTurn("c1", "u4", "alpha", nil, "cy")
		}, "u4", ""},
		{"named already", func(s *Store) {
			s.RecordUserTurn("c1", "u4", "alpha", nil, "cy")
			s.RetriedAs("c1", "u2", "u4")
			s.RecordUserTurn("c1", "u5", "alpha", nil, "cy")
		}, "u5", "u4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			s := New(dir, dir, Hooks{})
			s.RecordUserTurn("c1", "u1", "hello", nil, "cy")
			s.RecordUserTurn("c1", "u2", "alpha", nil, "cy")
			s.RecordUserTurn("c1", "u3", "bravo", nil, "cy")
			tc.setup(s)
			s.RetriedAs("c1", "u2", tc.as)
			for _, m := range New(dir, dir, Hooks{}).Get("c1").Messages {
				if m.ID == "u2" && (m.SentAgainAs != tc.want || m.Unsent != (tc.want != "")) {
					t.Errorf("u2: sent again as %q, unsent %v; want %q", m.SentAgainAs, m.Unsent, tc.want)
				}
				if m.ID != "u2" && m.SentAgainAs != "" {
					t.Errorf("%s named %q", m.ID, m.SentAgainAs)
				}
			}
		})
	}
}

// The chats' list counts the messages the chat shows: not one sent again
// whose copy the chat holds.
func TestTheCountLeavesOutAMessageSentAgain(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, dir, Hooks{})
	s.RecordUserTurn("c1", "u1", "alpha", nil, "cy")
	s.RecordUserTurn("c1", "u2", "bravo", nil, "cy")
	s.RecordUserTurn("c1", "u3", "alpha", nil, "cy")
	s.RetriedAs("c1", "u1", "u3")
	if n := string(Summary(s.Get("c1"), true).Get("messageCount")); n != "2" {
		t.Errorf("counted %s", n)
	}
}

// A message whose failed reply ran a tool keeps its place and its steps
// after its Retry at the end: the chat shows that the tool ran, and the
// message has no error left; the copy follows at the end.
func TestARetryKeepsAMessageAndTheStepsItsFailedReplyTook(t *testing.T) {
	dir := t.TempDir()
	s := New(dir, dir, Hooks{})
	s.RecordUserTurn("c1", "u1", "write the note", nil, "cy")
	s.RecordAssistantTurn("c1", Message{ID: "r1", Role: "assistant", ParentID: strp("u1"), Parts: []Part{{Kind: "tool_call", ID: "t1", Name: "kb_write", Status: "done"}}})
	s.RecordUserTurn("c1", "u2", "bravo", strp("r1"), "cy")
	s.RecordUserTurn("c1", "u3", "write the note", strp("u2"), "cy")
	s.RetriedAs("c1", "u1", "u3")
	var got []string
	for _, m := range s.WithUnanswered(s.Get("c1")).Messages {
		got = append(got, m.ID)
		if m.ID == "u1" && (m.Error != "" || m.Unsent || m.SentAgainAs != "") {
			t.Errorf("u1: error %q, unsent %v, sent again as %q", m.Error, m.Unsent, m.SentAgainAs)
		}
	}
	if want := "u1 r1 u2 u3"; strings.Join(got, " ") != want {
		t.Errorf("read back: %v, want %s", got, want)
	}
}
