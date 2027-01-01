package search

import (
	"path/filepath"
	"strings"
	"testing"
)

// A walk here whose command line is too long for this computer with the
// files whose meaning is not known marked (gufi.WalkLimits.KnownOnly)
// runs again without the marks, and keeps its search by meaning: at the
// shortest limit it runs at all with meaning, its walk holds no NEAR,
// and nothing is said to be left out. With room, the marks are sent.
func TestAWalkTooLongWithTheMarksKeepsItsMeaning(t *testing.T) {
	e := lineEngine(t, 30, 1536)
	dir := t.TempDir()
	walkValuesDirFor = func(string) string { return filepath.Join(dir, "walk") }
	t.Cleanup(func() { walkValuesDirFor = walkValuesDir })
	was := commandLineMax
	t.Cleanup(func() { commandLineMax = was })
	const q = "heron colony"
	_, _, full := lineSearch(t, e, q)
	if !strings.Contains(full, "NEAR(") {
		t.Fatalf("the walk sends no marks: %.300s", full)
	}
	kept := func(max int) bool {
		commandLineMax = max
		hits, left, _ := lineSearch(t, e, q)
		return len(left) == 0 && strings.Contains(foundBy(hits), "vector")
	}
	lo, hi := 1000, 200000
	if !kept(hi) {
		t.Fatal("meaning left out with room")
	}
	for lo < hi {
		if m := (lo + hi) / 2; kept(m) {
			hi = m
		} else {
			lo = m + 1
		}
	}
	// The name of the file the vectors are read from has a random number in
	// it, so one walk is a few characters longer than the next. The marks
	// are thousands.
	commandLineMax = lo + 100
	hits, left, walk := lineSearch(t, e, q)
	if len(left) != 0 || !strings.Contains(foundBy(hits), "vector") || strings.Contains(walk, "NEAR(") {
		t.Errorf("at %d: left out %+v, found %q, marks sent %v", commandLineMax, left, foundBy(hits), strings.Contains(walk, "NEAR("))
	}
}
