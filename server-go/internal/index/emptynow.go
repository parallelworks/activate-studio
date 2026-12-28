package index

import (
	"database/sql"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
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

// HeldFolder is a folder below a library's top that a sync found with
// nothing at all in it where its index holds files, and that it keeps as
// the last pass indexed it (KeepHeld). Other is HoldOther: another folder
// than the one indexed, so nothing is written in it; otherwise which
// folder it is is not known, and writes go on.
type HeldFolder struct {
	Rel   string `json:"rel"`
	Other bool   `json:"other,omitempty"`
}

// HeldFolders are the folders below the top of the scan sc that HoldOf's
// rule keeps, outermost first: nothing at all in it or below it, a folder
// the last pass recorded (ct), and an index under tree that holds files
// there. The inode decides as for the top folder. A folder the last pass
// did not record is new, and an index that holds no file there was
// emptied by a sync, so neither is kept. Only a folder that is empty now
// and whose inode changed, or is not known, has its index read, so a sync
// with none pays only a walk over the scan.
func HeldFolders(sc Scan, ct Ctimes, tree string) []HeldFolder {
	if sc.Held == nil || len(sc.Order) == 0 || ct.inos == nil {
		return nil
	}
	// What each folder holds, with all below it; a folder the scan could
	// not list below one counts as holding files.
	sub := make(map[string]int, len(sc.Order))
	for i := len(sc.Order) - 1; i >= 0; i-- {
		rel := sc.Order[i]
		sub[rel] += sc.Held[rel]
		if rel == "" {
			continue
		}
		p := ""
		if j := strings.LastIndexByte(rel, '/'); j >= 0 {
			p = rel[:j]
		}
		sub[p] += sub[rel]
	}
	for _, d := range sc.Denied {
		for p := d; ; {
			sub[p]++
			j := strings.LastIndexByte(p, '/')
			if p == "" {
				break
			}
			if j < 0 {
				p = ""
			} else {
				p = p[:j]
			}
		}
	}
	var out []HeldFolder
	for _, rel := range sc.Order {
		if rel == "" || sub[rel] > 0 {
			continue
		}
		if slices.ContainsFunc(out, func(h HeldFolder) bool { return strings.HasPrefix(rel, h.Rel+"/") }) {
			continue
		}
		was, recorded := ct.inos[rel]
		now := sc.Ino[rel]
		if !recorded || (was != 0 && was == now) {
			continue
		}
		if !IndexHolds(filepath.Join(tree, filepath.FromSlash(rel))) {
			continue
		}
		out = append(out, HeldFolder{Rel: rel, Other: was != 0 && now != 0})
	}
	return out
}

// Keep takes the folders held out of the scan, each with all below it, and
// names them in Kept: a sync takes them as the last pass left them, as it
// takes a folder it could not list (Denied), and indexes nothing there.
func (sc *Scan) Keep(held []HeldFolder) {
	if len(held) == 0 {
		return
	}
	under := func(rel string) bool {
		return slices.ContainsFunc(held, func(h HeldFolder) bool { return rel == h.Rel || strings.HasPrefix(rel, h.Rel+"/") })
	}
	order := sc.Order[:0:0]
	for _, rel := range sc.Order {
		if !under(rel) {
			order = append(order, rel)
			continue
		}
		delete(sc.Latest, rel)
		delete(sc.Ctime, rel)
		delete(sc.Ino, rel)
		delete(sc.Files, rel)
		delete(sc.Held, rel)
	}
	sc.Order = order
	for _, h := range held {
		sc.Kept = append(sc.Kept, h.Rel)
	}
}

// Untouched are the folders a sync takes as the last pass left them: those
// it could not list, and those it keeps (Kept).
func (sc Scan) Untouched() []string {
	if len(sc.Kept) == 0 {
		return sc.Denied
	}
	return append(slices.Clone(sc.Denied), sc.Kept...)
}
