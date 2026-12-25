//go:build !windows

package extdb

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// The second reading's findings on the drop by copy and the tree lock.

// A folder swapped for a link to another folder while its db.db is
// copied: neither folder's db.db is written through the link, and the
// drop is not counted done.
func TestDropTablesFolderSwappedForALink(t *testing.T) {
	for how, bin := range dropBins(t) {
		t.Run(how, func(t *testing.T) {
			root := t.TempDir()
			p := filepath.Join(root, "a", "db.db")
			other := filepath.Join(root, "other", "db.db")
			studioDB(t, p, 0o640)
			studioDB(t, other, 0o600)
			swapped := false
			defer func(f func(io.Writer, io.Reader) error) { copyBytes = f }(copyBytes)
			copyBytes = func(dst io.Writer, src io.Reader) error {
				_, err := io.Copy(dst, src)
				if !swapped {
					swapped = true
					os.Rename(filepath.Join(root, "a"), filepath.Join(root, "a-moved"))
					os.Symlink("other", filepath.Join(root, "a"))
				}
				return err
			}
			n, busy, err := dropTables(context.Background(), bin, []string{p}, []string{"words"}, 1)
			if n != 0 {
				t.Errorf("done %d (left %v, %v), want 0", n, busy, err)
			}
			if w, e, ok := dbState(t, other); w != 1 || e != 1 || ok != "ok" {
				t.Errorf("the other folder's db.db: words tables %d, entries %d, integrity %q", w, e, ok)
			}
			if w, e, ok := dbState(t, filepath.Join(root, "a-moved", "db.db")); w != 1 || e != 1 || ok != "ok" {
				t.Errorf("the moved folder's db.db: words tables %d, entries %d, integrity %q", w, e, ok)
			}
		})
	}
}

// lockless is a writer that takes no locks (SQLite's unix-none VFS, as
// GUFI's tools open their databases): it begins a transaction, says
// ready, and at a line on its input spills it into db.db and is killed.
const lockless = `import sqlite3, sys, os
p = sys.argv[1]
c = sqlite3.connect("file:" + p + "?vfs=unix-none", uri=True, isolation_level=None)
c.execute("PRAGMA cache_size=5")
c.execute("BEGIN")
c.execute("UPDATE entries SET name = name || 'x' WHERE rowid = 1")
print("ready", flush=True)
sys.stdin.readline()
c.execute("UPDATE entries SET name = name || hex(randomblob(200))")
print("spilled", flush=True)
os.kill(os.getpid(), 9)
`

// A journal that appears after the first check, from a writer that takes
// no locks and began while the copy was made, keeps db.db from being
// replaced: the copy is not renamed in under that journal, and the old
// file is whole once the next open rolls the journal back.
func TestDropTablesJournalAfterTheCheck(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("no python3")
	}
	if out, err := exec.Command("python3", "-I", "-c", "import sqlite3; sqlite3.connect('file::memory:?vfs=unix-none', uri=True)").CombinedOutput(); err != nil {
		t.Skipf("python3's sqlite3 has no unix-none: %s", out)
	}
	script := filepath.Join(t.TempDir(), "lockless.py")
	os.WriteFile(script, []byte(lockless), 0o600)
	p := filepath.Join(t.TempDir(), "a", "db.db")
	bigDB(t, p)
	ino := inodeOf(t, p)
	var cmd *exec.Cmd
	var in io.WriteCloser
	var out *bufio.Reader
	defer func(f func(io.Writer, io.Reader) error) { copyBytes = f }(copyBytes)
	copyBytes = func(dst io.Writer, src io.Reader) error {
		if cmd == nil {
			cmd = exec.Command("python3", "-I", script, p)
			in, _ = cmd.StdinPipe()
			o, _ := cmd.StdoutPipe()
			cmd.Stderr = os.Stderr
			out = bufio.NewReader(o)
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			if l, _ := out.ReadString('\n'); strings.TrimSpace(l) != "ready" {
				t.Fatalf("the writer: %q", l)
			}
		}
		_, err := io.Copy(dst, src)
		return err
	}
	n, busy, err := dropTables(context.Background(), "", []string{p}, []string{"words"}, 1)
	if cmd == nil {
		t.Fatal("no copy was made")
	}
	fmt.Fprintln(in)
	out.ReadString('\n')
	cmd.Wait()
	if n != 0 || len(busy) != 1 || err != nil || inodeOf(t, p) != ino {
		t.Errorf("done %d, left %v, %v; replaced %v", n, busy, err, inodeOf(t, p) != ino)
	}
	db, _ := sql.Open("sqlite", sqliteuri.File(p, "mode=rw"))
	defer db.Close()
	var entries int
	var ok string
	err1 := db.QueryRow("SELECT count(*) FROM entries").Scan(&entries)
	err2 := db.QueryRow("PRAGMA integrity_check").Scan(&ok)
	if err1 != nil || err2 != nil || entries != 3000 || ok != "ok" {
		t.Errorf("db.db after the writer died: entries %d (%v), integrity %q (%v)", entries, err1, ok, err2)
	}
	if left := leftOver(t, filepath.Dir(p)); len(left) > 0 {
		t.Errorf("left beside: %v", left)
	}
}

// A lock that cannot be taken is an error, never a write with no lock: a
// lock file this account may only read is locked through a read; a link
// or a folder at its name is refused; held by another, it says so.
func TestLockTreeFailsClosed(t *testing.T) {
	tree := t.TempDir()
	a, err := LockTree(tree)
	if err != nil || a.f == nil {
		t.Fatalf("first: %+v %v", a, err)
	}
	os.Chmod(filepath.Join(tree, TreeLockFile), 0o444)
	if _, err := LockTree(tree); !errors.Is(err, ErrTreeLocked) {
		t.Errorf("a read-only lock file while held: %v", err)
	}
	a.Unlock()

	if os.Getuid() != 0 {
		// Left by another account, readable to this one alone.
		tree := t.TempDir()
		os.WriteFile(filepath.Join(tree, TreeLockFile), []byte("process 1 on elsewhere since then\n"), 0o444)
		b, err := LockTree(tree)
		if err != nil || b.f == nil {
			t.Errorf("a lock file this account may only read: %+v %v", b, err)
		}
		if _, err := LockTree(tree); !errors.Is(err, ErrTreeLocked) {
			t.Errorf("a second on it: %v", err)
		}
		b.Unlock()
	}

	link := t.TempDir()
	os.Symlink("/nonexistent", filepath.Join(link, TreeLockFile))
	if l, err := LockTree(link); err == nil {
		t.Errorf("a link at the lock's name: %+v", l)
	}
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, TreeLockFile), 0o755)
	if l, err := LockTree(dir); err == nil {
		t.Errorf("a folder at the lock's name: %+v", l)
	}
}

// Where the file system takes no locks the write goes on, and its lock
// says so, for the caller to show.
func TestLockTreeWhereNoLocksAre(t *testing.T) {
	defer func(f func(int, int) error) { flockFile = f }(flockFile)
	flockFile = func(int, int) error { return unix.ENOSYS }
	l, err := LockTree(t.TempDir())
	if err != nil || l == nil || l.f != nil || !strings.Contains(l.Missing, "takes no locks") {
		t.Fatalf("%+v %v", l, err)
	}
	l.Unlock()
	flockFile = func(int, int) error { return unix.EIO }
	if l, err := LockTree(t.TempDir()); err == nil {
		t.Fatalf("another failure: %+v", l)
	}
}

// A helper that exits 0 having done nothing does not get the drop counted:
// the copy still holds the tables, and so does the db.db done in place.
func TestDropTablesHelperThatDoesNothing(t *testing.T) {
	dir := t.TempDir()
	w := filepath.Join(dir, "fake")
	os.WriteFile(w, []byte("#!/bin/sh\nexit 0\n"), 0o755)
	p := filepath.Join(dir, "a", "db.db")
	studioDB(t, p, 0o644)
	ino := inodeOf(t, p)
	n, busy, err := dropTables(context.Background(), w, []string{p}, []string{"words"}, 1)
	if n != 0 || len(busy) != 0 || err == nil || !strings.Contains(err.Error(), "gufi_sqlite3 left words in it") || strings.Contains(err.Error(), "<nil>") {
		t.Errorf("done %d, left %v, %v", n, busy, err)
	}
	if words, _, _ := dbState(t, p); words != 1 || inodeOf(t, p) != ino {
		t.Errorf("words tables %d, replaced %v", words, inodeOf(t, p) != ino)
	}
	if left := leftOver(t, dir); len(left) > 0 {
		t.Errorf("left beside: %v", left)
	}
}

// Copies an earlier run left are removed even where its pid is this
// process's (a container's pids repeat): a run's own are told by a part
// of their name drawn for the run.
func TestDropTablesLeftoverWithThisPid(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a", "db.db")
	studioDB(t, p, 0o644)
	ino := inodeOf(t, p)
	old := fmt.Sprintf("%s.%d-%d.drop", p, os.Getpid(), dropCopySeq.Load()+1)
	other := fmt.Sprintf("%s.%d-%s-%d.drop", p, os.Getpid(), "0000000000000000", dropCopySeq.Load()+1)
	for _, f := range []string{old, other} {
		os.WriteFile(f, []byte("left by an earlier run with this pid"), 0o600)
	}
	n, busy, err := dropTables(context.Background(), "", []string{p}, []string{"words"}, 1)
	if n != 1 || len(busy) != 0 || err != nil || inodeOf(t, p) == ino {
		t.Errorf("done %d, left %v, %v; by copy %v", n, busy, err, inodeOf(t, p) != ino)
	}
	for _, f := range []string{old, other} {
		if _, err := os.Lstat(f); err == nil {
			t.Errorf("%s is left", filepath.Base(f))
		}
	}
}

// The copy is its owner's alone from the moment it is made, whatever
// db.db's mode.
func TestDropTablesCopyIsTheOwnersAlone(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a", "db.db")
	studioDB(t, p, 0o644)
	var mode os.FileMode
	defer func(f func(io.Writer, io.Reader) error) { copyBytes = f }(copyBytes)
	copyBytes = func(dst io.Writer, src io.Reader) error {
		if fi, err := dst.(*os.File).Stat(); err == nil {
			mode = fi.Mode().Perm()
		}
		_, err := io.Copy(dst, src)
		return err
	}
	if n, _, err := dropTables(context.Background(), "", []string{p}, []string{"words"}, 1); n != 1 || err != nil {
		t.Fatalf("done %d: %v", n, err)
	}
	if mode != 0o600 {
		t.Errorf("the copy was made %v", mode)
	}
}

// A file put at the copy's name after it was made (here a whole copy of
// db.db, one row changed, that passes every count) is never renamed over
// db.db: the copy must be the file made.
func TestDropTablesCopySwappedUnderIt(t *testing.T) {
	for how, bin := range dropBins(t) {
		t.Run(how, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "a", "db.db")
			studioDB(t, p, 0o644)
			defer func(f func(io.Writer, io.Reader) error) { copyBytes = f }(copyBytes)
			copyBytes = func(dst io.Writer, src io.Reader) error {
				if _, err := io.Copy(dst, src); err != nil {
					return err
				}
				name := dst.(*os.File).Name()
				foreign := filepath.Join(filepath.Dir(p), "foreign")
				b, _ := os.ReadFile(p)
				os.WriteFile(foreign, b, 0o600)
				db, _ := sql.Open("sqlite", sqliteuri.File(foreign, ""))
				db.Exec("UPDATE entries SET name = 'foreign'")
				db.Close()
				return os.Rename(foreign, name)
			}
			dropTables(context.Background(), bin, []string{p}, []string{"words"}, 1)
			db, _ := sql.Open("sqlite", sqliteuri.File(p, "mode=ro"))
			defer db.Close()
			var n int
			db.QueryRow("SELECT count(*) FROM entries WHERE name = 'foreign'").Scan(&n)
			if n != 0 {
				t.Error("the file put at the copy's name was renamed over db.db")
			}
		})
	}
}

// A batch that fails having changed a copy in a way no count sees (a row's
// text) does not leave that copy to be tried again: each is made again
// from the old file.
func TestDropTablesFailedBatchCopyIsMadeAgain(t *testing.T) {
	bin := dropBins(t)["gufi_sqlite3"]
	if bin == "" {
		t.Skip("no gufi_sqlite3")
	}
	dir := t.TempDir()
	w := filepath.Join(dir, "gufi_sqlite3")
	script := fmt.Sprintf("#!/bin/sh\nif mkdir %s.once 2>/dev/null; then %s \"$1\" \"$2\" \"UPDATE d.entries SET name = 'tampered';\"; echo 'Error: killed' >&2; exit 137; fi\nexec %s \"$@\"\n", w, bin, bin)
	if err := os.WriteFile(w, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	var dbs []string
	for i := range 3 {
		p := filepath.Join(dir, fmt.Sprint(i), "db.db")
		studioDB(t, p, 0o644)
		dbs = append(dbs, p)
	}
	n, busy, err := dropTables(context.Background(), w, dbs, []string{"words"}, 1)
	if err != nil || n != 3 || len(busy) != 0 {
		t.Errorf("done %d, left %v: %v", n, busy, err)
	}
	if _, err := os.Stat(w + ".once"); err != nil {
		t.Fatal("the batch did not fail")
	}
	for _, p := range dbs {
		db, _ := sql.Open("sqlite", sqliteuri.File(p, "mode=ro"))
		var tampered int
		db.QueryRow("SELECT count(*) FROM entries WHERE name = 'tampered'").Scan(&tampered)
		db.Close()
		if tampered != 0 {
			t.Errorf("%s: the copy the failed batch changed was put in place", p)
		}
	}
}

// A change to db.db that keeps its inode, size and time (its header's
// change counter alone moved, as a write by a program that restores the
// time leaves it) keeps the copy from being put in place.
func TestDropTablesChangeCounterAlone(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a", "db.db")
	studioDB(t, p, 0o644)
	ino := inodeOf(t, p)
	defer func(f func(io.Writer, io.Reader) error) { copyBytes = f }(copyBytes)
	copyBytes = func(dst io.Writer, src io.Reader) error {
		if _, err := io.Copy(dst, src); err != nil {
			return err
		}
		fi, _ := os.Stat(p)
		f, err := os.OpenFile(p, os.O_RDWR, 0)
		if err != nil {
			return err
		}
		b := make([]byte, 4)
		f.ReadAt(b, 24)
		b[3]++
		f.WriteAt(b, 24)
		f.Close()
		return os.Chtimes(p, fi.ModTime(), fi.ModTime())
	}
	n, busy, err := dropTables(context.Background(), "", []string{p}, []string{"words"}, 1)
	if n != 0 || len(busy) != 1 || err != nil || inodeOf(t, p) != ino {
		t.Errorf("done %d, left %v, %v; replaced %v", n, busy, err, inodeOf(t, p) != ino)
	}
}

// A rename whose folder cannot be synced is not counted done.
func TestDropTablesFolderSyncFails(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a", "db.db")
	studioDB(t, p, 0o644)
	defer func(f func(*os.File) error) { syncDropDir = f }(syncDropDir)
	syncDropDir = func(*os.File) error { return unix.EIO }
	n, _, err := dropTables(context.Background(), "", []string{p}, []string{"words"}, 1)
	if n != 0 || err == nil || !strings.Contains(err.Error(), "syncing its folder") {
		t.Errorf("done %d: %v", n, err)
	}
}

// A run stopped (its context ended) as its batch is written gives up
// without making every copy again.
func TestDropTablesStoppedDoesNotCopyAgain(t *testing.T) {
	bin := dropBins(t)["gufi_sqlite3"]
	if bin == "" {
		t.Skip("no gufi_sqlite3")
	}
	dir := t.TempDir()
	var dbs []string
	for i := range 4 {
		p := filepath.Join(dir, fmt.Sprint(i), "db.db")
		studioDB(t, p, 0o644)
		dbs = append(dbs, p)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var copies atomic.Int32
	defer func(f func(io.Writer, io.Reader) error) { copyBytes = f }(copyBytes)
	copyBytes = func(dst io.Writer, src io.Reader) error {
		if copies.Add(1) == 4 {
			cancel()
		}
		_, err := io.Copy(dst, src)
		return err
	}
	_, _, err := dropTables(ctx, bin, dbs, []string{"words"}, 1)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err %v", err)
	}
	if n := copies.Load(); n != 4 {
		t.Errorf("%d copies made for 4 db.db", n)
	}
	for _, p := range dbs {
		if w, e, ok := dbState(t, p); w != 1 || e != 1 || ok != "ok" {
			t.Errorf("%s: words tables %d, entries %d, integrity %q", p, w, e, ok)
		}
	}
	if left := leftOver(t, dir); len(left) > 0 {
		t.Errorf("left beside: %v", left)
	}
}
