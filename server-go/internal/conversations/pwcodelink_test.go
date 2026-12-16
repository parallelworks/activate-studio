package conversations

import (
	"strconv"
	"sync"
	"testing"
)

func linked(dir string) (*Store, string) {
	s := New(dir, dir, Hooks{})
	return s, s.CreateWith(nil, "", nil, &PWCodeLink{Session: "s1", Model: "m1"}).ID
}

// Changes made at once are all kept, on disk too.
func TestChangesToALinkAreAllKept(t *testing.T) {
	dir := t.TempDir()
	s, id := linked(dir)
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			s.UpdatePWCode(id, "s1", func(l *PWCodeLink) { l.Library = append(append([]string{}, l.Library...), strconv.Itoa(i)) })
		})
	}
	wg.Wait()
	if l := s.Get(id).PWCode; len(l.Library) != 20 || l.Model != "m1" {
		t.Errorf("kept %+v", l)
	}
	if l := New(dir, dir, Hooks{}).Get(id).PWCode; len(l.Library) != 20 {
		t.Errorf("on disk %+v", l)
	}
}

func TestAChangeIsForTheSessionItNames(t *testing.T) {
	s, id := linked(t.TempDir())
	change := func(l *PWCodeLink) { l.Session, l.LastMessage = "s2", "a1" }
	if l := s.UpdatePWCode(id, "s1", change); l == nil || l.Session != "s2" || l.LastMessage != "a1" || l.Model != "m1" {
		t.Errorf("answered %+v", l)
	}
	if l := s.UpdatePWCode(id, "s1", func(l *PWCodeLink) { l.LastMessage = "a2" }); l != nil {
		t.Errorf("changed a session the chat left: %+v", l)
	}
	if l := s.Get(id).PWCode; l.Session != "s2" || l.LastMessage != "a1" {
		t.Errorf("kept %+v", l)
	}
	s.SetPWCode(id, nil)
	if s.UpdatePWCode(id, "s2", change) != nil || s.UpdatePWCode("none", "s1", change) != nil {
		t.Error("changed a link there is not")
	}
}

// The store keeps copies: a caller goes on changing its own.
func TestTheStoresLinkIsItsOwn(t *testing.T) {
	s, id := linked(t.TempDir())
	mine := &PWCodeLink{Session: "s1", Model: "m1"}
	made := s.CreateWith(nil, "", nil, mine).ID
	s.SetPWCode(id, mine)
	mine.Model = "m2"
	s.UpdatePWCode(id, "s1", func(*PWCodeLink) {}).Model = "m3"
	for _, c := range []string{id, made} {
		if l := s.Get(c).PWCode; l.Model != "m1" {
			t.Errorf("kept %+v", l)
		}
	}
}
