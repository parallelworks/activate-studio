package conversations

import (
	"encoding/json"
	"strings"
	"testing"
)

// RetriedAs names the copy on the message its Retry sent again, and on no
// other: not on one whose words or attachments differ, not on one a reply
// answers (with words, or with steps), and not where the copy is not in
// the chat. Where the message names a copy already, the copy is the one
// retried (a copy's own Retry names the first message): it names the new
// one, unless a reply answers it.
func TestRetriedAsNamesTheCopyOnTheMessageRetriedOnly(t *testing.T) {
	file := json.RawMessage(`[{"id":"f1"}]`)
	for _, tc := range []struct {
		name  string
		setup func(s *Store)
		as    string
		want  map[string]string
	}{
		{"the message retried", func(s *Store) { s.RecordUserTurn("c1", "u4", "alpha", nil, "cy") }, "u4", map[string]string{"u2": "u4"}},
		{"other words", func(s *Store) { s.RecordUserTurn("c1", "u4", "alpha edited", nil, "cy") }, "u4", nil},
		{"other attachments", func(s *Store) { s.RecordUserTurnWith("c1", "u4", "alpha", nil, "cy", file) }, "u4", nil},
		{"no such copy", func(s *Store) {}, "u9", nil},
		{"answered", func(s *Store) {
			s.RecordAssistantTurn("c1", Message{ID: "r2", Role: "assistant", Content: strp("alpha answered"), ParentID: strp("u2")})
			s.RecordUserTurn("c1", "u4", "alpha", nil, "cy")
		}, "u4", nil},
		{"answered by its steps", func(s *Store) {
			s.RecordAssistantTurn("c1", Message{ID: "r2", Role: "assistant", ParentID: strp("u2"), Parts: []Part{{Kind: "tool_call", ID: "t1", Name: "kb_write", Status: "done"}}})
			s.RecordUserTurn("c1", "u4", "alpha", nil, "cy")
		}, "u4", nil},
		{"named already: its copy is retried", func(s *Store) {
			s.RecordUserTurn("c1", "u4", "alpha", nil, "cy")
			s.RetriedAs("c1", "u2", "u4")
			s.RecordUserTurn("c1", "u5", "alpha", nil, "cy")
		}, "u5", map[string]string{"u2": "u4", "u4": "u5"}},
		{"named already, its copy answered", func(s *Store) {
			s.RecordUserTurn("c1", "u4", "alpha", nil, "cy")
			s.RetriedAs("c1", "u2", "u4")
			s.RecordAssistantTurn("c1", Message{ID: "r4", Role: "assistant", Content: strp("alpha answered"), ParentID: strp("u4")})
			s.RecordUserTurn("c1", "u5", "alpha", nil, "cy")
		}, "u5", map[string]string{"u2": "u4"}},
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
				if m.Role != "user" {
					continue
				}
				if want := tc.want[m.ID]; m.SentAgainAs != want || m.Unsent != (want != "") {
					t.Errorf("%s: sent again as %q, unsent %v; want %q", m.ID, m.SentAgainAs, m.Unsent, want)
				}
			}
		})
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
