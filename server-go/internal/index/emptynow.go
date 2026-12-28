package index

import (
	"database/sql"
	"errors"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/config"
	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// EmptyNow says a scan of a whole tree found nothing at all in it: no file
// below its root but a file manager's own (finderFiles), in folders it
// could list. That is what a sync sees of a mount point whose drive is not
// connected, or which is not mounted yet: an empty folder, or one with
// lost+found. A sync that takes it for every file deleted empties an index
// that can take hours to make; HoldOf says when it must not. A root it
// could not list is not empty (it is Denied, or gone), and a scan of one
// folder alone tells nothing of the tree.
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

// Hold is what a sync does with a folder it found empty (EmptyNow).
type Hold int

const (
	// NoHold: synced as any folder is, its index emptied with it.
	NoHold Hold = iota
	// HoldOther: another folder than the one the last pass indexed, most
	// likely the mount point of a drive not connected. The index is kept
	// as it was, and nothing is written in the folder, which would land
	// beside the mount and be taken for all there is at the next sync.
	HoldOther
	// HoldUnknown: which folder it is is not known. The index is kept as
	// it was; writes go on as usual.
	HoldUnknown
)

// HoldOf is what a sync does with the scan sc of a tree, given the record
// ct of the last pass and the index tree tree.
//
// The inode of the top folder decides. A person who empties a folder
// leaves that folder, with the inode the last pass recorded: the sync goes
// on as before, and empties the index. A drive not connected leaves the
// folder under its mount, another one with an inode of its own, also where
// the mount was a bind of a folder on the same disk: the index is kept. A
// folder deleted and made again is another one too, which Rebuild settles.
// The device number is not used: a network file system, or a restart, can
// give the same folder another one, and it would take a folder its owner
// emptied for a drive not connected. Where either inode is not known (an
// index from before the inodes were recorded, or a file system that gives
// none), the index is kept, and writes are not refused.
func HoldOf(sc Scan, ct Ctimes, tree string) Hold {
	if !EmptyNow(sc) || !IndexHolds(tree) {
		return NoHold
	}
	_, was := ct.Of("")
	now := sc.Ino[""]
	switch {
	case was == 0 || now == 0:
		return HoldUnknown
	case was == now:
		return NoHold
	}
	return HoldOther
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

// IndexedBefore is config.MainIndexedBefore of this indexer's main folder.
func (ix *Indexer) IndexedBefore() bool {
	return config.MainIndexedBefore(ix.P.KBRoot, ix.P.GufiIndex, filepath.Dir(ix.P.RootMark), filepath.Dir(ix.P.OldRootMark))
}
