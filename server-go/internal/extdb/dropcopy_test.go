//go:build !windows

package extdb

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// dropBins are the ways the drop runs: here (no gufi_sqlite3), and with
// gufi_sqlite3 where the tests have one.
func dropBins(t *testing.T) map[string]string {
	t.Helper()
	bins := map[string]string{"here": ""}
	dir := os.Getenv("STUDIO_GUFI_BIN")
	if dir == "" {
		dir = "/opt/gufi/bin"
	}
	bin := filepath.Join(dir, "gufi_sqlite3")
	if out, err := exec.Command(bin, ":memory:", "SELECT 1;").CombinedOutput(); err == nil && !strings.Contains(string(out), "Error") {
		bins["gufi_sqlite3"] = bin
	}
	return bins
}

// studioDB writes a db.db with GUFI's entries and the Studio's words,
// enough of them that dropping them gives pages back.
func studioDB(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", sqliteuri.File(path, ""))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("PRAGMA synchronous = OFF; BEGIN; CREATE TABLE entries (name TEXT, inode TEXT); INSERT INTO entries VALUES ('a.txt', '101'); CREATE VIRTUAL TABLE words USING fts5(tinode UNINDEXED, fname UNINDEXED, wordf)"); err != nil {
		t.Fatal(err)
	}
	text := strings.Repeat("heron kestrel plover tern budget observatory survey colony ", 40)
	for i := range 200 {
		if _, err := db.Exec("INSERT INTO words VALUES (?, ?, ?)", fmt.Sprint(i), fmt.Sprint(i), fmt.Sprint(i, text)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec("COMMIT"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func inodeOf(t *testing.T, path string) uint64 {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Sys().(*syscall.Stat_t).Ino
}

// dropped says a db.db has no words, its entries, no free pages and is
// whole.
func dropped(t *testing.T, path string) {
	t.Helper()
	db, err := sql.Open("sqlite", sqliteuri.File(path, "mode=ro"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var words, entries, free int
	var ok string
	db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name LIKE 'words%'").Scan(&words)
	db.QueryRow("SELECT count(*) FROM entries").Scan(&entries)
	db.QueryRow("PRAGMA freelist_count").Scan(&free)
	db.QueryRow("PRAGMA integrity_check").Scan(&ok)
	if words != 0 || entries != 1 || free != 0 || ok != "ok" {
		t.Errorf("%s: words tables %d, entries %d, free pages %d, integrity %q", path, words, entries, free, ok)
	}
}

func leftOver(t *testing.T, root string) []string {
	t.Helper()
	var left []string
	filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
		if err == nil && dropCopyName.MatchString(fi.Name()) {
			left = append(left, p)
		}
		return nil
	})
	return left
}

// Each db.db is written again beside itself without the Studio's tables
// and put in its place: smaller, its mode kept, a new file, nothing left
// beside it.
func TestDropTablesByCopy(t *testing.T) {
	for how, bin := range dropBins(t) {
		t.Run(how, func(t *testing.T) {
			root := t.TempDir()
			var dbs []string
			before := map[string]uint64{}
			sizes := map[string]int64{}
			for i := range 6 {
				p := filepath.Join(root, fmt.Sprintf("d%d", i), "db.db")
				studioDB(t, p, 0o640)
				dbs = append(dbs, p)
				before[p] = inodeOf(t, p)
				fi, _ := os.Stat(p)
				sizes[p] = fi.Size()
			}
			xattr := unix.Setxattr(dbs[0], "user.studio", []byte("kept"), 0) == nil
			n, err := dropTables(context.Background(), bin, dbs, []string{"words"}, 2)
			if err != nil || n != len(dbs) {
				t.Fatalf("dropped %d of %d: %v", n, len(dbs), err)
			}
			for _, p := range dbs {
				dropped(t, p)
				fi, _ := os.Stat(p)
				if inodeOf(t, p) == before[p] {
					t.Errorf("%s was not written again", p)
				}
				if fi.Mode().Perm() != 0o640 {
					t.Errorf("%s: mode %v", p, fi.Mode())
				}
				if fi.Size() >= sizes[p]/2 {
					t.Errorf("%s: %d bytes, %d before: the pages were not given back", p, fi.Size(), sizes[p])
				}
			}
			if xattr {
				b := make([]byte, 16)
				if n, err := unix.Getxattr(dbs[0], "user.studio", b); err != nil || string(b[:n]) != "kept" {
					t.Errorf("the extended attribute: %q %v", b[:max(n, 0)], err)
				}
			}
			if left := leftOver(t, root); len(left) > 0 {
				t.Errorf("left beside: %v", left)
			}
		})
	}
}

// posixACL is a POSIX ACL as Linux keeps it in an extended attribute: the
// owner rw, the user 4101 read, the group read, a mask and others none.
func posixACL() []byte {
	b := binary.LittleEndian.AppendUint32(nil, 2)
	for _, e := range [][3]uint32{{0x01, 6, 0xffffffff}, {0x02, 4, 4101}, {0x04, 4, 0xffffffff}, {0x10, 4, 0xffffffff}, {0x20, 0, 0xffffffff}} {
		b = binary.LittleEndian.AppendUint16(b, uint16(e[0]))
		b = binary.LittleEndian.AppendUint16(b, uint16(e[1]))
		b = binary.LittleEndian.AppendUint32(b, e[2])
	}
	return b
}

// Who may read a db.db stays as it was: its ACL goes to the copy, and an
// ACL the folder's default gave the copy and db.db had not is taken away.
func TestDropTablesByCopyKeepsACLs(t *testing.T) {
	root := t.TempDir()
	withACL := filepath.Join(root, "a", "db.db")
	studioDB(t, withACL, 0o640)
	if err := unix.Setxattr(withACL, "system.posix_acl_access", posixACL(), 0); err != nil {
		t.Skipf("no POSIX ACLs here: %v", err)
	}
	plain := filepath.Join(root, "b", "db.db")
	studioDB(t, plain, 0o600)
	if err := unix.Setxattr(filepath.Dir(plain), "system.posix_acl_default", posixACL(), 0); err != nil {
		t.Fatal(err)
	}
	want := func(p string) map[string]string {
		got := map[string]string{}
		for _, name := range []string{"system.posix_acl_access"} {
			b := make([]byte, 256)
			if n, err := unix.Getxattr(p, name, b); err == nil {
				got[name] = string(b[:n])
			}
		}
		return got
	}
	wantA, wantB := want(withACL), want(plain)
	fa, _ := os.Stat(withACL)
	ia, ib := inodeOf(t, withACL), inodeOf(t, plain)
	if n, err := dropTables(context.Background(), "", []string{withACL, plain}, []string{"words"}, 1); err != nil || n != 2 {
		t.Fatalf("%d %v", n, err)
	}
	if inodeOf(t, withACL) == ia || inodeOf(t, plain) == ib {
		t.Fatal("not written again by copy")
	}
	if got := want(withACL); fmt.Sprint(got) != fmt.Sprint(wantA) {
		t.Errorf("the ACL of a: %q, want %q", got, wantA)
	}
	if fi, _ := os.Stat(withACL); fi.Mode() != fa.Mode() {
		t.Errorf("the mode of a: %v, was %v", fi.Mode(), fa.Mode())
	}
	if got := want(plain); len(got) != 0 || len(wantB) != 0 {
		t.Errorf("b had no ACL and has %q", got)
	}
	if fi, _ := os.Stat(plain); fi.Mode().Perm() != 0o600 {
		t.Errorf("the mode of b: %v", fi.Mode())
	}
}

// Where a copy could not be what the old db.db is to everyone, or the old
// file is not the one copied, the tables are dropped in place, as before:
// the same file, its tables gone.
func TestDropTablesInPlaceWhere(t *testing.T) {
	for how, bin := range dropBins(t) {
		t.Run(how, func(t *testing.T) {
			root := t.TempDir()
			mk := func(name string) string {
				p := filepath.Join(root, name, "db.db")
				studioDB(t, p, 0o644)
				return p
			}
			plain := mk("plain")
			// A link: the link stays one, and the file it names is dropped.
			real := mk("real")
			link := filepath.Join(root, "link", "db.db")
			os.MkdirAll(filepath.Dir(link), 0o755)
			if err := os.Symlink(real, link); err != nil {
				t.Fatal(err)
			}
			hard := mk("hard")
			if err := os.Link(hard, filepath.Join(root, "hard", "other.db")); err != nil {
				t.Fatal(err)
			}
			journal := mk("journal")
			os.WriteFile(journal+"-journal", nil, 0o644)
			wal := mk("wal")
			os.WriteFile(wal+"-wal", nil, 0o644)
			locked := mk("locked")
			changed := mk("changed")
			full := mk("full")
			noxattr := mk("noxattr")

			// The lock is held as the copies are tried, and let go before
			// what is done in place runs.
			hold, _ := sql.Open("sqlite", sqliteuri.File(locked, "_txlock=immediate"))
			hold.SetMaxOpenConns(1)
			tx, err := hold.Begin()
			if err != nil {
				t.Fatal(err)
			}
			released := false
			defer hold.Close()
			defer func(f func(string)) { beforeDropRename = f }(beforeDropRename)
			beforeDropRename = func(db string) {
				if !released {
					tx.Rollback()
					released = true
				}
				if db == changed {
					later := time.Now().Add(time.Hour)
					os.Chtimes(changed, later, later)
				}
			}
			defer func(f func(io.Writer, io.Reader) error) { copyBytes = f }(copyBytes)
			copyBytes = func(dst io.Writer, src io.Reader) error {
				// The disk is full as the last bytes go: the copy looks
				// whole, and only the error says it is not.
				if f, ok := dst.(*os.File); ok && strings.HasPrefix(f.Name(), full+".") {
					io.Copy(dst, src)
					return syscall.ENOSPC
				}
				_, err := io.Copy(dst, src)
				return err
			}
			defer func(f func(src, dst *os.File) error) { setXattrs = f }(setXattrs)
			setXattrs = func(src, dst *os.File) error {
				if strings.HasPrefix(dst.Name(), noxattr+".") {
					return syscall.EPERM
				}
				return copyXattrs(src, dst)
			}

			inPlace := []string{real, hard, journal, wal, locked, changed, full, noxattr}
			before := map[string]uint64{plain: inodeOf(t, plain)}
			for _, p := range inPlace {
				before[p] = inodeOf(t, p)
			}
			dbs := []string{plain, link, hard, journal, wal, locked, changed, full, noxattr}
			n, err := dropTables(context.Background(), bin, dbs, []string{"words"}, 1)
			if err != nil || n != len(dbs) {
				t.Fatalf("dropped %d of %d: %v", n, len(dbs), err)
			}
			if inodeOf(t, plain) == before[plain] {
				t.Error("the plain db.db was not written again by copy")
			}
			for _, p := range append(inPlace, plain) {
				dropped(t, p)
			}
			for _, p := range inPlace {
				if inodeOf(t, p) != before[p] {
					t.Errorf("%s was written again by copy, not in place", p)
				}
			}
			if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
				t.Error("the link is no longer a link")
			}
			if inodeOf(t, filepath.Join(root, "hard", "other.db")) != inodeOf(t, hard) {
				t.Error("the hard link was broken")
			}
			if left := leftOver(t, root); len(left) > 0 {
				t.Errorf("left beside: %v", left)
			}
		})
	}
}

// corruptDB is a db.db whose words cannot be read: every page after its
// schema and its entries is overwritten.
func corruptDB(t *testing.T, path string) {
	t.Helper()
	studioDB(t, path, 0o644)
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	fi, _ := f.Stat()
	junk := []byte(strings.Repeat("\x55", int(fi.Size())-2*4096))
	if _, err := f.WriteAt(junk, 2*4096); err != nil {
		t.Fatal(err)
	}
}

// One db.db that cannot be read is said, and every other is done, by copy
// and, where the copies cannot be made, in place.
func TestDropTablesOneUnreadableAmongMany(t *testing.T) {
	for how, bin := range dropBins(t) {
		for _, way := range []string{"by copy", "in place"} {
			t.Run(how+" "+way, func(t *testing.T) {
				root := t.TempDir()
				var dbs []string
				before := map[string]uint64{}
				for i := range 60 {
					p := filepath.Join(root, fmt.Sprintf("d%02d", i), "db.db")
					if i == 7 {
						corruptDB(t, p)
					} else {
						studioDB(t, p, 0o644)
					}
					dbs = append(dbs, p)
					before[p] = inodeOf(t, p)
				}
				if way == "in place" {
					defer func(f func(src, dst *os.File) error) { setXattrs = f }(setXattrs)
					setXattrs = func(src, dst *os.File) error { return syscall.EPERM }
				}
				n, err := dropTables(context.Background(), bin, dbs, []string{"words"}, 2)
				if n != len(dbs)-1 || err == nil || !strings.Contains(err.Error(), dbs[7]) || !strings.HasPrefix(err.Error(), "1 of 60 db.db") {
					t.Fatalf("dropped %d: %v", n, err)
				}
				for i, p := range dbs {
					if i == 7 {
						continue
					}
					dropped(t, p)
					// The batch the unreadable one is in fails; each of its
					// others is tried alone, and done by copy still.
					if byCopy := inodeOf(t, p) != before[p]; byCopy != (way == "by copy") {
						t.Errorf("%s: by copy %v", p, byCopy)
					}
				}
				if left := leftOver(t, root); len(left) > 0 {
					t.Errorf("left beside: %v", left)
				}
			})
		}
	}
}

// A run killed between a copy and its rename leaves the old db.db whole
// with its tables, and the copy, which the next run removes as it drops
// them.
func TestDropTablesKilledBeforeRename(t *testing.T) {
	if os.Getenv("EXTDB_DROP_KILLED") != "" {
		return
	}
	root := t.TempDir()
	var dbs []string
	before := map[string]uint64{}
	for i := range 3 {
		p := filepath.Join(root, fmt.Sprintf("d%d", i), "db.db")
		studioDB(t, p, 0o644)
		dbs = append(dbs, p)
		before[p] = inodeOf(t, p)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestDropTablesKilledHelper$", "-test.count=1")
	cmd.Env = append(os.Environ(), "EXTDB_DROP_KILLED="+strings.Join(dbs, "\n"))
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 3 {
		t.Fatalf("the run was not killed at the rename: %v\n%s", err, out)
	}
	if left := leftOver(t, root); len(left) == 0 {
		t.Fatal("the killed run left no copy: it was not killed between copy and rename")
	}
	for _, p := range dbs {
		if inodeOf(t, p) != before[p] {
			t.Fatalf("%s was replaced before the kill", p)
		}
		db, _ := sql.Open("sqlite", sqliteuri.File(p, "mode=ro"))
		var words int
		db.QueryRow("SELECT count(*) FROM words").Scan(&words)
		db.Close()
		if words != 200 {
			t.Fatalf("%s after the kill: %d words", p, words)
		}
	}
	if n, err := dropTables(context.Background(), "", dbs, []string{"words"}, 1); err != nil || n != 3 {
		t.Fatalf("again: %d %v", n, err)
	}
	for _, p := range dbs {
		dropped(t, p)
	}
	if left := leftOver(t, root); len(left) > 0 {
		t.Errorf("left after the second run: %v", left)
	}
}

// TestDropTablesKilledHelper is the run TestDropTablesKilledBeforeRename
// kills: it exits at the first rename.
func TestDropTablesKilledHelper(t *testing.T) {
	list := os.Getenv("EXTDB_DROP_KILLED")
	if list == "" {
		t.Skip("run by TestDropTablesKilledBeforeRename")
	}
	beforeDropRename = func(string) { os.Exit(3) }
	dropTables(context.Background(), "", strings.Split(list, "\n"), []string{"words"}, 1)
	t.Fatal("not killed")
}

// As root, a db.db of another owner and group keeps them, and its mode,
// written again by copy.
func TestDropTablesByCopyAsRootKeepsOwner(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("root only")
	}
	root := t.TempDir()
	p := filepath.Join(root, "d", "db.db")
	studioDB(t, p, 0o640)
	if err := os.Chown(p, 4101, 4201); err != nil {
		t.Fatal(err)
	}
	ino := inodeOf(t, p)
	if n, err := dropTables(context.Background(), "", []string{p}, []string{"words"}, 1); err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
	fi, _ := os.Stat(p)
	st := fi.Sys().(*syscall.Stat_t)
	if inodeOf(t, p) == ino || st.Uid != 4101 || st.Gid != 4201 || fi.Mode().Perm() != 0o640 {
		t.Errorf("new file %v, owner %d, group %d, mode %v", inodeOf(t, p) != ino, st.Uid, st.Gid, fi.Mode())
	}
	dropped(t, p)
}
