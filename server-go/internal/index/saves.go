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
	// Changed: a person changed the labels of the file there now, so these
	// are not added to them.
	Changed bool `json:"changed,omitempty"`
}

// leftFile is a file that is not at its path any more.
type leftFile struct {
	Rel  string `json:"rel"`
	Born int64  `json:"born"`
}

type saveNotes struct {
	Root string `json:"root"`
	// Looked is when a sync last looked at the whole library, to the hour.
	Looked time.Time `json:"looked"`
	// Closed are the folders that were closed at that look, nil where none
	// has been: the file a path had cannot have gone into one since.
	Closed []string             `json:"closed"`
	Paths  map[string]*oldFile  `json:"paths"`
	Left   map[string]*leftFile `json:"left"`
	Full   bool                 `json:"full,omitempty"`
}

// saves holds the notes; mu is held while a database is put in place, so
// that a decision never looks at an index half replaced. Taken before
// said's, and let go with unlock.
type saves struct {
	mu    sync.Mutex
	n     *saveNotes
	kept  unread.Kept
	wrote time.Time
	said  saidLabels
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
	if s.n.Closed != nil {
		was.Closed = s.n.Closed
	}
	s.n = &saveNotes{Root: was.Root, Looked: was.Looked, Closed: was.Closed, Paths: paths, Left: left, Full: was.Full || s.n.Full}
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

// saveCompare is what differs between an index folder and the one built to
// take its place.
type saveCompare struct {
	gone, left map[string]fileRow // by path
	paths      map[string]*oldFile
	end        func()
}

// compareSaves compares built with the index of the folder rel it is to
// replace, with the folders in it unless alone; built is "" where that index
// goes. It is made before the tree is held for the placing, and noteSaves
// takes it in then; end ends it where nothing was placed.
func (c *jobCtx) compareSaves(rel, built string, alone bool) *saveCompare {
	ix := c.ix
	d := &saveCompare{gone: map[string]fileRow{}, left: map[string]fileRow{}, paths: map[string]*oldFile{}, end: func() {}}
	if !ix.keepsSaves() || c.apart {
		return nil
	}
	s := &ix.saves
	s.mu.Lock()
	none := len(s.notes(ix).Paths) == 0
	// What a person changes from here on is kept till the end: the old rows
	// may be read before it or after.
	s.reading(true)
	s.unlock(ix)
	d.end = sync.OnceFunc(func() {
		s.reading(false)
		s.heed(ix)
	})
	// A whole tree takes two reads a folder: not where nothing is labeled.
	if !alone && none && overlayTags().NoMainLabels(c.ctx) {
		return d
	}
	old := filepath.Join(ix.P.GufiIndex, filepath.FromSlash(rel))
	subs := []string{""}
	if !alone {
		subs = nil
		filepath.WalkDir(old, func(p string, e fs.DirEntry, err error) error {
			if err == nil && e.IsDir() {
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
		for name, w := range was {
			is, there := now[name]
			if there && w.same(is) {
				continue
			}
			p := path.Join(rel, filepath.ToSlash(sub), name)
			d.left[p] = w
			if !there {
				d.gone[p] = w
			} else if o := w.oldFile(); o != nil {
				d.paths[p] = o
			}
		}
	}
	return d
}

// over ends d, placed or not.
func (d *saveCompare) over() {
	if d != nil {
		d.end()
	}
}

func (r fileRow) oldFile() *oldFile {
	tags := splitLabels(r.tags)
	if len(tags) == 0 {
		return nil
	}
	return &oldFile{Tags: tags, Ino: r.ino, Born: r.born, UID: r.uid, At: time.Now()}
}

// noteSaves notes what d found, right before the new index goes in place.
// Call placed once it is.
func (c *jobCtx) noteSaves(d *saveCompare) (placed func()) {
	if d == nil {
		return func() {}
	}
	ix := c.ix
	s := &ix.saves
	s.mu.Lock()
	n := s.notes(ix)
	looked := n.Looked
	if st, err := os.Stat(ix.P.SweepState); err == nil && st.ModTime().After(looked) {
		looked = st.ModTime()
	}
	late := time.Since(looked) > savesKept
	changed := false
	for p, w := range d.left {
		if len(n.Left) < leftMax {
			n.Left[w.ino] = &leftFile{p, w.born}
		} else {
			n.Full = true
		}
	}
	for p := range d.gone {
		changed = changed || n.Paths[p] != nil
		delete(n.Paths, p)
	}
	for p, o := range d.paths {
		if had := n.Paths[p]; had != nil && had.Changed && had.Ino == o.Ino {
			// Its row had the labels a person gave the new file already.
			continue
		}
		if late {
			ix.labelNotKept(c.log, p, o.Tags, "the library was last looked at more than 7 days ago, so a save cannot be told from another file put there")
			continue
		}
		n.Paths[p], changed = o, true
	}
	changed = s.hear(ix) || changed
	// Before the old one goes: a stop right after has its labels noted.
	if changed || len(d.left) > 0 && time.Since(s.wrote) > time.Second {
		s.write(ix)
	}
	return func() {
		s.unlock(ix)
		d.end()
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

// saidLabels are the paths a person changed the labels of, for the notes to
// take in. Its lock is held for one file at most, so nobody who changes a
// label waits for a comparison or a decision over the library (saves.mu).
type saidLabels struct {
	mu      sync.Mutex
	paths   map[string]*saidLabel
	reading bool
}

type saidLabel struct {
	// old is the labeled file the index still had at the path, another than
	// the one labeled.
	old   *oldFile
	heard bool
}

// labelsChanged is kb.LabelsChanged: a person changes the labels of rels,
// before: they are not read or written yet.
func (ix *Indexer) labelsChanged(rels []string, before bool) {
	if !ix.keepsSaves() {
		return
	}
	s, olds := &ix.saves, map[string]*oldFile{}
	if before {
		folders := map[string]map[string]fileRow{}
		for _, r := range rels {
			id, ok := kb.Identify(filepath.Join(ix.P.KBRoot, filepath.FromSlash(r)))
			if !ok || id.Dir {
				continue
			}
			dir := parentOf(r)
			rows, read := folders[dir]
			if !read {
				rows, _ = fileRows(filepath.Join(ix.P.GufiIndex, filepath.FromSlash(dir), "db.db"))
				folders[dir] = rows
			}
			if w, there := rows[path.Base(r)]; there && !w.same(rowOf(id)) {
				olds[r] = w.oldFile()
			}
		}
	}
	s.said.mu.Lock()
	if s.said.paths == nil {
		s.said.paths = map[string]*saidLabel{}
	}
	for _, r := range rels {
		old := olds[r]
		if was := s.said.paths[r]; was != nil && was.old != nil {
			old = was.old
		}
		s.said.paths[r] = &saidLabel{old: old}
	}
	s.said.mu.Unlock()
	s.heed(ix)
}

// hear notes that a person changed the labels of the paths said: whether the
// notes changed. Call with mu.
func (s *saves) hear(ix *Indexer) (changed bool) {
	n := s.notes(ix)
	s.said.mu.Lock()
	defer s.said.mu.Unlock()
	for r, l := range s.said.paths {
		if o := n.Paths[r]; o != nil && !o.Changed {
			o.Changed, changed = true, true
		} else if o == nil && l.old != nil && !l.heard {
			o := *l.old
			o.Changed = true
			n.Paths[r], changed = &o, true
		}
		l.heard = true
		if !s.said.reading {
			delete(s.said.paths, r)
		}
	}
	return changed
}

// heed takes in what was said, where nobody has the notes now; who has them
// does so as they let go (unlock).
func (s *saves) heed(ix *Indexer) {
	waits := func() bool {
		s.said.mu.Lock()
		defer s.said.mu.Unlock()
		for _, l := range s.said.paths {
			if !l.heard {
				return true
			}
		}
		return false
	}
	for waits() && s.mu.TryLock() {
		if s.hear(ix) {
			s.write(ix)
		}
		s.mu.Unlock()
	}
}

func (s *saves) unlock(ix *Indexer) {
	s.mu.Unlock()
	s.heed(ix)
}

// reading is whether a comparison runs, which what is said is kept for.
func (s *saves) reading(on bool) {
	s.said.mu.Lock()
	defer s.said.mu.Unlock()
	s.said.reading = on
	if !on {
		maps.DeleteFunc(s.said.paths, func(_ string, l *saidLabel) bool { return l.heard })
	}
}

// carryOver is kb's CarryOver, unless a person changes the labels of the file
// or it has some by now (waits): then the next sync says what became of them.
func (ix *Indexer) carryOver(rel string, o *oldFile, id kb.Identity) (indexed, waits bool, err error) {
	s := &ix.saves
	s.said.mu.Lock()
	defer s.said.mu.Unlock()
	if s.said.paths[rel] != nil || len(ix.ownLabels(rel)) > 0 {
		return false, true, nil
	}
	indexed, err = overlayTags().CarryOver(rel, o.Tags, id, o.Ino)
	return indexed, false, err
}

func (ix *Indexer) ownLabels(rel string) []string {
	abs := filepath.Join(ix.P.KBRoot, filepath.FromSlash(rel))
	return overlayTags().ReadBatch([]string{abs})[abs]
}

// labeledMeanwhile says which of o's labels the file at rel, given its own
// since the save, does not have.
func (ix *Indexer) labeledMeanwhile(log func(string), rel string, o *oldFile) {
	own := ix.ownLabels(rel)
	lost := slices.DeleteFunc(slices.Clone(o.Tags), func(t string) bool { return slices.Contains(own, t) })
	if len(own) == 0 || len(lost) == 0 {
		return
	}
	were := " was"
	if len(lost) > 1 {
		were = " were"
	}
	log(fmt.Sprintf("labels: %s was saved as a new file and given %s meanwhile; its %s%s not added", rel, labelWords(own), labelWords(lost), were))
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
	defer s.unlock(ix)
	if !ix.keepsSaves() {
		if overlayTags() != nil {
			os.Remove(ix.savesFile())
			s.n = nil
		}
		return false
	}
	n := s.notes(ix)
	changed := s.hear(ix)
	had := len(n.Paths) + len(n.Left)
	tags := overlayTags()
	// The files there now, of the paths that can be decided.
	now := map[string]kb.Identity{}
	inodes := []string{}
	for rel, o := range n.Paths {
		id, ready, done := ix.savedNow(rel, o, scan)
		switch {
		case done:
			if id.Key != "" {
				ix.labeledMeanwhile(log, rel, o)
			}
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
	closed := append([]string{}, scan.Denied...)
	if d := ix.ReadDenied(); d != nil {
		closed = append(closed, d.Folders...)
	}
	slices.Sort(closed)
	closed = slices.Compact(closed)
	if len(now) > 0 {
		all = !slices.ContainsFunc(closed, func(rel string) bool { return !underAny(rel, n.Closed) && ix.hadFiles(rel) })
		for _, rel := range slices.Sorted(maps.Keys(now)) {
			if ctx.Err() != nil {
				break
			}
			o, id := n.Paths[rel], now[rel]
			if why := ix.notASave(rel, o, id, at, all); why != "" {
				ix.labelNotKept(log, rel, o.Tags, why)
				delete(n.Paths, rel)
				continue
			}
			folder, abs := parentOf(rel), filepath.Join(ix.P.KBRoot, filepath.FromSlash(rel))
			before := ScanOne(filepath.Dir(abs), ix.SkipDirs())
			quiet := before.Latest[""] == scan.Latest[folder] && before.Ctime[""] == scan.Ctime[folder]
			indexed, waits, err := ix.carryOver(rel, o, id)
			if waits {
				continue
			}
			delete(n.Paths, rel)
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
		if len(n.Paths) > 0 {
			// What still waits is decided by the folders closed before it.
			was := n.Closed
			closed = slices.DeleteFunc(closed, func(rel string) bool { return !underAny(rel, was) })
			if was == nil {
				closed = nil
			}
		}
		changed = changed || !slices.Equal(closed, n.Closed) || (closed == nil) != (n.Closed == nil)
		n.Closed = closed
	}
	if changed || had != len(n.Paths)+len(n.Left) || whole && stale {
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
		return kb.Identity{}, false, true
	}
	if !ok {
		return id, false, false
	}
	is := rowOf(id)
	if is.same(fileRow{ino: o.Ino, born: o.Born}) {
		return kb.Identity{}, false, true
	}
	if o.Changed || len(ix.ownLabels(rel)) > 0 {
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
		return "a folder of the library closed since it was last looked at, so the old file may have been moved there"
	}
	if n.Full {
		return "so many files changed place at once that a save cannot be told from a move"
	}
	was := fileRow{ino: o.Ino, born: o.Born}
	isOld := func(abs string) bool {
		x, ok := kb.Identify(abs)
		return ok && was.same(rowOf(x))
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

func rowOf(id kb.Identity) fileRow { return fileRow{ino: kb.InodeOf(id.Key), born: bornOf(id)} }

// hadFiles is whether the index has files of the folder rel, closed now, from
// when it was open: one of them may have moved within it or into it.
func (ix *Indexer) hadFiles(rel string) bool {
	found := false
	filepath.WalkDir(filepath.Join(ix.P.GufiIndex, filepath.FromSlash(rel)), func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Name() == "db.db" {
			if rows, _ := fileRows(p); len(rows) > 0 {
				found = true
				return fs.SkipAll
			}
		}
		return nil
	})
	return found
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
