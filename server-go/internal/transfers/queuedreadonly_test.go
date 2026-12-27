package transfers

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// A transfer that waits in the queue asks again at its start whether its
// library may be written: one made Read only meanwhile takes nothing, and
// a move does not take from one.
func TestAQueuedTransferAsksAtItsStart(t *testing.T) {
	r := newRig(t)
	lib := filepath.Join(r.dir, "lib")
	write(t, filepath.Join(lib, "keep.txt"), "k")
	write(t, filepath.Join(r.kb, "a.txt"), "a")
	var writable atomic.Bool
	writable.Store(true)
	const why = "it is Read only; choose Read and write on its card in Settings, Indexing, Libraries"
	r.moreFor = func(Viewer) []LibraryLoc {
		w := writable.Load()
		x := LibraryLoc{ID: "lib", Label: "Folder", Writable: w, FS: &LocalFS{Dir: lib}}
		if !w {
			x.ReadOnly = why
		}
		return []LibraryLoc{x}
	}
	into := r.mustPlan(single, req(ActionCopy, "library:kb", []string{"a.txt"}, "library:lib", ""))
	out := r.mustPlan(single, req(ActionMove, "library:lib", []string{"keep.txt"}, "library:kb", ""))

	// Every slot taken: both wait in the queue.
	for i := 0; i < cap(r.s.slots); i++ {
		r.s.slots <- struct{}{}
	}
	var started []string
	for _, p := range []*Plan{into, out} {
		x, err := r.s.Start(context.Background(), single, p.ID, ByUser, "")
		if err != nil {
			t.Fatalf("start: %v", err)
		}
		started = append(started, x.ID)
	}
	writable.Store(false)
	for i := 0; i < cap(r.s.slots); i++ {
		<-r.s.slots
	}
	for _, id := range started {
		x := r.wait(single, id)
		if x.State != StateFailed || !strings.Contains(x.Error, why) {
			t.Fatalf("a queued transfer once its library is Read only: %s %q", x.State, x.Error)
		}
	}
	if _, err := os.Stat(filepath.Join(lib, "a.txt")); !os.IsNotExist(err) {
		t.Fatal("written in a library made Read only")
	}
	if got := read(t, filepath.Join(lib, "keep.txt")); got != "k" {
		t.Fatalf("moved out of a library made Read only: %q", got)
	}
	noStaging(t, lib)
}
