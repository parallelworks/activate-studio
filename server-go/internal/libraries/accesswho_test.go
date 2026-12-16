package libraries

import "testing"

func TestWhoAnOwnLibraryIsSharedWith(t *testing.T) {
	for want, s := range map[string]Sharing{
		"Only you in this Studio.":                                                       {},
		"You, and 1 person you shared folders with.":                                     {People: 1},
		"You, and 3 people and 1 group you shared folders with.":                         {People: 3, Groups: 1},
		"You, and every account on tide, 2 people and 4 groups you shared folders with.": {People: 2, Groups: 4, Everyone: true},
	} {
		if got := s.who("tide"); got != want {
			t.Errorf("%+v: %q, want %q", s, got, want)
		}
	}
	// A folder someone shared: from whom, and what the viewer may do there.
	d := UserDef{ID: "u1", Site: "tide", Shared: &SharedInfo{From: "ada"}}
	if got := WhoOpens(d, true, Sharing{}); got != "ada shared it with you. You can read it and change files." {
		t.Error(got)
	}
	if got := WhoOpens(d, false, Sharing{}); got != "ada shared it with you. You can read it." {
		t.Error(got)
	}
}
