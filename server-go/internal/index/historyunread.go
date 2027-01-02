package index

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
)

// A folder that could not be read as a snapshot was taken is not a deleted
// one. The snapshot names it (NotRead) and has its files as they were last
// known: the index's, where a sync kept them, else those of the snapshot
// before, which are written once beside the snapshots and named by each
// that has them, however long the folder stays so.

// NotRead is a folder a snapshot could not be taken of.
type NotRead struct {
	Path  string  `json:"path"`
	Files int     `json:"files"`
	Bytes float64 `json:"bytes"`
	// AsOf is when its files were last known to be so, 0 where that is not
	// known.
	AsOf int64 `json:"asOf,omitempty"`
	// Kept is the file beside the snapshots that has its files, "" where
	// the snapshot does, or nothing is known of them.
	Kept string `json:"kept,omitempty"`
}

// notReadMax is how many such folders a snapshot names, those with files
// first; of the rest it has the number.
var notReadMax = 5000

// notReadShown is how many a comparison names.
const notReadShown = 20

// keptEnd ends the name of a file of files last known.
const keptEnd = ".kept.gz"

// notTaken is the refusal of a snapshot while the library's own folder, or
// its index, cannot be read.
func notTaken() error {
	return apierr.New(409, "The library's folder could not be read, so no snapshot is taken until it can be.")
}

// damaged is the refusal of a snapshot of an index with a folder whose
// database is none: gufi_query reads the folders in it and not its own files,
// so what is there is neither read nor as last known.
func damaged(folder string) error {
	if folder == "" {
		folder = "its top folder"
	}
	return apierr.New(409, "A part of the library's index is damaged (%s), so no snapshot is taken until it is built again: press Update index in Settings, Indexing, Libraries.", folder)
}

// refusal is a damaged index no snapshot was taken of: its time, and the
// folder with its database as it was. The index's time is not looked for
// below its third level, so a folder there built again shows by its own.
type refusal struct {
	indexed int64
	folder  string
	size    int64
	mtime   time.Time
}

func (h *History) refusalOf(indexed int64, folder string) *refusal {
	r := &refusal{indexed: indexed, folder: folder}
	if st, err := os.Stat(filepath.Join(h.ix.P.GufiIndex, filepath.FromSlash(folder), "db.db")); err == nil {
		r.size, r.mtime = st.Size(), st.ModTime()
	}
	return r
}

func (r *refusal) same(o *refusal) bool {
	return r.indexed == o.indexed && r.folder == o.folder && r.size == o.size && r.mtime.Equal(o.mtime)
}

// folderSet is folders by path; a path is in one that is it or above it.
type folderSet map[string]bool

func (s folderSet) of(p string) (folder string, ok bool) {
	for ; len(s) > 0; p = parentPath(p) {
		if s[p] {
			return p, true
		}
		if p == "" {
			break
		}
	}
	return "", false
}

func parentPath(p string) string { return p[:max(0, strings.LastIndexByte(p, '/'))] }

// foldersOf is paths without those inside another.
func foldersOf(paths []string) folderSet {
	all := folderSet{}
	for _, p := range paths {
		all[p] = true
	}
	out := folderSet{}
	for p := range all {
		if _, inside := all.of(parentPath(p)); p == "" || !inside {
			out[p] = true
		}
	}
	return out
}

// stillClosed adds to unread the folders before had that still cannot be
// opened, where the record has only some of them (deniedNow).
func (h *History) stillClosed(unread folderSet, before *snapshot) {
	for _, n := range before.NotRead {
		if _, ok := unread.of(n.Path); ok {
			continue
		}
		f, err := os.Open(filepath.Join(h.ix.P.KBRoot, filepath.FromSlash(n.Path)))
		if err == nil {
			_, err = f.Readdirnames(1)
			f.Close()
		}
		if errors.Is(err, fs.ErrPermission) {
			unread[n.Path] = true
		}
	}
}

// fillUnread gives snap, which has the index's files, its folders not read
// and what is known of their files, from before where the index has none. kept
// is what of those is to be written in snap's own file of them.
func (h *History) fillUnread(snap *snapshot, unread folderSet, before *snapshot) (kept []Entry) {
	if len(unread) == 0 {
		return nil
	}
	by := map[string]*NotRead{}
	for p := range unread {
		by[p] = &NotRead{Path: p}
	}
	add := func(e Entry) *NotRead {
		f, ok := unread.of(e.Path)
		if !ok {
			return nil
		}
		n := by[f]
		n.Files++
		n.Bytes += e.Size
		return n
	}
	for _, e := range snap.Entries {
		add(e)
	}
	inIndex := folderSet{}
	for p, n := range by {
		if n.Files > 0 {
			inIndex[p] = true
		}
	}
	if before != nil {
		had := map[string]NotRead{}
		for _, n := range before.NotRead {
			had[n.Path] = n
			// The oldest of what is in a folder not read is what is said of it.
			if f, ok := unread.of(n.Path); ok && n.Files > 0 && n.AsOf > 0 && (by[f].AsOf == 0 || n.AsOf < by[f].AsOf) {
				by[f].AsOf = n.AsOf
			}
		}
		earlier := before.notReadSet()
		for _, e := range before.Entries {
			f, ok := unread.of(e.Path)
			if !ok {
				continue
			}
			if by[f].AsOf == 0 {
				if _, ok := earlier.of(e.Path); !ok {
					by[f].AsOf = before.TakenAt
				}
			}
			if inIndex[f] {
				continue
			}
			add(e)
			if was := had[f].Kept; was != "" {
				by[f].Kept = was
			} else {
				by[f].Kept = snap.ID + keptEnd
				kept = append(kept, e)
			}
		}
	}
	for _, n := range by {
		snap.NotRead = append(snap.NotRead, *n)
	}
	sort.Slice(snap.NotRead, func(i, j int) bool {
		a, b := snap.NotRead[i], snap.NotRead[j]
		if a.Files != b.Files {
			return a.Files > b.Files
		}
		return a.Path < b.Path
	})
	if over := len(snap.NotRead) - notReadMax; over > 0 {
		snap.NotRead = snap.NotRead[:notReadMax]
		snap.NotReadMore += over
	}
	for _, n := range snap.NotRead {
		snap.Earlier += n.Files
		if n.Kept != "" {
			snap.Files += n.Files
			snap.Bytes += n.Bytes
		}
	}
	return kept
}

func (s *snapshot) notReadSet() folderSet {
	out := folderSet{}
	for _, n := range s.NotRead {
		out[n.Path] = true
	}
	return out
}

// keptNames are the files of files last known that s names.
func (s *snapshot) keptNames() []string {
	var out []string
	for _, n := range s.NotRead {
		if n.Kept != "" && !slices.Contains(out, n.Kept) {
			out = append(out, n.Kept)
		}
	}
	return out
}

// readKept adds to s the files last known it names. Of a folder whose file
// of them cannot be read nothing is known.
func (h *History) readKept(s *snapshot) {
	for _, name := range s.keptNames() {
		in, at := folderSet{}, map[string]int{}
		for i, n := range s.NotRead {
			if n.Kept == name {
				in[n.Path], at[n.Path] = true, i
			}
		}
		var entries []Entry
		b, err := readGz(filepath.Join(h.dir, filepath.Base(name)))
		if err != nil || json.Unmarshal(b, &entries) != nil {
			for _, i := range at {
				n := &s.NotRead[i]
				s.Files, s.Bytes, s.Earlier = s.Files-n.Files, s.Bytes-n.Bytes, s.Earlier-n.Files
				*n = NotRead{Path: n.Path}
			}
			continue
		}
		for _, e := range entries {
			if _, ok := in.of(e.Path); ok {
				s.Entries = append(s.Entries, e)
			}
		}
	}
	if len(s.keptNames()) > 0 {
		sortEntries(s.Entries)
	}
}

func sortEntries(entries []Entry) {
	sort.SliceStable(entries, func(i, j int) bool { return lessUTF16(entries[i].Path, entries[j].Path) })
}

// dropKept removes the files of files last known that no snapshot names,
// where every snapshot could be asked. Call with taking.
func (h *History) dropKept() {
	left, _ := filepath.Glob(filepath.Join(h.dir, "*.gz"+tmpEnd))
	for _, f := range left {
		os.Remove(f)
	}
	files, _ := filepath.Glob(filepath.Join(h.dir, "*"+keptEnd))
	if len(files) == 0 {
		return
	}
	snaps, _ := filepath.Glob(filepath.Join(h.dir, "*.json.gz"))
	if len(h.List()) != len(snaps) {
		return
	}
	named := map[string]bool{}
	h.mu.Lock()
	for _, m := range h.metas {
		for _, k := range m.kept {
			named[k] = true
		}
	}
	h.mu.Unlock()
	for _, f := range files {
		if !named[filepath.Base(f)] {
			os.Remove(f)
		}
	}
}

func readGz(file string) ([]byte, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	return io.ReadAll(zr)
}

// writeGz writes v beside file and puts it in its place, so a full disk or a
// stop leaves the one there, or none, and never a part of one. Call with
// taking: what a stop left beside is removed by dropKept.
func writeGz(file string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	zw.Write(b)
	zw.Close()
	tmp := file + tmpEnd
	err = os.WriteFile(tmp, gz.Bytes(), posixaccess.OwnFile(0o644))
	if err == nil {
		err = os.Rename(tmp, file)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// tmpEnd ends the name of a file being written.
const tmpEnd = ".tmp"

// notReadLine is a folder a comparison cannot tell the changes of.
type notReadLine struct {
	Path  string `json:"path"`
	Files int    `json:"files"`
	AsOf  int64  `json:"asOf,omitempty"`
	// Then: it could not be read at the earlier of the two, and the later
	// one names it no more. New: nothing was known of its files, so they are
	// not counted as added. Gone: the later one has no file there.
	Then bool `json:"then,omitempty"`
	New  bool `json:"new,omitempty"`
	Gone bool `json:"gone,omitempty"`
}

// unsure is what a comparison of a with b does not count, since a folder
// could not be read.
type unsure struct {
	a, b       *snapshot
	inA, inB   folderSet
	knownA     map[string]NotRead
	gone, come map[string]int // files by folder not counted
	dirs       [2]map[string]bool
	n          int
}

func newUnsure(a, b *snapshot) *unsure {
	u := &unsure{a: a, b: b, inA: a.notReadSet(), inB: b.notReadSet(), knownA: map[string]NotRead{}, gone: map[string]int{}, come: map[string]int{}}
	for _, n := range a.NotRead {
		u.knownA[n.Path] = n
	}
	return u
}

// alone is whether side (0 is a) has no file beside p and names only some of
// its folders not read, so p's may be one of the rest.
func (u *unsure) alone(side int, s *snapshot, p string) bool {
	if s.NotReadMore == 0 {
		return false
	}
	if u.dirs[side] == nil {
		u.dirs[side] = map[string]bool{}
		for _, e := range s.Entries {
			u.dirs[side][parentPath(e.Path)] = true
		}
	}
	return !u.dirs[side][parentPath(p)]
}

// added is whether b's e, which a has not, is new as far as is known.
func (u *unsure) added(e Entry) bool {
	if _, ok := u.inB.of(e.Path); ok {
		return false
	}
	if f, ok := u.inA.of(e.Path); ok && u.knownA[f].Files == 0 {
		u.come[f]++
		return false
	}
	if u.alone(0, u.a, e.Path) {
		u.n++
		return false
	}
	return true
}

// removed is whether a's e, which b has not, is gone as far as is known.
func (u *unsure) removed(e Entry) bool {
	if f, ok := u.inB.of(e.Path); ok {
		u.gone[f]++
		return false
	}
	if u.alone(1, u.b, e.Path) {
		u.n++
		return false
	}
	return true
}

// lines are the folders to name, those with the most files first.
func (u *unsure) lines() (shown []notReadLine, more int) {
	shown = []notReadLine{}
	for _, n := range u.b.NotRead {
		l := notReadLine{Path: n.Path, Files: n.Files, AsOf: n.AsOf}
		if l.Files == 0 {
			// What the earlier one had of it is the last known.
			l.Files, l.AsOf = u.gone[n.Path], u.a.TakenAt
			if f, ok := u.inA.of(n.Path); ok {
				l.AsOf = u.knownA[f].AsOf
			}
		}
		if l.Files > 0 {
			shown = append(shown, l)
		}
	}
	there := map[string]bool{}
	if len(u.inA) > 0 {
		for _, e := range u.b.Entries {
			if f, ok := u.inA.of(e.Path); ok {
				there[f] = true
			}
		}
	}
	for _, n := range u.a.NotRead {
		if _, ok := u.inB.of(n.Path); ok {
			continue
		}
		if n.Files > 0 {
			shown = append(shown, notReadLine{Path: n.Path, Files: n.Files, AsOf: n.AsOf, Then: true, Gone: !there[n.Path]})
		} else if c := u.come[n.Path]; c > 0 {
			shown = append(shown, notReadLine{Path: n.Path, Files: c, Then: true, New: true})
		}
	}
	sort.SliceStable(shown, func(i, j int) bool { return shown[i].Files > shown[j].Files })
	if len(shown) > notReadShown {
		shown, more = shown[:notReadShown], len(shown)-notReadShown
	}
	return shown, more
}

// levelNotRead is the folder not read that dir is in, and those right in dir.
func (s *snapshot) levelNotRead(dir string) (in *NotRead, here map[string]NotRead) {
	here = map[string]NotRead{}
	f, inside := s.notReadSet().of(dir)
	for _, n := range s.NotRead {
		if inside && n.Path == f {
			in = &NotRead{Path: n.Path, Files: n.Files, Bytes: n.Bytes, AsOf: n.AsOf}
		}
		if n.Path != "" && parentPath(n.Path) == dir {
			here[path.Base(n.Path)] = n
		}
	}
	return in, here
}
