package userlibs

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/remote"
)

// extOnlyStandIn is a large index built with GUFI's own tools, in small: a
// GUFI index of src four levels deep whose text and vectors are only in
// GUFI's common external databases (ext_assets, ext_bm25, ext_vectors in an
// ext_ur.db beside each db.db), with no words, gchunks, gvec or gvecmodel in
// any folder. minLevel leaves the folders above it without shards.
func extOnlyStandIn(t *testing.T, gufi, home string, minLevel int) string {
	t.Helper()
	if out, _ := exec.Command(filepath.Join(gufi, "gufi_query"), "-h").CombinedOutput(); !strings.Contains(string(out), "--external-copy") {
		t.Skip("gufi_query has no --external-copy")
	}
	src := filepath.Join(home, "big")
	for _, f := range []string{"heron.txt", "a/kestrel.txt", "a/b/osprey.txt", "a/b/c/budget.txt", "d/notes.txt"} {
		write(t, filepath.Join(src, f), "text of "+f+"\n")
	}
	idx := filepath.Join(home, "bigidx")
	os.MkdirAll(idx, 0o755)
	if out, err := exec.Command(filepath.Join(gufi, "gufi_dir2index"), "-x", src, idx).CombinedOutput(); err != nil {
		t.Fatalf("gufi_dir2index: %v %s", err, out)
	}
	tree := filepath.Join(idx, "big")
	n := 0
	filepath.Walk(tree, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.Name() != "db.db" {
			return nil
		}
		rel, _ := filepath.Rel(tree, filepath.Dir(p))
		level := 0
		if rel != "." {
			level = len(strings.Split(rel, "/"))
		}
		if level < minLevel {
			return nil
		}
		sql := gufiShard + "ATTACH '" + p + "' AS t;" +
			"INSERT INTO ext_assets SELECT name, CAST(inode AS TEXT), mtime, 'fs', 'file', name FROM t.entries WHERE type = 'f';" +
			"INSERT INTO ext_bm25 SELECT CAST(inode AS TEXT), mtime, 'fs', name, name, 0, 'text of ' || replace(name, '.', ' ') FROM t.entries WHERE type = 'f';" +
			"INSERT INTO ext_vectors SELECT CAST(inode AS TEXT), mtime, 'sentence-transformers/all-MiniLM-L6-v2', 384, name, zeroblob(16) FROM t.entries WHERE type = 'f';"
		if out, err := exec.Command(filepath.Join(gufi, "gufi_sqlite3"), filepath.Join(filepath.Dir(p), "ext_ur.db"), sql).CombinedOutput(); err != nil {
			t.Fatalf("shard: %v %s", err, out)
		}
		n++
		return nil
	})
	if n == 0 {
		t.Fatal("no shard was written")
	}
	return tree
}

// shortWalks makes the connection test's walks of the whole index run long.
func shortWalks(t *testing.T, count, ext time.Duration) {
	c, e := countFor, extFor
	countFor, extFor = count, ext
	t.Cleanup(func() { countFor, extFor = c, e })
}

// libraryOf is the library a search scopes, from the definitions stored.
func (h *harness) libraryOf(id string) libraries.Library {
	h.t.Helper()
	ix := filepath.Join(h.dir, "ix")
	reg := libraries.New(libraries.Options{KBRoot: filepath.Join(h.dir, "kb"), IndexBase: ix, GufiIndex: filepath.Join(ix, "gufi", "kb"),
		GufiBin: filepath.Join(h.dir, "no-local-gufi"), Getenv: func(string) string { return "" }, SSHSite: remote.SSHSite})
	libs, _, err := reg.Scope(context.Background(), []string{id}, libraries.ViewerOf(""), "kb")
	if err != nil || len(libs) != 1 {
		h.t.Fatalf("scope: %v %v", libs, err)
	}
	l := libs[0]
	if reg.Lacks(l, "fullText") || !reg.WordsSearched(l) {
		h.t.Errorf("%s is taken to have no text: %+v", id, l)
	}
	if reg.Lacks(l, "vectors") {
		h.t.Errorf("%s is taken to have no vectors: %+v", id, l)
	}
	return l
}

// counted waits for the counts in the background.
func (h *harness) counted() {
	h.t.Helper()
	for i := 0; h.m.countsLeft() > 0; i++ {
		if i > 600 {
			h.t.Fatal("the count in the background did not finish")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func holdCounts(t *testing.T, bg time.Duration) {
	b := bgCountFor
	bgCountFor = bg
	t.Cleanup(func() { bgCountFor = b })
}

// A large index in GUFI's format alone, connected over ssh, whose
// whole-tree count runs past the connection test's limit: the test samples
// its top levels and says its text is in GUFI's external databases and that
// the count goes on; the library is added with that sample, searched by
// words and meaning at once and read both ways; the count goes on in the
// background and is stored with it when done, and Refresh does the same.
func TestLargeExtOnlyIndexOverSSHIsCountedInTheBackground(t *testing.T) {
	gufi := needGufi(t)
	h, home, _ := sshHarness(t)
	extOnlyStandIn(t, gufi, home, 0)
	spec := map[string]any{"destination": "me@linux-box", "port": 2222, "label": "Big", "indexRoot": "~/bigidx/big", "gufiBin": gufi}
	for _, c := range []struct {
		what       string
		count, ext time.Duration
		says       string
	}{
		{"the count runs long", time.Millisecond, time.Minute, `^\S+/bigidx/big has a db\.db\. In its top three levels, its text is in GUFI's external databases, with vectors, so search covers the words in its files now\. Counting its directories took over a minute, so it goes on in the background once the library is added\. Until it is done, search reads GUFI's external databases in every folder and the Studio's own tables wherever a folder has them\.$`},
		{"the look for text runs long", time.Minute, time.Millisecond, `^A GUFI index of 5 directories and 5 files\. In its top three levels, its text is in GUFI's external databases, with vectors, so search covers the words in its files now\. Looking through the whole index for text took over a minute, so it goes on`},
	} {
		shortWalks(t, c.count, c.ext)
		// The count in the background runs long too, at first.
		holdCounts(t, time.Millisecond)
		r := h.post("/api/user-libraries/ssh/test", spec)
		if r.Body["ok"] != true {
			t.Fatalf("%s: %v", c.what, r.Body)
		}
		match(t, stepDetail(r, "index"), c.says, c.what+": index step")
		for _, s := range r.Body["steps"].([]any) {
			if m := s.(map[string]any); m["name"] == "index" && (m["warn"] != true || m["short"] != "Still counting") {
				t.Errorf("%s: the index step warns that the count goes on: %v", c.what, m)
			}
		}
		added := h.post("/api/user-libraries/ssh", spec)
		if added.Status != 200 {
			t.Fatalf("%v", added.Body)
		}
		h.counted()
		d := h.m.Users.Load("single")[0]
		if d.ExtFound == nil || !d.ExtFound.Partial || !d.ExtFound.Text || !d.ExtFound.Vectors || d.FullText == nil || !*d.FullText {
			t.Fatalf("%s: stored with what its top levels hold: %+v %v", c.what, d.ExtFound, d.FullText)
		}
		l := h.libraryOf(d.ID)
		if !l.ExtCounting || l.ExtText || l.ExtVectorsOnly || !l.Caps.FullText || !l.Caps.ExtText || !l.Caps.ExtVectors {
			t.Errorf("%s: read both ways until counted: %+v", c.what, l)
		}
		eq(t, h.library(d.ID)["counting"], true, c.what+": listed as being counted")

		// Refresh runs long as well, and this time the count in the
		// background finishes: the whole index is stored, its text and
		// vectors in GUFI's external databases alone.
		holdCounts(t, time.Hour)
		again := h.post("/api/user-libraries/"+d.ID+"/refresh", map[string]any{})
		eq(t, again.Status, 200, "refresh")
		h.counted()
		d = h.m.Users.Load("single")[0]
		if d.ExtFound == nil || d.ExtFound.Partial || !d.ExtFound.TextOnly() || !d.ExtFound.VectorsOnly() || d.Directories == nil || *d.Directories != 5 || d.Files == nil || *d.Files != 5 {
			t.Errorf("%s: counted in the background: %+v dirs %v files %v", c.what, d.ExtFound, d.Directories, d.Files)
		}
		l = h.libraryOf(d.ID)
		if l.ExtCounting || !l.ExtText || !l.ExtVectorsOnly {
			t.Errorf("%s: read from the shards alone once counted: %+v", c.what, l)
		}
		eq(t, h.library(d.ID)["counting"], nil, c.what+": no longer listed as being counted")
		eq(t, h.library(d.ID)["directories"], 5.0, c.what+": its directories listed")
		h.do("DELETE", "/api/user-libraries/"+d.ID, nil)
	}
}

// The same over pw ssh, with text only below the levels sampled: the test
// finds none at the top and says so, and the library is still searched by
// words and meaning, never taken to have none, until its count in the
// background finds the text; a count stopped by a restart starts again from
// the library list.
func TestLargeIndexWithTextDeepOverPw(t *testing.T) {
	gufi := needGufi(t)
	h, home := pwHarness(t)
	extOnlyStandIn(t, gufi, home, 3)
	shortWalks(t, time.Millisecond, time.Minute)
	holdCounts(t, time.Millisecond)
	spec := map[string]any{"cluster": "cluster-a", "indexRoot": "~/bigidx/big", "gufiBin": gufi}
	r := h.post("/api/user-libraries/pw/test", spec)
	if r.Body["ok"] != true {
		t.Fatalf("%v", r.Body)
	}
	match(t, stepDetail(r, "index"), `has a db\.db\. Its top three levels hold no text or vectors\. Counting its directories took over a minute, so it goes on in the background once the library is added\.`, "index step")
	added := h.post("/api/user-libraries/pw", spec)
	if added.Status != 200 {
		t.Fatalf("%v", added.Body)
	}
	h.counted()
	d := h.m.Users.Load("single")[0]
	if d.ExtFound == nil || !d.ExtFound.Partial || d.ExtFound.Text {
		t.Fatalf("stored as being counted: %+v", d.ExtFound)
	}
	l := h.libraryOf(d.ID)
	if !l.ExtCounting || l.ExtText {
		t.Errorf("read both ways until counted: %+v", l)
	}

	// The list does not count it again within the hour after a count that
	// failed; after a restart it does, and finds the text.
	holdCounts(t, time.Hour)
	h.listing()
	eq(t, h.m.countsLeft(), 0, "no count again within the hour")
	if d := h.m.Users.Load("single")[0]; !d.ExtFound.Counting() {
		t.Fatalf("counted again within the hour: %+v", d.ExtFound)
	}
	h.m.counts = bgCounts{}
	h.listing()
	h.counted()
	d = h.m.Users.Load("single")[0]
	if d.ExtFound == nil || d.ExtFound.Partial || !d.ExtFound.TextOnly() || d.FullText == nil || !*d.FullText || d.Directories == nil || *d.Directories != 5 {
		t.Errorf("counted after the restart: %+v %v", d.ExtFound, d.FullText)
	}
	if l := h.libraryOf(d.ID); !l.ExtText || l.ExtCounting {
		t.Errorf("read from the shards alone once counted: %+v", l)
	}
}

// A count in the background is listed as going on until what it found is
// stored: one taken off the list first left a moment in which a caller
// waiting for the list to empty read the library as still being counted
// (TestLargeExtOnlyIndexOverSSHIsCountedInTheBackground failed so, now
// and then, in CI). Here the store is held while the count runs, so the
// count finishes its walks and waits to store them; it stays listed.
func TestACountInTheBackgroundIsListedUntilItIsStored(t *testing.T) {
	gufi := needGufi(t)
	h, home, _ := sshHarness(t)
	extOnlyStandIn(t, gufi, home, 0)
	spec := map[string]any{"destination": "me@linux-box", "port": 2222, "label": "Big", "indexRoot": "~/bigidx/big", "gufiBin": gufi}
	shortWalks(t, time.Millisecond, time.Minute)
	holdCounts(t, time.Millisecond)
	if added := h.post("/api/user-libraries/ssh", spec); added.Status != 200 {
		t.Fatalf("%v", added.Body)
	}
	h.counted()
	d := h.m.Users.Load("single")[0]
	if !d.ExtFound.Counting() {
		t.Fatalf("stored as counted already: %+v", d.ExtFound)
	}

	holdCounts(t, time.Hour)
	held, release := make(chan struct{}), make(chan struct{})
	go h.m.Users.Modify("single", func(defs []libraries.UserDef) ([]libraries.UserDef, error) {
		close(held)
		<-release
		return defs, nil
	})
	<-held
	h.m.countLater("single", &d, "", true)
	// The walks of this small index take well under a second; the count
	// then waits for the store.
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if h.m.countsLeft() == 0 {
			close(release)
			t.Fatal("the count was taken off the list before what it found was stored")
		}
	}
	close(release)
	h.counted()
	if d := h.m.Users.Load("single")[0]; d.ExtFound.Counting() || d.Directories == nil || *d.Directories != 5 {
		t.Errorf("once off the list, the count is stored: %+v dirs %v", d.ExtFound, d.Directories)
	}
}
