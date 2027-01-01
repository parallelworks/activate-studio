package chat

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/agentsites"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// A session made to take over a chat (its own gone) gets the chat's earlier
// turns with its first message, and pw code would name it after them. It is
// named as its chat instead: a chat with a title keeps it, and one without
// is named after the person's own words, never the handover's.
func TestASessionThatTakesOverAChatDoesNotRenameIt(t *testing.T) {
	handover := "Earlier in this conversation, before you joined it"
	for _, c := range []struct {
		name  string
		title *string
		// named: the title came from the first session's name.
		named bool
		want  string
	}{
		{"its first message", sp("What is the budget?"), false, "What is the budget?"},
		{"its session's name", sp("Budget talk"), true, "Budget talk"},
		{"none", nil, false, "go on"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &fakePW{script: helloTurn}
			x := (&renames{}).on(f)
			m, base := pwModule(t, f, nil)
			chat := m.Conv.Create(c.title, "")
			post(t, base, map[string]any{"conversationId": chat.ID, "userMessageId": "u1",
				"messages": []any{map[string]any{"role": "user", "content": "What is the budget?"}}})
			if c.named {
				m.sessionNamed(m.Conv.Get(chat.ID), jsonv.NewObject("autoName", "Budget talk"))
			}
			if c.title == nil {
				m.Conv.SetTitle(chat.ID, "")
			}
			time.Sleep(100 * time.Millisecond)
			x.mu.Lock()
			x.names = nil
			x.mu.Unlock()
			// Its session gone: the next message starts one that takes over.
			m.Conv.SetPWCode(chat.ID, &conversations.PWCodeLink{Site: agentsites.Local, Session: "gone-1", Workspace: t.TempDir(),
				CreatedAt: time.Now().Format(time.RFC3339Nano)})
			made := len(f.created)
			post(t, base, map[string]any{"conversationId": chat.ID, "userMessageId": "u2",
				"messages": []any{map[string]any{"role": "user", "content": "go on"}}})
			if len(f.created) != made+1 || !strings.Contains(strings.Join(f.messages, "\n"), handover) {
				t.Fatalf("no session took over: %d made, messages %q", len(f.created)-made, f.messages)
			}
			time.Sleep(300 * time.Millisecond)
			// The new session as pw code then lists it: the name given from
			// here, else its own, after the handover.
			row := jsonv.NewObject("autoName", handover+": User: What is the budget?")
			if n := x.got(); n != "" {
				row.Set("name", n[strings.LastIndex(n, "|")+1:])
			}
			m.sessionNamed(m.Conv.Get(chat.ID), row)
			if got := titleOf(m, chat.ID); got != c.want {
				t.Fatalf("title %q, want %q (session named %q)", got, c.want, x.got())
			}
		})
	}
}

// The same where a command opened the session that took over, and the
// chat's earlier turns go with the first message from its view.
func TestASessionThatTakesOverFromItsViewDoesNotRenameTheChat(t *testing.T) {
	f := &fakePW{script: helloTurn}
	x := (&renames{}).on(f)
	m, base := pwModule(t, f, nil)
	chat := m.Conv.Create(sp("What is the budget?"), "")
	post(t, base, map[string]any{"conversationId": chat.ID, "userMessageId": "u1",
		"messages": []any{map[string]any{"role": "user", "content": "What is the budget?"}}})
	c := m.Conv.Get(chat.ID)
	upto := c.Messages[len(c.Messages)-1].ID
	time.Sleep(100 * time.Millisecond)
	x.mu.Lock()
	x.names = nil
	x.mu.Unlock()
	m.Conv.SetPWCode(chat.ID, &conversations.PWCodeLink{Site: agentsites.Local, Session: "s1", Workspace: t.TempDir(),
		CreatedAt: time.Now().Format(time.RFC3339Nano), Owed: &conversations.PWCodeOwed{Upto: upto}})
	code, out, _ := send(t, http.MethodPost, base+"/api/code/machines/"+directMachine+"/sessions/s1/messages", `{"text":"go on"}`)
	if code != 200 || !strings.Contains(strings.Join(f.messages, "\n"), "Earlier in this conversation") {
		t.Fatalf("%d %v %q", code, out, f.messages)
	}
	waitFor(t, func() bool { return x.got() == "What is the budget?" })
}
