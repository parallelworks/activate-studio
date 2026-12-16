package conversations

import "testing"

// The session an outside harness has for a chat, and that it answers it,
// outlive a restart of the Studio, and are the store's own.
func TestAnOutsideHarnessIsKept(t *testing.T) {
	ix := t.TempDir()
	s := New(ix, t.TempDir(), Hooks{})
	c := s.Create(nil, "")
	set := func(l *HarnessLink) { l.Session, l.Agent, l.Folder, l.Path = "s1", "execute", "/kb/ursa/x", "ursa/x" }
	link := s.UpdateHarness(c.ID, "ursa", set)
	if link == nil || link.ID != "ursa" || link.Session != "s1" || s.UpdateHarness("gone", "ursa", set) != nil {
		t.Fatalf("UpdateHarness: %+v", link)
	}
	link.Session = "changed since"
	s.SetEngine(c.ID, "ursa")
	s.RecordUserTurn(c.ID, "u1", "hi", nil, "")
	if s.Get(c.ID).Harness.Session != "s1" {
		t.Error("the stored session changed with the caller's")
	}
	got := New(ix, t.TempDir(), Hooks{}).Get(c.ID)
	if got == nil || got.Harness == nil || got.Harness.Session != "s1" || got.Harness.Path != "ursa/x" || got.Engine != "ursa" {
		t.Errorf("after a restart: %+v", got)
	}
}

// Each change keeps what another made; another harness starts its own.
func TestAChangeToAHarnesssLinkKeepsTheRest(t *testing.T) {
	s := New(t.TempDir(), t.TempDir(), Hooks{})
	id := s.Create(nil, "").ID
	s.UpdateHarness(id, "ursa", func(l *HarnessLink) { l.Session, l.Agent = "s1", "execute" })
	if l := s.UpdateHarness(id, "ursa", func(l *HarnessLink) { l.LastMessage = "a1" }); l.Session != "s1" || l.Agent != "execute" || l.LastMessage != "a1" {
		t.Errorf("link %+v", l)
	}
	if l := s.UpdateHarness(id, "other", func(l *HarnessLink) { l.Agent = "chat" }); l.ID != "other" || l.Session != "" || l.LastMessage != "" {
		t.Errorf("another harness's link %+v", l)
	}
}
