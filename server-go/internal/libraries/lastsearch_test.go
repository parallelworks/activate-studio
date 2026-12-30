package libraries

import (
	"testing"
	"time"
)

// Searches end in any order: one begun before a Check that passed, or
// before the last one noted, does not bring an old refusal back.
func TestAnOlderSearchSaysNothingNew(t *testing.T) {
	r := New(Options{IndexBase: t.TempDir()})
	t.Cleanup(func() { r.Close(time.Second) })
	l := Library{ID: "u-lab", Label: "Lab index", IndexRoot: RemoteRootOf("single", "u-lab")}
	refused := &Omission{ID: l.ID, Label: l.Label, Reason: "not reachable over ssh: timed out"}
	began := time.Now()
	r.SearchWorks(l.IndexRoot)
	r.NoteSearch(l, began.Add(-time.Second), refused)
	if got := r.LastSearch(l.IndexRoot); got != nil {
		t.Fatalf("begun before the Check: %+v", got)
	}
	r.NoteSearch(l, time.Now(), refused)
	if got := r.LastSearch(l.IndexRoot); got == nil || got.Reason != refused.Reason || got.Partial {
		t.Fatalf("begun after it: %+v", got)
	}
}
