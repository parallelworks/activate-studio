package libapi

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/index"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// vectorsIn counts the passages and vectors in an index tree.
func vectorsIn(t *testing.T, tree string) (chunks, vectors int) {
	t.Helper()
	filepath.WalkDir(tree, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "db.db" {
			return nil
		}
		has, err := exec.Command(filepath.Join(testGufi, "gufi_sqlite3"), p, "SELECT count(*) FROM sqlite_master WHERE name = 'gvec';").CombinedOutput()
		if err != nil || strings.TrimSpace(string(has)) != "1" {
			return nil
		}
		out, err := exec.Command(filepath.Join(testGufi, "gufi_sqlite3"), p,
			"SELECT (SELECT count(*) FROM gchunks) || ' ' || (SELECT count(*) FROM gvec);").CombinedOutput()
		if err != nil || strings.Contains(string(out), "Error") {
			t.Fatalf("vectors in %s: %s %v", p, out, err)
		}
		if f := strings.Fields(string(out)); len(f) == 2 {
			c, _ := strconv.Atoi(f[0])
			v, _ := strconv.Atoi(f[1])
			chunks, vectors = chunks+c, vectors+v
		}
		return nil
	})
	return chunks, vectors
}

// emptied makes src an empty folder, as a mount point with its drive not
// connected is, with what a file manager and a file system leave in one;
// the files go to src-away. back puts them back.
func emptied(t *testing.T, src string) (back func()) {
	t.Helper()
	away := src + "-away"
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

func (f *buildFixture) gapOf(id string) *libraries.Omission {
	for _, x := range f.s.Reg.List(f.s.kbLabel(), libraries.Deployment) {
		if x.ID == id {
			return f.s.Reg.Gap(x, true, true)
		}
	}
	f.t.Fatalf("no library %s", id)
	return nil
}

// refused says a write was refused with why, as every write in a library
// whose folder is held is.
func (f *buildFixture) refused(id, why string) {
	f.t.Helper()
	if code, b := f.upload(id, "", "new.md", "new"); code != 403 || b["error"] != why {
		f.t.Fatalf("an upload in %s: %d %v", id, code, b)
	}
	if code, b := f.call("POST", "/api/kb/mkdir?library="+id, map[string]any{"path": "new"}); code != 403 || b["error"] != why {
		f.t.Fatalf("a new folder in %s: %d %v", id, code, b)
	}
}

// A folder library whose folder a sync finds with nothing at all in it, and
// another folder than the one indexed, as a drive not connected leaves it,
// keeps its index as it was, with its passages and vectors; its card and
// search say so, and nothing is written in it. Its files back, the next
// sync goes on with nothing indexed again that did not change, and the
// line goes. Rebuild empties the index. A folder its owner empties, the
// same folder, syncs as before; one with no inode recorded is held but
// written in; a folder empty from the start, or emptied by a delete in the
// Studio, syncs as before.
func TestAFolderFoundEmptyKeepsItsIndex(t *testing.T) {
	if out, err := exec.Command(filepath.Join(testGufi, "gufi_sqlite3"), ":memory:", "SELECT vec_version();").CombinedOutput(); err != nil || strings.Contains(string(out), "Error") {
		t.Skip("no gufi_sqlite3 with sqlite-vec")
	}
	f := newBuildFixture(t)
	kb.Register(f.mux, f.a)

	src := filepath.Join(f.dir, "drive")
	put(t, filepath.Join(src, "a.md"), "alpha notes\n")
	put(t, filepath.Join(src, "sub", "b.md"), "beta notes on the okapi\n")
	id := f.addLocal(src, true)
	tree := f.library(id)["indexRoot"].(string)
	addVectors(t, tree, "b.md", 1)
	chunks, vectors := vectorsIn(t, tree)
	if chunks != 2 || vectors != 2 {
		t.Fatalf("the vectors made: %d passages, %d vectors", chunks, vectors)
	}
	subDB := filepath.Join(tree, "sub", "db.db")
	stOf := func() time.Time {
		st, err := os.Stat(subDB)
		if err != nil {
			t.Fatal(err)
		}
		return st.ModTime()
	}
	subAt := stOf()

	back := emptied(t, src)
	done, err := f.s.builds.sync(id)
	if err != nil || len(done) != 0 {
		t.Fatalf("a sync of the folder found empty: %v %v", done, err)
	}
	l := f.library(id)
	if l["empty"] != src || l["missing"] != nil {
		t.Fatalf("its card: empty %v missing %v", l["empty"], l["missing"])
	}
	if b := l["build"].(map[string]any); b["state"] != "ready" || b["error"] != nil || cardFiles(l) != 2 {
		t.Fatalf("its build after the sync: %v", b)
	}
	want(t, "found empty", f.hits("beta", id), []string{"sub/b.md"})
	want(t, "found empty", f.hits("alpha", id), []string{"a.md"})
	if c, v := vectorsIn(t, tree); c != chunks || v != vectors {
		t.Fatalf("found empty: %d passages, %d vectors, were %d, %d", c, v, chunks, vectors)
	}
	if g := f.gapOf(id); g == nil || !g.Partial || g.Reason != "its folder, "+src+", is empty now; results are from its last pass" {
		t.Fatalf("what search says: %+v", g)
	}
	why := src + " is empty and is not the folder that was indexed, so its drive is probably not connected. Connect it, or press Rebuild to use the folder as it is."
	if l["emptyOther"] != true || l["writable"] != false || l["writeChoice"].(map[string]any)["why"] != why || f.s.Reg.HeldWhy(id) != why || l["heldWhy"] != why || l["readOnlyWhy"] != nil {
		t.Fatalf("held, its card: %v %v %v %v %v", l["emptyOther"], l["writable"], l["writeChoice"], l["heldWhy"], l["readOnlyWhy"])
	}
	f.refused(id, why)
	if entries, _ := os.ReadDir(src); len(entries) != 2 {
		t.Fatalf("written in the folder held: %v", entries)
	}
	// Again: the same.
	if done, err := f.s.builds.sync(id); err != nil || len(done) != 0 || f.library(id)["empty"] != src {
		t.Fatalf("a second sync: %v %v %v", done, err, f.library(id)["empty"])
	}

	// Its files back: the folder above them was moved here, so it is
	// read again alone; the folder in it and its vectors are as they were.
	back()
	done, err = f.s.builds.sync(id)
	if err != nil || !slices.Equal(done, []string{"(top folder)"}) {
		t.Fatalf("the sync with its files back: %v %v", done, err)
	}
	if l := f.library(id); l["empty"] != nil || l["emptyOther"] != nil || l["heldWhy"] != nil || l["writable"] != true || l["build"].(map[string]any)["error"] != nil {
		t.Fatalf("its files back, the card: %v %v %v", l["empty"], l["writable"], l["build"])
	}
	if !stOf().Equal(subAt) {
		t.Fatal("the folder in it was indexed again")
	}
	if c, v := vectorsIn(t, tree); c != chunks || v != vectors {
		t.Fatalf("its files back: %d passages, %d vectors, were %d, %d", c, v, chunks, vectors)
	}
	if g := f.gapOf(id); g != nil {
		t.Fatalf("search, its files back: %+v", g)
	}
	want(t, "its files back", f.hits("beta", id), []string{"sub/b.md"})

	// Another folder again: Rebuild uses it as it is, and empties the index.
	emptied(t, src)
	f.s.builds.sync(id)
	if f.library(id)["empty"] != src {
		t.Fatal("emptied again: no line")
	}
	if code, b := f.call("POST", "/api/libraries/"+id+"/rebuild", nil); code != 200 {
		t.Fatalf("rebuild: %d %v", code, b)
	}
	eventually(t, "the rebuild", func() bool {
		b := f.library(id)["build"].(map[string]any)
		return b["state"] == "ready" && cardFiles(f.library(id)) == 1
	})
	if l := f.library(id); l["empty"] != nil {
		t.Fatalf("after Rebuild: %v", l["empty"])
	}
	want(t, "after Rebuild", f.hits("beta", id), nil)
	if done, err := f.s.builds.sync(id); err != nil || len(done) != 0 || f.library(id)["empty"] != nil {
		t.Fatalf("a sync after Rebuild: %v %v %v", done, err, f.library(id)["empty"])
	}
	if code, b := f.upload(id, "", "new.md", "new"); code != 200 {
		t.Fatalf("an upload after Rebuild: %d %v", code, b)
	}

	// Emptied by its owner: the same folder, so it syncs as before, with
	// no line, and takes writes.
	own := filepath.Join(f.dir, "own")
	put(t, filepath.Join(own, "c.md"), "gamma\n")
	put(t, filepath.Join(own, "sub", "d.md"), "delta\n")
	wid := f.addLocal(own, true)
	os.RemoveAll(filepath.Join(own, "c.md"))
	os.RemoveAll(filepath.Join(own, "sub"))
	if done, err := f.s.builds.sync(wid); err != nil || len(done) == 0 {
		t.Fatalf("a sync of a folder its owner emptied: %v %v", done, err)
	}
	if l := f.library(wid); l["empty"] != nil || cardFiles(l) != 0 || l["writable"] != true {
		t.Fatalf("emptied by its owner: %v %v %v", l["empty"], l["build"], l["writable"])
	}
	want(t, "emptied by its owner", f.hits("gamma", wid), nil)

	// No inode recorded (an index of an earlier version): a whole folder
	// syncs as always; emptied, it is held with the line, and written in.
	old := filepath.Join(f.dir, "old")
	put(t, filepath.Join(old, "e.md"), "epsilon\n")
	put(t, filepath.Join(old, "sub", "f.md"), "zeta\n")
	oldID := f.addLocal(old, true)
	forget := func() {
		state := f.s.builds.stateFile(oldID)
		os.Remove(index.InoPath(state))
		os.Remove(index.CtimePath(state))
	}
	forget()
	put(t, filepath.Join(old, "g.md"), "eta\n")
	if _, err := f.s.builds.sync(oldID); err != nil || f.library(oldID)["empty"] != nil {
		t.Fatalf("the first sync of an earlier version's index: %v %v", err, f.library(oldID)["empty"])
	}
	want(t, "an earlier version's index", f.hits("eta", oldID), []string{"g.md"})
	want(t, "an earlier version's index", f.hits("zeta", oldID), []string{"sub/f.md"})
	forget()
	for _, n := range []string{"e.md", "g.md", "sub"} {
		os.RemoveAll(filepath.Join(old, n))
	}
	f.s.builds.sync(oldID)
	if l := f.library(oldID); l["empty"] != old || l["emptyOther"] != nil || l["writable"] != true || f.s.Reg.HeldWhy(oldID) != "" {
		t.Fatalf("no inode recorded, emptied: %v %v %v", l["empty"], l["emptyOther"], l["writable"])
	}
	want(t, "no inode recorded, emptied", f.hits("zeta", oldID), []string{"sub/f.md"})
	if code, b := f.upload(oldID, "", "h.md", "theta"); code != 200 {
		t.Fatalf("an upload with no inode recorded: %d %v", code, b)
	}

	// Empty from the start: no line, at its build or any sync.
	none := filepath.Join(f.dir, "none")
	put(t, filepath.Join(none, ".DS_Store"), "finder")
	nid := f.addLocal(none, true)
	for range 2 {
		if _, err := f.s.builds.sync(nid); err != nil || f.library(nid)["empty"] != nil {
			t.Fatalf("a folder empty from the start: %v %v", err, f.library(nid)["empty"])
		}
	}
	if g := f.gapOf(nid); g != nil && strings.Contains(g.Reason, "empty") {
		t.Fatalf("search, of a folder empty from the start: %+v", g)
	}

	// The last file deleted in the Studio: followed, with no line.
	one := filepath.Join(f.dir, "one")
	put(t, filepath.Join(one, "x.md"), "xenon\n")
	oid := f.addLocal(one, true)
	if code, b := f.call("POST", "/api/kb/delete?library="+oid, map[string]any{"paths": []string{"x.md"}}); code != 200 {
		t.Fatalf("delete: %d %v", code, b)
	}
	eventually(t, "the delete followed", func() bool { return len(f.hits("xenon", oid)) == 0 })
	if _, err := f.s.builds.sync(oid); err != nil {
		t.Fatal(err)
	}
	if l := f.library(oid); l["empty"] != nil || cardFiles(l) != 0 {
		t.Fatalf("the last file deleted in the Studio: %v %v", l["empty"], l["build"])
	}
}

// The main library's folder found with nothing at all in it, another than
// the one indexed: its card and search say so, as of a folder library, and
// nothing is written in it, till its files are back. Its folder not there
// at all: the same, as Folder not found.
func TestTheMainFolderFoundEmptyOnItsCard(t *testing.T) {
	f := newBuildFixture(t)
	kb.Register(f.mux, f.a)
	put(t, filepath.Join(f.kb, "projects", "gear.md"), "the gear ratio is odd\n")
	if code, b := f.call("POST", "/api/index/build", map[string]any{}); code != 200 {
		t.Fatalf("index main: %d %v", code, b)
	}
	eventually(t, "the main library's build", func() bool { return !f.s.ix().Indexing() && len(f.hits("gear", "kb")) > 0 })
	sweep := func() { f.s.ix().Sweep(context.Background(), func(string) {}) }
	sweep()
	back := emptied(t, f.kb)
	sweep()
	if l := f.library(libraries.PrimaryID); l["empty"] != f.kb {
		t.Fatalf("the main library's card: %v", l["empty"])
	}
	if g := f.gapOf(libraries.PrimaryID); g == nil || !g.Partial || g.Reason != "its folder, "+f.kb+", is empty now; results are from its last pass" {
		t.Fatalf("what search says: %+v", g)
	}
	want(t, "found empty", f.hits("gear", "kb"), []string{"projects/gear.md"})
	mainWhy := f.kb + " is empty and is not the folder that was indexed, so its drive is probably not connected. Connect it, or press Update index to use the folder as it is."
	f.refused("kb", mainWhy)
	if l := f.library(libraries.PrimaryID); l["emptyOther"] != true || l["writable"] != false || l["heldWhy"] != mainWhy || l["readOnlyWhy"] != nil {
		t.Fatalf("the main library held: %v %v %v %v", l["emptyOther"], l["writable"], l["heldWhy"], l["readOnlyWhy"])
	}
	back()
	sweep()
	if l := f.library(libraries.PrimaryID); l["empty"] != nil {
		t.Fatalf("its files back: %v", l["empty"])
	}
	if g := f.gapOf(libraries.PrimaryID); g != nil {
		t.Fatalf("search, its files back: %+v", g)
	}
	if code, b := f.upload("kb", "", "back.md", "back"); code != 200 {
		t.Fatalf("an upload with its files back: %d %v", code, b)
	}

	// Not there at all.
	away := f.kb + "-gone"
	if err := os.Rename(f.kb, away); err != nil {
		t.Fatal(err)
	}
	sweep()
	if l := f.library(libraries.PrimaryID); l["missing"] != f.kb || l["writable"] != false {
		t.Fatalf("the main folder not there: %v %v", l["missing"], l["writable"])
	}
	if g := f.gapOf(libraries.PrimaryID); g == nil || g.Reason != "its folder, "+f.kb+", is not there now; results are from its last pass" {
		t.Fatalf("search, the main folder not there: %+v", g)
	}
	f.refused("kb", libraries.FolderGone)
	if _, err := os.Stat(f.kb); err == nil {
		t.Fatal("the main folder made again")
	}
	want(t, "the main folder not there", f.hits("gear", "kb"), []string{"projects/gear.md"})
	os.Rename(away, f.kb)
	if l := f.library(libraries.PrimaryID); l["missing"] != nil || l["writable"] != true {
		t.Fatalf("the main folder back: %v %v", l["missing"], l["writable"])
	}
}
