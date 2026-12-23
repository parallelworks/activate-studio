package extdb

import (
	"context"
	"database/sql"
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
func TestLoadSpreadAloneStartsAgain(t *testing.T) {
	recs := map[Key]string{}
	for i := uint64(0); i < 50; i++ {
		recs[Key{Inode: 5_000_000 + i, Mtime: 10, ExtraInfo: "fs1"}] = fmt.Sprintf("plover %d", i)
	}
	art := artifactWith(t, recs)
	gone := artifactWith(t, map[Key]string{{Inode: 6_000_007, Mtime: 5, ExtraInfo: "fs1"}: "an old version"})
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

	s := earlier(true)
	stop := 0
	beforeLink = func(string) error {
		if stop++; stop == 20 {
			panic("stopped")
		}
		return nil
	}
	func() {
		defer func() { recover() }()
		LoadSpreadPending(s, art)
	}()
	beforeLink = func(string) error { return nil }
	if inSpread(t, s, 5_000_000) != 0 && inSpread(t, s, 5_000_049) != 0 {
		t.Fatal("the stopped load did not start the tree again")
	}
	if asides(t, s) != 1 {
		t.Fatal("the stopped load set nothing aside")
	}
	st, err := LoadSpreadPending(s, art)
	if err != nil || st.Files != 50 {
		t.Fatalf("after the stop: %+v %v", st, err)
	}
	for k := range recs {
		if n := inSpread(t, s, k.Inode); n != 1 {
			t.Fatalf("%d: %d records", k.Inode, n)
		}
	}
	if n := inSpread(t, s, 6_000_007); n != 0 {
		t.Errorf("the tree kept a record the artifact does not hold")
	}
	entries, _ := os.ReadDir(filepath.Join(s.Top, s.Prefix))
	if len(entries) != 1 {
		t.Errorf("beside the fsid folder: %v", entries)
	}
	if left := leftIn(t, s.Top); len(left) != 0 {
		t.Errorf("left in the spread tree: %v", left)
	}

	s = earlier(false)
	if st, err := LoadSpreadPending(s, art); err != nil || st.Files != 50 {
		t.Fatalf("not alone: %+v %v", st, err)
	}
	if n := inSpread(t, s, 6_000_007); n != 1 {
		t.Errorf("not alone, the tree lost a record it held")
	}

	// Where the disk has not the room for the folder twice, the records
	// are loaded into the dbs it holds, as without Alone.
	s = earlier(true)
	roomFor = func(string, int64) bool { return false }
	st, err = LoadSpreadPending(s, art)
	roomFor = func(string, int64) bool { return true }
	if err != nil || st.Files != 50 || inSpread(t, s, 6_000_007) != 1 || asides(t, s) != 0 {
		t.Fatalf("no room: %+v %v", st, err)
	}

	// A load that fails while it writes the folder again (here, out of
	// room) puts the folder back as it was, and says so; the next one
	// writes it.
	s = earlier(true)
	beforeLink = func(string) error { return syscall.ENOSPC }
	_, err = LoadSpreadPending(s, art)
	beforeLink = func(string) error { return nil }
	if err == nil || !strings.Contains(err.Error(), "it is as it was") {
		t.Fatalf("a failed rewrite: %v", err)
	}
	if inSpread(t, s, 6_000_007) != 1 || inSpread(t, s, 5_000_003) != 1 || asides(t, s) != 0 {
		t.Fatal("a failed rewrite did not put the folder back")
	}
	if st, err := LoadSpreadPending(s, art); err != nil || st.Files != 50 || inSpread(t, s, 6_000_007) != 0 {
		t.Fatalf("after a failed rewrite: %+v %v", st, err)
	}

	// A load that stopped after recording its load, with the old folder
	// not removed yet: the next one removes it and keeps the tree.
	aside := filepath.Join(s.Top, s.Prefix, s.Fsid) + setAside + "1-2"
	if err := os.MkdirAll(filepath.Join(aside, "00"), 0o755); err != nil {
		t.Fatal(err)
	}
	if st, err := LoadSpreadPending(s, art); err != nil || st.Files != 0 || asides(t, s) != 0 || inSpread(t, s, 5_000_003) != 1 {
		t.Fatalf("a recorded load's leftover: %+v %v", st, err)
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
