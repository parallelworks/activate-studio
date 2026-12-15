package index

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/dbstamp"
	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
)

// A renamed folder looks to a sync like one gone and one new, so its index
// was removed and every file in it read again. Now a folder gone from one
// path and at another is taken as renamed when the device and inode in
// the stamp of its old database match the new folder, unambiguously, the
// new path has no index, and the new folder still holds at least one of the
// entries the old index lists: its index and its extract cache move with it.

// Move is a folder renamed: From its old path, To its new one, below the
// library's folder.
type Move struct{ From, To string }

// FindMoves pairs folders gone (each with an index, outermost only) with
// new folders (none with an index, outermost only) by the device and inode
// in the stamp of the gone folder's database. A database with no stamp, a
// match that is not one to one, or a new folder that keeps none of the old
// one's entries is no move: Linux hands a removed folder's inode to the next
// one made, so a folder deleted and another created looks the same by inode.
func FindMoves(src, index string, gone, added []string) []Move {
	if len(gone) == 0 || len(added) == 0 {
		return nil
	}
	type id struct{ dev, ino uint64 }
	was := map[id][]string{}
	for _, r := range gone {
		s, ok, err := dbstamp.Read(filepath.Join(index, r, "db.db"))
		if err != nil || !ok || s.Ino == 0 {
			continue
		}
		k := id{s.Dev, s.Ino}
		was[k] = append(was[k], r)
	}
	now := map[id][]string{}
	for _, n := range added {
		if exists(filepath.Join(index, n)) {
			continue
		}
		p := filepath.Join(src, n)
		st, err := os.Stat(p)
		if err != nil {
			continue
		}
		ino := inodeOf(p, st)
		if ino == 0 {
			continue
		}
		k := id{devOf(st), ino}
		now[k] = append(now[k], n)
	}
	var out []Move
	for k, from := range was {
		to := now[k]
		if len(from) == 1 && len(to) == 1 && sharesAnEntry(filepath.Join(index, from[0]), filepath.Join(src, to[0])) {
			out = append(out, Move{From: from[0], To: to[0]})
		}
	}
	slices.SortFunc(out, func(a, b Move) int { return strings.Compare(a.To, b.To) })
	return out
}

// sharesAnEntry is whether the folder at srcDir still holds a file or
// folder named as one the index at indexDir lists: its database's entries
// and the folders below it. A rename keeps them all; a folder made after
// another was removed, with its inode, keeps none.
func sharesAnEntry(indexDir, srcDir string) bool {
	now, err := os.ReadDir(srcDir)
	if err != nil || len(now) == 0 {
		return false
	}
	has := make(map[string]bool, len(now))
	for _, e := range now {
		has[e.Name()] = true
	}
	if subs, err := os.ReadDir(indexDir); err == nil {
		for _, e := range subs {
			if e.IsDir() && has[e.Name()] {
				return true
			}
		}
	}
	h, err := dbstamp.OpenRead(filepath.Join(indexDir, "db.db"))
	if err != nil {
		return false
	}
	defer h.Close()
	rows, err := h.Query("SELECT name FROM entries")
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if rows.Scan(&name) == nil && has[name] {
			return true
		}
	}
	return false
}

// Outermost are the paths of rels not inside another of them.
func Outermost(rels []string) []string {
	s := slices.Clone(rels)
	slices.Sort(s)
	var out []string
	for _, r := range s {
		if r == "" {
			continue
		}
		if !slices.ContainsFunc(out, func(o string) bool { return strings.HasPrefix(r, o+"/") }) {
			out = append(out, r)
		}
	}
	return out
}

// MoveLib is a library a move happens in.
type MoveLib struct {
	// Src is its folder, Index its index tree, Cache its extract cache
	// tree, Staging the folder a move's index waits in (outside Index),
	// Intent the file that notes a move in progress.
	Src, Index, Cache, Staging, Intent string
	Scan                               Scan
	// IDs are the stats the last sync recorded; Latest and Ctimes its
	// record, by the old paths.
	IDs    IndexIDs
	Latest func(rel string) (int64, bool)
	Ctimes Ctimes
	// Settings is the digest the index is stamped at.
	Settings string
	// RebuildOwn indexes a folder's own files again (its db.db alone);
	// RebuildTree it and everything in it.
	RebuildOwn, RebuildTree func(rel string) error
}

// moveIntent is what the intent file notes of a move in progress.
type moveIntent struct {
	From, To, Staging string
	// Stage: "staged" once the index is in Staging, "cached" once the
	// extract cache moved too.
	Stage string
}

func (l MoveLib) note(m moveIntent) error {
	b, _ := json.Marshal(m)
	tmp := l.Intent + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, l.Intent)
}

// Do moves the index and extract cache of a folder renamed m.From to
// m.To. Where text is kept per file, the library writes external database
// files, or something below the folder changed, the whole folder is
// indexed again from the moved cache, which reads no file whose text is
// cached. Otherwise its index moves: through Staging, where the folders
// gone below it are dropped, permissions taken from the sources, and each
// database carried that is not as the last sync recorded it judged; the
// folder's own database is rebuilt, since it stores the folder's name.
// It returns the folders below m.To indexed again besides m.To.
func (l MoveLib) Do(m Move) (redone []string, err error) {
	from := filepath.Join(l.Index, m.From)
	whole := posixaccess.FileLevel() || hasShards(from) || l.changedBelow(m)
	staging := filepath.Join(l.Staging, fmt.Sprintf("move-%d", randomInt(1_000_000_000)))
	if !whole {
		if err := os.MkdirAll(l.Staging, 0o755); err != nil {
			return nil, err
		}
		if err := l.note(moveIntent{From: m.From, To: m.To, Staging: staging, Stage: "staged"}); err != nil {
			return nil, err
		}
		openDir(from)
		if err := os.Rename(from, staging); err != nil {
			os.Remove(l.Intent)
			return nil, err
		}
	}
	l.moveCache(m)
	if whole {
		err := l.RebuildTree(m.To)
		if err == nil {
			rmTree(from)
		}
		return nil, err
	}
	l.note(moveIntent{From: m.From, To: m.To, Staging: staging, Stage: "cached"})
	defer os.Remove(l.Intent)
	// Folders gone below it are dropped; the rest take their sources'
	// permissions, and a database carried that is not as recorded is
	// judged.
	var judge []string
	for _, sub := range indexDirs(staging) {
		dir := filepath.Join(staging, sub)
		srcDir := filepath.Join(l.Src, m.To, sub)
		sst, err := os.Stat(srcDir)
		if err != nil {
			rmTree(dir)
			continue
		}
		putBackAccess(dir, sst, shardsIn(dir))
		if sub == "" {
			continue
		}
		was, had := l.IDs.Recorded(m.From + "/" + sub)
		now, err := statFolder(dir, keysOf(was.Ext))
		if err != nil || !had || !now.same(was) {
			judge = append(judge, sub)
		}
	}
	openDir(filepath.Dir(filepath.Join(l.Index, m.To)))
	if err := os.MkdirAll(filepath.Dir(filepath.Join(l.Index, m.To)), 0o755); err != nil {
		return nil, err
	}
	if err := os.Rename(staging, filepath.Join(l.Index, m.To)); err != nil {
		os.Rename(staging, from)
		return nil, err
	}
	// In place: a stop from here leaves a folder the next sync takes as
	// new, with an index, and indexes again alone.
	l.note(moveIntent{From: m.From, To: m.To, Staging: staging, Stage: "placed"})
	for _, sub := range judge {
		rel := m.To + "/" + sub
		in := IntegrityIn{Src: l.Src, Index: l.Index, Scan: l.Scan, Settings: l.Settings}
		if why, _ := judgeFolder(in, rel, false); why != "" && why != "fixed" {
			if err := l.RebuildOwn(rel); err != nil {
				return redone, err
			}
			redone = append(redone, rel)
		}
	}
	return redone, l.RebuildOwn(m.To)
}

// changedBelow is whether a folder below the moved one changed since the
// last sync, by the record kept under its old path. The moved folder's
// own files need no look: its database is rebuilt in any case, and the
// rename itself moved its times.
func (l MoveLib) changedBelow(m Move) bool {
	for _, rel := range l.Scan.Order {
		if !strings.HasPrefix(rel, m.To+"/") {
			continue
		}
		old := m.From + strings.TrimPrefix(rel, m.To)
		v, ok := l.Latest(old)
		if !ok || v < l.Scan.Latest[rel] {
			return true
		}
		if c, has := l.Ctimes.saved[old]; has && c < l.Scan.Ctime[rel] {
			return true
		}
	}
	return false
}

// moveCache moves the extract cache of m.From to m.To whole, as an
// in-app rename does: entries keep their bytes and modified times, so the
// usual check (#1154's stamp) passes those whose file is unchanged. A
// cache already at m.To is not this folder's and goes first; a move that
// fails drops the entries, which are read again.
func (l MoveLib) moveCache(m Move) {
	from, to := filepath.Join(l.Cache, m.From), filepath.Join(l.Cache, m.To)
	if !exists(from) {
		return
	}
	rmTree(to)
	os.MkdirAll(filepath.Dir(to), 0o755)
	if os.Rename(from, to) != nil {
		rmTree(from)
	}
}

func hasShards(tree string) bool {
	for _, rel := range indexDirs(tree) {
		if len(shardsIn(filepath.Join(tree, rel))) > 0 {
			return true
		}
	}
	return false
}

func keysOf[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// RecoverMove undoes a move a stop cut off, before anything clears
// staging: its index is put back at its old path and its cache too, so
// the next sync, which finds the folder still renamed, moves it again.
func RecoverMove(l MoveLib) string {
	b, err := os.ReadFile(l.Intent)
	if err != nil {
		return ""
	}
	defer os.Remove(l.Intent)
	var m moveIntent
	if json.Unmarshal(b, &m) != nil || m.Staging == "" || !strings.HasPrefix(m.Staging, l.Staging+string(filepath.Separator)) {
		return ""
	}
	if m.Stage == "placed" {
		return ""
	}
	from := filepath.Join(l.Index, m.From)
	if exists(m.Staging) && !exists(from) {
		os.MkdirAll(filepath.Dir(from), 0o755)
		os.Rename(m.Staging, from)
	}
	if m.Stage == "cached" {
		cf, ct := filepath.Join(l.Cache, m.From), filepath.Join(l.Cache, m.To)
		if exists(ct) && !exists(cf) {
			os.MkdirAll(filepath.Dir(cf), 0o755)
			os.Rename(ct, cf)
		}
	}
	return m.From + " → " + m.To
}
