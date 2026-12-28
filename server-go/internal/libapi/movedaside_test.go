package libapi

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/index"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
)

// A folder that was no mount, moved aside and made again empty in its
// place (mv results results-old && mkdir results), or deleted and made
// again (rm -rf results && mkdir results), is followed, in a library and
// in the main folder: search has its files only under the new name, and
// a write in the new folder is taken.
func TestAFolderMovedAsideAndMadeAgainIsFollowed(t *testing.T) {
	f := newBuildFixture(t)
	kb.Register(f.mux, f.a)
	src := filepath.Join(f.dir, "lib")
	results := filepath.Join(src, "results")
	put(t, filepath.Join(src, "a.md"), "alpha notes\n")
	put(t, filepath.Join(results, "r.md"), "notes on the ratel\n")
	put(t, filepath.Join(results, "deep", "s.md"), "notes on the serval\n")
	id := f.addLocal(src, true)
	if _, err := f.s.builds.sync(id); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(results, filepath.Join(src, "results-old")); err != nil {
		t.Fatal(err)
	}
	os.Mkdir(results, 0o755)
	if _, err := f.s.builds.sync(id); err != nil {
		t.Fatal(err)
	}
	if l := f.library(id); len(heldOn(l)) != 0 {
		t.Fatalf("moved aside: held %v", heldOn(l))
	}
	want(t, "moved aside, ratel", f.hits("ratel", id), []string{"results-old/r.md"})
	want(t, "moved aside, serval", f.hits("serval", id), []string{"results-old/deep/s.md"})
	if code, b := f.upload(id, "results", "w.md", "notes on the wombat\n"); code != 200 {
		t.Fatalf("a write in the new folder: %d %v", code, b)
	}
	f.s.builds.followed(id)
	want(t, "the write in the new folder", f.hits("wombat", id), []string{"results/w.md"})

	if err := os.RemoveAll(results); err != nil {
		t.Fatal(err)
	}
	os.Mkdir(results, 0o755)
	if _, err := f.s.builds.sync(id); err != nil {
		t.Fatal(err)
	}
	if l := f.library(id); len(heldOn(l)) != 0 {
		t.Fatalf("deleted and made again: held %v", heldOn(l))
	}
	want(t, "deleted and made again, wombat", f.hits("wombat", id), nil)
	if code, b := f.upload(id, "results", "v.md", "notes on the vole\n"); code != 200 {
		t.Fatalf("a write after rm and mkdir: %d %v", code, b)
	}
	f.s.builds.followed(id)
	want(t, "the write after rm and mkdir", f.hits("vole", id), []string{"results/v.md"})

	// The main folder.
	mres := filepath.Join(f.kb, "results")
	put(t, filepath.Join(f.kb, "root.md"), "notes at the top\n")
	put(t, filepath.Join(mres, "r.md"), "notes on the genet\n")
	put(t, filepath.Join(mres, "deep", "s.md"), "notes on the civet\n")
	f.buildMain("genet")
	sweep := func() { f.s.ix().Sweep(context.Background(), func(string) {}) }
	sweep()
	if err := os.Rename(mres, filepath.Join(f.kb, "results-old")); err != nil {
		t.Fatal(err)
	}
	os.Mkdir(mres, 0o755)
	sweep()
	if l := f.library(libraries.PrimaryID); len(heldOn(l)) != 0 {
		t.Fatalf("main, moved aside: held %v", heldOn(l))
	}
	want(t, "main, moved aside, genet", f.hits("genet", "kb"), []string{"results-old/r.md"})
	want(t, "main, moved aside, civet", f.hits("civet", "kb"), []string{"results-old/deep/s.md"})
	if code, b := f.upload("kb", "results", "w.md", "notes on the jerboa\n"); code != 200 {
		t.Fatalf("main, a write in the new folder: %d %v", code, b)
	}
	eventually(t, "main, the write in the new folder", func() bool { return strings.Join(f.hits("jerboa", "kb"), ",") == "results/w.md" })

	if err := os.RemoveAll(mres); err != nil {
		t.Fatal(err)
	}
	os.Mkdir(mres, 0o755)
	sweep()
	if l := f.library(libraries.PrimaryID); len(heldOn(l)) != 0 {
		t.Fatalf("main, deleted and made again: held %v", heldOn(l))
	}
	want(t, "main, deleted and made again, jerboa", f.hits("jerboa", "kb"), nil)
	if code, b := f.upload("kb", "results", "v.md", "notes on the dormouse\n"); code != 200 {
		t.Fatalf("main, a write after rm and mkdir: %d %v", code, b)
	}
	eventually(t, "main, the write after rm and mkdir", func() bool { return strings.Join(f.hits("dormouse", "kb"), ",") == "results/v.md" })
}

// The same through the Studio: Rename results, then New folder results,
// within the follow's wait, so one follow reads both.
func TestARenameThenNewFolderInTheStudioIsFollowed(t *testing.T) {
	was := followWait
	followWait = time.Second
	t.Cleanup(func() { followWait = was })
	f := newBuildFixture(t)
	kb.Register(f.mux, f.a)
	src := filepath.Join(f.dir, "lib")
	put(t, filepath.Join(src, "a.md"), "alpha notes\n")
	put(t, filepath.Join(src, "results", "r.md"), "notes on the ratel\n")
	put(t, filepath.Join(src, "results", "deep", "s.md"), "notes on the serval\n")
	id := f.addLocal(src, true)
	if _, err := f.s.builds.sync(id); err != nil {
		t.Fatal(err)
	}
	renameThenNew := func(lib string) {
		t.Helper()
		if code, b := f.call("POST", "/api/kb/rename?library="+lib, map[string]any{"path": "results", "name": "results-old", "library": lib}); code != 200 {
			t.Fatalf("%s, rename: %d %v", lib, code, b)
		}
		if code, b := f.call("POST", "/api/kb/mkdir?library="+lib, map[string]any{"path": "results", "library": lib}); code != 200 {
			t.Fatalf("%s, new folder: %d %v", lib, code, b)
		}
	}
	renameThenNew(id)
	f.s.builds.followed(id)
	if l := f.library(id); len(heldOn(l)) != 0 {
		t.Fatalf("after the follow: held %v", heldOn(l))
	}
	want(t, "ratel", f.hits("ratel", id), []string{"results-old/r.md"})
	want(t, "serval", f.hits("serval", id), []string{"results-old/deep/s.md"})
	if _, err := f.s.builds.sync(id); err != nil {
		t.Fatal(err)
	}
	if l := f.library(id); len(heldOn(l)) != 0 {
		t.Fatalf("the next sync: held %v", heldOn(l))
	}
	if code, b := f.upload(id, "results", "w.md", "notes on the wombat\n"); code != 200 {
		t.Fatalf("a write in the new folder: %d %v", code, b)
	}
	f.s.builds.followed(id)
	want(t, "the write in the new folder", f.hits("wombat", id), []string{"results/w.md"})

	// The main folder, whose follows are index jobs.
	put(t, filepath.Join(f.kb, "root.md"), "notes at the top\n")
	put(t, filepath.Join(f.kb, "results", "r.md"), "notes on the genet\n")
	put(t, filepath.Join(f.kb, "results", "deep", "s.md"), "notes on the civet\n")
	f.buildMain("genet")
	sweep := func() { f.s.ix().Sweep(context.Background(), func(string) {}) }
	sweep()
	renameThenNew("kb")
	// The follow of a rename at the top is an index job; the sync after it
	// reads the folders.
	quiet := 0
	eventually(t, "main, the follow", func() bool {
		if f.s.ix().Indexing() {
			quiet = 0
			return false
		}
		quiet++
		return quiet >= 5
	})
	sweep()
	if l := f.library(libraries.PrimaryID); len(heldOn(l)) != 0 {
		t.Fatalf("main, after the follow: held %v", heldOn(l))
	}
	want(t, "main, genet", f.hits("genet", "kb"), []string{"results-old/r.md"})
	want(t, "main, civet", f.hits("civet", "kb"), []string{"results-old/deep/s.md"})
	if code, b := f.upload("kb", "results", "w.md", "notes on the jerboa\n"); code != 200 {
		t.Fatalf("main, a write in the new folder: %d %v", code, b)
	}
	eventually(t, "main, the write in the new folder", func() bool { return strings.Join(f.hits("jerboa", "kb"), ",") == "results/w.md" })
}

// A drive inside a library whose mount no pass has recorded yet, as at the
// first sync after the record began: kept, but not as another folder, so
// writes go on.
func TestADriveBeforeItsMountIsRecordedIsKeptAndWritable(t *testing.T) {
	f := newBuildFixture(t)
	kb.Register(f.mux, f.a)
	src := filepath.Join(f.dir, "drive")
	nas := filepath.Join(src, "nas")
	put(t, filepath.Join(src, "a.md"), "alpha notes\n")
	put(t, filepath.Join(nas, "b.md"), "beta notes on the okapi\n")
	asMounts(t, nas)
	id := f.addLocal(src, true)
	if _, err := f.s.builds.sync(id); err != nil {
		t.Fatal(err)
	}
	// The inodes' file as a Studio from before the record wrote it.
	at := index.InoPath(f.s.builds.stateFile(id))
	b, err := os.ReadFile(at)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]uint64
	json.Unmarshal(b, &m)
	for k := range m {
		if strings.Contains(k, "\x00") {
			delete(m, k)
		}
	}
	b, _ = json.Marshal(m)
	os.WriteFile(at, b, 0o644)

	emptiedOut(t, nas, filepath.Join(f.dir, "nas-away"))
	if _, err := f.s.builds.sync(id); err != nil {
		t.Fatal(err)
	}
	l := f.library(id)
	if !strings.Contains(strings.Join(heldOn(l), ","), nas) {
		t.Fatalf("held %v", heldOn(l))
	}
	want(t, "nas kept", f.hits("okapi", id), []string{"nas/b.md"})
	if code, b := f.upload(id, "nas", "w.md", "notes on the wombat\n"); code != 200 {
		t.Fatalf("a write in nas: %d %v", code, b)
	}
}

// buildMain builds the main library's index and waits till word is found.
func (f *buildFixture) buildMain(word string) {
	f.t.Helper()
	if code, b := f.call("POST", "/api/index/build", map[string]any{}); code != 200 {
		f.t.Fatalf("index main: %d %v", code, b)
	}
	eventually(f.t, "the main library's build", func() bool { return !f.s.ix().Indexing() && len(f.hits(word, "kb")) > 0 })
}
