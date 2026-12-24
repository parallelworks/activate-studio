package chat

import (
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
