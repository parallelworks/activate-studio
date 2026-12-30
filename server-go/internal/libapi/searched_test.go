package libapi

import (
	"fmt"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// A library stopped at the search time limit is not reported as searched
// (it is in slow); one that answered in part, or with nothing, was searched.
func TestSearchedLeavesOutLibrariesNotSearched(t *testing.T) {
	libs := []libraries.Library{{ID: "kb"}, {ID: "slow"}, {ID: "part"}, {ID: "gone"}}
	om := []libraries.Omission{
		{ID: "slow", TimeLimit: true, Partial: true},
		{ID: "part", Partial: true},
		{ID: "gone"},
	}
	if got := fmt.Sprint(searchedOf(libs, om)); got != "[kb part gone]" {
		t.Fatalf("searched %s", got)
	}
}

// The answer says what the last search of each library on another computer
// came to, null for one that went through, and nothing of those here.
func TestAnAnswerCarriesTheLastSearchOfLibrariesElsewhere(t *testing.T) {
	reg := libraries.New(libraries.Options{IndexBase: t.TempDir()})
	t.Cleanup(func() { reg.Close(time.Second) })
	far, fine := libraries.Library{ID: "far", IndexRoot: libraries.RemoteRootOf("single", "far")}, libraries.Library{ID: "fine", IndexRoot: libraries.RemoteRootOf("single", "fine")}
	reg.NoteSearch(far, time.Now(), &libraries.Omission{ID: "far", Reason: "not reachable over ssh: timed out"})
	got := (&Service{Reg: reg}).lastSearches([]libraries.Library{{ID: "kb", IndexRoot: "/idx"}, far, fine})
	if len(got) != 2 || got["far"] == nil || got["far"].Reason != "not reachable over ssh: timed out" || got["fine"] != nil {
		t.Fatalf("%v", got)
	}
}
