package notices

import (
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/chat"
)

// recoveredOf is chat id's last reply kept from its session's history
// after its turn ended, written at when.
func recoveredOf(id, reply string, when time.Time) chat.ChatState {
	c := chatOf(id, "pwr-"+reply, when)
	c.Reply.Recovered = true
	return c
}

// A reply kept from a session's history after its turn ended may be an
// old one the person saw in piko's own view: it is news only where they
// looked at the chat before it came. With no look noted (a chat not opened
// since this version, on the first start or any later one), it is not,
// and the chat keeps its time.
func TestARecoveredReplyWithNoLookIsNoNews(t *testing.T) {
	s := newStudio(t, false)
	p := &person{chats: []chat.ChatState{chatOf("c1", "r1", at(-60))}}
	s.people[""] = p
	s.read("")
	s.now = at(10)
	p.chats[0] = recoveredOf("c1", "r2", at(5))
	a := s.read("")
	if len(a.Items) != 0 || a.Chats["c1"].Unread != "" {
		t.Fatalf("no look: %s %+v", ids(a), a.Chats)
	}
	s.start()
	if a := s.read(""); len(a.Items) != 0 {
		t.Errorf("after a restart: %s", ids(a))
	}
}

// Closed as piko wrote, after a look: the reply kept later came after the
// look, so it is news once, and opening the chat says it was seen.
func TestARecoveredReplyAfterALookIsNewsOnce(t *testing.T) {
	s := newStudio(t, false)
	p := &person{chats: []chat.ChatState{chatOf("c1", "r1", at(-60))}}
	s.people[""] = p
	s.read("")
	s.now = at(1)
	if _, a := s.ask("", "POST", "/api/notices/seen", map[string]any{"conversations": []string{"c1"}}); len(a.Items) != 0 {
		t.Fatalf("looked: %s", ids(a))
	}
	// The window closes; piko finishes at 3; the Studio keeps it at 20.
	s.start()
	s.now = at(20)
	p.chats[0] = recoveredOf("c1", "r2", at(3))
	a := s.read("")
	if ids(a) != "chat reply Chat c1 [chat]" || a.Items[0].At != iso(at(3)) || a.Chats["c1"].Unread != "reply" {
		t.Fatalf("after the look: %s %+v", ids(a), a.Chats)
	}
	if _, a := s.ask("", "POST", "/api/notices/seen", map[string]any{"conversations": []string{"c1"}}); len(a.Items) != 0 || a.Chats["c1"].Unread != "" {
		t.Errorf("opened: %s %+v", ids(a), a.Chats)
	}
	if a := s.read(""); len(a.Items) != 0 {
		t.Errorf("read again: %s", ids(a))
	}
}

// A recovered reply from before the person's last look is one they saw as
// piko's copy: no news, though no reply of the chat's was seen.
func TestARecoveredReplyBeforeTheLastLookIsNoNews(t *testing.T) {
	s := newStudio(t, false)
	p := &person{chats: []chat.ChatState{chatOf("c1", "r1", at(-60))}}
	s.people[""] = p
	s.read("")
	s.now = at(30)
	s.ask("", "POST", "/api/notices/seen", map[string]any{"conversations": []string{"c1"}})
	s.now = at(40)
	p.chats[0] = recoveredOf("c1", "r2", at(20))
	if a := s.read(""); len(a.Items) != 0 || a.Chats["c1"].Unread != "" {
		t.Errorf("before the look: %s %+v", ids(a), a.Chats)
	}
}

// A reply the Studio followed keeps the rule it had: news with no look at
// the chat, and after one.
func TestALiveReplyIsNewsWithOrWithoutALook(t *testing.T) {
	s := newStudio(t, false)
	p := &person{chats: []chat.ChatState{chatOf("c1", "r1", at(-60)), chatOf("c2", "r1", at(-60))}}
	s.people[""] = p
	s.read("")
	s.now = at(1)
	s.ask("", "POST", "/api/notices/seen", map[string]any{"conversations": []string{"c2"}})
	s.now = at(10)
	p.chats[0] = chatOf("c1", "r2", at(5))
	p.chats[1] = chatOf("c2", "r3", at(5))
	a := s.read("")
	if a.Chats["c1"].Unread != "reply" || a.Chats["c2"].Unread != "reply" || len(a.Items) != 2 {
		t.Errorf("live replies: %s %+v", ids(a), a.Chats)
	}
}

// Each person's looks are their own, and a look is noted again only after
// a minute; a chat no longer listed is forgotten.
func TestLooksArePerPerson(t *testing.T) {
	s := newStudio(t, true)
	s.people["ana"] = &person{chats: []chat.ChatState{chatOf("c1", "r1", at(-60))}}
	s.people["ben"] = &person{chats: []chat.ChatState{chatOf("c1", "r1", at(-60))}}
	s.read("ana")
	s.read("ben")
	s.now = at(1)
	s.ask("ana", "POST", "/api/notices/seen", map[string]any{"conversations": []string{"c1"}})
	s.now = at(10)
	s.people["ana"].chats[0] = recoveredOf("c1", "r2", at(5))
	s.people["ben"].chats[0] = recoveredOf("c1", "r2", at(5))
	if a := s.read("ana"); a.Chats["c1"].Unread != "reply" {
		t.Errorf("ana looked: %+v", a.Chats)
	}
	if a := s.read("ben"); a.Chats["c1"].Unread != "" {
		t.Errorf("ben did not: %+v", a.Chats)
	}

	var r record
	now := at(0)
	r.look("c1", now)
	r.changed = false
	r.look("c1", now.Add(30*time.Second))
	if r.changed || r.Looked["c1"] != iso(now) {
		t.Errorf("again within a minute: %v %q", r.changed, r.Looked["c1"])
	}
	r.look("c1", now.Add(2*time.Minute))
	if r.Looked["c1"] != iso(now.Add(2*time.Minute)) {
		t.Errorf("after a minute: %q", r.Looked["c1"])
	}
	r.keepLooked([]chat.ChatState{{ID: "c2"}})
	if _, ok := r.Looked["c1"]; ok {
		t.Error("a chat no longer listed is remembered")
	}
	r.look("c3", now)
	r.keepLooked(nil)
	if _, ok := r.Looked["c3"]; !ok {
		t.Error("no chats read forgot the looks")
	}
}
