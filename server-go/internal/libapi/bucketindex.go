package libapi

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
	"github.com/parallelworks/activate-studio/server-go/internal/tracefile"
)

// A bucket library's index takes each write the Library makes at once,
// without a listing: an object's row is added, changed or removed in its
// folder's database, and a folder's database is made or removed, as
// gufi_trace2index would have written them from a listing that held the
// change. A listing running meanwhile builds its index from what it saw;
// the changes made while it ran are made again in the index it swaps in.

// indexEdit is one change to a bucket library's index: an object at Path
// with its size and time (File), a folder made (Dir), or either removed
// (Gone, a folder with everything under it).
type indexEdit struct {
	Path  string
	Dir   bool
	Gone  bool
	Size  int64
	MTime int64
}

// bucketEdits keeps a library's index edits one at a time, and those made
// while a listing runs.
type bucketEdits struct {
	mu      sync.Mutex
	locks   map[string]*sync.Mutex
	pending map[string][]indexEdit
}

func (b *bucketEdits) lock(id string) *sync.Mutex {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.locks == nil {
		b.locks = map[string]*sync.Mutex{}
	}
	l := b.locks[id]
	if l == nil {
		l = &sync.Mutex{}
		b.locks[id] = l
	}
	return l
}

// keep notes edits made while id is listed.
func (b *bucketEdits) keep(id string, edits []indexEdit) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pending == nil {
		b.pending = map[string][]indexEdit{}
	}
	b.pending[id] = append(b.pending[id], edits...)
}

// take is the edits kept for id, and forgets them.
func (b *bucketEdits) take(id string) []indexEdit {
	b.mu.Lock()
	defer b.mu.Unlock()
	e := b.pending[id]
	delete(b.pending, id)
	return e
}

// editIndex makes edits in the index tree, in order. A change of a path
// the index cannot hold (as a listing would leave it out) is passed over.
func editIndex(tree string, edits []indexEdit) error {
	if _, err := os.Stat(filepath.Join(tree, "db.db")); err != nil {
		return fmt.Errorf("the library has no index yet: %w", err)
	}
	for _, e := range edits {
		rel := strings.Trim(e.Path, "/")
		if rel == "" || rel != path.Clean(rel) || strings.HasPrefix(rel, "../") || strings.ContainsRune(rel, 0) {
			continue
		}
		var err error
		switch {
		case e.Gone && e.Dir:
			err = removeIndexDir(tree, rel)
		case e.Gone:
			err = removeIndexFile(tree, rel)
		case e.Dir:
			err = indexDir(tree, rel)
		default:
			err = indexFile(tree, rel, e.Size, e.MTime)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
	}
	return nil
}

func openIndexDB(file string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", sqliteuri.File(file, "_pragma=busy_timeout(60000)"))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// indexDir makes the folder rel and those above it, each with a database
// of the same tables as its parent's and a summary row of its own.
func indexDir(tree, rel string) error {
	dir := filepath.Join(tree, filepath.FromSlash(rel))
	if _, err := os.Stat(filepath.Join(dir, "db.db")); err == nil {
		return nil
	}
	parent := path.Dir(rel)
	pdir := tree
	if parent != "." {
		if err := indexDir(tree, parent); err != nil {
			return err
		}
		pdir = filepath.Join(tree, filepath.FromSlash(parent))
	}
	if len(path.Base(rel)) > 255 {
		return nil
	}
	pst, err := os.Stat(pdir)
	if err != nil {
		return err
	}
	if err := os.Mkdir(dir, pst.Mode().Perm()); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	pdb := filepath.Join(pdir, "db.db")
	src, err := openIndexDB(pdb)
	if err != nil {
		return err
	}
	defer src.Close()
	rows, err := src.Query("SELECT sql FROM sqlite_master WHERE sql IS NOT NULL ORDER BY rowid")
	if err != nil {
		return err
	}
	var schema []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			rows.Close()
			return err
		}
		schema = append(schema, s)
	}
	rows.Close()
	// Made beside its place and renamed into it, so a search never meets a
	// database without its tables.
	tmp := filepath.Join(dir, ".db.db.new")
	os.Remove(tmp)
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	f.Close()
	if fst, err := os.Stat(pdb); err == nil {
		os.Chmod(tmp, fst.Mode().Perm())
	}
	db, err := openIndexDB(tmp)
	if err != nil {
		os.Remove(tmp)
		return err
	}
	err = func() error {
		defer db.Close()
		// Attached before the transaction, which an attach cannot be made in.
		if _, err := db.Exec("ATTACH DATABASE ? AS p", sqliteuri.File(pdb, "mode=ro")); err != nil {
			return err
		}
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback()
		for _, s := range schema {
			if _, err := tx.Exec(s); err != nil {
				return err
			}
		}
		if _, err := tx.Exec("INSERT INTO summary SELECT * FROM p.summary WHERE isroot = 1 LIMIT 1"); err != nil {
			return err
		}
		now := time.Now().Unix()
		if _, err := tx.Exec(`UPDATE summary SET name = ?, pinode = inode, inode = ?, atime = ?, mtime = ?, ctime = ?, crtime = ? WHERE isroot = 1`,
			path.Base(rel), strconv.FormatUint(tracefile.Inode(rel, true, 0), 10), now, now, now, now); err != nil {
			return err
		}
		if _, err := tx.Exec(bucketTotals); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		_, err = db.Exec("DETACH DATABASE p")
		return err
	}()
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, "db.db"))
}

// bucketTotals are a folder's totals over its rows, as gufi_trace2index
// makes them: of every row for the times, of objects for sizes and blocks;
// an empty folder's least and greatest are the ends of the range.
var bucketTotals = strings.NewReplacer("LEAST", "9223372036854775807", "GREATEST", "(-9223372036854775807 - 1)").Replace(`UPDATE summary SET
 (totfiles, totlinks, totsize, minsize, maxsize, totzero, totltk, totmtk, totltm, totmtm, totmtg, totmtt, minblocks, maxblocks, totblocks) =
 (SELECT count(*), 0, coalesce(sum(size), 0), coalesce(min(size), LEAST), coalesce(max(size), GREATEST),
  coalesce(sum(size = 0), 0), coalesce(sum(size <= 1024), 0), coalesce(sum(size > 1024), 0),
  coalesce(sum(size <= 1048576), 0), coalesce(sum(size > 1048576), 0), coalesce(sum(size > 1073741824), 0), coalesce(sum(size > 1099511627776), 0),
  coalesce(min(blocks), LEAST), coalesce(max(blocks), GREATEST), coalesce(sum(blocks), 0)
  FROM entries WHERE type = 'f'),
 (minuid, maxuid, mingid, maxgid, minmtime, maxmtime, totmtime, minatime, maxatime, totatime, minctime, maxctime, totctime, mincrtime, maxcrtime, totcrtime) =
 (SELECT coalesce(min(uid), LEAST), coalesce(max(uid), GREATEST), coalesce(min(gid), LEAST), coalesce(max(gid), GREATEST),
  coalesce(min(mtime), LEAST), coalesce(max(mtime), GREATEST), coalesce(sum(mtime), 0),
  coalesce(min(atime), LEAST), coalesce(max(atime), GREATEST), coalesce(sum(atime), 0),
  coalesce(min(ctime), LEAST), coalesce(max(ctime), GREATEST), coalesce(sum(ctime), 0),
  coalesce(min(crtime), LEAST), coalesce(max(crtime), GREATEST), coalesce(sum(crtime), 0) FROM entries)
 WHERE isroot = 1`)

// indexFile adds or changes an object's row in its folder's database.
func indexFile(tree, rel string, size, mtime int64) error {
	parent := path.Dir(rel)
	dir := tree
	if parent != "." {
		if err := indexDir(tree, parent); err != nil {
			return err
		}
		dir = filepath.Join(tree, filepath.FromSlash(parent))
	}
	db, err := openIndexDB(filepath.Join(dir, "db.db"))
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	name := path.Base(rel)
	if _, err := tx.Exec("DELETE FROM entries WHERE name = ?", name); err != nil {
		return err
	}
	// The inode a listing would give it: the first try no other row of the
	// folder has.
	ino := ""
	for try := 0; try < 64; try++ {
		ino = strconv.FormatUint(tracefile.Inode(rel, false, try), 10)
		var n int
		if err := tx.QueryRow("SELECT count(*) FROM entries WHERE inode = ?", ino).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			break
		}
	}
	if _, err := tx.Exec(`INSERT INTO entries (name, type, dev, inode, mode, nlink, uid, gid, size, blksize, blocks, atime, mtime, ctime, linkname, xattr_names, crtime, ossint1, ossint2, ossint3, ossint4, osstext1, osstext2)
		SELECT ?, 'f', 0, ?, ?, 1, uid, gid, ?, 4096, ?, ?, ?, ?, '', X'', ?, 0, 0, 0, 0, '', '' FROM summary WHERE isroot = 1 LIMIT 1`,
		name, ino, tracefile.FileMode, size, (size+511)/512, mtime, mtime, mtime, mtime); err != nil {
		return err
	}
	if _, err := tx.Exec(bucketTotals); err != nil {
		return err
	}
	return tx.Commit()
}

// removeIndexFile takes an object's row out of its folder's database.
func removeIndexFile(tree, rel string) error {
	file := filepath.Join(tree, filepath.FromSlash(path.Dir(rel)), "db.db")
	if _, err := os.Stat(file); err != nil {
		return nil
	}
	db, err := openIndexDB(file)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("DELETE FROM entries WHERE name = ?", path.Base(rel)); err != nil {
		return err
	}
	if _, err := tx.Exec(bucketTotals); err != nil {
		return err
	}
	return tx.Commit()
}

// removeIndexDir takes a folder, and everything under it, out of the tree.
func removeIndexDir(tree, rel string) error {
	dir := filepath.Join(tree, filepath.FromSlash(rel))
	if !strings.HasPrefix(dir, filepath.Clean(tree)+string(filepath.Separator)) {
		return nil
	}
	return os.RemoveAll(dir)
}
