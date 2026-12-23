package extdb

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// The Studio's tables are dropped from a db.db by writing a copy of it
// beside it without them, with no journal and no syncs, syncing that once,
// and renaming it over db.db: a stop at any point leaves the old db.db or
// the new one, each whole. In place, a drop and the VACUUM that gives the
// pages back wait on the disk ten times each (98 ms a db.db against 15 ms
// so, 500 of them, one at a time). A db.db is done in place, as before,
// where the copy could not be what the old file is to everyone who reads
// it: see dropByCopy.

// dropBatch is how many db.db one gufi_sqlite3 takes.
const dropBatch = 50

// dropCopyName is the name of a copy being written: db.db.<token>.drop.
var dropCopyName = regexp.MustCompile(`^db\.db\.[0-9]+-[0-9]+\.drop$`)

var dropCopySeq atomic.Int64

// Hooks for tests: beforeDropRename runs as a copy is about to be renamed
// over db.db, copyBytes copies the old file into the new.
var (
	beforeDropRename = func(db string) {}
	copyBytes        = func(dst io.Writer, src io.Reader) error { _, err := io.Copy(dst, src); return err }
	setXattrs        = copyXattrs
)

// dropJobs is how many batches go side by side: studio-remote's threads
// (4 when not set), at most half the processors.
func dropJobs(threads int) int {
	if threads <= 0 {
		threads = 4
	}
	return max(1, min(threads, runtime.NumCPU()/2))
}

// dropCopy is a db.db being written again: the old file, open and locked
// for writes until the copy is in its place, and the copy.
type dropCopy struct {
	db, tmp string
	old     *os.File
	id      fileID
	counter []byte
	lock    *sql.DB
	tx      *sql.Tx
}

// release lets the old file go: its write lock first, then the file, as
// closing any other descriptor of a file in this process ends SQLite's
// locks on it.
func (c *dropCopy) release() {
	if c.tx != nil {
		c.tx.Rollback()
	}
	if c.lock != nil {
		c.lock.Close()
	}
	if c.old != nil {
		c.old.Close()
	}
}

// abandon removes the copy and lets the old file go.
func (c *dropCopy) abandon() {
	os.Remove(c.tmp)
	c.release()
}

// headerCounter is SQLite's file change counter, bytes 24 to 27 of its
// header, read from f.
func headerCounter(f *os.File) []byte {
	b := make([]byte, 4)
	if _, err := f.ReadAt(b, 24); err != nil {
		return nil
	}
	return b
}

// startCopy makes the copy of db, or says why db is done in place. It
// keeps db open and holds its write lock (BEGIN IMMEDIATE, not waited for)
// until the copy is renamed over it or abandoned, so no write to db can
// begin meanwhile.
func startCopy(db string) (*dropCopy, string) {
	dir := filepath.Dir(db)
	// What a stopped write left here goes first.
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if dropCopyName.MatchString(e.Name()) {
				os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
	for _, side := range []string{"-journal", "-wal"} {
		if _, err := os.Lstat(db + side); err == nil {
			return nil, "a " + side + " beside it"
		}
	}
	// Opened without following a link: a db.db that is one is done in
	// place, through it, as before.
	old, err := openNoFollow(db)
	if err != nil {
		return nil, err.Error()
	}
	c := &dropCopy{db: db, old: old}
	id, ok := fileIDOf(old)
	if !ok {
		c.release()
		return nil, "its owner cannot be read here"
	}
	if !id.regular {
		c.release()
		return nil, "not a regular file"
	}
	if id.links > 1 {
		c.release()
		return nil, "more than one hard link"
	}
	c.id = id
	c.lock, err = sql.Open("sqlite", sqliteuri.File(db, "_pragma=busy_timeout(0)&_txlock=immediate"))
	if err != nil {
		c.release()
		return nil, err.Error()
	}
	c.lock.SetMaxOpenConns(1)
	if c.tx, err = c.lock.Begin(); err != nil {
		c.tx = nil
		c.release()
		return nil, "its write lock: " + err.Error()
	}
	c.tmp = fmt.Sprintf("%s.%d-%d.drop", db, os.Getpid(), dropCopySeq.Add(1))
	f, err := createExcl(c.tmp)
	if err != nil {
		c.release()
		return nil, err.Error()
	}
	// The file as it is under the lock: its counter and size now are what
	// the rename is checked against.
	c.counter = headerCounter(old)
	if id2, ok := fileIDOf(old); !ok || id2 != id {
		f.Close()
		c.abandon()
		return nil, "it changed as it was opened"
	}
	err = copyBytes(f, io.NewSectionReader(old, 0, id.size))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		c.abandon()
		return nil, "the copy: " + err.Error()
	}
	return c, ""
}

// finishCopy gives the copy db's owner, group, extended attributes (ACLs
// among them) and mode, syncs it, and renames it over db, if db is still
// the file that was copied; otherwise it says why db is done in place.
// The copy is never readable by more than db is: it is made 0600 and its
// mode is set last.
func (c *dropCopy) finishCopy() string {
	f, err := os.OpenFile(c.tmp, os.O_RDWR, 0)
	if err != nil {
		c.abandon()
		return err.Error()
	}
	why := func() string {
		if err := chownTo(f, c.id); err != nil {
			return "its owner or group: " + err.Error()
		}
		if err := setXattrs(c.old, f); err != nil {
			return "its extended attributes: " + err.Error()
		}
		if err := f.Chmod(c.id.mode); err != nil {
			return "its mode: " + err.Error()
		}
		if id, ok := fileIDOf(f); !ok || id.mode != c.id.mode || id.uid != c.id.uid || id.gid != c.id.gid {
			return "its mode, owner or group did not take"
		}
		if err := f.Sync(); err != nil {
			return "syncing the copy: " + err.Error()
		}
		return ""
	}()
	f.Close()
	if why != "" {
		c.abandon()
		return why
	}
	beforeDropRename(c.db)
	// The old file must be the one copied: its inode, size, time and
	// SQLite's change counter as they were under the lock. A file system
	// that does not honor the lock, or a change made without SQLite, is
	// caught here.
	now, err := os.Lstat(c.db)
	if err != nil {
		c.abandon()
		return err.Error()
	}
	if id, ok := fileIDOfInfo(now); !ok || id != c.id || !bytes.Equal(headerCounter(c.old), c.counter) {
		c.abandon()
		return "it changed while it was copied"
	}
	// A writer already waiting for db's lock when it is renamed gets the
	// old file once the lock is let go, and what it writes there is lost;
	// a writer that opens db after the rename gets the new one. The rename
	// is taken to be atomic, a network file system's too.
	if err := os.Rename(c.tmp, c.db); err != nil {
		c.abandon()
		return err.Error()
	}
	c.release()
	return ""
}

// dropTables drops tables from each db.db and gives their pages back,
// jobs batches of 50 side by side: with gufi_sqlite3 (which carries
// sqlite-vec, for gvec) where it is there, else here. A db.db that fails
// is said in the error, and the others go on; it returns how many were
// done.
func dropTables(ctx context.Context, sqlite3 string, dbs, tables []string, jobs int) (int, error) {
	jobs = max(1, jobs)
	var mu sync.Mutex
	done := 0
	var failed []string
	batches := make(chan []string)
	var wg sync.WaitGroup
	for range min(jobs, (len(dbs)+dropBatch-1)/dropBatch) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for part := range batches {
				n, bad := dropPart(ctx, sqlite3, part, tables)
				mu.Lock()
				done += n
				failed = append(failed, bad...)
				mu.Unlock()
			}
		}()
	}
	for i := 0; i < len(dbs); i += dropBatch {
		if ctx.Err() != nil {
			break
		}
		batches <- dbs[i:min(i+dropBatch, len(dbs))]
	}
	close(batches)
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return done, err
	}
	if len(failed) > 0 {
		return done, fmt.Errorf("%d of %d db.db kept them: %s", len(failed), len(dbs), failed[0])
	}
	return done, nil
}

func dropStatements(prefix string, tables []string) string {
	var b strings.Builder
	for _, t := range tables {
		fmt.Fprintf(&b, "DROP TABLE IF EXISTS %s%s; ", prefix, t)
	}
	return b.String()
}

// dropPart drops tables from up to 50 db.db: those it can by copy, the
// others in place. It returns how many were done and why each other was
// not.
func dropPart(ctx context.Context, sqlite3 string, dbs, tables []string) (int, []string) {
	var copies []*dropCopy
	var inPlace []string
	for _, db := range dbs {
		if c, _ := startCopy(db); c != nil {
			copies = append(copies, c)
		} else {
			inPlace = append(inPlace, db)
		}
	}
	// The copies are written with no journal and no syncs: until their
	// rename nothing reads them.
	stmt := func(prefix string) []string {
		return []string{"PRAGMA " + prefix + "journal_mode = OFF;", "PRAGMA " + prefix + "synchronous = OFF;", "BEGIN; " + dropStatements(prefix, tables) + "COMMIT;", "VACUUM " + strings.TrimSuffix(prefix, ".") + ";"}
	}
	run := func(cs []*dropCopy) error {
		if executable(sqlite3) {
			var lines []string
			for _, c := range cs {
				lines = append(lines, "ATTACH "+quote(c.tmp)+" AS d;")
				lines = append(lines, stmt("d.")...)
				lines = append(lines, "DETACH d;")
			}
			return runSqlite3(ctx, sqlite3, ":memory:", lines...)
		}
		for _, c := range cs {
			db, err := sql.Open("sqlite", sqliteuri.File(c.tmp, "_pragma=journal_mode(OFF)&_pragma=synchronous(OFF)"))
			if err != nil {
				return err
			}
			db.SetMaxOpenConns(1)
			_, err = db.Exec("BEGIN; " + dropStatements("", tables) + "COMMIT;")
			if err == nil {
				_, err = db.Exec("VACUUM")
			}
			db.Close()
			if err != nil {
				return err
			}
		}
		return nil
	}
	written := copies
	if len(copies) > 0 && run(copies) != nil {
		// One copy that fails stops its process: each is tried alone, and
		// those that fail again are done in place.
		written = nil
		for _, c := range copies {
			if run([]*dropCopy{c}) == nil {
				written = append(written, c)
			} else {
				c.abandon()
				inPlace = append(inPlace, c.db)
			}
		}
	}
	done := 0
	var dirs []string
	for _, c := range written {
		if why := c.finishCopy(); why != "" {
			inPlace = append(inPlace, c.db)
			continue
		}
		done++
		dirs = append(dirs, filepath.Dir(c.db))
	}
	// Each rename is on the disk before the drop is counted done.
	syncAll(dirs, true, 1)
	n, bad := dropInPlace(ctx, sqlite3, inPlace, tables)
	return done + n, bad
}

// dropInPlace drops tables from each db.db in place, journaled and
// synced, then VACUUMs it: in one gufi_sqlite3 where it is there, and
// where that fails, each alone, so one that fails leaves the others.
func dropInPlace(ctx context.Context, sqlite3 string, dbs, tables []string) (int, []string) {
	if len(dbs) == 0 {
		return 0, nil
	}
	one := func(part []string) error {
		if executable(sqlite3) {
			// A lock held a moment is waited for, as the Go path does.
			lines := []string{"PRAGMA busy_timeout = 60000;"}
			for _, f := range part {
				lines = append(lines, "ATTACH "+quote(f)+" AS d;", "BEGIN; "+dropStatements("d.", tables)+"COMMIT;", "VACUUM d;", "DETACH d;")
			}
			return runSqlite3(ctx, sqlite3, ":memory:", lines...)
		}
		for _, f := range part {
			db, err := sql.Open("sqlite", sqliteuri.File(f, "_pragma=busy_timeout(60000)"))
			if err != nil {
				return err
			}
			_, err = db.Exec("BEGIN; " + dropStatements("", tables) + "COMMIT;")
			if err == nil {
				_, err = db.Exec("VACUUM")
			}
			db.Close()
			if err != nil {
				return fmt.Errorf("%s: %w", f, err)
			}
		}
		return nil
	}
	if one(dbs) == nil {
		return len(dbs), nil
	}
	done := 0
	var bad []string
	for _, f := range dbs {
		if ctx.Err() != nil {
			bad = append(bad, f+": "+ctx.Err().Error())
			continue
		}
		if err := one([]string{f}); err != nil {
			bad = append(bad, f+": "+oneLine(err.Error()))
			continue
		}
		done++
	}
	return done, bad
}
