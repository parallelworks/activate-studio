package maps_test

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/maps"
)

// A map made again is swapped in whole, its folder renamed into place, but
// between the old folder's rename and the new one's there is none, and a
// build that writes overview.json in place leaves it empty for a moment.
// A read then answered that there was no map, with a map there before and
// after (TestLocalMapRoutesAndSchedule's refresh failed so in CI). While a
// build runs, the map last read stands in.
func TestAMapBeingMadeAgainStaysAvailable(t *testing.T) {
	w := newWorld(t)
	write(t, filepath.Join(w.dir, "kb", "notes", "a.md"), "# a\n")
	w.index(filepath.Join(w.dir, "kb"), filepath.Join(w.dir, "ix", "gufi"))
	// No rebuild the index asked for runs during the test.
	w.m.ResetForTests()
	out := w.m.SemanticMapDir
	overview := `{"version":3,"available":true,"files":1,"shown":1,"clusters":[{"c":0,"label":"notes","count":1}],"points":[],"links":[]}`
	write(t, filepath.Join(out, "overview.json"), overview)
	if r := w.get("/api/kb/semantic-map"); r["available"] != true {
		t.Fatalf("the map before: %v", r)
	}

	for _, gap := range []struct {
		what string
		make func()
	}{
		{"no folder between two renames", func() { os.RemoveAll(out) }},
		{"overview.json written in place, empty for now", func() { os.WriteFile(filepath.Join(out, "overview.json"), nil, 0o644) }},
	} {
		started, finish := make(chan struct{}), make(chan struct{})
		var once sync.Once
		w.m.Build = func(tg maps.Target) error {
			once.Do(func() { gap.make(); close(started); <-finish })
			write(t, filepath.Join(tg.Out, "overview.json"), overview)
			return nil
		}
		w.m.Schedule("kb", 0)
		<-started
		r := w.get("/api/kb/semantic-map")
		if r["available"] != true || r["building"] != true {
			t.Errorf("%s: read while the map is made again: %v", gap.what, r)
		}
		close(finish)
		for end := time.Now().Add(5 * time.Second); w.get("/api/kb/semantic-map")["building"] != false; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: the build never ended", gap.what)
			}
		}
		if r := w.get("/api/kb/semantic-map"); r["available"] != true {
			t.Errorf("%s: the map after: %v", gap.what, r)
		}
	}

}
