//go:build !windows

package chat

import (
	"context"
	"net/http"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// closedMidReply is the bed's chat as the Studio leaves it when its window
// closes while piko writes the reply to text: the message, marked with
// piko's id for it, and no reply. piko finishes the turn alone.
func (b *standBed) closedMidReply(t *testing.T, text string) string {
	t.Helper()
	c := b.m.Conv.Get(b.conv)
	var parent *string
	if n := len(c.Messages); n > 0 {
		parent = sp(c.Messages[n-1].ID)
		if c.ActiveBranchID != nil {
			parent = sp(*c.ActiveBranchID)
		}
	}
	b.direct(t, http.MethodPost, "/messages", map[string]any{"text": text})
	until(t, "the turn to end", func() bool { return b.status(t) == "idle" })
	piko := ""
	for _, x := range b.history(t) {
		if o := jsonv.Obj(x); jsonv.String(jsonv.Path(o, "kind")) == "user" && jsonv.String(jsonv.Path(o, "text")) == text {
			piko = jsonv.String(jsonv.Path(o, "messageId"))
		}
	}
	if piko == "" {
		t.Fatalf("%q is not in the session", text)
	}
	id := "pwu-" + piko
	b.m.Conv.RecordUserTurn(b.conv, id, text, parent, "")
	b.m.Conv.MarkPikoTurn(b.conv, id, conversations.PikoMark{Message: piko})
	return id
}

// Closed as piko wrote, then opened; closed again as it wrote, then opened
// and sent to: each reply piko finished alone is in the chat once, in its
// place, and the reply the Studio followed after them too.
func TestRepliesPikoFinishedAloneAreKeptInOrder(t *testing.T) {
	b := newStandBed(t)
	b.closedMidReply(t, "take 1s alpha one")
	b.restart()
	b.opened(t)
	b.opened(t)
	want := "take 1s alpha one | Answer to: take 1s alpha one"
	if got, beside := thread(b.m, b.conv); got != want || beside != 0 {
		t.Fatalf("opened: %q (%d beside it), want %q", got, beside, want)
	}
	b.closedMidReply(t, "take 1s bravo two")
	b.restart()
	b.opened(t)
	b.view(t, http.MethodPost, "/messages", map[string]any{"text": "charlie three"})
	b.ended(t)
	b.opened(t)
	want += " | take 1s bravo two | Answer to: take 1s bravo two | charlie three | Answer to: charlie three"
	if got, beside := thread(b.m, b.conv); got != want || beside != 0 {
		t.Fatalf("sent to: %q (%d beside it), want %q", got, beside, want)
	}
}

// Closed as piko wrote, the server started again and the chat sent to
// before it is opened: the turn's end keeps the reply before its own.
func TestAReplyPikoFinishedAloneIsKeptAsTheChatIsSentTo(t *testing.T) {
	b := newStandBed(t)
	b.closedMidReply(t, "take 1s alpha one")
	b.restart()
	b.view(t, http.MethodPost, "/messages", map[string]any{"text": "bravo two"})
	b.ended(t)
	want := "take 1s alpha one | Answer to: take 1s alpha one | bravo two | Answer to: bravo two"
	if got, beside := thread(b.m, b.conv); got != want || beside != 0 {
		t.Fatalf("chat: %q (%d beside it), want %q", got, beside, want)
	}
}

// The same as the server starts, after a crash: the chat has the reply
// before it is opened, and opening it keeps nothing twice.
func TestAReplyPikoFinishedAloneIsKeptAsTheServerStarts(t *testing.T) {
	b := newStandBed(t)
	b.closedMidReply(t, "take 1s alpha one")
	b.restart()
	b.m.catchUpAtStart(context.Background())
	want := "take 1s alpha one | Answer to: take 1s alpha one"
	if got, beside := thread(b.m, b.conv); got != want || beside != 0 {
		t.Fatalf("started: %q (%d beside it), want %q", got, beside, want)
	}
	b.restart()
	b.opened(t)
	if got, beside := thread(b.m, b.conv); got != want || beside != 0 {
		t.Fatalf("opened: %q (%d beside it), want %q", got, beside, want)
	}
}

// An edited message's turn piko took back is not brought back, nor its
// reply kept.
func TestAnEditedMessageIsNotBroughtBack(t *testing.T) {
	b := newStandBed(t)
	id := b.closedMidReply(t, "take 1s alpha one")
	// Edited: the chat's thread goes on from a message in its place.
	b.m.Conv.RecordUserTurn(b.conv, "pwu-edited", "alpha, edited", nil, "")
	b.restart()
	b.opened(t)
	for _, x := range b.m.Conv.Get(b.conv).Messages {
		if x.Role == "assistant" && x.ParentID != nil && *x.ParentID == id {
			t.Fatalf("the edited message's reply kept: %+v", x)
		}
	}
	if got, _ := thread(b.m, b.conv); got != "alpha, edited" {
		t.Errorf("thread %q", got)
	}
}
