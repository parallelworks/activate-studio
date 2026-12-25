package index

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// stopInWrite stops a process in the middle of a write to the database at
// db, as a kill of the Studio or its host does: its pages are partly in the
// file and the journal holds them as they were. With wal, the database is in
// WAL mode and a committed write is left in its log.
const stopInWrite = `import sqlite3,sys,os
c=sqlite3.connect(sys.argv[1],isolation_level=None)
if sys.argv[2]=="wal":
  c.execute("pragma journal_mode=wal"); c.execute("pragma wal_autocheckpoint=0")
  c.execute("insert into t values('logged')")
  os._exit(0)
c.execute("pragma cache_size=1"); c.execute("begin immediate")
for t in [x[0] for x in c.execute("select name from sqlite_master where type='table' and sql not like '%VIRTUAL%' and name not like 'sqlite%'").fetchall()]:
  cols=[x[1] for x in c.execute('pragma table_info("%s")'%t)]
  try: c.execute('update "%s" set "%s"="%s"||\'half\''%(t,cols[-1],cols[-1]))
  except Exception: pass
c.execute("create table big(x)")
c.executemany("insert into big values(?)",[("y"*4000,)]*500)
os._exit(0)`

func stopIn(t *testing.T, db, mode string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("needs python3, to stop a process in a write")
	}
	if b, err := exec.Command("python3", "-I", "-c", stopInWrite, db, mode).CombinedOutput(); err != nil {
		t.Fatal(string(b), err)
	}
	if !leftWrite(db) {
		t.Fatal("the stop left no write beside the database")
	}
}

func makeDB(t *testing.T, file string, rows ...string) {
	t.Helper()
	h, err := sql.Open("sqlite", sqliteuri.File(file, ""))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if _, err := h.Exec("CREATE TABLE t (x TEXT)"); err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if _, err := h.Exec("INSERT INTO t VALUES (?)", r); err != nil {
			t.Fatal(err)
		}
	}
}

// rowsOf is what the database at file holds, opened for writing (which
// plays back whatever is beside it) or to read, with its integrity check.
func rowsOf(t *testing.T, file string, write bool) string {
	t.Helper()
	q := "mode=ro"
	if write {
		q = "mode=rw"
	}
	h, err := sql.Open("sqlite", sqliteuri.File(file, q))
	if err != nil {
		return "ERR " + err.Error()
	}
	defer h.Close()
	var ok string
	if err := h.QueryRow("PRAGMA integrity_check").Scan(&ok); err != nil {
		return "ERR " + err.Error()
	}
	var big int
	h.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = 'big'").Scan(&big)
	r, err := h.Query("SELECT x FROM t ORDER BY rowid")
	if err != nil {
		return "ERR " + err.Error()
	}
	defer r.Close()
	var out []string
	for r.Next() {
		var x string
		r.Scan(&x)
		out = append(out, x)
	}
	if big > 0 {
		out = append(out, "(big)")
	}
	return ok + " " + strings.Join(out, ",")
}

func nothingBeside(t *testing.T, db string) {
	t.Helper()
	for _, s := range []string{"-journal", "-wal", "-shm"} {
		if exists(db + s) {
			t.Errorf("%s is left beside the database", s)
		}
	}
}

// A database a write was stopped in, replaced by a new one: a stop at each
// step of putting the new one in place leaves a database that reads as the
// new one, or as the old one before the write, never the old pages in the
// new one, and nothing that plays them back later.
func TestAStoppedWriteIsFinishedBeforeANewDatabase(t *testing.T) {
	setup := func(t *testing.T, mode string) (live, built string) {
		dir := t.TempDir()
		live, built = filepath.Join(dir, "db.db"), filepath.Join(dir, "new.db")
		makeDB(t, live, "old")
		stopIn(t, live, mode)
		makeDB(t, built, "new")
		return live, built
	}
	t.Run("put in place", func(t *testing.T) {
		live, built := setup(t, "journal")
		if err := placeDatabase(built, live); err != nil {
			t.Fatal(err)
		}
		nothingBeside(t, live)
		for _, w := range []bool{false, true} {
			if got := rowsOf(t, live, w); got != "ok new" {
				t.Errorf("opened for writing %v: %s", w, got)
			}
		}
	})
	t.Run("stopped once it was finished, before the new one", func(t *testing.T) {
		live, _ := setup(t, "journal")
		if err := settleJournal(live); err != nil {
			t.Fatal(err)
		}
		nothingBeside(t, live)
		if got := rowsOf(t, live, false); got != "ok old" {
			t.Errorf("the old one, finished: %s", got)
		}
	})
	t.Run("SQLite cannot finish it", func(t *testing.T) {
		live, built := setup(t, "journal")
		settleHook = func(string) error { return errors.New("disk I/O error") }
		t.Cleanup(func() { settleHook = nil })
		err := placeDatabase(built, live)
		if err == nil || !strings.Contains(err.Error(), "read again") {
			t.Fatalf("placed: %v", err)
		}
		nothingBeside(t, live)
		for _, w := range []bool{false, true} {
			if got := rowsOf(t, live, w); got != "ok new" {
				t.Errorf("opened for writing %v: %s", w, got)
			}
		}
	})
	t.Run("stopped after the new one, before what was left is removed", func(t *testing.T) {
		live, built := setup(t, "journal")
		if err := os.Rename(built, live); err != nil {
			t.Fatal(err)
		}
		// The next sync reads the folder again and puts another in place.
		again := filepath.Join(filepath.Dir(live), "again.db")
		makeDB(t, again, "again")
		if err := placeDatabase(again, live); err != nil {
			t.Fatal(err)
		}
		nothingBeside(t, live)
		if got := rowsOf(t, live, true); got != "ok again" {
			t.Errorf("%s", got)
		}
	})
	t.Run("a log of a database in WAL mode", func(t *testing.T) {
		live, built := setup(t, "wal")
		if err := placeDatabase(built, live); err != nil {
			t.Fatal(err)
		}
		nothingBeside(t, live)
		if got := rowsOf(t, live, true); got != "ok new" {
			t.Errorf("%s", got)
		}
	})
	t.Run("the log finished on the old one", func(t *testing.T) {
		live, _ := setup(t, "wal")
		if err := settleJournal(live); err != nil {
			t.Fatal(err)
		}
		nothingBeside(t, live)
		if got := rowsOf(t, live, false); got != "ok old,logged" {
			t.Errorf("%s", got)
		}
	})
}

// A write still going on is waited for, never taken for one left behind:
// its journal is its own until it ends.
func TestAWriteGoingOnIsNotFinishedForIt(t *testing.T) {
	dir := t.TempDir()
	live := filepath.Join(dir, "db.db")
	makeDB(t, live, "old")
	h, err := sql.Open("sqlite", sqliteuri.File(live, "_pragma=busy_timeout(5000)"))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	conn, _ := h.Conn(context.Background())
	defer conn.Close()
	conn.ExecContext(context.Background(), "PRAGMA cache_size=1")
	if _, err := conn.ExecContext(context.Background(), "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(context.Background(), "UPDATE t SET x = 'going on'"); err != nil {
		t.Fatal(err)
	}
	conn.ExecContext(context.Background(), "CREATE TABLE big(x)")
	for range 300 {
		conn.ExecContext(context.Background(), "INSERT INTO big VALUES (?)", strings.Repeat("y", 4000))
	}
	if !leftWrite(live) {
		t.Skip("this SQLite keeps the write in memory")
	}
	done := make(chan error)
	go func() { done <- settleJournal(live) }()
	time.Sleep(300 * time.Millisecond)
	select {
	case err := <-done:
		t.Fatalf("did not wait for the write: %v", err)
	default:
	}
	if _, err := conn.ExecContext(context.Background(), "ROLLBACK"); err != nil {
		t.Fatalf("the write could not be taken back: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := rowsOf(t, live, false); got != "ok old" {
		t.Errorf("%s", got)
	}
}

// Through a sync: a label's write stopped in the middle of a folder's
// database, then a change in that folder and a sync. The folder's new
// database reads whole, holds the new file, and a label written into it
// later plays nothing back.
func TestASyncAfterALabelWriteStopped(t *testing.T) {
	f := newFixture(t)
	if j := f.finished(mustBuild(t, f.ix).ID); j.State != "done" {
		t.Fatalf("build %s %v", j.State, *j.Error)
	}
	db := filepath.Join(f.ix.P.GufiIndex, "alpha", "db.db")
	stopIn(t, db, "journal")
	write(t, filepath.Join(f.kb, "alpha", "new.md"), "a new note\n")
	later := time.Now().Add(2 * time.Second)
	os.Chtimes(filepath.Join(f.kb, "alpha"), later, later)
	f.ix.Sweep(context.Background(), func(string) {})
	nothingBeside(t, db)
	names := func(write bool) string {
		q := "mode=ro"
		if write {
			q = "mode=rw"
		}
		h, err := sql.Open("sqlite", sqliteuri.File(db, q))
		if err != nil {
			return "ERR " + err.Error()
		}
		defer h.Close()
		var ok string
		if err := h.QueryRow("PRAGMA integrity_check").Scan(&ok); err != nil {
			return "ERR " + err.Error()
		}
		var big int
		h.QueryRow("SELECT count(*) FROM sqlite_master WHERE name = 'big'").Scan(&big)
		r, err := h.Query("SELECT name FROM entries ORDER BY name")
		if err != nil {
			return "ERR " + err.Error()
		}
		defer r.Close()
		var out []string
		for r.Next() {
			var n string
			r.Scan(&n)
			out = append(out, n)
		}
		if big > 0 {
			out = append(out, "(big)")
		}
		return ok + " " + strings.Join(out, ",")
	}
	if got := names(false); got != "ok new.md,note.md" {
		t.Errorf("after the sync: %s", got)
	}
	r := kb.Roots{KBRoot: f.kb, IndexBase: f.base, IndexDir: f.ix.P.IndexDir, GufiIndex: f.ix.P.GufiIndex}
	tags := &kb.Tags{Roots: r, Overlay: &kb.Overlay{Roots: r}, Indexer: kb.NoIndexer{}}
	if _, err := tags.Apply(context.Background(), []string{"alpha/note.md"}, []string{"lab"}, nil); err != nil {
		t.Fatal(err)
	}
	if got := names(true); got != "ok new.md,note.md" {
		t.Errorf("after a label: %s", got)
	}
}
