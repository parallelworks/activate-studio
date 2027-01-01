package index

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/parallelworks/activate-studio/server-go/internal/reach"
	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// leaveOutOutside takes out of a tree just built of the folder src, in the
// library at root, what is not in that library (internal/reach): the
// Studio's own files, and names gufi_dir2index, which goes by paths, read
// in a folder that was not the one there when it is opened here.
func leaveOutOutside(root, built, src string) error {
	if !reach.Narrows(root) {
		return nil
	}
	var mu sync.Mutex
	var failed error
	slots := make(sideBySide, scanWorkers())
	var wg sync.WaitGroup
	var walk func(dir, from string)
	walk = func(dir, from string) {
		if err := keepHeld(root, dir, from); err != nil {
			if errors.Is(err, errNotHeld) && dir != built {
				err = rmTree(dir)
				if err == nil {
					return
				}
			}
			mu.Lock()
			failed = errors.Join(failed, fmt.Errorf("%s: %w", from, err))
			mu.Unlock()
			return
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if e.IsDir() {
				slots.run(&wg, func() { walk(filepath.Join(dir, e.Name()), filepath.Join(from, e.Name())) })
			}
		}
	}
	walk(built, src)
	wg.Wait()
	return failed
}

var errNotHeld = errors.New("the folder cannot be opened")

// keepHeld leaves in the folder dir of an index tree the names that are in
// the source folder from.
func keepHeld(root, dir, from string) error {
	file := filepath.Join(dir, "db.db")
	if _, err := os.Stat(file); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	d, err := reach.OpenDir(root, from)
	if err != nil {
		return errNotHeld
	}
	defer d.Close()
	entries, err := d.Entries()
	if err != nil {
		return errNotHeld
	}
	there := make(map[string]bool, len(entries))
	for _, e := range entries {
		there[e.Name()] = true
	}
	db, err := sql.Open("sqlite", sqliteuri.File(file, "_pragma=busy_timeout(60000)"))
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	rows, err := db.Query("SELECT name, inode FROM entries")
	if err != nil {
		return err
	}
	defer rows.Close()
	type row struct{ name, inode string }
	var out []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.name, &r.inode); err != nil {
			return err
		}
		if !there[r.name] {
			out = append(out, r)
		}
	}
	if err := rows.Err(); err != nil || len(out) == 0 {
		return err
	}
	rows.Close()
	var xattrs int
	if err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'xattrs_pwd'").Scan(&xattrs); err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, r := range out {
		if _, err := tx.Exec("DELETE FROM entries WHERE name = ?", r.name); err != nil {
			return err
		}
		if xattrs > 0 {
			if _, err := tx.Exec("DELETE FROM xattrs_pwd WHERE inode = ?", r.inode); err != nil {
				return err
			}
		}
	}
	if _, err := tx.Exec(folderTotals); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	// The pages the rows were on are written over.
	_, err = db.Exec("VACUUM")
	return err
}
