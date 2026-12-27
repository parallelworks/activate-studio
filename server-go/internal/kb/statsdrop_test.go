package kb

import "testing"

// A drop of one library's counts (a sync or a write of a library built
// here) keeps every other library's, its counts as a person included; a
// count begun before its drop is not kept.
func TestForgetCountsDropsOneLibrary(t *testing.T) {
	var s statsCache
	a, b := t.TempDir(), t.TempDir()
	s.put(a, a, dropOf(a), corpus{Files: 1})
	s.put(a+"\x00as-person", a, dropOf(a), corpus{Files: 1})
	s.put(b, b, dropOf(b), corpus{Files: 2})
	ForgetCounts(a)
	if _, _, ok := s.get(a, a); ok {
		t.Fatal("the library that changed is still counted as before")
	}
	if _, _, ok := s.get(a+"\x00as-person", a); ok {
		t.Fatal("its counts as a person are still kept")
	}
	if _, c, ok := s.get(b, b); !ok || c.Files != 2 {
		t.Fatalf("another library's counts were dropped: %v %v", ok, c)
	}
	before := dropOf(b)
	ForgetCounts(b + "/")
	s.put(b, b, before, corpus{Files: 3})
	if _, _, ok := s.get(b, b); ok {
		t.Fatal("a count begun before the drop was kept")
	}
	s.put(b, b, dropOf(b), corpus{Files: 4})
	if _, c, ok := s.get(b, b); !ok || c.Files != 4 {
		t.Fatalf("a count after the drop: %v %v", ok, c)
	}
}
