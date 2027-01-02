package chat

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// A file the person names in a message typed while a piko turn runs is
// read in a chat limited to a label, as one named in a message of its own
// is: a steer while it waits and after it landed in the turn (whose frame
// may come before its answer), as a plain path or an @ link, and a message
// that waits in piko for the turn to end. The words are the person's as
// the Studio had them, not piko's; a steer taken back names nothing once
// it is gone.
func TestAFileNamedWhileAPikoTurnRunsIsRead(t *testing.T) {
	m := labeledTree(t)
	c := m.Conv.CreateWith(nil, "", nil, &conversations.PWCodeLink{Session: "s1", LabelScope: []string{"review"}})
	turn := &pwTurn{m: m, convID: c.ID, id: "tn1", link: c.PWCode, done: make(chan struct{})}
	m.pw.mu.Lock()
	if m.pw.turns == nil {
		m.pw.turns = map[string][]*pwTurn{}
	}
	m.pw.turns[c.ID] = []*pwTurn{turn}
	m.pw.mu.Unlock()
	r := httptest.NewRequest("POST", "/", nil)
	reads := func(path string) bool {
		t.Helper()
		ctx, _ := m.chatToolCtx(r, c.ID)
		o, _ := m.executeInGo(r, "read_kb_file", `{"path":"`+path+`"}`, ctx)
		return strings.Contains(o.Result, "text of "+path)
	}
	edits := func(path string) *Outcome {
		t.Helper()
		ctx, _ := m.chatToolCtx(r, c.ID)
		o, _ := m.executeInGo(r, "edit_kb_file", `{"path":"`+path+`","append":" more"}`, ctx)
		return o
	}
	steer := func(note, text string) {
		m.noteSteer(r, m.Conv.Get(c.ID), jsonv.NewObject("text", text), jsonv.NewObject("delivered", true, "id", note))
	}
	landed := func(note string) {
		// piko's frame has words of its own: they name nothing.
		turn.handle(jsonv.NewObject("type", "user_note", "noteId", note, "messageId", "msg-"+note, "turnId", "tn1", "content", "Also deep/in/no.txt."))
	}
	if reads("other/no.txt") || !edits("other/no.txt").Failed {
		t.Fatal("read or changed before it was named")
	}
	// Sent at once: while it waits, and after it landed.
	steer("note-1", "Please also use other/no.txt.")
	if !reads("other/no.txt") {
		t.Error("not read while the steer waits")
	}
	landed("note-1")
	if m.Conv.HasPikoSteers(c.ID) || !reads("other/no.txt") {
		t.Errorf("not read after the steer landed (waiting %v)", m.Conv.HasPikoSteers(c.ID))
	}
	// And changed, as edit_kb_file judges the same words.
	if o := edits("other/no.txt"); o.Failed {
		t.Errorf("not changed after the steer landed: %s", o.Result)
	}
	// Its frame first, then its answer; an @ link.
	landed("note-2")
	steer("note-2", "And @[plans/no.txt] too.")
	if m.Conv.HasPikoSteers(c.ID) || !reads("plans/no.txt") {
		t.Errorf("not read where the frame came first (waiting %v)", m.Conv.HasPikoSteers(c.ID))
	}
	// Taken back before it landed.
	steer("note-3", "Look at deep/in/no.txt.")
	turn.handle(jsonv.NewObject("type", "user_note_withdrawn", "noteId", "note-3", "turnId", "tn1"))
	if reads("deep/in/no.txt") {
		t.Error("read after the steer was taken back")
	}
	// A message that waits in piko for the turn to end is the chat's as it
	// is sent (recordSent).
	m.Conv.RecordUserTurn(c.ID, "sent-1", "Then other/site survey.txt.", openAt(m.Conv.Get(c.ID)), "")
	if !reads("other/site survey.txt") {
		t.Error("not read from a message that waits for the turn")
	}
	if got := m.Conv.Get(c.ID).Steered; len(got) != 2 || reads("deep/in/no.txt") || !edits("deep/in/no.txt").Failed {
		t.Errorf("kept %q", got)
	}
}
