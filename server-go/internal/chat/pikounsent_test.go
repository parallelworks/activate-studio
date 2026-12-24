package chat

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
)

// A message of a piko chat that did not reach piko, sent again from the
// session's view (its Retry there sends its words as the view sends a
// message), is named sent again: it reads back as not sent, with no error
// and no Retry, and the view no longer offers it.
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
	read := m.Conv.WithUnanswered(m.Conv.Get(c.ID))
	n := 0
	for _, mm := range read.Messages {
		if mm.Role != "user" || mm.Text() != "fail-me alpha" {
			continue
		}
		n++
		if mm.ID == "f1" && (!mm.NotSent || mm.Error != "" || mm.SentAgainAs == "") {
			t.Errorf("the one not sent reads back: notSent %v, error %q, sent again as %q", mm.NotSent, mm.Error, mm.SentAgainAs)
		}
	}
	if n != 2 {
		t.Fatalf("the chat holds it %d times", n)
	}
}

// One with files is sent again through the chat's stream, as the session
// view's Retry sends it: its words and its files reach piko in one
// message, at the end of the chat, and the one not sent is named sent
// again, so it reads back as history.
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
	read := m.Conv.WithUnanswered(m.Conv.Get(c.ID))
	var again *conversations.Message
	for i, mm := range read.Messages {
		switch mm.ID {
		case "f1":
			if mm.SentAgainAs != "r1" || !mm.NotSent || mm.Error != "" {
				t.Errorf("the one not sent reads back: sent again as %q, notSent %v, error %q", mm.SentAgainAs, mm.NotSent, mm.Error)
			}
		case "r1":
			again = &read.Messages[i]
		}
	}
	if again == nil || again.Unsent || !strings.Contains(string(again.Attachments), notes) {
		t.Fatalf("the copy sent: %+v", again)
	}
}
