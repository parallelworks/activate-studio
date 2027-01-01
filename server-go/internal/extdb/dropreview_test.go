//go:build !windows

package extdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// bigDB is studioDB with 3,000 entries, so that a copy cut short lacks
// some of them.
func bigDB(t *testing.T, path string) {
	t.Helper()
	studioDB(t, path, 0o644)
	db, err := sql.Open("sqlite", sqliteuri.File(path, ""))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("PRAGMA synchronous = OFF; DELETE FROM entries; WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM c WHERE x < 3000) INSERT INTO entries SELECT 'file-name-' || x || hex(randomblob(60)), x FROM c"); err != nil {
		t.Fatal(err)
	}
}

// whole says a db.db holds its entries, whole, and whether its words are
// gone.
func whole(t *testing.T, path string, entries int) (dropped bool) {
	t.Helper()
	words, n, ok := dbState(t, path)
	if n != entries || ok != "ok" {
		t.Errorf("%s: entries %d of %d, integrity %q", path, n, entries, ok)
	}
	return words == 0
}

// A second write of a tree, while one holds its lock, says who holds it;
// the lock goes with Unlock.
func TestLockTree(t *testing.T) {
	tree := t.TempDir()
	a, err := LockTree(tree)
	if err != nil {
		t.Fatal(err)
	}
	_, err = LockTree(tree)
	if !errors.Is(err, ErrTreeLocked) || !strings.Contains(err.Error(), fmt.Sprintf("process %d on ", os.Getpid())) {
		t.Fatalf("a second lock: %v", err)
	}
	a.Unlock()
	if _, err := os.Lstat(filepath.Join(tree, TreeLockFile)); err == nil {
		t.Error("the lock file is left")
	}
	b, err := LockTree(tree)
	if err != nil {
		t.Fatalf("after Unlock: %v", err)
	}
	b.Unlock()
}

// The lock is the process's: one killed lets it go.
func TestLockTreeEndsWithItsProcess(t *testing.T) {
	if tree := os.Getenv("EXTDB_TREE_LOCK"); tree != "" {
		if _, err := LockTree(tree); err != nil {
			os.Exit(2)
		}
		os.WriteFile(filepath.Join(tree, "ready"), nil, 0o644)
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	tree := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestLockTreeEndsWithItsProcess$", "-test.count=1")
	cmd.Env = append(os.Environ(), "EXTDB_TREE_LOCK="+tree)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 500; i++ {
		if _, err := os.Stat(filepath.Join(tree, "ready")); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	_, err := LockTree(tree)
	if !errors.Is(err, ErrTreeLocked) || !strings.Contains(err.Error(), fmt.Sprintf("process %d on ", cmd.Process.Pid)) {
		cmd.Process.Kill()
		t.Fatalf("while another process holds it: %v", err)
	}
	cmd.Process.Kill()
	cmd.Wait()
	l, err := LockTree(tree)
	if err != nil {
		t.Fatalf("after its holder was killed: %v", err)
	}
	l.Unlock()
}

// A conversion of a tree another writes stops before it removes or writes
// anything, and says who holds it: the other's copy in a folder stays.
func TestConvertTreeWhileAnotherWrites(t *testing.T) {
	bin := convertBin(t)
	src, tree := studioTree(t, bin, map[string]string{"heron.txt": "the heron colony nests by the river", "sub/budget.txt": "budget for the observatory"}, nil, nil)
	other := filepath.Join(tree, "sub", fmt.Sprintf("db.db.%d-1.drop", os.Getpid()+1))
	if err := os.WriteFile(other, []byte("another run's copy"), 0o600); err != nil {
		t.Fatal(err)
	}
	held, err := LockTree(tree)
	if err != nil {
		t.Fatal(err)
	}
	o := ConvertOptions{Dir: filepath.Join(t.TempDir(), ".extdb"), Source: src, GufiBin: bin}
	rep, err := ConvertTree(context.Background(), tree, o)
	if !errors.Is(err, ErrTreeLocked) || !strings.Contains(rep.Why, "another write of this index is running (process ") {
		t.Fatalf("%v: %+v", err, rep)
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("the other run's copy: %v", err)
	}
	if shards := shardsIn(t, tree); len(shards) != 1 || shards[0] != TreeLockFile {
		t.Errorf("written at its top: %v", shards)
	}
	held.Unlock()
	rep, err = ConvertTree(context.Background(), tree, o)
	if err != nil || rep.Error != "" {
		t.Fatalf("after: %v: %+v", err, rep)
	}
	if _, err := os.Stat(other); err == nil {
		t.Error("a stopped run's copy is left")
	}
}

// Two drops of the same db.db side by side, without the tree's lock (two
// Studios of different versions), lose none: each db.db is whole, done or
// left.
func TestDropTablesTwoRunsSideBySide(t *testing.T) {
	if list := os.Getenv("EXTDB_DROP_TWO"); list != "" {
		dropTables(context.Background(), os.Getenv("EXTDB_DROP_BIN"), strings.Split(list, "\n"), []string{"words"}, 1)
		return
	}
	for how, bin := range dropBins(t) {
		t.Run(how, func(t *testing.T) {
			root := t.TempDir()
			var dbs []string
			for i := range 100 {
				p := filepath.Join(root, fmt.Sprint(i), "db.db")
				studioDB(t, p, 0o644)
				dbs = append(dbs, p)
			}
			var cmds []*exec.Cmd
			for i := range 2 {
				cmd := exec.Command(os.Args[0], "-test.run=^TestDropTablesTwoRunsSideBySide$", "-test.count=1")
				cmd.Env = append(os.Environ(), "EXTDB_DROP_TWO="+strings.Join(dbs, "\n"), "EXTDB_DROP_BIN="+bin)
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				cmds = append(cmds, cmd)
				time.Sleep(time.Duration(40*i) * time.Millisecond)
			}
			for _, c := range cmds {
				c.Wait()
			}
			done := 0
			for _, p := range dbs {
				if whole(t, p, 1) {
					done++
				}
			}
			t.Logf("%d of %d done, the others left", done, len(dbs))
			if left := leftOver(t, root); len(left) > 0 {
				t.Errorf("left beside: %v", left)
			}
		})
	}
}

// A copy removed before it is written (as a run that took it for a
// stopped one's would) is not made again empty by the write: the write
// fails, the copy is made again, and db.db is done, whole.
func TestDropTablesCopyRemovedUnderIt(t *testing.T) {
	for how, bin := range dropBins(t) {
		t.Run(how, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "a", "db.db")
			studioDB(t, p, 0o644)
			ino := inodeOf(t, p)
			removed := false
			defer func(f func(io.Writer, io.Reader) error) { copyBytes = f }(copyBytes)
			copyBytes = func(dst io.Writer, src io.Reader) error {
				_, err := io.Copy(dst, src)
				if f, ok := dst.(*os.File); ok && !removed {
					removed = true
					os.Remove(f.Name())
				}
				return err
			}
			n, busy, err := dropTables(context.Background(), bin, []string{p}, []string{"words"}, 1)
			if err != nil || n != 1 || len(busy) != 0 || !removed {
				t.Fatalf("dropped %d, left %v: %v", n, busy, err)
			}
			dropped(t, p)
			if inodeOf(t, p) == ino {
				t.Error("not done by copy")
			}
			if left := leftOver(t, filepath.Dir(p)); len(left) > 0 {
				t.Errorf("left beside: %v", left)
			}
		})
	}
}

// A copy that lacks rows of the old file (one cut short, whose integrity
// check still says ok) is not put in place: db.db is done in place, whole.
func TestDropTablesCopyShortOfRows(t *testing.T) {
	for how, bin := range dropBins(t) {
		t.Run(how, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "a", "db.db")
			bigDB(t, p)
			ino := inodeOf(t, p)
			defer func(f func(io.Writer, io.Reader) error) { copyBytes = f }(copyBytes)
			copyBytes = func(dst io.Writer, src io.Reader) error {
				_, err := io.Copy(dst, src)
				if f, ok := dst.(*os.File); ok {
					h, _ := sql.Open("sqlite", sqliteuri.File(f.Name(), "_pragma=journal_mode(OFF)"))
					h.Exec("DELETE FROM entries WHERE rowid > 866")
					h.Close()
				}
				return err
			}
			n, busy, err := dropTables(context.Background(), bin, []string{p}, []string{"words"}, 1)
			if err != nil || n != 1 || len(busy) != 0 {
				t.Fatalf("dropped %d, left %v: %v", n, busy, err)
			}
			if !whole(t, p, 3000) {
				t.Error("its words are left")
			}
			if inodeOf(t, p) != ino {
				t.Error("the short copy was put in place")
			}
		})
	}
}

// gufi_sqlite3 killed at a moment in its batch (out of memory): each copy
// it had begun is made again, and every db.db ends whole and done.
func TestDropTablesGufiKilledInABatch(t *testing.T) {
	bin := dropBins(t)["gufi_sqlite3"]
	if bin == "" {
		t.Skip("no gufi_sqlite3")
	}
	dir := t.TempDir()
	for step := 0; step < 30; step++ {
		w := filepath.Join(dir, fmt.Sprintf("w%d", step))
		// The first call is killed after a moment; later calls run.
		script := fmt.Sprintf("#!/bin/sh\nif mkdir %s.once 2>/dev/null; then %s \"$@\" & p=$!; sleep %.4f; kill -9 $p; wait $p; exit 137; fi\nexec %s \"$@\"\n", w, bin, float64(step)*0.002, bin)
		if err := os.WriteFile(w, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		var dbs []string
		for i := range 4 {
			p := filepath.Join(dir, fmt.Sprint(step, "-", i), "db.db")
			bigDB(t, p)
			dbs = append(dbs, p)
		}
		n, busy, err := dropTables(context.Background(), w, dbs, []string{"words"}, 1)
		if err != nil || n != 4 || len(busy) != 0 {
			t.Errorf("killed after %d ms: dropped %d, left %v: %v", step*2, n, busy, err)
		}
		for _, p := range dbs {
			if !whole(t, p, 3000) {
				t.Errorf("%s keeps its words", p)
			}
		}
		if left := leftOver(t, dir); len(left) > 0 {
			t.Errorf("left beside: %v", left)
		}
	}
}

// A batch that fails after it wrote part of a copy (its first copy cut to
// 866 of its 3,000 entries) does not leave that copy to be tried again
// as it is: each is made again from the old file, and every db.db ends
// whole and done.
func TestDropTablesFailedBatchLeavesNoHalfCopy(t *testing.T) {
	bin := dropBins(t)["gufi_sqlite3"]
	if bin == "" {
		t.Skip("no gufi_sqlite3")
	}
	dir := t.TempDir()
	w := filepath.Join(dir, "gufi_sqlite3")
	script := fmt.Sprintf("#!/bin/sh\nif mkdir %s.once 2>/dev/null; then %s \"$1\" \"$2\" 'DELETE FROM d.entries WHERE rowid > 866;'; echo 'Error: killed' >&2; exit 137; fi\nexec %s \"$@\"\n", w, bin, bin)
	if err := os.WriteFile(w, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	var dbs []string
	for i := range 4 {
		p := filepath.Join(dir, fmt.Sprint(i), "db.db")
		bigDB(t, p)
		dbs = append(dbs, p)
	}
	n, busy, err := dropTables(context.Background(), w, dbs, []string{"words"}, 1)
	if err != nil || n != 4 || len(busy) != 0 {
		t.Errorf("dropped %d, left %v: %v", n, busy, err)
	}
	for _, p := range dbs {
		if !whole(t, p, 3000) {
			t.Errorf("%s keeps its words", p)
		}
	}
	if _, err := os.Stat(w + ".once"); err != nil {
		t.Error("the batch did not fail")
	}
}

// What changes in who may read db.db between the copy of its attributes
// and the rename (an ACL entry withdrawn, its mode narrowed) is what the
// new file has.
func TestDropTablesAttributesChangedAtTheRename(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a", "db.db")
	studioDB(t, p, 0o644)
	acl := unix.Setxattr(p, "system.posix_acl_access", posixACLOf(4101, 4102), 0) == nil
	if err := unix.Setxattr(p, "user.a", []byte("1"), 0); err != nil && !acl {
		t.Skipf("no extended attributes here: %v", err)
	}
	unix.Setxattr(p, "user.b", []byte("2"), 0)
	ino := inodeOf(t, p)
	var want []byte
	defer func(f func(string)) { beforeDropRename = f }(beforeDropRename)
	beforeDropRename = func(string) {
		if acl {
			unix.Setxattr(p, "system.posix_acl_access", posixACLOf(4101), 0)
		}
		unix.Removexattr(p, "user.b")
		os.Chmod(p, 0o600)
		b := make([]byte, 256)
		n, _ := unix.Getxattr(p, "system.posix_acl_access", b)
		want = b[:max(n, 0)]
	}
	n, busy, err := dropTables(context.Background(), "", []string{p}, []string{"words"}, 1)
	if err != nil || n != 1 || len(busy) != 0 {
		t.Fatalf("dropped %d, left %v: %v", n, busy, err)
	}
	if inodeOf(t, p) == ino {
		t.Fatal("not done by copy")
	}
	dropped(t, p)
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	if _, err := unix.Getxattr(p, "user.b", make([]byte, 8)); err == nil {
		t.Error("an attribute removed is there again")
	}
	if acl {
		b := make([]byte, 256)
		n, _ := unix.Getxattr(p, "system.posix_acl_access", b)
		if string(b[:max(n, 0)]) != string(want) || strings.Contains(string(want), "\x06\x10\x00\x00") {
			t.Error("an account taken out of the ACL is in it again")
		}
	}
}

// posixACLOf is a POSIX ACL as Linux keeps it in an extended attribute:
// the owner rw, each user read, the group read, a mask and others none.
func posixACLOf(users ...uint32) []byte {
	b := []byte{2, 0, 0, 0}
	add := func(tag, perm uint16, id uint32) {
		b = append(b, byte(tag), byte(tag>>8), byte(perm), byte(perm>>8), byte(id), byte(id>>8), byte(id>>16), byte(id>>24))
	}
	add(0x01, 6, 0xffffffff)
	for _, u := range users {
		add(0x02, 4, u)
	}
	add(0x04, 4, 0xffffffff)
	add(0x10, 4, 0xffffffff)
	add(0x20, 0, 0xffffffff)
	return b
}

// A folder moved as its db.db is written again, a link to another folder
// put at its name or not: the moved folder's db.db is done, and nothing is
// written in the other.
func TestDropTablesFolderMoved(t *testing.T) {
	for _, how := range []string{"link", "gone"} {
		t.Run(how, func(t *testing.T) {
			root := t.TempDir()
			p := filepath.Join(root, "a", "db.db")
			other := filepath.Join(root, "other", "db.db")
			studioDB(t, p, 0o640)
			studioDB(t, other, 0o600)
			oino := inodeOf(t, other)
			defer func(f func(string)) { beforeDropRename = f }(beforeDropRename)
			beforeDropRename = func(string) {
				os.Rename(filepath.Join(root, "a"), filepath.Join(root, "a-moved"))
				if how == "link" {
					os.Symlink("other", filepath.Join(root, "a"))
				}
			}
			n, _, err := dropTables(context.Background(), "", []string{p}, []string{"words"}, 1)
			if err != nil || n != 1 {
				t.Fatalf("dropped %d: %v", n, err)
			}
			dropped(t, filepath.Join(root, "a-moved", "db.db"))
			if whole(t, other, 1) || inodeOf(t, other) != oino {
				t.Error("the other folder's db.db was written")
			}
			if left := leftOver(t, root); len(left) > 0 {
				t.Errorf("left beside: %v", left)
			}
		})
	}
}

// A shard waiting to be put in place is readable by its owner alone.
func TestWaitingShardIsTheOwnersAlone(t *testing.T) {
	file := filepath.Join(t.TempDir(), "ext_ur.db")
	ps, err := writeShard(file, Prefix, nil, nil, "", 0o644, false)
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(ps.tmp); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("waiting: %v %v", fi, err)
	}
	if _, err := ps.place(); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(file); fi.Mode().Perm() != 0o644 {
		t.Errorf("in place: %v", fi.Mode())
	}
}
