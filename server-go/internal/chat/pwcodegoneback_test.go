package chat

import (
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/agentsites"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
)

// A chat told its session was gone, whose session pw code has again (its
// store put back, a daemon that came back with it), goes on in that same
// session at its next message, and is no longer said to have lost it.
func TestAChatWhoseSessionIsBackIsNoLongerSaidGone(t *testing.T) {
	f := &fakePW{script: helloTurn}
	m, base := pwModule(t, f, nil)
	c := m.Conv.Create(nil, "")
	said := "This chat's piko session is no longer on this computer. Send a message to go on in a new session, with this chat's earlier messages."
	m.Conv.SetPWCode(c.ID, &conversations.PWCodeLink{Site: agentsites.Local, Session: "s1", Workspace: t.TempDir(),
		CreatedAt: time.Now().Format(time.RFC3339Nano), Gone: said, Moved: true})
	post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1",
		"messages": []any{map[string]any{"role": "user", "content": "go on"}}})
	l := m.Conv.Get(c.ID).PWCode
	if l.Session != "s1" || len(f.created) != 0 {
		t.Fatalf("not the same session: %+v, %d made", l, len(f.created))
	}
	if l.Gone != "" || l.Moved {
		t.Fatalf("still said gone: %q moved=%v", l.Gone, l.Moved)
	}
}
