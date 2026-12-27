package index

import (
	"database/sql"
	"errors"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// EmptyNow says a scan of a whole tree found nothing at all in it: no file
// below its root but a file manager's own (finderFiles), in folders it
// could list. That is what a sync sees of a mount point whose drive is not
// connected, or which is not mounted yet: an empty folder, or one with
// lost+found. A sync that takes it for every file deleted empties an index
// that can take hours to make, so a sync that finds it changes nothing
// where the index holds files (IndexHolds), and says so; Rebuild empties
// it. A root it could not list is not empty (it is Denied, or gone), and
// a scan of one folder alone tells nothing of the tree.
func EmptyNow(s Scan) bool {
	if s.Held == nil {
		return false
	}
	if _, listed := s.Latest[""]; !listed {
		return false
	}
	for _, n := range s.Held {
		if n > 0 {
			return false
		}
	}
	return true
}

// IndexHolds says an index tree holds the entry of a file other than a
// file manager's own: a folder that was empty from the start, or emptied by
// a delete the Studio followed, has an index that holds none. It stops at
// the first such entry. A database it cannot read counts as holding files,
// so a doubt keeps the index.
func IndexHolds(tree string) bool {
	names := make([]string, 0, len(finderFiles))
	for n := range finderFiles {
		names = append(names, "'"+strings.ReplaceAll(n, "'", "''")+"'")
	}
	sort.Strings(names)
	q := "SELECT 1 FROM entries WHERE name NOT IN (" + strings.Join(names, ", ") + ") LIMIT 1"
	holds := errors.New("holds")
	err := filepath.WalkDir(tree, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == tree && errors.Is(err, fs.ErrNotExist) {
				return fs.SkipAll
			}
			return holds
		}
		if d.IsDir() || d.Name() != "db.db" {
			return nil
		}
		db, err := sql.Open("sqlite", sqliteuri.File(p, "mode=ro&_pragma=busy_timeout(5000)"))
		if err != nil {
			return holds
		}
		defer db.Close()
		var one int
		switch err := db.QueryRow(q).Scan(&one); {
		case err == nil:
			return holds
		case errors.Is(err, sql.ErrNoRows):
			return nil
		default:
			return holds
		}
	})
	return err != nil
}
