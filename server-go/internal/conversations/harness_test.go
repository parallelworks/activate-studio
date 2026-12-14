package conversations

import "testing"

// The session an outside harness has for a chat, and that it answers it,
// outlive a restart of the Studio, and are the store's own.
func TestAnOutsideHarnessIsKept(t *testing.T) {
	ix := t.TempDir()
	s := New(ix, t.TempDir(), Hooks{})
	c := s.Create(nil, "")
	link := &HarnessLink{ID: "ursa", Session: "s1", Agent: "execute", Folder: "/kb/ursa/x", Path: "ursa/x"}
	if !s.SetHarness(c.ID, link) || s.SetHarness("gone", link) {
		t.Fatal("SetHarness")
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
