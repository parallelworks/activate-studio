package chat

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
)

// A message of a piko chat that did not reach piko, sent again from the
// session's view (its Retry there sends its words as the view sends a
// message), is named sent again: the chat reads back the copy alone, and
// the record keeps the one not sent, named.
func TestAMessageNotSentToPikoIsSentAgainFromTheSessionsView(t *testing.T) {
	f := &fakePW{}
	m, base := pwModule(t, f, nil)
	queues(f)
	c := m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Site: "local", Session: "s1", Workspace: "/w"})
	m.Conv.RecordUserTurn(c.ID, "f1", "fail-me alpha", nil, "")
	m.Conv.MarkUnsent(c.ID, "f1")
	say(t, base, directMachine, "bravo after it")
	answerTurn(f, "tn1", "Bravo.", "")
	until(t, "bravo's reply", func() bool { return !m.following(c.ID) })
	say(t, base, directMachine, "fail-me alpha")
	answerTurn(f, "tn2", "Alpha.", "")
	until(t, "the reply", func() bool { return !m.following(c.ID) })
	if got := lastSent(f); got != "fail-me alpha" {
		t.Fatalf("piko was sent %q", got)
	}
	for name, l := range map[string][]conversations.Message{"read": m.Conv.WithUnanswered(m.Conv.Get(c.ID)).Messages, "record": m.Conv.Get(c.ID).Messages} {
		n, f1 := 0, false
		for _, mm := range l {
			if mm.Role == "user" && mm.Text() == "fail-me alpha" {
				n++
				f1 = f1 || mm.ID == "f1" && mm.Unsent && mm.SentAgainAs != ""
			}
		}
		if want := map[string]int{"read": 1, "record": 2}[name]; n != want || f1 != (name == "record") {
			t.Errorf("the chat's %s holds it %d times, the one not sent named sent again: %v", name, n, f1)
		}
	}
}

// One with files is sent again through the chat's stream, as the session
// view's Retry sends it: its words and its files reach piko in one
// message, at the end of the chat, and the one not sent is named sent
// again: the chat reads back the copy alone.
func TestAMessageWithFilesNotSentToPikoIsSentAgainThroughTheStream(t *testing.T) {
	f := &fakePW{script: helloTurn}
	m, base := pwModule(t, f, nil)
	notes := attach(t, m, "notes.txt", []byte("the budget is in notes"))
	c := m.Conv.Create(nil, "")
	post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1",
		"messages": []any{map[string]any{"role": "user", "content": "hello"}}})
	until(t, "the first reply", func() bool { return !m.following(c.ID) })
	last := lastReplyID(t, m, c.ID)
	m.Conv.RecordUserTurnWith(c.ID, "f1", "fail-me alpha", &last, "", json.RawMessage(`[{"id":"`+notes+`","filename":"notes.txt"}]`))
	m.Conv.MarkUnsent(c.ID, "f1")
	sse := post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "r1", "parentMessageId": "f1", "opensSession": true,
		"messages": []any{map[string]any{"role": "user", "content": "fail-me alpha", "attachment_ids": []string{notes}}}})
	if !strings.Contains(sse, "event: done") {
		t.Fatalf("the turn was not run here:\n%s", sse)
	}
	until(t, "the reply", func() bool { return !m.following(c.ID) })
	if n := len(f.messages); n != 2 || !strings.HasPrefix(f.messages[1], "fail-me alpha") ||
		!strings.Contains(f.messages[1], "[Attached file: notes.txt; stored in the knowledge base at uploads/chat/notes.txt]") {
		t.Fatalf("piko was sent %q", f.messages)
	}
	if c := m.Conv.Get(c.ID); !slices.ContainsFunc(c.Messages, func(x conversations.Message) bool { return x.ID == "f1" && x.SentAgainAs == "r1" }) {
		t.Errorf("the record does not name the one not sent sent again: %+v", c.Messages)
	}
	read := m.Conv.WithUnanswered(m.Conv.Get(c.ID))
	var again *conversations.Message
	for i, mm := range read.Messages {
		switch mm.ID {
		case "f1":
			t.Errorf("the one not sent reads back: %+v", mm)
		case "r1":
			again = &read.Messages[i]
		}
	}
	if again == nil || again.Unsent || !strings.Contains(string(again.Attachments), notes) {
		t.Fatalf("the copy sent: %+v", again)
	}
}
