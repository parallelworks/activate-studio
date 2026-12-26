package unread

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func heldOf(file string) []Held {
	var out []Held
	for _, h := range HeldFiles() {
		if h.File == file {
			out = append(out, h)
		}
	}
	return out
}

// A guarded file not read is on the list the Notices page reads, with its
// name in the data folder, why, what holds meanwhile and what to do, and
// is gone from it once it reads.
func TestAGuardedFileNotReadIsHeld(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("modes")
	}
	ix := t.TempDir()
	file := filepath.Join(ix, "settings.json")
	os.WriteFile(file, []byte(`{}`), 0)
	g := &Guard{IndexBase: ix, File: file, Refuse: true, Title: "The settings could not be read", Then: "Nothing is saved.", Others: "Some features may be off."}
	if _, err := g.Read(); err == nil {
		t.Fatal("read at mode 000")
	}
	h := heldOf(file)
	if len(h) != 1 || h[0].Title != g.Title || h[0].Others != g.Others ||
		h[0].Admin != "settings.json in the Studio's data folder could not be read (permission denied). Nothing is saved. Make it readable by the Studio's account, or repair it; it is read again at the next try." {
		t.Fatalf("%+v", h)
	}
	os.Chmod(file, 0o600)
	if _, err := g.Read(); err != nil {
		t.Fatal(err)
	}
	g.Good()
	if h := heldOf(file); len(h) != 0 {
		t.Errorf("still held: %+v", h)
	}
	// Without words of its own, the notice names the file, for
	// administrators only.
	g2 := &Guard{IndexBase: ix, File: filepath.Join(ix, "other.json")}
	os.WriteFile(g2.File, []byte("x"), 0o600)
	g2.NotJSON(os.ErrInvalid)
	os.WriteFile(g2.File, []byte("x"), 0o600)
	if h := heldOf(g2.File); len(h) != 0 {
		t.Fatalf("set aside, so read: %+v", h)
	}
	g2.Refuse = true
	g2.NotJSON(os.ErrInvalid)
	if h := heldOf(g2.File); len(h) != 1 || h[0].Title != "other.json could not be read" || h[0].Others != "" || !strings.Contains(h[0].Admin, "other.json in the Studio's data folder") {
		t.Fatalf("%+v", h)
	}
}

// Show replaces a source's list; none clears it.
func TestShow(t *testing.T) {
	Show("a-source", []Held{{File: "f1"}, {File: "f2"}})
	if h := heldOf("f2"); len(h) != 1 {
		t.Fatal(h)
	}
	Show("a-source", []Held{{File: "f1"}})
	if h := heldOf("f2"); len(h) != 0 {
		t.Fatal(h)
	}
	Show("a-source", nil)
	if h := heldOf("f1"); len(h) != 0 {
		t.Fatal(h)
	}
}

// A file Read could not read is on the list for administrators, named in
// the data folder, until it reads again or is moved aside for a write.
func TestAFileReadCouldNotReadIsHeld(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("modes")
	}
	ix := t.TempDir()
	file := filepath.Join(ix, "lists.json")
	os.WriteFile(file, []byte(`[]`), 0)
	Read(ix, file, false, Array)
	h := heldOf(file)
	if len(h) != 1 || h[0].Title != "lists.json could not be read" || h[0].Others != "" ||
		!strings.HasPrefix(h[0].Admin, "lists.json in the Studio's data folder could not be read (permission denied). Nothing is written over it") {
		t.Fatalf("%+v", h)
	}
	os.Chmod(file, 0o600)
	Read(ix, file, false, Array)
	if h := heldOf(file); len(h) != 0 {
		t.Fatalf("read again: %+v", h)
	}
	os.WriteFile(file, []byte(`[{`), 0o600)
	_, err := Read(ix, file, false, Array)
	if h := heldOf(file); len(h) != 1 || !strings.Contains(h[0].Admin, "counts as empty, until something is saved to it") {
		t.Fatalf("not JSON: %+v", h)
	}
	if err := MakeWay(ix, file, Array, err); err != nil {
		t.Fatal(err)
	}
	if h := heldOf(file); len(h) != 0 {
		t.Fatalf("moved aside: %+v", h)
	}
	// One outside the data folder is named by its path.
	out := filepath.Join(t.TempDir(), "studio.env")
	os.WriteFile(out, []byte("A=1"), 0)
	Read("", out, false, nil)
	if h := heldOf(out); len(h) != 1 || !strings.HasPrefix(h[0].Admin, out+" could not be read") {
		t.Fatalf("outside: %+v", h)
	}
	os.Chmod(out, 0o600)
	Read("", out, false, nil)
}

// A file put right, or removed, leaves the list when the Notices page
// looks again (Recheck), without its store reading it; not more often than
// every few seconds a source.
func TestRecheckLooksAgain(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("modes")
	}
	ix := t.TempDir()
	file := filepath.Join(ix, "lists.json")
	os.WriteFile(file, []byte(`[]`), 0)
	Read(ix, file, false, Array)
	os.Chmod(file, 0o600)
	Recheck()
	if h := heldOf(file); len(h) != 1 {
		t.Fatalf("looked again at once: %+v", h)
	}
	was := lookEvery
	lookEvery = 0
	t.Cleanup(func() { lookEvery = was })
	Recheck()
	if h := heldOf(file); len(h) != 0 {
		t.Fatalf("put right, still held: %+v", h)
	}
	os.WriteFile(file, []byte(`[{`), 0o600)
	Read(ix, file, false, Array)
	os.Remove(file)
	Recheck()
	if h := heldOf(file); len(h) != 0 {
		t.Fatalf("removed, still held: %+v", h)
	}
	// A guarded file is looked at with the store's own read.
	g := &Guard{IndexBase: ix, File: filepath.Join(ix, "g.json"), Refuse: true}
	os.WriteFile(g.File, []byte(`{}`), 0)
	looked := 0
	g.Again = func() { looked++; g.Read(); g.Good() }
	g.Read()
	os.Chmod(g.File, 0o600)
	Recheck()
	if h := heldOf(g.File); len(h) != 0 || looked != 1 {
		t.Fatalf("guarded: %d %+v", looked, h)
	}
}
