package index

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// A main library's label is its file's, and Word, LibreOffice and vim save
// by putting a new file at the old one's path. As a folder's new database
// goes in place, noteSaves compares it with the one it replaces, which has
// the old files and their labels; at the end of a sync, with every folder
// read, settleSaves gives a new file the label its path had, where nothing
// says it is another file than the one saved. What is noted between is in
// INDEX_BASE/label-saves.json, so that a stop in between loses nothing.
// Not with the folders' permissions on: there the Studio would write a
// label where the person who saved may not have been able to.

// savesKept is how long after the library was last looked at a new file is
// still taken for a save, and how long one not yet decided waits.
const savesKept = 7 * 24 * time.Hour

// leftMax is how many files that left their places are remembered; past it
// no label is carried over until the next sync has ended.
var leftMax = 20_000

// oldFile is the labeled file a path had.
type oldFile struct {
	Tags []string  `json:"tags"`
	Ino  string    `json:"ino"`
	Born int64     `json:"born"` // seconds, 0 where the disk has none
	UID  int64     `json:"uid"`
	At   time.Time `json:"at"`
}

// leftFile is a file that is not at its path any more.
type leftFile struct {
	Rel  string `json:"rel"`
	Born int64  `json:"born"`
}

type saveNotes struct {
	Root string `json:"root"`
	// Looked is when a sync last looked at the whole library, to the hour.
	Looked time.Time            `json:"looked"`
	Paths  map[string]*oldFile  `json:"paths"`
	Left   map[string]*leftFile `json:"left"`
	Full   bool                 `json:"full,omitempty"`
}

// saves holds the notes; mu is held while a database is put in place, so
// that a decision never looks at an index half replaced.
type saves struct {
	mu    sync.Mutex
	n     *saveNotes
	kept  unread.Kept
	wrote time.Time
}

func (ix *Indexer) keepsSaves() bool {
	return ix.library == "" && !ix.protected && ix.unknown == "" && overlayTags() != nil
}

func (ix *Indexer) savesFile() string { return filepath.Join(ix.P.IndexBase, "label-saves.json") }

// notes are the notes, read the first time. Call with mu.
func (s *saves) notes(ix *Indexer) *saveNotes {
	if s.n == nil {
		s.n = &saveNotes{}
		s.kept = unread.Kept{IndexBase: ix.P.IndexBase, File: ix.savesFile(), Kind: unread.Object}
		s.take(s.kept.Load())
	} else if b, ok := s.kept.Again(); ok {
		s.take(b)
	}
	if s.n.Root != ix.P.KBRoot {
		// None yet, or another main folder's.
		s.n = &saveNotes{Root: ix.P.KBRoot, Paths: map[string]*oldFile{}, Left: map[string]*leftFile{}}
	}
	return s.n
}

// take takes a file read into memory, under what memory has already.
func (s *saves) take(b []byte) {
	var was saveNotes
	if b == nil || json.Unmarshal(b, &was) != nil || (s.n.Root != "" && s.n.Root != was.Root) {
		return
	}
	paths, left := map[string]*oldFile{}, map[string]*leftFile{}
	for _, n := range []*saveNotes{&was, s.n} {
		for k, v := range n.Paths {
			if v != nil {
				paths[k] = v
			}
		}
		for k, v := range n.Left {
			if v != nil {
				left[k] = v
			}
		}
	}
	if s.n.Looked.After(was.Looked) {
		was.Looked = s.n.Looked
	}
	s.n = &saveNotes{Root: was.Root, Looked: was.Looked, Paths: paths, Left: left, Full: was.Full || s.n.Full}
}

// write writes the notes. Call with mu.
func (s *saves) write(ix *Indexer) {
	was, err := s.kept.Before()
	if err != nil {
		return
	}
	s.take(was)
	b, _ := json.Marshal(s.n)
	tmp := ix.savesFile() + ".tmp"
	if os.WriteFile(tmp, b, posixaccess.OwnFile(0o644)) == nil && os.Rename(tmp, ix.savesFile()) == nil {
		s.wrote = time.Now()
	}
}

// fileRow is a file of a folder's database.
type fileRow struct {
	ino       string
	born, uid int64
	tags      string
}

func (a fileRow) same(b fileRow) bool {
	return a.ino == b.ino && (a.born == 0 || b.born == 0 || a.born == b.born)
}

// fileRows are the files of the database db with their labels; ok false
// where it could not be read, or is not there.
func fileRows(db string) (rows map[string]fileRow, ok bool) {
	if !exists(db) {
		return nil, false
	}
	h, err := sql.Open("sqlite", sqliteuri.File(db, "mode=ro&_pragma=busy_timeout(5000)"))
	if err != nil {
		return nil, false
	}
	defer h.Close()
	rs, err := h.Query("SELECT e.name, CAST(e.inode AS TEXT), COALESCE(e.crtime, 0), COALESCE(e.uid, 0), COALESCE(CAST(x.value AS TEXT), '')" +
		" FROM entries e LEFT JOIN xattrs_pwd x ON x.inode = e.inode AND CAST(x.name AS TEXT) = '" + kb.TagXattr + "' WHERE e.type = 'f'")
	if err != nil {
		return nil, false
	}
	defer rs.Close()
	rows = map[string]fileRow{}
	for rs.Next() {
		var name string
		var r fileRow
		if rs.Scan(&name, &r.ino, &r.born, &r.uid, &r.tags) != nil {
			return nil, false
		}
		rows[name] = r
	}
	return rows, rs.Err() == nil
}

// noteSaves notes what changes as built takes the place of the index of the
// folder rel, with the folders in it unless alone; built is "" where that
// index goes. Call placed once it is in place.
func (c *jobCtx) noteSaves(rel, built string, alone bool) (placed func()) {
	ix := c.ix
	if !ix.keepsSaves() || c.apart {
		return func() {}
	}
	s := &ix.saves
	s.mu.Lock()
	n := s.notes(ix)
	// A whole tree takes two reads a folder: not where nothing is labeled.
	if !alone && len(n.Paths) == 0 && overlayTags().NoMainLabels(c.ctx) {
		return s.mu.Unlock
	}
	looked := n.Looked
	if st, err := os.Stat(ix.P.SweepState); err == nil && st.ModTime().After(looked) {
		looked = st.ModTime()
	}
	late := time.Since(looked) > savesKept
	changed, left := false, len(n.Left)
	old := filepath.Join(ix.P.GufiIndex, filepath.FromSlash(rel))
	one := func(sub string, was, now map[string]fileRow) {
		for name, w := range was {
			p := path.Join(rel, filepath.ToSlash(sub), name)
			is, there := now[name]
			if there && w.same(is) {
				continue
			}
			if len(n.Left) < leftMax {
				n.Left[w.ino] = &leftFile{p, w.born}
			} else {
				n.Full = true
			}
			switch tags := splitLabels(w.tags); {
			case !there:
				changed = changed || n.Paths[p] != nil
				delete(n.Paths, p)
			case len(tags) == 0:
			case late:
				ix.labelNotKept(c.log, p, tags, "the library was last looked at more than 7 days ago, so a save cannot be told from another file put there")
			default:
				n.Paths[p], changed = &oldFile{tags, w.ino, w.born, w.uid, time.Now()}, true
			}
		}
	}
	subs := []string{""}
	if !alone {
		subs = nil
		filepath.WalkDir(old, func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				if sub, err := filepath.Rel(old, p); err == nil {
					subs = append(subs, sub)
				}
			}
			return nil
		})
	}
	for _, sub := range subs {
		was, _ := fileRows(filepath.Join(old, sub, "db.db"))
		now := map[string]fileRow{}
		if db := filepath.Join(built, sub, "db.db"); built != "" && len(was) > 0 && exists(db) {
			var ok bool
			if now, ok = fileRows(db); !ok {
				// Not read: nothing is known to have gone.
				continue
			}
		}
		one(sub, was, now)
	}
	// Before the old one goes: a stop right after has its labels noted.
	if changed || len(n.Left) != left && time.Since(s.wrote) > time.Second {
		s.write(ix)
	}
	return func() {
		s.mu.Unlock()
		if changed && c.kind() != "sweep" {
			// One folder after a write here: its label is back soon, not at
			// the next sync on the interval.
			ix.RequestSweep(2 * time.Second)
		}
	}
}

func splitLabels(v string) []string {
	return slices.DeleteFunc(strings.Split(v, ","), func(t string) bool { return strings.TrimSpace(t) == "" })
}

func (ix *Indexer) labelNotKept(log func(string), rel string, tags []string, why string) {
	log(fmt.Sprintf("labels: %s was replaced, and the new file did not get its %s: %s", rel, labelWords(tags), why))
}

func labelWords(tags []string) string {
	if len(tags) == 1 {
		return "label " + tags[0]
	}
	return "labels " + strings.Join(tags, ", ")
}

// forgetSaves ends what is noted of paths a person changed the labels of.
func (ix *Indexer) forgetSaves(rels []string) {
	if !ix.keepsSaves() {
		return
	}
	s := &ix.saves
	s.mu.Lock()
	defer s.mu.Unlock()
	n, changed := s.notes(ix), false
	for _, r := range rels {
		if n.Paths[r] != nil {
			delete(n.Paths, r)
			changed = true
		}
	}
	if changed {
		s.write(ix)
	}
}

// settleSaves decides on the files noted, at the end of a sync that saw the
// library as scan; whole is whether the index now has all of it. It is
// whether scan took in a label written: the label moves the file's ctime,
// which the next sync would else take for a change.
func (ix *Indexer) settleSaves(ctx context.Context, scan Scan, whole bool, log func(string)) (wrote bool) {
	if ix.library != "" {
		return false
	}
	s := &ix.saves
	s.mu.Lock()
	defer s.mu.Unlock()
	if !ix.keepsSaves() {
		if overlayTags() != nil {
			os.Remove(ix.savesFile())
			s.n = nil
		}
		return false
	}
	n := s.notes(ix)
	had := len(n.Paths) + len(n.Left)
	tags := overlayTags()
	// The files there now, of the paths that can be decided.
	now := map[string]kb.Identity{}
	inodes := []string{}
	for rel, o := range n.Paths {
		id, ready, done := ix.savedNow(rel, o, scan)
		switch {
		case done:
			delete(n.Paths, rel)
		case ready && whole:
			now[rel] = id
			inodes = append(inodes, o.Ino, kb.InodeOf(id.Key))
		case time.Since(o.At) > savesKept:
			ix.labelNotKept(log, rel, o.Tags, "no sync read the whole library in 7 days")
			delete(n.Paths, rel)
		}
	}
	at, all := map[string][]string{}, true
	if len(now) > 0 {
		if at, all = tags.PathsOf(ctx, inodes); !all {
			// The index did not answer: asked again at the next sync.
			now = nil
		}
	}
	if len(now) > 0 {
		unseen := scan.Untouched()
		if d := ix.ReadDenied(); d != nil {
			unseen = append(slices.Clone(unseen), d.Folders...)
		}
		// A disk's own lost+found is always closed, and nobody moves into it.
		all = all && !slices.ContainsFunc(unseen, func(rel string) bool { return path.Base(filepath.ToSlash(rel)) != "lost+found" })
		for _, rel := range slices.Sorted(maps.Keys(now)) {
			if ctx.Err() != nil {
				break
			}
			o, id := n.Paths[rel], now[rel]
			delete(n.Paths, rel)
			if why := ix.notASave(rel, o, id, at, all); why != "" {
				ix.labelNotKept(log, rel, o.Tags, why)
				continue
			}
			folder, abs := parentOf(rel), filepath.Join(ix.P.KBRoot, filepath.FromSlash(rel))
			before := ScanOne(filepath.Dir(abs), ix.SkipDirs())
			quiet := before.Latest[""] == scan.Latest[folder] && before.Ctime[""] == scan.Ctime[folder]
			indexed, err := tags.CarryOver(rel, o.Tags, id, o.Ino)
			if err != nil {
				ix.labelNotKept(log, rel, o.Tags, err.Error())
				continue
			}
			log(fmt.Sprintf("labels: %s was saved as a new file, which has its %s now", rel, labelWords(o.Tags)))
			if st, err := os.Stat(abs); err == nil && indexed && quiet {
				scan.Ctime[folder] = max(scan.Ctime[folder], ctimeMs(st))
				wrote = true
			}
		}
		tags.Invalidate(ctx)
	}
	if len(n.Paths) == 0 && whole {
		n.Left, n.Full = map[string]*leftFile{}, false
	}
	stale := time.Since(n.Looked) > time.Hour
	if whole {
		n.Looked = time.Now()
	}
	if had != len(n.Paths)+len(n.Left) || whole && stale {
		s.write(ix)
	}
	return wrote
}

// savedNow is the file at rel now. done: there is nothing to decide, since
// it is the old one, has labels of its own, or is no file. ready: the sync
// that saw scan has it in the index.
func (ix *Indexer) savedNow(rel string, o *oldFile, scan Scan) (id kb.Identity, ready, done bool) {
	abs := filepath.Join(ix.P.KBRoot, filepath.FromSlash(rel))
	st, err := os.Lstat(abs)
	if err != nil {
		// Gone, or its folder is closed for now.
		return id, false, os.IsNotExist(err)
	}
	id, ok := kb.Identify(abs)
	if !st.Mode().IsRegular() {
		return id, false, true
	}
	if !ok {
		return id, false, false
	}
	is := fileRow{ino: kb.InodeOf(id.Key), born: bornOf(id)}
	if is.same(fileRow{ino: o.Ino, born: o.Born}) || len(overlayTags().ReadBatch([]string{abs})[abs]) > 0 {
		return id, false, true
	}
	folder := parentOf(rel)
	rows, _ := fileRows(filepath.Join(ix.P.GufiIndex, filepath.FromSlash(folder), "db.db"))
	row, there := rows[path.Base(rel)]
	// A file put there after the scan: the one it replaced may have gone to
	// a folder the sync did not see change.
	return id, there && row.same(is) && ctimeMs(st) <= scan.Ctime[folder] && int64(msOf(st)) <= scan.Latest[folder], false
}

// notASave is why the file id at rel is not taken for a save of o's, "" where
// it is. at is where the index has each of the two files, all whether it has
// every file there is.
func (ix *Indexer) notASave(rel string, o *oldFile, id kb.Identity, at map[string][]string, all bool) string {
	ino, n := kb.InodeOf(id.Key), ix.saves.n
	if !all {
		return "a part of the library could not be read, so the old file may have been moved there"
	}
	if n.Full {
		return "so many files changed place at once that a save cannot be told from a move"
	}
	was := fileRow{ino: o.Ino, born: o.Born}
	isOld := func(abs string) bool {
		x, ok := kb.Identify(abs)
		return ok && was.same(fileRow{ino: kb.InodeOf(x.Key), born: bornOf(x)})
	}
	abs := filepath.Join(ix.P.KBRoot, filepath.FromSlash(rel))
	for _, p := range at[o.Ino] {
		if p != rel && isOld(filepath.Join(ix.P.KBRoot, filepath.FromSlash(p))) {
			return "it stays with the old file, which is at " + p
		}
	}
	// What the index leaves out, such as a program's own backup.
	names, err := os.ReadDir(filepath.Dir(abs))
	if err != nil {
		return "its folder could not be read"
	}
	for _, e := range names {
		if e.Name() != path.Base(rel) && e.Type().IsRegular() && isOld(filepath.Join(filepath.Dir(abs), e.Name())) {
			return "it stays with the old file, which is at " + path.Join(parentOf(rel), e.Name())
		}
	}
	if l := n.Left[ino]; l != nil && l.Rel != rel && (fileRow{ino: ino, born: l.Born}).same(fileRow{ino: ino, born: bornOf(id)}) {
		return "the new file was in the library before, at " + l.Rel
	}
	for _, p := range at[ino] {
		if p != rel {
			return "the new file is in the library at " + p + " too"
		}
	}
	if st, err := os.Stat(abs); err != nil {
		return "it could not be looked at"
	} else if uid := uidOf(st); uid >= 0 && uid != o.UID {
		return "the new file has another owner than the old one"
	}
	return ""
}

// bornOf is when a file was made, in seconds as the index has it.
func bornOf(id kb.Identity) int64 {
	ns, _ := strconv.ParseInt(id.Btime, 10, 64)
	return ns / int64(time.Second)
}

// parentOf is the folder of a path in the library, "" for its top.
func parentOf(rel string) string {
	if d := path.Dir(rel); d != "." {
		return d
	}
	return ""
}
