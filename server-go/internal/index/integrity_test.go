package index

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/dbstamp"
	"github.com/parallelworks/activate-studio/server-go/internal/extract"
)

// sweepLog runs a sync and returns what it indexed and what it logged.
func sweepLog(t *testing.T, f *fixture) ([]string, string) {
	t.Helper()
	var b strings.Builder
	got := f.ix.Sweep(context.Background(), func(m string) { b.WriteString(m + "\n") })
	return got, b.String()
}

// quiet is a sync that indexes nothing.
func quiet(t *testing.T, f *fixture, when string) {
	t.Helper()
	if got, log := sweepLog(t, f); len(got) > 0 {
		t.Fatalf("%s a sync indexed %v:\n%s", when, got, log)
	}
}

func copyTree(t *testing.T, from, to string) {
	t.Helper()
	if out, err := exec.Command("cp", "-a", from, to).CombinedOutput(); err != nil {
		t.Fatalf("cp -a: %v %s", err, out)
	}
}

// Every database a build writes carries a stamp naming its source folder,
// and a sync with nothing changed opens none of them.
func TestABuildStampsEveryFolderDatabase(t *testing.T) {
	f := newFixture(t)
	buildDone(t, f)
	for _, rel := range []string{"", "alpha", "beta", "beta/inner"} {
		s, ok, err := dbstamp.Read(filepath.Join(f.ix.P.GufiIndex, rel, "db.db"))
		if err != nil || !ok {
			t.Fatalf("%q: no stamp (%v)", rel, err)
		}
		st, _ := os.Stat(filepath.Join(f.kb, rel))
		if s.Ino != inodeOf(filepath.Join(f.kb, rel), st) || s.Settings == "" || s.Build == 0 {
			t.Errorf("%q: stamp %+v", rel, s)
		}
	}
	if !exists(IDsPath(f.ix.P.SweepState)) || !exists(CheckedPath(f.ix.P.SweepState)) {
		t.Fatal("a build left no stats file")
	}
	quiet(t, f, "after a build")
}

// A database deleted, or replaced by another tool's (GUFI's own, with no
// stamp and none of the Studio's text), is indexed again, and the log
// says why; the folder's text is back.
func TestADatabaseDeletedOrReplacedIsIndexedAgain(t *testing.T) {
	f := newFixture(t)
	buildDone(t, f)
	db := filepath.Join(f.ix.P.GufiIndex, "alpha", "db.db")
	os.Remove(db)
	got, log := sweepLog(t, f)
	if !slices.Contains(got, "alpha") || !strings.Contains(log, "alpha is indexed again: index missing") {
		t.Fatalf("a deleted database: indexed %v\n%s", got, log)
	}
	if !strings.Contains(textOf(t, db, "note.md"), "wombatfish") {
		t.Fatal("its text is not back")
	}
	quiet(t, f, "once put back")

	// GUFI's own database of the same folder, as gufi_incremental_update
	// writes one.
	other := filepath.Join(t.TempDir(), "other")
	if out, err := exec.Command(filepath.Join(gufiBin, "gufi_dir2index"), "-n", "1", filepath.Join(f.kb, "beta"), other).CombinedOutput(); err != nil {
		t.Fatalf("gufi_dir2index: %v %s", err, out)
	}
	bdb := filepath.Join(f.ix.P.GufiIndex, "beta", "db.db")
	tmp := bdb + ".new"
	copyTree(t, filepath.Join(other, "beta", "db.db"), tmp)
	os.Rename(tmp, bdb)
	got, log = sweepLog(t, f)
	if !slices.Contains(got, "beta") || !strings.Contains(log, "beta is indexed again: changed outside the Studio") {
		t.Fatalf("a replaced database: indexed %v\n%s", got, log)
	}
	if slices.Contains(got, "beta/inner") {
		t.Errorf("the folder in it was indexed again too: %v", got)
	}
	if !strings.Contains(textOf(t, bdb, "note.md"), "wombatfish") {
		t.Fatal("its text is not back")
	}
	quiet(t, f, "once put back")
}

// An index copied back as it was (cp -a, new inodes) is kept: each
// database is judged once and none indexed again. Restored from before an
// edit, with the sync record lost, the edited folder is indexed again and
// a folder deleted since loses its index.
func TestARestoredIndexIsKeptUnlessOlderThanItsFolder(t *testing.T) {
	f := newFixture(t)
	buildDone(t, f)
	backup := filepath.Join(t.TempDir(), "backup")
	copyTree(t, f.ix.P.GufiIndex, backup)
	rmTree(f.ix.P.GufiIndex)
	copyTree(t, backup, f.ix.P.GufiIndex)
	quiet(t, f, "restored as it was")

	time.Sleep(1100 * time.Millisecond)
	write(t, filepath.Join(f.kb, "alpha", "note.md"), "notes in alpha about a pangolin\n")
	write(t, filepath.Join(f.kb, "gone", "x.md"), "soon gone\n")
	sweepLog(t, f)
	rmTree(filepath.Join(f.kb, "gone"))
	rmTree(f.ix.P.GufiIndex)
	copyTree(t, backup, f.ix.P.GufiIndex)
	// the backup has no "gone"; put one in as the restore would have it
	os.MkdirAll(filepath.Join(f.ix.P.GufiIndex, "gone"), 0o755)
	copyTree(t, filepath.Join(backup, "beta", "inner", "db.db"), filepath.Join(f.ix.P.GufiIndex, "gone", "db.db"))
	os.Remove(f.ix.P.SweepState)
	got, log := sweepLog(t, f)
	if !slices.Contains(got, "alpha") || slices.Contains(got, "beta") {
		t.Fatalf("restored from before an edit: indexed %v\n%s", got, log)
	}
	if !strings.Contains(log, "gone has no folder any more") || exists(filepath.Join(f.ix.P.GufiIndex, "gone")) {
		t.Errorf("the index of a folder gone is kept:\n%s", log)
	}
	if !strings.Contains(textOf(t, filepath.Join(f.ix.P.GufiIndex, "alpha", "db.db"), "note.md"), "pangolin") {
		t.Fatal("the edit is not indexed")
	}
	quiet(t, f, "once synced")
}

// An index folder whose permissions were changed gets its source
// folder's back, and is not indexed again.
func TestAnIndexFolderGetsItsSourcePermissionsBack(t *testing.T) {
	f := newFixture(t)
	buildDone(t, f)
	dir := filepath.Join(f.ix.P.GufiIndex, "alpha")
	src, _ := os.Stat(filepath.Join(f.kb, "alpha"))
	os.Chmod(dir, 0o777)
	got, log := sweepLog(t, f)
	if len(got) > 0 || !strings.Contains(log, "alpha: put back its index folder's permissions") {
		t.Fatalf("indexed %v\n%s", got, log)
	}
	if st, _ := os.Stat(dir); st.Mode().Perm() != src.Mode().Perm() {
		t.Fatalf("its mode is %v, its folder's %v", st.Mode().Perm(), src.Mode().Perm())
	}
}

// A folder indexed again alone takes its source folder's mode, as a full
// build gives it.
func TestAFolderIndexedAloneTakesItsSourcePermissions(t *testing.T) {
	f := newFixture(t)
	buildDone(t, f)
	time.Sleep(20 * time.Millisecond)
	os.Chmod(filepath.Join(f.kb, "beta"), 0o700)
	defer os.Chmod(filepath.Join(f.kb, "beta"), 0o755)
	write(t, filepath.Join(f.kb, "beta", "more.md"), "more\n")
	sweepLog(t, f)
	if st, _ := os.Stat(filepath.Join(f.ix.P.GufiIndex, "beta")); st.Mode().Perm() != 0o700 {
		t.Fatalf("its index folder is %v", st.Mode().Perm())
	}
}

// Deleting the index records it: no sync builds it again, a stop partway
// included; an index lost while ready is built again.
func TestADeletedIndexStaysDeletedAndALostOneIsBuilt(t *testing.T) {
	f := newFixture(t)
	buildDone(t, f)
	j, err := f.ix.StartDelete()
	if err != nil {
		t.Fatal(err)
	}
	f.finished(j.ID)
	if st := f.ix.BuildState(); st != BuildDeleted {
		t.Fatalf("after Delete the state is %q", st)
	}
	quiet(t, f, "after Delete")
	if exists(filepath.Join(f.ix.P.GufiIndex, "db.db")) {
		t.Fatal("a sync built the deleted index")
	}

	buildDone(t, f)
	if st := f.ix.BuildState(); st != BuildReady {
		t.Fatalf("after a build the state is %q", st)
	}
	rmTree(f.ix.P.GufiIndex)
	_, log := sweepLog(t, f)
	if !strings.Contains(log, "the index is missing") {
		t.Fatalf("a lost index:\n%s", log)
	}
	if b := f.ix.CurrentBuild(); b != nil {
		f.finished(b.ID)
	}
	if !exists(filepath.Join(f.ix.P.GufiIndex, "db.db")) {
		t.Fatal("the lost index was not built again")
	}
}

// A database damaged in place, keeping its size and times, is indexed
// again once a search notes it and quick_check confirms it; a path
// outside the index is not acted on.
func TestADamagedDatabaseASearchNotesIsIndexedAgain(t *testing.T) {
	f := newFixture(t)
	buildDone(t, f)
	db := filepath.Join(f.ix.P.GufiIndex, "alpha", "db.db")
	st, _ := os.Stat(db)
	b, _ := os.ReadFile(db)
	for i := 4096; i < len(b) && i < 4096*3; i++ {
		b[i] ^= 0x5a
	}
	os.WriteFile(db, b, 0o644)
	os.Chtimes(db, st.ModTime(), st.ModTime())
	NoteDamaged("gufi_query: " + db + ": database disk image is malformed\n/etc/passwd.db: file is not a database\n")
	got, log := sweepLog(t, f)
	if !slices.Contains(got, "alpha") || !strings.Contains(log, "alpha is indexed again: damaged") {
		t.Fatalf("indexed %v\n%s", got, log)
	}
	if !strings.Contains(textOf(t, db, "note.md"), "wombatfish") {
		t.Fatal("its text is not back")
	}
	quiet(t, f, "once repaired")
}

// "Check index" runs quick_check on every database, before any search.
func TestCheckIndexFindsADamagedDatabase(t *testing.T) {
	f := newFixture(t)
	buildDone(t, f)
	db := filepath.Join(f.ix.P.GufiIndex, "beta", "inner", "db.db")
	st, _ := os.Stat(db)
	b, _ := os.ReadFile(db)
	for i := 4096; i < len(b) && i < 4096*3; i++ {
		b[i] ^= 0x5a
	}
	os.WriteFile(db, b, 0o644)
	os.Chtimes(db, st.ModTime(), st.ModTime())
	quiet(t, f, "before the check")
	WantCheckAll(f.ix.P.GufiIndex)
	got, log := sweepLog(t, f)
	if !slices.Contains(got, "beta/inner") || !strings.Contains(log, "beta/inner is indexed again: damaged") {
		t.Fatalf("indexed %v\n%s", got, log)
	}
}

// The first sync after the upgrade keeps databases with no stamp that
// have their depth's tables; after it, one with none is not the Studio's.
func TestUnstampedDatabasesAreKeptOnlyOnTheFirstSyncAfterTheUpgrade(t *testing.T) {
	f := newFixture(t)
	buildDone(t, f)
	for _, rel := range []string{"", "alpha", "beta", "beta/inner"} {
		h, err := dbstamp.Open(filepath.Join(f.ix.P.GufiIndex, rel, "db.db"))
		if err != nil {
			t.Fatal(err)
		}
		h.Exec("DROP TABLE " + dbstamp.Table)
		h.Close()
	}
	RemoveIDs(f.ix.P.SweepState)
	quiet(t, f, "the first sync after the upgrade")
	if !exists(CheckedPath(f.ix.P.SweepState)) {
		t.Fatal("the check is not marked done")
	}
	backup := filepath.Join(t.TempDir(), "b")
	copyTree(t, filepath.Join(f.ix.P.GufiIndex, "alpha", "db.db"), backup)
	os.Rename(backup, filepath.Join(f.ix.P.GufiIndex, "alpha", "db.db"))
	got, log := sweepLog(t, f)
	if !slices.Contains(got, "alpha") || !strings.Contains(log, "changed outside the Studio") {
		t.Fatalf("an unstamped database restored later: indexed %v\n%s", got, log)
	}
}

// A folder renamed keeps its index and its extract cache: nothing in it
// is read again, its databases name its new path, and a sync after is
// quiet, the stats file lost included.
func TestARenamedFolderKeepsItsIndexAndCache(t *testing.T) {
	f := newFixture(t)
	write(t, filepath.Join(f.kb, "beta", "inner", "minutes.eml"), mailOf("the minutes name the tapir"))
	buildDone(t, f)
	entry := extract.CacheFile(f.ix.P.ExtractCache, "beta/inner/minutes.eml")
	before, err := os.Stat(entry)
	if err != nil {
		t.Fatalf("no cache entry: %v", err)
	}
	if err := os.Rename(filepath.Join(f.kb, "beta"), filepath.Join(f.kb, "gamma")); err != nil {
		t.Fatal(err)
	}
	got, log := sweepLog(t, f)
	if !strings.Contains(log, "gamma was beta; moving its index and cache") {
		t.Fatalf("not taken for a move: %v\n%s", got, log)
	}
	// Only the moved folder's own database is rebuilt, since it stores the
	// folder's name; gamma/inner's is carried as it was (MoveLib.Do).
	if !slices.Equal(got, []string{"gamma"}) {
		t.Fatalf("indexed %v, want only gamma", got)
	}
	if exists(filepath.Join(f.ix.P.GufiIndex, "beta")) || exists(filepath.Join(f.ix.P.ExtractCache, "beta")) {
		t.Fatal("the old path's index or cache is left")
	}
	moved := extract.CacheFile(f.ix.P.ExtractCache, "gamma/inner/minutes.eml")
	after, err := os.Stat(moved)
	if err != nil || !after.ModTime().Equal(before.ModTime()) {
		t.Fatalf("the cache entry was not moved as it was: %v", err)
	}
	if !strings.Contains(textOf(t, filepath.Join(f.ix.P.GufiIndex, "gamma", "inner", "db.db"), "minutes.eml"), "tapir") {
		t.Fatal("the folder carried lost its text")
	}
	s, _, _ := dbstamp.Read(filepath.Join(f.ix.P.GufiIndex, "gamma", "db.db"))
	st, _ := os.Stat(filepath.Join(f.kb, "gamma"))
	if s.Ino != inodeOf(filepath.Join(f.kb, "gamma"), st) {
		t.Fatal("the moved folder's database is not stamped for it")
	}
	quiet(t, f, "after the move")
	RemoveIDs(f.ix.P.SweepState)
	quiet(t, f, "with the stats file lost after the move")
}

// A move a stop cut off with the index in staging is put back at startup,
// cache included, and the next sync moves it again; a stale cache at the
// new path is not taken for the folder's; a database below replaced just
// before the move is indexed again.
func TestAMoveCutOffIsPutBackAndStaleOrReplacedPartsAreNotKept(t *testing.T) {
	f := newFixture(t)
	buildDone(t, f)
	lib := f.ix.moveLib(Scan{}, sweepState{}, Ctimes{}, IndexIDs{})
	staging := filepath.Join(lib.Staging, "move-1")
	os.MkdirAll(lib.Staging, 0o755)
	os.Rename(filepath.Join(f.ix.P.GufiIndex, "beta"), staging)
	lib.note(moveIntent{From: "beta", To: "gamma", Staging: staging, Stage: "staged"})
	if m := RecoverMove(lib); m == "" || !exists(filepath.Join(f.ix.P.GufiIndex, "beta", "inner", "db.db")) {
		t.Fatalf("not put back (%q)", m)
	}
	quiet(t, f, "once put back")

	// GUFI's database of beta/inner, then the rename, with a cache entry
	// of another file already at the new path.
	other := filepath.Join(t.TempDir(), "other")
	exec.Command(filepath.Join(gufiBin, "gufi_dir2index"), "-n", "1", filepath.Join(f.kb, "beta", "inner"), other).Run()
	idb := filepath.Join(f.ix.P.GufiIndex, "beta", "inner", "db.db")
	copyTree(t, filepath.Join(other, "inner", "db.db"), idb+".new")
	os.Rename(idb+".new", idb)
	stale := extract.CacheFile(f.ix.P.ExtractCache, "gamma/alien.md")
	write(t, stale, "an alien entry\n")
	os.Rename(filepath.Join(f.kb, "beta"), filepath.Join(f.kb, "gamma"))
	got, log := sweepLog(t, f)
	if !strings.Contains(log, "gamma was beta") || !slices.Contains(got, "gamma/inner") {
		t.Fatalf("indexed %v\n%s", got, log)
	}
	if exists(stale) {
		t.Error("the stale cache at the new path is kept")
	}
	if !strings.Contains(textOf(t, filepath.Join(f.ix.P.GufiIndex, "gamma", "inner", "db.db"), "note.md"), "wombatfish") {
		t.Fatal("the replaced database below was not indexed again")
	}
	quiet(t, f, "after the move")
}

// The stats file reads back as written, and one cut short or of another
// format counts as lost; 4,000 folders read in a few milliseconds.
func TestTheStatsFileReadsBackAndACutOneIsLost(t *testing.T) {
	m := map[string]folderIDs{}
	for i := 0; i < 4000; i++ {
		f := fileID{Ino: uint64(i + 1), Size: 123456, Mtime: 1733900000000000000 + int64(i), Mode: 0o755, Uid: 501, Gid: 20}
		v := folderIDs{Dir: f, DB: f}
		if i%10 == 0 {
			v.Ext = map[string]fileID{"ext_ur.db": f, "ext_or.db": f}
		}
		m[fmt.Sprintf("d%d/a b\u00e9/d%d", i%8, i)] = v
	}
	b := formatIDs(m)
	t0 := time.Now()
	got, ok := parseIDs(b)
	took := time.Since(t0)
	if !ok || len(got) != len(m) {
		t.Fatalf("read back %d of %d (%v)", len(got), len(m), ok)
	}
	for k, v := range m {
		if !got[k].same(v) {
			t.Fatalf("%s: %+v, want %+v", k, got[k], v)
		}
	}
	t.Logf("read %d bytes in %v", len(b), took)
	if took > 50*time.Millisecond {
		t.Errorf("reading 4,000 folders took %v", took)
	}
	if _, ok := parseIDs(b[:len(b)-7]); ok {
		t.Error("a file cut short is read")
	}
	if _, ok := parseIDs([]byte(`{"a":{}}`)); ok {
		t.Error("a file of another format is read")
	}
}
