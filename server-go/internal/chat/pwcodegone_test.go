package chat

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/agentsites"
	"github.com/parallelworks/activate-studio/server-go/internal/cloudhome"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// A chat whose pw code session is no longer in pw code's store (a cloud
// cluster destroyed and started again, say) is told so in one line, and
// goes on in a new session: in its folder where that is still there, in
// the person's own where it is gone; a folder they chose that is gone is
// said, and not made again.
func TestAChatWhoseSessionIsGoneIsToldSo(t *testing.T) {
	f := &fakePW{script: helloTurn}
	m, base := pwModule(t, f, nil)
	say := func(id string) string {
		t.Helper()
		return post(t, base, map[string]any{"conversationId": id, "userMessageId": "u" + time.Now().Format("150405.000000000"),
			"messages": []any{map[string]any{"role": "user", "content": "What is the budget?"}}})
	}
	link := func(id, ws string, picked bool) {
		m.Conv.SetPWCode(id, &conversations.PWCodeLink{Site: agentsites.Local, Session: "gone-1", Workspace: ws, Picked: picked,
			CreatedAt: time.Now().Format(time.RFC3339Nano)})
	}

	// The folder is still there: the new session works in it.
	here := t.TempDir()
	c := m.Conv.Create(nil, "")
	link(c.ID, here, false)
	out := say(c.ID)
	if want := "This chat's pw code session is no longer on this computer. A new session started in " + here + ", with this chat's earlier messages."; !strings.Contains(out, want) {
		t.Fatalf("folder there: %.600s", out)
	}
	if got := m.Conv.Get(c.ID).PWCode; got.Session != "s1" || got.Workspace != here {
		t.Fatalf("link: %+v", got)
	}

	// Its folder is gone too: the person's own is made again.
	gone := filepath.Join(t.TempDir(), "studio-chat")
	c2 := m.Conv.Create(nil, "")
	link(c2.ID, gone, false)
	out = say(c2.ID)
	if !strings.Contains(out, "This chat's pw code session is no longer on this computer, and its folder "+gone+" is gone. A new session started in ") {
		t.Fatalf("folder gone: %.600s", out)
	}
	if ws := m.Conv.Get(c2.ID).PWCode.Workspace; ws == gone || !strings.HasSuffix(ws, "studio-chat") {
		t.Fatalf("made again in %q", ws)
	} else if _, err := os.Stat(ws); err != nil {
		t.Fatal(err)
	}

	// A folder the person chose that is gone is said, and nothing starts.
	c3 := m.Conv.Create(nil, "")
	link(c3.ID, gone, true)
	before := len(f.created)
	out = say(c3.ID)
	if !strings.Contains(out, "and its folder "+gone+" is gone. Start a new chat to work in another folder.") || len(f.created) != before {
		t.Fatalf("picked folder gone: %.600s", out)
	}
	if _, err := os.Stat(gone); err == nil {
		t.Fatal("a folder the person chose was made again")
	}
}

// The sessions the Studio opened for a person's chats on its cluster that
// the cluster's pw code no longer lists are found in the Code page's
// listing, once the cluster is connected, with one line for them; other
// people's chats, and a cluster not connected, are not.
func TestTheCodePageFindsSessionsTheClusterNoLongerHas(t *testing.T) {
	m := signInStudio(t, &fakePW{script: helloTurn})
	prev := m.A.Providers.CloudWhere
	m.A.Providers.CloudWhere = func(_ context.Context, site, key string) *cloudhome.Where {
		return &cloudhome.Where{Cluster: "testcluster", Cloud: true, Home: "/home/cy"}
	}
	t.Cleanup(func() { m.A.Providers.CloudWhere = prev })
	mk := func(owner, session string) {
		c := m.Conv.CreateWith(nil, owner, nil, nil)
		m.Conv.SetPWCode(c.ID, &conversations.PWCodeLink{Site: "testcluster", Session: session, Workspace: "/home/" + owner + "/studio-chat"})
	}
	mk("cy", "kept")
	mk("cy", "lost-1")
	mk("cy", "lost-2")
	mk("bob", "bobs")
	r := as("cy", "GET", "/api/code-page/sessions", "")
	machines := func(status string) []any {
		return []any{map[string]any{"id": "m1", "name": "testcluster", "status": status, "studioHome": true}}
	}
	rows := []any{map[string]any{"id": "kept", "machineId": "m1"}}
	toAny := func(v []any) []any {
		b, _ := json.Marshal(v)
		out, _ := jsonv.Decode(b)
		return jsonv.Arr(out)
	}

	m.pageMissing(r, toAny(machines("disconnected")), toAny(rows))
	if got := m.missingNow(r); got != nil {
		t.Fatalf("a cluster not connected: %v", got)
	}
	m.pageMissing(r, toAny(machines("connected")), toAny(rows))
	got, _ := jsonv.Marshal(m.missingNow(r))
	for _, want := range []string{`"line":"2 pw code sessions this Studio opened are no longer on testcluster. testcluster is a cloud cluster: home there, where pw code keeps its sessions, is on its own disks and can be lost when its nodes are replaced, as for maintenance, and when the cluster is destroyed."`,
		`"session":"lost-1"`, `"session":"lost-2"`, `"sessionLine":"This pw code session is no longer on testcluster.`} {
		if !strings.Contains(string(got), want) {
			t.Errorf("missing %s in %s", want, got)
		}
	}
	if strings.Contains(string(got), "bobs") || strings.Contains(string(got), `"kept"`) {
		t.Errorf("another person's, or one still there: %s", got)
	}
	// They are back: nothing is said.
	m.pageMissing(r, toAny(machines("connected")), toAny(append(rows, map[string]any{"id": "lost-1", "machineId": "m1"}, map[string]any{"id": "lost-2", "machineId": "m1"})))
	if got := m.missingNow(r); got != nil {
		t.Fatalf("all there: %v", got)
	}
}

// A chat's view that finds its session gone is told so in one line, and
// the chat shows its own thread (Gone on its link) until its next message
// starts a new session.
func TestAChatsViewFindsItsSessionGone(t *testing.T) {
	f := &fakePW{script: helloTurn}
	m, base := pwModule(t, f, nil)
	here := t.TempDir()
	c := m.Conv.Create(nil, "")
	m.Conv.SetPWCode(c.ID, &conversations.PWCodeLink{Site: agentsites.Local, Session: "gone-1", Workspace: here,
		CreatedAt: time.Now().Format(time.RFC3339Nano)})
	code, out, h := send(t, http.MethodGet, base+"/api/code/machines/"+directMachine+"/sessions/gone-1", "")
	want := "This chat's pw code session is no longer on this computer. Send a message to go on in a new session, with this chat's earlier messages."
	if code != 409 || out["detail"] != want || h.Get("X-Studio-Chat-Moved") != c.ID {
		t.Fatalf("view: %d %v %q", code, out, h.Get("X-Studio-Chat-Moved"))
	}
	if g := m.Conv.Get(c.ID).PWCode.Gone; g != want {
		t.Fatalf("kept: %q", g)
	}
	post(t, base, map[string]any{"conversationId": c.ID, "userMessageId": "u1",
		"messages": []any{map[string]any{"role": "user", "content": "go on"}}})
	if l := m.Conv.Get(c.ID).PWCode; l.Session != "s1" || l.Gone != "" {
		t.Fatalf("after the next message: %+v", l)
	}
}

// A chat whose session is still in the computer's pw code, which the Studio
// does not use, goes on in the Studio's own. That is said as a move, the
// same by its view and by its next message, and names the folder only where
// it is another one. A session that is lost is never said so.
func TestAChatMovedToTheStudiosOwnPWCode(t *testing.T) {
	was := leftBehind
	t.Cleanup(func() { leftBehind = was })
	leftBehind = func(_ *pwTarget, l *conversations.PWCodeLink) bool { return l.Session == "theirs" }
	const moved = "This chat now continues in the Studio's own pw code, since pw code in your terminal may be on another ACTIVATE platform. Earlier messages came along."
	f := &fakePW{script: helloTurn}
	m, base := pwModule(t, f, nil)
	here := t.TempDir()
	chat := func(l conversations.PWCodeLink) string {
		c := m.Conv.Create(nil, "")
		l.Site, l.CreatedAt = agentsites.Local, time.Now().Format(time.RFC3339Nano)
		m.Conv.SetPWCode(c.ID, &l)
		return c.ID
	}
	drop := func(id string) {
		m.Conv.Delete(map[string]bool{id: true}, func(*conversations.Conversation) bool { return true })
	}
	view := func(session string) any {
		code, out, _ := send(t, http.MethodGet, base+"/api/code/machines/"+directMachine+"/sessions/"+session, "")
		if code != 409 {
			t.Errorf("view of %s: %d", session, code)
		}
		return out["detail"]
	}
	say := func(id string) string {
		return post(t, base, map[string]any{"conversationId": id, "userMessageId": "u1",
			"messages": []any{map[string]any{"role": "user", "content": "go on"}}})
	}
	c := chat(conversations.PWCodeLink{Session: "theirs", Workspace: here})
	if got := view("theirs"); got != moved {
		t.Errorf("view: %v", got)
	}
	if l := m.Conv.Get(c).PWCode; l.Gone != moved || !l.Moved {
		t.Errorf("kept: %+v", l)
	}
	if sse := say(c); !strings.Contains(sse, `"gone":"`+moved+`","moved":true`) {
		t.Errorf("message: %s", sse)
	}
	if l := m.Conv.Get(c).PWCode; l.Session != "s1" || l.Workspace != here || l.Gone != "" || l.Moved {
		t.Errorf("after the message: %+v", l)
	}
	drop(c)

	// A continued chat has no session of the Studio's to go on in, and one
	// whose chosen folder is gone has nowhere to: neither moves.
	c = chat(conversations.PWCodeLink{Session: "theirs", Workspace: here, Continued: true})
	if got, _ := view("theirs").(string); !strings.HasSuffix(got, "Start a new chat to go on.") || m.Conv.Get(c).PWCode.Moved {
		t.Errorf("continued: %s", got)
	}
	drop(c)
	c = chat(conversations.PWCodeLink{Session: "theirs", Workspace: here + "/none", Picked: true})
	if got, _ := view("theirs").(string); !strings.HasSuffix(got, "Start a new chat to work in another folder.") || m.Conv.Get(c).PWCode.Moved {
		t.Errorf("no folder: %s", got)
	}

	// One whose session is lost is told so, not that it moved.
	c = chat(conversations.PWCodeLink{Session: "lost", Workspace: here})
	if got, _ := view("lost").(string); !strings.Contains(got, "is no longer on this computer") || m.Conv.Get(c).PWCode.Moved {
		t.Errorf("lost: %s", got)
	}
	if sse := say(c); !strings.Contains(sse, "is no longer on this computer. A new session started in "+here) || !strings.Contains(sse, `"moved":false`) {
		t.Errorf("lost, message: %s", sse)
	}

	if got := movedLine("/home/me/studio-chat"); !strings.HasPrefix(got, "This chat now continues in the Studio's own pw code, in /home/me/studio-chat, since ") {
		t.Errorf("another folder: %s", got)
	}
}
