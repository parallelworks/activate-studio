package extdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// inSpread is how many ext_assets rows a spread tree's db holds of inode.
func inSpread(t *testing.T, s Spread, inode uint64) int {
	t.Helper()
	db, err := sql.Open("sqlite", sqliteuri.File(s.Path(inode), "mode=ro"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	db.QueryRow("SELECT count(*) FROM ext_assets WHERE inode = ?", InodeArg(inode)).Scan(&n)
	return n
}

// leftIn lists the files of a spread tree that are neither a db nor its
// configuration.
func leftIn(t *testing.T, top string) []string {
	t.Helper()
	var out []string
	filepath.WalkDir(top, func(p string, d fs.DirEntry, err error) error {
		// The tree's record of its loads stays.
		if err == nil && !d.IsDir() && !strings.HasSuffix(p, ".db") && !strings.HasSuffix(p, ".sql") && !(strings.HasPrefix(d.Name(), ".load-") && !strings.HasSuffix(p, ".new")) {
			out = append(out, strings.TrimPrefix(p, top+"/"))
		}
		return nil
	})
	return out
}

// A load that stops partway (here, before the third of its four dbs is in
// place) leaves files out of the spread tree. The next write's export
// passes those files by, as the artifact holds them: it put nothing, and
// loaded nothing, so they never reached the shards. The tree now records
// from when it may lack records, and the next write loads those.
func TestConvertTreeAfterAStoppedLoadLoadsEveryFile(t *testing.T) {
	bin := convertBin(t)
	files := map[string]string{"heron.txt": "the heron colony", "kestrel.txt": "kestrel survey", "osprey.txt": "osprey nest count", "plover.txt": "plover chicks"}
	src, tree := studioTree(t, bin, files, nil, nil)
	entries, _, _, err := readEntries(filepath.Join(tree, "db.db"))
	if err != nil || len(entries) != 4 {
		t.Fatalf("%v %v", entries, err)
	}
	lib := filepath.Join(t.TempDir(), ".extdb")
	s := Spread{Top: filepath.Join(lib, "spread"), Prefix: Prefix, Fsid: FsidFolder("test:/")}
	placed := 0
	beforeLink = func(string) error {
		if placed++; placed == 3 {
			panic("stopped")
		}
		return nil
	}
	defer func() { beforeLink = func(string) error { return nil } }()
	opts := ConvertOptions{Dir: lib, Source: src, Fsid: "test:/", GufiBin: bin}
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("the load did not stop")
			}
		}()
		ConvertTree(context.Background(), tree, opts)
	}()
	beforeLink = func(string) error { return nil }
	in := 0
	for _, e := range entries {
		in += inSpread(t, s, e.Inode)
	}
	if in != 2 {
		t.Fatalf("the stopped load put %d files in the spread tree, want 2", in)
	}

	rep, err := ConvertTree(context.Background(), tree, opts)
	if err != nil || rep.Files != 4 || rep.Error != "" {
		t.Fatalf("the next write: %+v %v", rep, err)
	}
	for _, e := range entries {
		if n := inSpread(t, s, e.Inode); n != 1 {
			t.Errorf("%s: %d records in the spread tree", e.Name, n)
		}
	}
	if got := walk(t, bin, tree, "plover", searchLimits(), nil, "fts"); len(got) != 1 {
		t.Errorf("words: %v", got)
	}
	if left := leftIn(t, s.Top); len(left) != 0 {
		t.Errorf("left in the spread tree: %v", left)
	}
	if st := readState(s.stateFile(filepath.Join(lib, ArtifactFile))); !st.known || st.token != "" {
		t.Errorf("the tree's record of its loads: %+v", st)
	}
}

// An export that stops partway (here, at its third file) has put some
// files in the artifact. The next write's export passes those by, and
// loaded only what it put itself, so they never reached the spread tree or
// the shards, and the folder kept its own tables for good. The tree now
// records from when it may lack records, and the next write loads those.
func TestConvertTreeAfterAStoppedExportLoadsEveryFile(t *testing.T) {
	bin := convertBin(t)
	files := map[string]string{"heron.txt": "the heron colony", "kestrel.txt": "kestrel survey", "osprey.txt": "osprey nest count", "plover.txt": "plover chicks"}
	src, tree := studioTree(t, bin, files, nil, nil)
	lib := filepath.Join(t.TempDir(), ".extdb")
	n := 0
	stop := func(name string) string {
		if n++; n == 3 {
			panic("stopped")
		}
		return "document"
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("the export did not stop")
			}
		}()
		ConvertTree(context.Background(), tree, ConvertOptions{Dir: lib, Source: src, Fsid: "test:/", GufiBin: bin, Route: stop})
	}()
	a, err := Create(filepath.Join(lib, ArtifactFile))
	if err != nil {
		t.Fatal(err)
	}
	states, _ := a.States()
	a.Close()
	if len(states) != 2 {
		t.Fatalf("the stopped export put %d files, want 2", len(states))
	}
	// It ran a minute before the next write.
	db, err := sql.Open("sqlite", filepath.Join(lib, ArtifactFile))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE studio_extract_files SET at = at - 60"); err != nil {
		t.Fatal(err)
	}
	db.Close()

	rep, err := ConvertTree(context.Background(), tree, ConvertOptions{Dir: lib, Source: src, Fsid: "test:/", GufiBin: bin})
	if err != nil || rep.Files != 4 || rep.Dropped != 1 || rep.Error != "" {
		t.Fatalf("the next write: %+v %v", rep, err)
	}
	s := Spread{Top: filepath.Join(lib, "spread"), Prefix: Prefix, Fsid: FsidFolder("test:/")}
	entries, _, _, _ := readEntries(filepath.Join(tree, "db.db"))
	for _, e := range entries {
		if n := inSpread(t, s, e.Inode); n != 1 {
			t.Errorf("%s: %d records in the spread tree", e.Name, n)
		}
	}
}

// New dbs are written beside their place and put there whole; nothing of
// the load is left, and its mark goes. A load of another artifact is not
// marked by it.
// A library an earlier Studio converted, whose artifact lacks files its
// spread tree holds (begun again, say): the first write of this version
// writes the folder again, and no file leaves the shards.
func TestConvertTreeKeepsWhatTheArtifactLacks(t *testing.T) {
	bin := convertBin(t)
	files := map[string]string{"heron.txt": "the heron colony", "kestrel.txt": "kestrel survey", "osprey.txt": "osprey nest count", "plover.txt": "plover chicks"}
	src, tree := studioTree(t, bin, files, nil, nil)
	lib := filepath.Join(t.TempDir(), ".extdb")
	o := ConvertOptions{Dir: lib, Source: src, Fsid: "test:/", GufiBin: bin}
	if rep, err := ConvertTree(context.Background(), tree, o); err != nil || rep.Files != 4 {
		t.Fatalf("the conversion: %+v %v", rep, err)
	}
	entries, _, _, _ := readEntries(filepath.Join(tree, "db.db"))
	db, err := sql.Open("sqlite", filepath.Join(lib, ArtifactFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries[:2] {
		for _, q := range []string{
			"DELETE FROM ext_bm25 WHERE asset_id IN (SELECT asset_id FROM ext_assets WHERE inode = ?)",
			"DELETE FROM studio_vectors WHERE asset_id IN (SELECT asset_id FROM ext_assets WHERE inode = ?)",
			"DELETE FROM ext_assets WHERE inode = ?",
			"DELETE FROM studio_extract_files WHERE inode = ?",
		} {
			if _, err := db.Exec(q, InodeArg(e.Inode)); err != nil && !strings.Contains(err.Error(), "no such table") {
				t.Fatal(err)
			}
		}
	}
	db.Close()
	s := Spread{Top: filepath.Join(lib, "spread"), Prefix: Prefix, Fsid: FsidFolder("test:/")}
	os.Remove(s.stateFile(filepath.Join(lib, ArtifactFile)))

	rep, err := ConvertTree(context.Background(), tree, o)
	if err != nil || rep.Files != 4 || rep.Error != "" {
		t.Fatalf("the next write: %+v %v", rep, err)
	}
	for _, e := range entries {
		if n := inSpread(t, s, e.Inode); n != 1 {
			t.Errorf("%s: %d records in the spread tree", e.Name, n)
		}
	}
}

func TestLoadSpreadLeavesNothingBehind(t *testing.T) {
	art := artifactWith(t, map[Key]string{
		{Inode: 101, Mtime: 10, ExtraInfo: "fs1"}:    "heron colony",
		{Inode: 202, Mtime: 20, ExtraInfo: "fs1"}:    "kestrel survey",
		{Inode: 100101, Mtime: 30, ExtraInfo: "fs1"}: "osprey nest",
	})
	s := Spread{Top: filepath.Join(t.TempDir(), "spread"), Prefix: Prefix, Fsid: "fs1"}
	// A load of it that stopped: its token in the tree's record, and a
	// file beside a db that was never put in place.
	os.MkdirAll(filepath.Dir(s.Path(202)), 0o755)
	os.WriteFile(s.Path(202)+".1-2.tmp", []byte("half written"), 0o644)
	// And the db its new ones were copied from.
	os.WriteFile(filepath.Join(s.Top, s.Prefix, s.Fsid, "template.1-2.tmp"), []byte("half written"), 0o644)
	if err := writeState(s.stateFile(art), loadState{token: "1-2"}); err != nil {
		t.Fatal(err)
	}
	st, err := LoadSpread(s, art)
	if err != nil || st.Files != 3 || st.DBs != 3 || st.Chunks != 3 {
		t.Fatalf("%+v %v", st, err)
	}
	for _, ino := range []uint64{101, 202, 100101} {
		if n := inSpread(t, s, ino); n != 1 {
			t.Errorf("%d: %d records", ino, n)
		}
	}
	if left := leftIn(t, s.Top); len(left) != 0 {
		t.Errorf("left in the spread tree: %v", left)
	}
	if st := readState(s.stateFile(art)); !st.known || st.token != "" {
		t.Errorf("the tree's record of its loads: %+v", st)
	}
	// Loaded again: the dbs are there now, and are written in place.
	if st, err := LoadSpread(s, art); err != nil || st.Files != 3 {
		t.Fatalf("again: %+v %v", st, err)
	}
	for _, ino := range []uint64{101, 202, 100101} {
		if n := inSpread(t, s, ino); n != 1 {
			t.Errorf("again, %d: %d records", ino, n)
		}
	}
	if s.stateFile(art) == s.stateFile(art+"-other") {
		t.Error("the record is not the artifact's own")
	}
}

// A load puts what the tree may lack, by what it recorded, whatever since
// says: all of it where it recorded nothing; nothing, and writes nothing,
// where it lacks nothing.
func TestLoadSpreadStartsWhereTheTreeLeftOff(t *testing.T) {
	art := artifactWith(t, map[Key]string{
		{Inode: 101, Mtime: 10, ExtraInfo: "fs1"}: "heron colony",
		{Inode: 202, Mtime: 20, ExtraInfo: "fs1"}: "kestrel survey",
	})
	s := Spread{Top: filepath.Join(t.TempDir(), "spread"), Prefix: Prefix, Fsid: "fs1"}
	later := int64(1) << 40
	if st, err := LoadSpreadSince(s, art, later); err != nil || st.Files != 2 {
		t.Fatalf("a tree that recorded nothing: %+v %v", st, err)
	}
	if err := writeState(s.stateFile(art), loadState{through: later, known: true}); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(s.Path(101))
	if st, err := LoadSpreadPending(s, art); err != nil || st.Files != 0 {
		t.Fatalf("a tree that lacks nothing: %+v %v", st, err)
	}
	if after, _ := os.ReadFile(s.Path(101)); string(after) != string(before) {
		t.Error("a load with nothing to put wrote")
	}
	if st := readState(s.stateFile(art)); st.through != later {
		t.Errorf("the record moved: %+v", st)
	}
	// Recorded before the files were put: both again.
	if err := writeState(s.stateFile(art), loadState{through: 0, known: true}); err != nil {
		t.Fatal(err)
	}
	if st, err := LoadSpreadPending(s, art); err != nil || st.Files != 2 {
		t.Fatalf("a tree that lacks them: %+v %v", st, err)
	}
	if st, err := LoadSpreadPending(s, filepath.Join(t.TempDir(), "none.db")); err != nil || st.Files != 0 {
		t.Fatalf("no artifact: %+v %v", st, err)
	}
}

// A new db another load put in place first is not replaced: this load's
// records are written into it.
// A write puts its files and loads them in the same second, as a small one
// does: the next write, with nothing changed, puts nothing again, and one
// put right after is loaded still.
func TestLoadSpreadPutsNothingTwice(t *testing.T) {
	// From the start of a second, so the puts and the first load share it.
	time.Sleep(time.Until(time.Unix(time.Now().Unix()+1, 0)))
	art := artifactWith(t, map[Key]string{
		{Inode: 101, Mtime: 10, ExtraInfo: "fs1"}: "heron colony",
		{Inode: 202, Mtime: 20, ExtraInfo: "fs1"}: "kestrel survey",
	})
	s := Spread{Top: filepath.Join(t.TempDir(), "spread"), Prefix: Prefix, Fsid: "fs1", Alone: true}
	if st, err := LoadSpreadSince(s, art, time.Now().Unix()); err != nil || st.Files != 2 {
		t.Fatalf("the first load: %+v %v", st, err)
	}
	if st, err := LoadSpreadSince(s, art, time.Now().Unix()); err != nil || st.Files != 0 {
		t.Fatalf("the next, with nothing put: %+v %v", st, err)
	}
	a, err := Create(art)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Put(File{Key: Key{Inode: 303, Mtime: 30, ExtraInfo: "fs1"}, State: StateText, Reader: "text", Chunks: Split("plover nest", 100)}); err != nil {
		t.Fatal(err)
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	if st, err := LoadSpreadPending(s, art); err != nil || st.Files != 1 || inSpread(t, s, 303) != 1 {
		t.Fatalf("one put after: %+v %v", st, err)
	}
}

func TestLoadSpreadKeepsADBAnotherLoadMade(t *testing.T) {
	// 1000101 and 2000101 share their db.
	mine := artifactWith(t, map[Key]string{{Inode: 1000101, Mtime: 10, ExtraInfo: "fs1"}: "heron colony"})
	other := artifactWith(t, map[Key]string{{Inode: 2000101, Mtime: 20, ExtraInfo: "fs1"}: "kestrel survey"})
	s := Spread{Top: filepath.Join(t.TempDir(), "spread"), Prefix: Prefix, Fsid: "fs1"}
	if s.Path(1000101) != s.Path(2000101) {
		t.Fatal("not one db")
	}
	beforeLink = func(p string) error {
		beforeLink = func(string) error { return nil }
		if _, err := LoadSpread(s, other); err != nil {
			t.Fatal(err)
		}
		return nil
	}
	t.Cleanup(func() { beforeLink = func(string) error { return nil } })
	st, err := LoadSpread(s, mine)
	if err != nil || st.Files != 1 || st.DBs != 1 || st.Chunks != 1 {
		t.Fatalf("%+v %v", st, err)
	}
	for _, ino := range []uint64{1000101, 2000101} {
		if n := inSpread(t, s, ino); n != 1 {
			t.Errorf("%d: %d records", ino, n)
		}
	}
	if left := leftIn(t, s.Top); len(left) != 0 {
		t.Errorf("left in the spread tree: %v", left)
	}
}

// A file put again keeps only its new chunks, and one put again without
// text keeps none; a new file's put reads no other file's chunks.
func TestPutAgainReplacesChunks(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.db")
	a, err := Create(p)
	if err != nil {
		t.Fatal(err)
	}
	k := Key{Inode: 101, Mtime: 10, ExtraInfo: "fs1"}
	other := Key{Inode: 202, Mtime: 20, ExtraInfo: "fs1"}
	for _, f := range []File{
		{Key: k, State: StateText, Reader: "text", Chunks: Split("heron colony", 100)},
		{Key: other, State: StateText, Reader: "text", Chunks: Split("kestrel survey", 100)},
		{Key: k, State: StateText, Reader: "text", Chunks: Split("osprey nest", 100)},
	} {
		if err := a.Put(f); err != nil {
			t.Fatal(err)
		}
	}
	a.Close()
	count := func(q string) int {
		db, _ := sql.Open("sqlite", sqliteuri.File(p, "mode=ro"))
		defer db.Close()
		var n int
		db.QueryRow(q).Scan(&n)
		return n
	}
	if count("SELECT count(*) FROM ext_bm25 WHERE ext_bm25 MATCH 'heron'") != 0 || count("SELECT count(*) FROM ext_bm25 WHERE ext_bm25 MATCH 'osprey'") != 1 ||
		count("SELECT count(*) FROM ext_bm25 WHERE ext_bm25 MATCH 'kestrel'") != 1 || count("SELECT count(*) FROM ext_assets") != 2 {
		t.Fatal("put again kept the old chunks or lost another file's")
	}
	a, _ = Create(p)
	if err := a.Put(File{Key: k, State: StateEmpty}); err != nil {
		t.Fatal(err)
	}
	a.Close()
	if count("SELECT count(*) FROM ext_bm25 WHERE ext_bm25 MATCH 'osprey'") != 0 || count("SELECT count(*) FROM ext_assets") != 1 {
		t.Fatal("a file put again without text kept its chunks")
	}
}

// Loads of two artifacts into one tree at the same time, each making the
// same new dbs, keep each other's records: each writes its own files
// beside the dbs, and the second to put one in place writes into it.
func TestLoadSpreadTwoAtOnce(t *testing.T) {
	a, b := map[Key]string{}, map[Key]string{}
	for i := uint64(0); i < 300; i++ {
		// i and 1,000,000 + i share their db.
		a[Key{Inode: 3_000_000 + i, Mtime: 10, ExtraInfo: "fs1"}] = fmt.Sprintf("heron %d", i)
		b[Key{Inode: 4_000_000 + i, Mtime: 20, ExtraInfo: "fs1"}] = fmt.Sprintf("kestrel %d", i)
	}
	arts := []string{artifactWith(t, a), artifactWith(t, b)}
	s := Spread{Top: filepath.Join(t.TempDir(), "spread"), Prefix: Prefix, Fsid: "fs1"}
	errs := make(chan error, 2)
	for _, art := range arts {
		go func() {
			_, err := LoadSpread(s, art)
			errs <- err
		}()
	}
	for range arts {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	for i := uint64(0); i < 300; i++ {
		for _, ino := range []uint64{3_000_000 + i, 4_000_000 + i} {
			if n := inSpread(t, s, ino); n != 1 {
				t.Fatalf("%d: %d records", ino, n)
			}
		}
	}
	if left := leftIn(t, s.Top); len(left) != 0 {
		t.Errorf("left in the spread tree: %v", left)
	}
}

// A tree that is one artifact's alone, with no record of loading it (an
// earlier Studio wrote it), is written again from the artifact as new dbs:
// it then holds the artifact's records and nothing else. A load stopped
// partway through that leaves the old folder set aside, and the next one
// removes it and writes the tree again. Without Alone, every record is
// loaded into the dbs the tree holds, and they keep what else they held.
func TestLoadSpreadAloneWritesTheFolderAgain(t *testing.T) {
	recs, half := map[Key]string{}, map[Key]string{}
	for i := uint64(0); i < 50; i++ {
		k := Key{Inode: 5_000_000 + i, Mtime: 10, ExtraInfo: "fs1"}
		recs[k] = fmt.Sprintf("plover %d", i)
		if i%2 == 0 {
			half[k] = fmt.Sprintf("plover %d", i)
		}
	}
	art := artifactWith(t, recs)
	gone := artifactWith(t, map[Key]string{{Inode: 6_000_007, Mtime: 5, ExtraInfo: "fs1"}: "an old version"})
	// earlier is a tree an earlier Studio loaded: both artifacts' records,
	// and no record of either.
	earlier := func(alone bool) Spread {
		s := Spread{Top: filepath.Join(t.TempDir(), "spread"), Prefix: Prefix, Fsid: "fs1"}
		for _, a := range []string{gone, art} {
			if _, err := LoadSpread(s, a); err != nil {
				t.Fatal(err)
			}
			os.Remove(s.stateFile(a))
		}
		s.Alone = alone
		return s
	}
	// whole says the tree holds every record it held, each once.
	whole := func(s Spread, what string) {
		t.Helper()
		for k := range recs {
			if n := inSpread(t, s, k.Inode); n != 1 {
				t.Fatalf("%s: %d: %d records", what, k.Inode, n)
			}
		}
		if inSpread(t, s, 6_000_007) != 1 {
			t.Fatalf("%s: the tree lost a record the artifact does not hold", what)
		}
	}
	// beside lists what is beside the fsid folder.
	beside := func(s Spread) []string {
		entries, _ := os.ReadDir(filepath.Join(s.Top, s.Prefix))
		var out []string
		for _, e := range entries {
			if e.Name() != s.Fsid {
				out = append(out, e.Name())
			}
		}
		return out
	}
	stopAt := func(step string, nth int) {
		n := 0
		beforeWriteAgain = func(st, p string) error {
			if st == step {
				if n++; n == nth {
					panic("stopped")
				}
			}
			return nil
		}
	}
	defer func() { beforeWriteAgain = func(string, string) error { return nil } }()
	load := func(s Spread, a string) SpreadStats {
		t.Helper()
		st, err := LoadSpreadPending(s, a)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	stopped := func(s Spread) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Fatal("the load did not stop")
			}
		}()
		LoadSpreadPending(s, art)
	}

	// Written again whole, swapped in: what loading in place would give,
	// and nothing left beside.
	s := earlier(true)
	if st := load(s, art); st.Files != 50 || st.Note != "" {
		t.Fatalf("written again: %+v", st)
	}
	whole(s, "written again")
	if b := beside(s); len(b) != 0 {
		t.Errorf("beside the fsid folder: %v", b)
	}
	if left := leftIn(t, s.Top); len(left) != 0 {
		t.Errorf("left in the spread tree: %v", left)
	}

	// Stopped while it writes the new folder, or before the swap: every
	// version finds the old folder whole, and the next load finishes.
	for _, step := range []string{"db", "swap"} {
		s = earlier(true)
		stopAt(step, map[string]int{"db": 20, "swap": 1}[step])
		stopped(s)
		beforeWriteAgain = func(string, string) error { return nil }
		whole(s, "stopped at "+step)
		if b := beside(s); len(b) != 1 || !strings.Contains(b[0], newFolder) {
			t.Fatalf("stopped at %s, beside: %v", step, b)
		}
		if st := load(s, art); st.Files != 50 {
			t.Fatalf("after a stop at %s: %+v", step, st)
		}
		whole(s, "after a stop at "+step)
		if b := beside(s); len(b) != 0 {
			t.Errorf("after a stop at %s, beside: %v", step, b)
		}
	}

	// Where the folders cannot be exchanged, two renames; stopped between
	// them, the next load puts the old folder back and finishes.
	exchange = func(a, b string) error { return errors.ErrUnsupported }
	s = earlier(true)
	if st := load(s, art); st.Files != 50 {
		t.Fatalf("two renames: %+v", st)
	}
	whole(s, "two renames")
	s = earlier(true)
	stopAt("renamed", 1)
	stopped(s)
	beforeWriteAgain = func(string, string) error { return nil }
	if _, err := os.Stat(filepath.Join(s.Top, s.Prefix, s.Fsid)); err == nil {
		t.Fatal("stopped between the renames, the folder is there")
	}
	if st := load(s, art); st.Files != 50 {
		t.Fatalf("after a stop between the renames: %+v", st)
	}
	whole(s, "after a stop between the renames")
	if b := beside(s); len(b) != 0 {
		t.Errorf("after a stop between the renames, beside: %v", b)
	}
	exchange = exchangeDirs

	// Out of room or over a quota while it writes the new folder: the same
	// load goes on in place, and says so.
	for _, e := range []error{syscall.ENOSPC, syscall.EDQUOT} {
		s = earlier(true)
		n := 0
		beforeWriteAgain = func(st, p string) error {
			if st == "db" {
				if n++; n == 20 {
					return &fs.PathError{Op: "write", Path: p, Err: e}
				}
			}
			return nil
		}
		st, err := LoadSpreadPending(s, art)
		beforeWriteAgain = func(string, string) error { return nil }
		if err != nil || st.Files != 50 || !strings.Contains(st.Note, "loaded in place instead") || !strings.Contains(st.Note, e.Error()) {
			t.Fatalf("%v: %+v %v", e, st, err)
		}
		whole(s, e.Error())
		if b := beside(s); len(b) != 0 {
			t.Errorf("%v, beside: %v", e, b)
		}
		if st := load(s, art); st.Files != 0 {
			t.Errorf("%v, the next load: %+v", e, st)
		}
	}

	// Without the room for a second copy: in place, and it says so.
	s = earlier(true)
	roomFor = func(string, int64) bool { return false }
	st := load(s, art)
	roomFor = func(string, int64) bool { return true }
	if st.Files != 50 || !strings.Contains(st.Note, "room") {
		t.Fatalf("no room: %+v", st)
	}
	whole(s, "no room")

	// Not alone: into the dbs in place.
	s = earlier(false)
	if st := load(s, art); st.Files != 50 {
		t.Fatalf("not alone: %+v", st)
	}
	whole(s, "not alone")

	// An artifact that lacks half the files the tree holds (begun again,
	// say): nothing leaves the tree.
	s = earlier(true)
	partial := artifactWith(t, half)
	if st := load(s, partial); st.Files != 25 {
		t.Fatalf("half: %+v", st)
	}
	whole(s, "half")

	// A db with a journal beside it is copied by what SQLite reads of it.
	s = earlier(true)
	j := s.Path(6_000_007) + "-journal"
	if err := os.WriteFile(j, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if st := load(s, art); st.Files != 50 {
		t.Fatalf("journal beside: %+v", st)
	}
	whole(s, "journal beside")

	// Stopped after the swap, before the record (the old folder beside):
	// the next load removes it and writes the folder again from the new.
	os.Remove(s.stateFile(art))
	if err := os.MkdirAll(filepath.Join(s.Top, s.Prefix, s.Fsid)+newFolder+"1-2", 0o755); err != nil {
		t.Fatal(err)
	}
	if st := load(s, art); st.Files != 50 {
		t.Fatalf("after the swap: %+v", st)
	}
	whole(s, "after the swap")
	// Stopped after the record: what is beside only goes.
	for _, b := range []string{newFolder, setAside} {
		if err := os.MkdirAll(filepath.Join(s.Top, s.Prefix, s.Fsid)+b+"1-2", 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if st := load(s, art); st.Files != 0 {
		t.Fatalf("after the record: %+v", st)
	}
	whole(s, "after the record")
	if b := beside(s); len(b) != 0 {
		t.Errorf("after the record, beside: %v", b)
	}
}

// asides counts the fsid folders set aside beside s's.
func asides(t *testing.T, s Spread) int {
	t.Helper()
	entries, _ := os.ReadDir(filepath.Join(s.Top, s.Prefix))
	n := 0
	for _, e := range entries {
		if strings.Contains(e.Name(), setAside) {
			n++
		}
	}
	return n
}

// A new db of the spread tree, copied from one made once, holds the
// tables begin makes in an empty db, the same to the letter, and the
// records put into it; the one it was copied from is not left.
func TestLoadSpreadNewDBsHoldBeginsSchema(t *testing.T) {
	art := artifactWith(t, map[Key]string{
		{Inode: 101, Mtime: 10, ExtraInfo: "fs1"}: "heron colony",
		{Inode: 202, Mtime: 20, ExtraInfo: "fs1"}: "kestrel survey",
	})
	s := Spread{Top: filepath.Join(t.TempDir(), "spread"), Prefix: Prefix, Fsid: "fs1"}
	if st, err := LoadSpread(s, art); err != nil || st.DBs != 2 {
		t.Fatalf("%+v %v", st, err)
	}
	schema := func(p string) string {
		t.Helper()
		db, err := sql.Open("sqlite", sqliteuri.File(p, "mode=ro"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		rows, err := db.Query("SELECT type, name, coalesce(sql, '') FROM sqlite_master ORDER BY name")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var b strings.Builder
		for rows.Next() {
			var ty, name, q string
			rows.Scan(&ty, &name, &q)
			fmt.Fprintf(&b, "%s %s %s\n", ty, name, q)
		}
		return b.String()
	}
	want := filepath.Join(t.TempDir(), "begin.db")
	db, err := openShard(want, true, true)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := begin(db, want, Prefix, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	db.Close()
	for _, ino := range []uint64{101, 202} {
		if got := schema(s.Path(ino)); got != schema(want) {
			t.Errorf("%d: the schema of its db\n%s\nwant\n%s", ino, got, schema(want))
		}
		if n := inSpread(t, s, ino); n != 1 {
			t.Errorf("%d: %d records", ino, n)
		}
	}
	filepath.WalkDir(s.Top, func(p string, d fs.DirEntry, err error) error {
		if err == nil && strings.HasPrefix(d.Name(), "template.") {
			t.Errorf("left: %s", p)
		}
		return nil
	})
}
