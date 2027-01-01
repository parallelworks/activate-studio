package extdb

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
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
	modsqlite "modernc.org/sqlite"
)

// The Studio's tables are dropped from a db.db by writing a copy of it
// beside it without them, with no journal and no syncs, syncing that once,
// and renaming it over db.db: a stop at any point leaves the old db.db or
// the new one, each whole. In place, a drop and the VACUUM that gives the
// pages back wait on the disk ten times each (98 ms a db.db against 15 ms
// so, 500 of them, one at a time). A db.db is done in place, as before,
// where the copy could not be what the old file is to everyone who reads
// it, and left as it is where it is being written (BusyNote).
//
// The caller holds the tree's lock (LockTree): a copy another run left is
// removed, and two runs would remove each other's.

// dropBatch is how many db.db one gufi_sqlite3 takes.
const dropBatch = 50

// dropCopyName is the name of a copy being written:
// db.db.<pid>-<run>-<n>.drop, run drawn for this process (dropRun), so a
// copy an earlier process with the same pid left (a container's pids
// repeat) is told from this one's own. db.db.<pid>-<n>.drop is an earlier
// build's.
var dropCopyName = regexp.MustCompile(`^db\.db\.[0-9]+-([0-9a-f]{16}-)?[0-9]+\.drop$`)

var dropCopySeq atomic.Int64

// dropRun is drawn once a process: the part of its copies' names that
// says they are its own.
var dropRun = func() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}()

// ownCopy says a copy's name is this process's.
func ownCopy(name string) bool {
	return strings.HasPrefix(name, fmt.Sprintf("db.db.%d-%s-", os.Getpid(), dropRun))
}

// Hooks for tests: beforeDropRename runs as a copy is about to be renamed
// over db.db, copyBytes copies the old file into the new.
var (
	beforeDropRename = func(db string) {}
	copyBytes        = func(dst io.Writer, src io.Reader) error { _, err := io.Copy(dst, src); return err }
	setXattrs        = copyXattrs
	syncDropDir      = func(f *os.File) error { return f.Sync() }
)

// dropJobs is how many batches go side by side: studio-remote's threads
// (4 when not set), at most half the processors.
func dropJobs(threads int) int {
	if threads <= 0 {
		threads = 4
	}
	return max(1, min(threads, runtime.NumCPU()/2))
}

// dropCopy is a db.db being written again: its folder, the old file, open
// and locked for writes until the copy is in its place, and the copy.
type dropCopy struct {
	db, base, name string
	dir, old       *os.File
	id             fileID
	tmpID          fileID
	counter        []byte
	tables         []string
	want           map[string]int64
	lock           *sql.DB
	tx             *sql.Tx
}

func (c *dropCopy) tmp() string { return filepath.Join(filepath.Dir(c.db), c.name) }

// release lets the old file go: its write lock first, then the file, as
// closing any other descriptor of a file in this process ends SQLite's
// locks on it.
func (c *dropCopy) release() {
	if c.tx != nil {
		c.tx.Rollback()
		c.tx = nil
	}
	if c.lock != nil {
		c.lock.Close()
		c.lock = nil
	}
	if c.old != nil {
		c.old.Close()
		c.old = nil
	}
}

// close lets the copy's folder go too.
func (c *dropCopy) close() {
	c.release()
	if c.dir != nil {
		c.dir.Close()
		c.dir = nil
	}
}

// abandon removes the copy and lets the old file go.
func (c *dropCopy) abandon() {
	if c.name != "" {
		unlinkAt(c.dir, c.name)
	}
	c.close()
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

// isBusy says err is SQLite's: a lock another holds.
func isBusy(err error) bool {
	var se *modsqlite.Error
	return errors.As(err, &se) && (se.Code()&0xff == sqliteBusy || se.Code()&0xff == sqliteLocked)
}

// startCopy makes the copy of db, or says why db is done in place, or with
// being that it is being written and is left. It keeps db's folder and db
// open, and holds db's write lock (BEGIN IMMEDIATE, not waited for) until
// the copy is renamed over it or abandoned, so no write to db can begin
// meanwhile. All it does in the folder is by the folder's descriptor: a
// folder moved or replaced meanwhile is not written.
func startCopy(db string, tables []string) (c *dropCopy, why string, being bool) {
	c = &dropCopy{db: db, base: filepath.Base(db), tables: tables}
	dir, err := openDir(filepath.Dir(db))
	if err != nil {
		return nil, err.Error(), false
	}
	c.dir = dir
	fail := func(why string, being bool) (*dropCopy, string, bool) {
		c.abandon()
		return nil, why, being
	}
	// A copy a stopped run left goes first; under the tree's lock no other
	// run is at work here, and this one's own are kept.
	if names, err := dir.Readdirnames(-1); err == nil {
		for _, n := range names {
			if dropCopyName.MatchString(n) && !ownCopy(n) {
				unlinkAt(dir, n)
			}
		}
	}
	if journalBeside(db) {
		return fail("a journal beside it", true)
	}
	// Opened without following a link: a db.db that is one is done in
	// place, through it, as before.
	if c.old, err = openAt(dir, c.base); err != nil {
		return fail(err.Error(), false)
	}
	id, _, err := fstatID(c.old)
	if err != nil {
		return fail("its owner cannot be read here", false)
	}
	if !id.regular {
		return fail("not a regular file", false)
	}
	if id.links > 1 {
		return fail("more than one hard link", false)
	}
	c.id = id
	// A db.db in WAL mode is done in place: a connection to it keeps a
	// log and an index beside it, which would be the new file's after the
	// rename.
	if h := make([]byte, 2); func() bool { _, err := c.old.ReadAt(h, 18); return err != nil || h[0] == 2 || h[1] == 2 }() {
		return fail("in WAL mode, or not a database", false)
	}
	c.lock, err = sql.Open("sqlite", sqliteuri.File(db, "mode=rw&_pragma=busy_timeout(0)&_txlock=immediate"))
	if err != nil {
		return fail(err.Error(), false)
	}
	c.lock.SetMaxOpenConns(1)
	if c.tx, err = c.lock.Begin(); err != nil {
		c.tx = nil
		return fail("its write lock: "+err.Error(), isBusy(err))
	}
	// What the copy must hold: every object of the old file but the
	// tables dropped, each table's rows. Read under the lock, through it.
	if c.want, err = tableCounts(c.tx, tables); err != nil {
		if isBusy(err) {
			return fail("its write lock: "+err.Error(), true)
		}
		return fail("reading it: "+err.Error(), false)
	}
	// The file as it is under the lock: its counter and size now are what
	// the rename is checked against.
	c.counter = headerCounter(c.old)
	if id2, _, err := fstatID(c.old); err != nil || id2 != id {
		return fail("it changed as it was opened", true)
	}
	if err := c.makeTmp(); err != nil {
		return fail("the copy: "+err.Error(), false)
	}
	return c, "", false
}

// makeTmp writes the copy of the old file, a new file in its folder that
// its owner alone may read.
func (c *dropCopy) makeTmp() error {
	c.name = fmt.Sprintf("%s.%d-%s-%d.drop", c.base, os.Getpid(), dropRun, dropCopySeq.Add(1))
	f, err := createExclAt(c.dir, c.name)
	if err != nil {
		c.name = ""
		return err
	}
	c.tmpID, _, err = fstatID(f)
	if err == nil {
		err = copyBytes(f, io.NewSectionReader(c.old, 0, c.id.size))
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		unlinkAt(c.dir, c.name)
		c.name = ""
	}
	return err
}

// remake throws the copy away and writes it again from the old file, which
// stays locked: what failed may have left it half written.
func (c *dropCopy) remake() error {
	if c.name != "" {
		unlinkAt(c.dir, c.name)
	}
	return c.makeTmp()
}

// tableCounts is what a db.db holds but the tables dropped (and their
// virtual tables' own): each object's type and name, and a table's rows
// (-1 for a virtual table, counted in its own tables).
func tableCounts(q interface {
	Query(string, ...any) (*sql.Rows, error)
	QueryRow(string, ...any) *sql.Row
}, dropped []string) (map[string]int64, error) {
	gone := func(n string) bool {
		for _, t := range dropped {
			if n == t || strings.HasPrefix(n, t+"_") {
				return true
			}
		}
		return false
	}
	rows, err := q.Query("SELECT type, name, tbl_name, coalesce(sql, '') FROM sqlite_master")
	if err != nil {
		return nil, err
	}
	type object struct{ kind, name, sql string }
	var objects []object
	for rows.Next() {
		var o object
		var tbl string
		if err := rows.Scan(&o.kind, &o.name, &tbl, &o.sql); err != nil {
			rows.Close()
			return nil, err
		}
		if strings.HasPrefix(o.name, "sqlite_") || gone(o.name) || gone(tbl) {
			continue
		}
		objects = append(objects, o)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := map[string]int64{}
	for _, o := range objects {
		n := int64(-1)
		if o.kind == "table" && !strings.HasPrefix(strings.ToUpper(strings.TrimSpace(o.sql)), "CREATE VIRTUAL") {
			if err := q.QueryRow(`SELECT count(*) FROM "` + strings.ReplaceAll(o.name, `"`, `""`) + `"`).Scan(&n); err != nil {
				return nil, err
			}
		}
		out[o.kind+" "+o.name] = n
	}
	return out, nil
}

// stillHas is the first of the tables dropped (or their virtual tables'
// own) that a db.db still holds, or "".
func stillHas(path string, dropped []string) (string, error) {
	h, err := sql.Open("sqlite", sqliteuri.Reader(path))
	if err != nil {
		return "", err
	}
	defer h.Close()
	rows, err := h.Query("SELECT name FROM sqlite_master WHERE type = 'table'")
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return "", err
		}
		for _, t := range dropped {
			if n == t || strings.HasPrefix(n, t+"_") {
				return n, nil
			}
		}
	}
	return "", rows.Err()
}

// sameCounts says what differs between two tableCounts, or "".
func sameCounts(want, got map[string]int64) string {
	for k, n := range want {
		if m, ok := got[k]; !ok {
			return "it lacks " + k
		} else if m != n {
			return fmt.Sprintf("%s holds %d rows of %d", k, m, n)
		}
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			return "it has " + k + " too"
		}
	}
	return ""
}

// finishCopy checks the copy holds what the old file does but the tables
// dropped; gives it db's owner, group, extended attributes (ACLs among
// them) and mode, syncs it, and renames it over db, if db is still the
// file that was copied; otherwise it says why db is done in place, or
// with being that it is being written and is left. The copy is never
// readable by more than db is: it is made 0600 and its mode is set last.
func (c *dropCopy) finishCopy() (why string, being bool) {
	fail := func(why string, being bool) (string, bool) {
		c.abandon()
		return why, being
	}
	h, err := sql.Open("sqlite", sqliteuri.Reader(c.tmp()))
	if err != nil {
		return fail(err.Error(), false)
	}
	got, err := tableCounts(h, c.tables)
	h.Close()
	if err != nil {
		return fail("reading the copy: "+err.Error(), false)
	}
	if d := sameCounts(c.want, got); d != "" {
		return fail("the copy is not whole: "+d, false)
	}
	if left, err := stillHas(c.tmp(), c.tables); err != nil || left != "" {
		if err != nil {
			return fail("reading the copy again: "+oneLine(err.Error()), false)
		}
		return fail("the copy still has "+left, false)
	}
	f, err := openAtRW(c.dir, c.name)
	if err != nil {
		return fail(err.Error(), false)
	}
	defer f.Close()
	if id, _, err := fstatID(f); err != nil || id.dev != c.tmpID.dev || id.ino != c.tmpID.ino {
		return fail("the copy is not the file it made", false)
	}
	// The old file's owner, group, attributes and mode, read again where
	// they changed (its ctime moved) since they were given to the copy.
	var given fileMeta
	for try := 0; ; try++ {
		id, meta, err := statAt(c.dir, c.base)
		if err != nil {
			return fail(err.Error(), false)
		}
		// The old file must be the one copied: its inode, size, time and
		// SQLite's change counter as they were under the lock. A file
		// system that does not honor the lock, or a change made without
		// SQLite, is caught here.
		if id != c.id || !bytes.Equal(headerCounter(c.old), c.counter) {
			return fail("it changed while it was copied", true)
		}
		if try > 0 && meta == given {
			break
		}
		if try == 4 {
			return fail("its owner, mode or attributes kept changing", false)
		}
		if err := chownTo(f, meta); err != nil {
			return fail("its owner or group: "+err.Error(), false)
		}
		if err := setXattrs(c.old, f); err != nil {
			return fail("its extended attributes: "+err.Error(), false)
		}
		if err := f.Chmod(meta.mode); err != nil {
			return fail("its mode: "+err.Error(), false)
		}
		if _, now, err := fstatID(f); err != nil || now.mode != meta.mode || now.uid != meta.uid || now.gid != meta.gid {
			return fail("its mode, owner or group did not take", false)
		}
		if err := f.Sync(); err != nil {
			return fail("syncing the copy: "+err.Error(), false)
		}
		given = meta
		if try == 0 {
			beforeDropRename(c.db)
		}
	}
	if id, _, err := statAt(c.dir, c.name); err != nil || id.dev != c.tmpID.dev || id.ino != c.tmpID.ino {
		return fail("the copy is not the file it made", false)
	}
	// A writer that takes no locks (GUFI's tools, through SQLite's
	// unix-none VFS) may have begun since the first look: its journal,
	// named for db.db, would be rolled back into the new file by its next
	// open. Looked for again, through the folder, last before the rename.
	for _, side := range []string{"-journal", "-wal"} {
		if _, _, err := statAt(c.dir, c.base+side); err == nil {
			return fail("a journal beside it", true)
		}
	}
	// A program that has db open as it is renamed, waiting for its lock
	// or not, writes to the old file afterwards and that write is lost:
	// with a DELETE or TRUNCATE journal it is told so by an error, with
	// OFF or MEMORY it is told nothing. One that opens db after the
	// rename writes to the new one. The rename is taken to be atomic, a
	// network file system's too.
	if err := renameAt(c.dir, c.name, c.base); err != nil {
		return fail(err.Error(), false)
	}
	c.name = ""
	c.release()
	return "", false
}

// dropTables drops tables from each db.db and gives their pages back,
// jobs batches of 50 side by side: with gufi_sqlite3 (which carries
// sqlite-vec, for gvec) where it is there, else here. A db.db being
// written is left and returned in busy; one that fails is said in the
// error, and the others go on. It returns how many were done.
func dropTables(ctx context.Context, sqlite3 string, dbs, tables []string, jobs int) (int, []string, error) {
	jobs = max(1, jobs)
	var mu sync.Mutex
	done := 0
	var busy, failed []string
	batches := make(chan []string)
	var wg sync.WaitGroup
	for range min(jobs, (len(dbs)+dropBatch-1)/dropBatch) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for part := range batches {
				n, left, bad := dropPart(ctx, sqlite3, part, tables)
				mu.Lock()
				done += n
				busy = append(busy, left...)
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
		return done, busy, err
	}
	if len(failed) > 0 {
		return done, busy, fmt.Errorf("%d of %d db.db kept them: %s", len(failed), len(dbs), failed[0])
	}
	return done, busy, nil
}

func dropStatements(prefix string, tables []string) string {
	var b strings.Builder
	for _, t := range tables {
		fmt.Fprintf(&b, "DROP TABLE IF EXISTS %s%s; ", prefix, t)
	}
	return b.String()
}

// attachRW attaches a database that is there, as d: never made by ATTACH.
func attachRW(path string) string {
	return "ATTACH " + quote(sqliteuri.File(path, "mode=rw")) + " AS d;"
}

// inPlace is a db.db to be done in place, with the file it was when its
// copy was tried: seen, from its path before the copy, or id, the file
// the copy was made from.
type inPlace struct {
	db    string
	seen  os.FileInfo
	id    fileID
	hasID bool
}

// same says the file at w's path, a link followed, is still the one its
// copy was tried on.
func (w inPlace) same() bool {
	if w.hasID {
		id, err := statPathID(w.db)
		return err == nil && id.dev == w.id.dev && id.ino == w.id.ino
	}
	now, err := os.Stat(w.db)
	return err == nil && (w.seen == nil || os.SameFile(now, w.seen))
}

// dropPart drops tables from up to 50 db.db: those it can by copy, the
// others in place, but none being written. It returns how many were done,
// those left, and why each other was not.
func dropPart(ctx context.Context, sqlite3 string, dbs, tables []string) (int, []string, []string) {
	var copies []*dropCopy
	var rest []inPlace
	var busy []string
	for _, db := range dbs {
		seen, _ := os.Stat(db)
		c, _, being := startCopy(db, tables)
		switch {
		case c != nil:
			copies = append(copies, c)
		case being:
			busy = append(busy, db)
		default:
			rest = append(rest, inPlace{db: db, seen: seen})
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
				lines = append(lines, attachRW(c.tmp()))
				lines = append(lines, stmt("d.")...)
				lines = append(lines, "DETACH d;")
			}
			return runSqlite3(ctx, sqlite3, ":memory:", lines...)
		}
		for _, c := range cs {
			db, err := sql.Open("sqlite", sqliteuri.File(c.tmp(), "mode=rw&_pragma=journal_mode(OFF)&_pragma=synchronous(OFF)"))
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
	// The file the copy was made from, never its path looked up again:
	// a folder swapped for a link since would name another folder's.
	seenOf := func(c *dropCopy) inPlace {
		return inPlace{db: c.db, id: c.id, hasID: true}
	}
	written := copies
	if len(copies) > 0 && run(copies) != nil {
		// A run stopped gives up here: every copy goes, nothing is done.
		if ctx.Err() != nil {
			for _, c := range copies {
				c.abandon()
			}
			return 0, busy, nil
		}
		// One copy that fails stops its process, and those it had begun
		// may be half written: each is made again from the old file and
		// tried alone, and those that fail again are done in place.
		written = nil
		for _, c := range copies {
			if c.remake() == nil && run([]*dropCopy{c}) == nil {
				written = append(written, c)
				continue
			}
			rest = append(rest, seenOf(c))
			c.abandon()
		}
	}
	done := 0
	var renamed []*dropCopy
	for _, c := range written {
		seen := seenOf(c)
		why, being := c.finishCopy()
		switch {
		case why == "":
			done++
			renamed = append(renamed, c)
		case being:
			busy = append(busy, c.db)
		default:
			rest = append(rest, seen)
		}
	}
	// Each rename is on the disk before the drop is counted done.
	var unsynced []string
	for _, c := range renamed {
		if err := syncDropDir(c.dir); err != nil {
			done--
			unsynced = append(unsynced, c.db+": syncing its folder: "+oneLine(err.Error()))
		}
		c.close()
	}
	if ctx.Err() != nil {
		return done, busy, unsynced
	}
	n, left, bad := dropInPlace(ctx, sqlite3, rest, tables)
	return done + n, append(busy, left...), append(unsynced, bad...)
}

// dropInPlace drops tables from each db.db in place, journaled and
// synced, then VACUUMs it, each under its exclusive lock taken here
// (lockForDrop): in one gufi_sqlite3 where it is there, and where that
// fails, each alone, so one that fails leaves the others. A db.db being
// written, or no longer the file its copy was tried on, is left. It
// returns how many were done, those left, and why each other was not.
func dropInPlace(ctx context.Context, sqlite3 string, dbs []inPlace, tables []string) (int, []string, []string) {
	var busy, bad []string
	var held []*dropLock
	var part []string
	defer func() {
		for _, l := range held {
			l.release()
		}
	}()
	for _, w := range dbs {
		l, being, err := lockForDrop(w.db)
		switch {
		case being:
			busy = append(busy, w.db)
			continue
		case err != nil:
			bad = append(bad, w.db+": "+oneLine(err.Error()))
			continue
		}
		// Through a link, as before; but a folder moved, or something
		// else put at its name, since its copy was tried is not written.
		if !w.same() {
			l.release()
			busy = append(busy, w.db)
			continue
		}
		held = append(held, l)
		part = append(part, w.db)
	}
	if len(part) == 0 {
		return 0, busy, bad
	}
	if executable(sqlite3) {
		one := func(fs []string) error {
			var lines []string
			for _, f := range fs {
				lines = append(lines, attachRW(f), "BEGIN; "+dropStatements("d.", tables)+"COMMIT;", "VACUUM d;", "DETACH d;")
			}
			return runSqlite3(ctx, sqlite3, ":memory:", lines...)
		}
		ran := part
		if one(part) != nil {
			ran = nil
			for _, f := range part {
				if ctx.Err() != nil {
					bad = append(bad, f+": "+ctx.Err().Error())
					continue
				}
				if err := one([]string{f}); err != nil {
					bad = append(bad, f+": "+oneLine(err.Error()))
					continue
				}
				ran = append(ran, f)
			}
		}
		// Done is what each db.db holds after the run, not its exit status:
		// read once the locks are let go.
		for _, l := range held {
			l.release()
		}
		held = nil
		done := 0
		for _, f := range ran {
			if left, err := stillHas(f, tables); err != nil || left != "" {
				if err != nil {
					bad = append(bad, f+": reading it again after gufi_sqlite3: "+oneLine(err.Error()))
				} else {
					bad = append(bad, f+": gufi_sqlite3 left "+left+" in it")
				}
				continue
			}
			done++
		}
		return done, busy, bad
	}
	done := 0
	for i, f := range part {
		// Written through the connection that holds the lock, which keeps
		// it (locking_mode EXCLUSIVE) for the VACUUM too.
		l := held[i]
		_, err := l.tx.Exec(dropStatements("", tables))
		if err == nil {
			err = l.tx.Commit()
		}
		if err == nil {
			_, err = l.db.Exec("VACUUM")
		}
		if err != nil {
			bad = append(bad, f+": "+oneLine(err.Error()))
			continue
		}
		done++
	}
	return done, busy, bad
}

// dropLock is a db.db's exclusive lock, held by a connection of its own.
type dropLock struct {
	db *sql.DB
	tx *sql.Tx
}

func (l *dropLock) release() {
	l.tx.Rollback()
	l.db.Close()
}

// journalBeside says whether a rollback journal or a write-ahead log is
// beside a db.db.
func journalBeside(f string) bool {
	for _, side := range []string{"-journal", "-wal"} {
		if _, err := os.Lstat(f + side); err == nil {
			return true
		}
	}
	return false
}

// lockForDrop takes f's exclusive lock, not waited for, and holds it until
// release, so that no reader or writer that keeps SQLite's locks is in f
// while it is written: gufi_sqlite3 takes no locks (GUFI opens its
// databases with SQLite's unix-none VFS). being says f is being written:
// its lock is held, or a journal is beside it (that of a writer at work,
// or of one that stopped, which SQLite's next writer rolls back; not this
// one).
func lockForDrop(f string) (l *dropLock, being bool, err error) {
	if journalBeside(f) {
		return nil, true, nil
	}
	db, err := sql.Open("sqlite", sqliteuri.File(f, "mode=rw&_pragma=busy_timeout(0)&_pragma=locking_mode(EXCLUSIVE)&_txlock=exclusive"))
	if err != nil {
		return nil, false, err
	}
	db.SetMaxOpenConns(1)
	tx, err := db.Begin()
	if err != nil {
		db.Close()
		if isBusy(err) {
			return nil, true, nil
		}
		return nil, false, err
	}
	l = &dropLock{db, tx}
	// A writer that takes no locks (gufi_sqlite3) may have begun since. A
	// log beside a db.db in WAL mode is this connection's now: none was
	// there, and no other connection has it open, as its lock says.
	if _, err := os.Lstat(f + "-journal"); err == nil {
		l.release()
		return nil, true, nil
	}
	return l, false, nil
}

// WhyBusy is why a folder whose db.db was being written keeps its own
// tables.
const WhyBusy = "the folder keeps its own tables: its db.db was being written"

// SQLite's primary result codes for a lock another holds.
const (
	sqliteBusy   = 5
	sqliteLocked = 6
)

// BusyNote says, in one line, that n folders were being written when their
// Studio tables were to be dropped, and keep them.
func BusyNote(n int) string {
	if n == 1 {
		return "1 folder was being written and was left; Write now takes it"
	}
	return fmt.Sprintf("%d folders were being written and were left; Write now takes them", n)
}
