package transfers

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// The main library for a person who may only add to it (Settings lets
// everyone who signs in add): a transfer copies into it, writes over
// nothing there, and moves nothing out of it or within it.
func TestAMainLibraryThatTakesNewFilesOnly(t *testing.T) {
	r := newRig(t)
	main := filepath.Join(r.dir, "main")
	os.MkdirAll(filepath.Join(main, "in"), 0o755)
	write(t, filepath.Join(main, "theirs.txt"), "theirs")
	r.more = append(r.more, LibraryLoc{ID: "main", Label: "Shared library", Writable: true, AddOnly: true, FS: &LocalFS{Dir: main}})
	write(t, filepath.Join(r.hostA, "mine.txt"), "mine")
	write(t, filepath.Join(r.hostA, "theirs.txt"), "mine too")

	if tr := r.run(single, req(ActionCopy, "saved:a", []string{"mine.txt"}, "library:main", "")); tr.State != StateSucceeded || read(t, filepath.Join(main, "mine.txt")) != "mine" {
		t.Fatalf("a copy in: %+v", tr)
	}
	if tr := r.run(single, req(ActionMove, "saved:a", []string{"mine.txt"}, "library:main", "in")); tr.State != StateSucceeded || read(t, filepath.Join(main, "in", "mine.txt")) != "mine" {
		t.Fatalf("a move in from one's own place: %+v", tr)
	}
	q := req(ActionCopy, "saved:a", []string{"theirs.txt"}, "library:main", "")
	if _, err := r.plan(single, q); statusOf(err) != 400 || !strings.Contains(messageOf(err), "already in") {
		t.Fatalf("a taken name: %v", err)
	}
	q.Options.Replace = true
	if _, err := r.plan(single, q); statusOf(err) != 403 || !strings.Contains(messageOf(err), "only its administrators replace") {
		t.Fatalf("a replace: %v", err)
	}
	for _, q := range []Request{
		req(ActionMove, "library:main", []string{"theirs.txt"}, "saved:b", ""),
		req(ActionMove, "library:main", []string{"theirs.txt"}, "library:main", "in"),
	} {
		if _, err := r.plan(single, q); statusOf(err) != 403 || !strings.Contains(messageOf(err), "only its administrators move") {
			t.Fatalf("a move out of it: %v", err)
		}
	}
	if read(t, filepath.Join(main, "theirs.txt")) != "theirs" {
		t.Fatal("theirs.txt changed")
	}
	// Copying out of it is reading.
	if tr := r.run(single, req(ActionCopy, "library:main", []string{"theirs.txt"}, "saved:b", "")); tr.State != StateSucceeded {
		t.Fatalf("a copy out: %+v", tr)
	}
	for _, l := range r.s.Locations(t.Context(), single) {
		if l.ID == "library:main" && (!l.Writable || !l.AddOnly) {
			t.Fatalf("its location: %+v", l)
		}
	}
}

// The main library as a viewer who may only add to it sees it: writable
// for transfers, not read only.
func TestLibraryReadOnlyForOneWhoMayAdd(t *testing.T) {
	kb := libraries.Library{ID: "kb", Primary: true}
	if got := libraryReadOnly(kb, Viewer{MainReadOnly: "adds only", MainAddOnly: true}); got != "" {
		t.Errorf("adds: %q", got)
	}
	if got := libraryReadOnly(kb, Viewer{MainReadOnly: "admins only"}); got != "admins only" {
		t.Errorf("admins only: %q", got)
	}
}
