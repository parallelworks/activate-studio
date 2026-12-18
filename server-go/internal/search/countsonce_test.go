package search

import (
	"reflect"
	"sync"
	"testing"
)

// A folder's counts are made once, however many ask at a time, and kept
// until the index changes.
func TestTreeStatsAreMadeOnceUntilTheIndexChanges(t *testing.T) {
	bin, root := countsIndex(t)
	e, _ := countsEngine(bin, root)
	InvalidateCounts()
	t.Cleanup(InvalidateCounts)

	var a, b TreeStats
	var errA, errB error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); a, errA = e.TreeStats(t.Context(), root, "") }()
	go func() { defer wg.Done(); b, errB = e.TreeStats(t.Context(), root, "") }()
	wg.Wait()
	if errA != nil || errB != nil {
		t.Fatal(errA, errB)
	}
	if !reflect.DeepEqual(a, b) || a.Files != 11 {
		t.Fatalf("asked at once: %+v and %+v", a, b)
	}
	if !e.TreeStatsKept(root, "") || e.TreeStatsKept(root, "a") {
		t.Error("only the folder asked about is kept")
	}

	labelRow(t, root, "a/b", "trailing.", false, "late")
	again, err := e.TreeStats(t.Context(), root, "")
	if err != nil || !reflect.DeepEqual(again, a) {
		t.Errorf("asked again, the counts are made again: %+v %v", again, err)
	}
	if sub, err := e.TreeStats(t.Context(), root, "e"); err != nil || sub.Files != 1 {
		t.Errorf("a folder of it is counted on its own: %+v %v", sub, err)
	}

	InvalidateCounts()
	after, err := e.TreeStats(t.Context(), root, "")
	if err != nil {
		t.Fatal(err)
	}
	if after.Files != 11 || !reflect.DeepEqual(after.Labels[len(after.Labels)-1], LabelCount{"late", 1}) {
		t.Errorf("after the index changed: %+v", after)
	}
}
