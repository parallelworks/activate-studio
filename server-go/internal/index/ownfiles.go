package index

import (
	"database/sql"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/ownfile"
	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// LeaveOutOwn takes the AGENTS.md files the Studio keeps for pw code
// (internal/ownfile) out of a tree just built of the folder src: the row of
// each, and what it added to its folder's totals. gufi_dir2index passes
// over names it is given, and a person's AGENTS.md has the same one. One that cannot
// be taken out stays, with a line to warn. Editors' lock files
// (extract.LockFile), there while a document is open, are taken out the
// same way, as the Library does not list them.
func LeaveOutOwn(built, src string, warn func(string)) {
	LeaveOutOwnProgress(built, src, warn, nil)
}

// LeaveOutOwnProgress is LeaveOutOwn, calling progress about every half
// second with the folders checked and the folders the tree holds: each
// check reads the folder's source, which on a network file system is slow
// over a big tree.
func LeaveOutOwnProgress(built, src string, warn func(string), progress func(done, total int)) {
	total := 0
	if progress != nil {
		filepath.WalkDir(built, func(_ string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				total++
			}
			return nil
		})
	}
	// The walk of the built tree is local and stays here; the checks of
	// the source, three round trips each over NFS, go to as many workers
	// as a scan has. Done counts checks finished, not folders walked, so
	// the bar does not run ahead of the work. mu keeps warn and progress
	// from being called at once.
	var mu sync.Mutex
	done := 0
	last := time.Now()
	checked := func() {
		if progress == nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		done++
		if time.Since(last) >= 500*time.Millisecond {
			last = time.Now()
			progress(done, total)
		}
	}
	warnOne := func(s string) {
		if warn != nil {
			mu.Lock()
			defer mu.Unlock()
			warn(s)
		}
	}
	rels := make(chan string, scanWorkers())
	var wg sync.WaitGroup
	for range scanWorkers() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for rel := range rels {
				// One warning a folder: a database the first could not
				// change is not tried again.
				if leaveOutOwnAt(filepath.Join(built, rel), filepath.Join(src, rel, ownfile.Name), warnOne) {
					leaveOutLocksAt(filepath.Join(built, rel), warnOne)
				}
				checked()
			}
		}()
	}
	filepath.WalkDir(built, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() && p != built {
				return fs.SkipDir
			}
			return nil
		}
		if !d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(built, p)
		if err != nil {
			checked()
			return nil
		}
		rels <- rel
		return nil
	})
	close(rels)
	wg.Wait()
	if progress != nil {
		progress(done, total)
	}
}

// leaveOutOwnAt takes own out of the folder dir's database when it is the
// Studio's. A folder without a database is passed over. False where it
// warned.
func leaveOutOwnAt(dir, own string, warn func(string)) bool {
	if !ownfile.At(own) {
		return true
	}
	db := filepath.Join(dir, "db.db")
	if _, err := os.Stat(db); err != nil {
		return true
	}
	if err := leaveOut(db, ownfile.Name); err != nil {
		warn(fmt.Sprintf("%s could not be left out of the index: %v", own, err))
		return false
	}
	return true
}

// lockRows are the rows of editors' lock files in a folder's database
// (extract.LockFile). GLOB, since LIKE takes _ in a name for any letter.
const lockRows = "type = 'f' AND (name GLOB '~$*' OR name GLOB '.~lock.*')"

// leaveOutLocksAt takes editors' lock files out of the folder dir's
// database. A folder without a database, or without such a file, is left
// as it was.
func leaveOutLocksAt(dir string, warn func(string)) {
	db := filepath.Join(dir, "db.db")
	if _, err := os.Stat(db); err != nil {
		return
	}
	if err := leaveOutWhere(db, true, lockRows); err != nil {
		warn(fmt.Sprintf("the lock files in %s could not be left out of the index: %v", dir, err))
	}
}

// folderTotals are a folder's totals over what is in it, as gufi_dir2index
// (sumit in GUFI's utils.c) makes them: the columns anything here reads,
// and the others of their kind. An empty folder's least and greatest are
// the ends of the range.
var folderTotals = strings.NewReplacer("LEAST", "9223372036854775807", "GREATEST", "(-9223372036854775807 - 1)").Replace(`UPDATE summary SET
 (totfiles, totsize, minsize, maxsize, totzero, totltk, totmtk, totltm, totmtm, totmtg, totmtt) =
 (SELECT count(*), coalesce(sum(size), 0), coalesce(min(size), LEAST), coalesce(max(size), GREATEST),
  coalesce(sum(size = 0), 0), coalesce(sum(size <= 1024), 0), coalesce(sum(size > 1024), 0),
  coalesce(sum(size <= 1048576), 0), coalesce(sum(size > 1048576), 0), coalesce(sum(size > 1073741824), 0), coalesce(sum(size > 1099511627776), 0)
  FROM entries WHERE type = 'f'),
 (minmtime, maxmtime, totmtime) =
 (SELECT coalesce(min(mtime), LEAST), coalesce(max(mtime), GREATEST), coalesce(sum(mtime), 0) FROM entries)
 WHERE isroot = 1`)

// leaveOut takes the file name out of one folder's database.
func leaveOut(file, name string) error {
	return leaveOutWhere(file, false, "name = ? AND type = 'f'", name)
}

// leaveOutWhere takes the entries where says out of one folder's database,
// and their part of its totals. A database with none is only read, and so
// is one with no entries table where noTable says that is none, as the
// lock pass does for databases that are not GUFI's (the helper's text
// pass keeps one).
func leaveOutWhere(file string, noTable bool, where string, args ...any) error {
	db, err := sql.Open("sqlite", sqliteuri.File(file, "_pragma=busy_timeout(60000)"))
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if noTable {
		var tables int
		if err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'entries'").Scan(&tables); err != nil || tables == 0 {
			return err
		}
	}
	var some int
	if err := db.QueryRow("SELECT EXISTS (SELECT 1 FROM entries WHERE "+where+")", args...).Scan(&some); err != nil || some == 0 {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec("DELETE FROM entries WHERE "+where, args...)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return err
	}
	if _, err := tx.Exec(folderTotals); err != nil {
		return err
	}
	return tx.Commit()
}
