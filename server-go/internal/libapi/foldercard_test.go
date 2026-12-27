package libapi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// filesIn is what Status counts in the library id (GET /api/kb/stats).
func (f *buildFixture) filesIn(id string) float64 {
	f.t.Helper()
	code, b := f.call("GET", "/api/kb/stats?library="+id, nil)
	if code != 200 {
		f.t.Fatalf("stats of %s: %d %v", id, code, b)
	}
	n, _ := b["files"].(float64)
	return n
}

func cardFiles(l map[string]any) float64 {
	b, _ := l["build"].(map[string]any)
	n, _ := b["files"].(float64)
	return n
}

// The card of a library of a folder on this computer says what Add a
// library said of the libraries it is in, and what search says of a folder
// it could not read; Status counts what the card counts after a write.
func TestTheCardOfAFolderLibrary(t *testing.T) {
	f := newBuildFixture(t)
	kb.Register(f.mux, f.a)

	sub := filepath.Join(f.kb, "projects")
	put(t, filepath.Join(sub, "gear.md"), "the gear ratio is odd\n")
	in := f.addLocal(sub, true)
	ov, _ := f.library(in)["overlap"].([]any)
	if len(ov) != 1 || ov[0].(map[string]any)["library"] != "kb" || ov[0].(map[string]any)["in"] != true ||
		!strings.Contains(ov[0].(map[string]any)["text"].(string), "is in "+f.s.kbLabel()+" already") {
		t.Fatalf("a library inside the main one, on its card: %v", f.library(in)["overlap"])
	}

	src := filepath.Join(f.dir, "notes")
	put(t, filepath.Join(src, "a.md"), "alpha\n")
	put(t, filepath.Join(src, "b.md"), "beta\n")
	id := f.addLocal(src, true)
	if l := f.library(id); l["overlap"] != nil || l["unreadable"] != nil || l["missing"] != nil {
		t.Fatalf("a folder of its own: %v %v %v", l["overlap"], l["unreadable"], l["missing"])
	}

	// Counted by Status first, so a count is kept.
	if n := f.filesIn(id); n != 2 || cardFiles(f.library(id)) != 2 {
		t.Fatalf("before: Status %v, card %v", n, cardFiles(f.library(id)))
	}
	for _, name := range []string{"c.md", "d.md"} {
		if code, b := f.upload(id, "", name, "gamma"); code != 200 {
			t.Fatalf("upload %s: %d %v", name, code, b)
		}
	}
	eventually(t, "the card counts the uploads", func() bool { return cardFiles(f.library(id)) == 4 })
	if n := f.filesIn(id); n != 4 {
		t.Fatalf("Status counts %v where the card counts 4", n)
	}

	if os.Geteuid() != 0 {
		locked := filepath.Join(src, "locked")
		put(t, filepath.Join(locked, "x.md"), "x\n")
		if err := os.Chmod(locked, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(locked, 0o755) })
		if _, err := f.s.builds.sync(id); err != nil {
			t.Fatal(err)
		}
		if u, _ := f.library(id)["unreadable"].(string); !strings.HasPrefix(u, "a folder could not be read (") || !strings.Contains(u, locked) {
			t.Fatalf("a folder it cannot read, on its card: %q", u)
		}
		os.Chmod(locked, 0o755)
		os.RemoveAll(locked)
		f.s.builds.sync(id)
	}

	// A file's Details give the library's folder, as Settings does, not
	// its index.
	if code, b := f.call("GET", "/api/kb/details?path=a.md&library="+id, nil); code != 200 || b["folder"] != src {
		t.Fatalf("Details of a file: %d folder %v index %v", code, b["folder"], b["index"])
	}

	// A folder in it the account cannot write: an upload there says so.
	if os.Geteuid() != 0 {
		ro := filepath.Join(src, "ro")
		put(t, filepath.Join(ro, "x.md"), "x\n")
		os.Chmod(ro, 0o555)
		code, b := f.upload(id, "ro", "y.md", "y")
		os.Chmod(ro, 0o755)
		os.RemoveAll(ro)
		if code != 403 || b["error"] != "Permission denied: the account the Studio runs as cannot write in this folder." {
			t.Fatalf("an upload to a folder that cannot be written: %d %v", code, b)
		}
		f.s.builds.sync(id)
	}

	// Its folder moved away outside the Studio.
	moved := src + "-moved"
	if err := os.Rename(src, moved); err != nil {
		t.Fatal(err)
	}
	l := f.library(id)
	if l["missing"] != src || l["writable"] != false || l["writeChoice"].(map[string]any)["why"] != libraries.FolderGone {
		t.Fatalf("a folder not there: missing %v writable %v choice %v", l["missing"], l["writable"], l["writeChoice"])
	}
	if code, b := f.call("GET", "/api/kb/details?path=&library="+id, nil); code != 200 || b["library"].(map[string]any)["missing"] != src {
		t.Fatalf("Details of a library whose folder is not there: %d %v", code, b["library"])
	}
	if code, b := f.call("PUT", "/api/libraries/"+id+"/write", map[string]any{"write": true}); code != 409 || b["error"] != libraries.FolderGone {
		t.Fatalf("Read and write for a folder not there: %d %v", code, b)
	}
	if code, b := f.call("POST", "/api/libraries/"+id+"/rebuild", nil); code != 409 || b["error"] != libraries.FolderGone {
		t.Fatalf("a rebuild of a folder not there: %d %v", code, b)
	}
	if code, _ := f.upload(id, "", "e.md", "epsilon"); code == 200 {
		t.Fatal("written in a folder not there")
	}
	// A sync takes nothing for deleted: the index keeps the files.
	if _, err := f.s.builds.sync(id); err != nil {
		t.Fatal(err)
	}
	want(t, "after a sync", f.hits("alpha", id), []string{"a.md"})
	if b := f.library(id)["build"].(map[string]any); b["error"] != src+" is not a folder any more" || cardFiles(f.library(id)) != 4 {
		t.Fatalf("the sync: %v", b)
	}
	for _, x := range f.s.Reg.List(f.s.kbLabel(), libraries.Deployment) {
		if x.ID != id {
			continue
		}
		g := f.s.Reg.Gap(x, true, true)
		if g == nil || !g.Partial || g.Reason != "its folder, "+src+", is not there any more; results are from its last pass" {
			t.Fatalf("what search says: %+v", g)
		}
	}

	// Put back: as it was.
	if err := os.Rename(moved, src); err != nil {
		t.Fatal(err)
	}
	if l := f.library(id); l["missing"] != nil || l["writable"] != true || l["build"].(map[string]any)["error"] != nil {
		t.Fatalf("put back, before a sync: missing %v writable %v the sync's line %v", l["missing"], l["writable"], l["build"].(map[string]any)["error"])
	}
}
