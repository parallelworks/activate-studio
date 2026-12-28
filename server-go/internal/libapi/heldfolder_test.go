package libapi

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/index"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// emptiedOut is emptied, with the files kept outside the library, at away.
func emptiedOut(t *testing.T, src, away string) (back func()) {
	t.Helper()
	if err := os.Rename(src, away); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(src, ".DS_Store"), "finder")
	if err := os.Mkdir(filepath.Join(src, "lost+found"), 0o700); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if err := os.RemoveAll(src); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(away, src); err != nil {
			t.Fatal(err)
		}
	}
}

// asMounts has the scans of a test read each folder in dirs as a drive
// mounted there (index.SetTestDevices); a folder made later in its place
// is not one.
func asMounts(t *testing.T, dirs ...string) {
	t.Helper()
	if err := index.SetTestDevices(dirs...); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { index.SetTestDevices() })
}

func heldOn(l map[string]any) []string {
	var out []string
	if xs, ok := l["heldFolders"].([]any); ok {
		for _, x := range xs {
			out = append(out, x.(string))
		}
	}
	return out
}

// A drive inside a library, mounted at a folder in it and not connected:
// that folder is found with nothing at all in it, another than the one
// indexed. Its part of the index is kept, with a line on the card, and
// nothing is written in it, while the rest of the library syncs and takes
// writes as always. Back, nothing in it is indexed again; Rebuild uses
// the folder as it is.
func TestADriveInsideALibraryIsKept(t *testing.T) {
	f := newBuildFixture(t)
	kb.Register(f.mux, f.a)
	src := filepath.Join(f.dir, "drive")
	nas := filepath.Join(src, "nas")
	put(t, filepath.Join(src, "a.md"), "alpha notes\n")
	put(t, filepath.Join(nas, "b.md"), "beta notes on the okapi\n")
	put(t, filepath.Join(nas, "deep", "c.md"), "gamma notes on the tapir\n")
	asMounts(t, nas)
	id := f.addLocal(src, true)
	tree := f.library(id)["indexRoot"].(string)
	deepDB := filepath.Join(tree, "nas", "deep", "db.db")
	at := func() time.Time { st, _ := os.Stat(deepDB); return st.ModTime() }
	deepAt := at()

	back := emptiedOut(t, nas, filepath.Join(f.dir, "nas-away"))
	put(t, filepath.Join(src, "new.md"), "delta notes\n")
	done, err := f.s.builds.sync(id)
	if err != nil || slices.ContainsFunc(done, func(r string) bool { return r == "nas" || r == "nas/deep" || r == "nas (removed)" || r == "nas/deep (removed)" }) {
		t.Fatalf("the sync with nas empty: %v %v", done, err)
	}
	l := f.library(id)
	if !slices.Equal(heldOn(l), []string{nas}) || l["empty"] != nil || l["writable"] != true || l["build"].(map[string]any)["state"] != "ready" {
		t.Fatalf("the card: held %v, empty %v, writable %v, build %v", heldOn(l), l["empty"], l["writable"], l["build"])
	}
	want(t, "nas kept", f.hits("okapi", id), []string{"nas/b.md"})
	want(t, "the rest synced", f.hits("delta", id), []string{"new.md"})
	why := nas + " is empty and is not the folder that was indexed, so its drive is probably not connected. Connect it, or press Rebuild to use the folder as it is."
	if code, b := f.upload(id, "nas", "x.md", "x"); code != 403 || b["error"] != why {
		t.Fatalf("an upload into nas: %d %v", code, b)
	}
	if code, b := f.call("POST", "/api/kb/mkdir?library="+id, map[string]any{"path": "nas/new"}); code != 403 || b["error"] != why {
		t.Fatalf("a new folder in nas: %d %v", code, b)
	}
	if got := f.s.Reg.HeldWhyAt(id, "nas/deep/x.md"); got != why {
		t.Fatalf("a write deeper in nas: %q", got)
	}
	if got := f.s.Reg.HeldWhyAt(id, "nasty.md"); got != "" {
		t.Fatalf("a name that starts as nas does: %q", got)
	}
	if code, b := f.upload(id, "", "y.md", "y"); code != 200 {
		t.Fatalf("an upload beside nas: %d %v", code, b)
	}
	if entries, _ := os.ReadDir(nas); len(entries) != 2 {
		t.Fatalf("written in nas: %v", entries)
	}

	// Back: no longer held, and the folder in it not indexed again.
	back()
	if _, err := f.s.builds.sync(id); err != nil {
		t.Fatal(err)
	}
	if l := f.library(id); len(heldOn(l)) != 0 {
		t.Fatalf("nas back: %v", heldOn(l))
	}
	if !at().Equal(deepAt) {
		t.Fatal("nas back: a folder that did not change was indexed again")
	}
	want(t, "nas back", f.hits("tapir", id), []string{"nas/deep/c.md"})

	// Rebuild uses the folder as it is.
	emptiedOut(t, nas, filepath.Join(f.dir, "nas-away"))
	f.s.builds.sync(id)
	if len(heldOn(f.library(id))) != 1 {
		t.Fatal("emptied again: not held")
	}
	if code, b := f.call("POST", "/api/libraries/"+id+"/rebuild", nil); code != 200 {
		t.Fatalf("rebuild: %d %v", code, b)
	}
	eventually(t, "the rebuild", func() bool {
		l := f.library(id)
		return l["build"].(map[string]any)["state"] == "ready" && len(heldOn(l)) == 0
	})
	want(t, "after Rebuild", f.hits("okapi", id), nil)
	if code, b := f.upload(id, "nas", "x.md", "x"); code != 200 {
		t.Fatalf("an upload into nas after Rebuild: %d %v", code, b)
	}
}

// The same for a drive inside the main library, whose card names Update
// index.
func TestADriveInsideTheMainLibraryIsKept(t *testing.T) {
	f := newBuildFixture(t)
	kb.Register(f.mux, f.a)
	nas := filepath.Join(f.kb, "nas")
	put(t, filepath.Join(f.kb, "projects", "gear.md"), "the gear ratio is odd\n")
	put(t, filepath.Join(nas, "n.md"), "notes on the narwhal\n")
	asMounts(t, nas)
	if code, b := f.call("POST", "/api/index/build", map[string]any{}); code != 200 {
		t.Fatalf("index main: %d %v", code, b)
	}
	eventually(t, "the main library's build", func() bool { return !f.s.ix().Indexing() && len(f.hits("narwhal", "kb")) > 0 })
	sweep := func() { f.s.ix().Sweep(context.Background(), func(string) {}) }
	sweep()
	back := emptiedOut(t, nas, filepath.Join(f.dir, "nas-away"))
	sweep()
	if l := f.library(libraries.PrimaryID); !slices.Equal(heldOn(l), []string{nas}) || l["empty"] != nil || l["writable"] != true {
		t.Fatalf("the main library's card: held %v, empty %v, writable %v", heldOn(l), l["empty"], l["writable"])
	}
	want(t, "nas kept", f.hits("narwhal", "kb"), []string{"nas/n.md"})
	why := nas + " is empty and is not the folder that was indexed, so its drive is probably not connected. Connect it, or press Update index to use the folder as it is."
	if code, b := f.upload("kb", "nas", "x.md", "x"); code != 403 || b["error"] != why {
		t.Fatalf("an upload into nas: %d %v", code, b)
	}
	if code, b := f.upload("kb", "projects", "y.md", "y"); code != 200 {
		t.Fatalf("an upload beside nas: %d %v", code, b)
	}
	back()
	sweep()
	if l := f.library(libraries.PrimaryID); len(heldOn(l)) != 0 {
		t.Fatalf("nas back: %v", heldOn(l))
	}
	if code, b := f.upload("kb", "nas", "x.md", "x"); code != 200 {
		t.Fatalf("an upload into nas, back: %d %v", code, b)
	}
}
