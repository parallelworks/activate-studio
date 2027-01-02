package kb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"

	"github.com/parallelworks/activate-studio/server-go/internal/gufi"
	"github.com/parallelworks/activate-studio/server-go/internal/reach"
	"github.com/parallelworks/activate-studio/server-go/internal/sqliteuri"
)

// TagXattr is the xattr the main library's labels are kept in.
const TagXattr = "user.studio.tags"

const tagDelim = "\x1e"

var (
	tagStrip = regexp.MustCompile(`[^a-z0-9 _-]`)
	tagSpace = regexp.MustCompile(`[` + jsWS + `]+`)
)

// NormalizeTag is tags.ts's normalizeTag.
func NormalizeTag(t string) string {
	s := strings.ToLower(JSTrim(t))
	s = tagStrip.ReplaceAllString(s, "")
	s = tagSpace.ReplaceAllString(s, "-")
	return SliceUTF16(s, 40)
}

func splitTags(v string) []string {
	out := []string{}
	for _, t := range strings.Split(v, ",") {
		if t = JSTrim(t); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// tagMaps are the main library's labels by path from its index, with the
// overlay over them: folders and files apart.
type tagMaps struct {
	dirs, files     map[string][]string
	dirOrd, fileOrd []string
	over            []gufi.LabelEntry // the overlay's files, by path
	at              time.Time
	// err is why the labels could not be read, and part why some of them
	// could not, for a reader that must know (readMaps).
	err  error
	part string
}

func (m *tagMaps) file(p string) ([]string, bool) { v, ok := m.files[p]; return v, ok }

func (m *tagMaps) dir(p string) ([]string, bool) { v, ok := m.dirs[p]; return v, ok }

func (m *tagMaps) set(dir bool, p string, t []string) {
	if dir {
		if _, ok := m.dirs[p]; !ok {
			m.dirOrd = append(m.dirOrd, p)
		}
		m.dirs[p] = t
	} else {
		if _, ok := m.files[p]; !ok {
			m.fileOrd = append(m.fileOrd, p)
		}
		m.files[p] = t
	}
}

// Tags is the labels of the main library (on its files, or in the
// overlay) and of every other library (kept by the Studio).
type Tags struct {
	Roots   Roots
	Overlay *Overlay
	Library *LibraryLabels
	Runner  *gufi.Runner
	Indexer Indexer
	// GufiAvailable is config's GufiAvailable.
	GufiAvailable func() bool
	// FoldersOn is whether the shared library follows its folders'
	// permissions (app.FolderGateOn): Apply then asks the gate itself.
	FoldersOn func() bool

	mu    sync.Mutex
	cache *tagMaps
	// load is the read in flight; gen counts invalidations, so a read
	// that started before one is not kept.
	load *tagLoad
	gen  uint64
	// readHook, when set (tests), runs after a read has its index rows.
	// It is set while reads run, so it is held atomically.
	readHook atomic.Pointer[func()]
	// dirs are index folders read for labels (hitLookup, folderMaps).
	dirs map[string]*indexDir
}

type tagLoad struct {
	done chan struct{}
	m    *tagMaps
}

// Invalidate drops the label maps here and, through the indexer, Node's.
func (t *Tags) Invalidate(ctx context.Context) {
	t.mu.Lock()
	t.cache = nil
	t.load = nil
	t.gen++
	t.mu.Unlock()
	if t.Indexer != nil {
		t.Indexer.Changed(ctx, "tagMaps")
	}
}

func (t *Tags) gufiOK() bool { return t.GufiAvailable != nil && t.GufiAvailable() && t.Runner != nil }

// rows runs one gufi_query over the main index.
func (t *Tags) rows(ctx context.Context, sqlText string) ([][]string, error) {
	out, _, err := t.rowsRead(ctx, sqlText)
	return out, err
}

// rowsRead is rows, and what of the index gufi_query did not read.
func (t *Tags) rowsRead(ctx context.Context, sqlText string) (out [][]string, left unreadRows, err error) {
	res, err := t.Runner.Run(ctx, gufi.Command{Tool: gufi.ToolQuery, Timeout: 60 * time.Second,
		Args: []string{"-n", "8", "-d", tagDelim, "-E", sqlText, t.Roots.GufiIndex}})
	if err != nil {
		return nil, left, err
	}
	if res.ExitCode != 0 && len(res.Stdout) == 0 {
		return nil, left, &os.PathError{Op: "gufi_query", Path: t.Roots.GufiIndex, Err: os.ErrInvalid}
	}
	for _, l := range strings.Split(string(res.Stdout), "\n") {
		if l != "" {
			out = append(out, strings.Split(l, tagDelim))
		}
	}
	u, root := gufi.UnreadOf(res.Stderr, res.StderrCut), jsResolve(t.Roots.GufiIndex, "")
	denied := gufi.Under(root, u.Denied)
	if slices.Contains(denied, "") {
		return nil, left, &os.PathError{Op: "gufi_query", Path: t.Roots.GufiIndex, Err: os.ErrPermission}
	}
	return out, unreadRows{failed: res.ExitCode != 0, cut: u.Cut, folders: append(denied, gufi.Under(root, u.Damaged)...)}, nil
}

// unreadRows is what of the index a gufi_query that gave rows did not
// read: folders, by their paths in it, and whatever it was where it failed.
type unreadRows struct {
	failed, cut bool
	folders     []string
}

// LabelsInPart ends what is said of labels not all read.
const LabelsInPart = "so a labeled file there may be missing"

// said is why the labels of these rows are not all there, "" where they are.
func (u unreadRows) said() string {
	n := len(u.folders)
	what := "a folder of its index"
	switch {
	case n == 0 && !u.failed:
		return ""
	case n == 0:
		return "the labels of a part of its index could not be read, " + LabelsInPart
	case u.cut && n == 1:
		what = "at least one folder of its index"
	case u.cut:
		what = fmt.Sprintf("at least %d folders of its index", n)
	case n > 1:
		what = fmt.Sprintf("%d folders of its index", n)
	}
	such := u.folders[0]
	if such == "" {
		such = "its top folder"
	}
	return "the labels of " + what + " could not be read, such as " + such + ", " + LabelsInPart
}

func (t *Tags) relOf(p string) string {
	idx := jsResolve(t.Roots.GufiIndex, "")
	abs := jsResolve(p, "")
	if strings.HasPrefix(abs, idx+"/") {
		return abs[len(idx)+1:]
	}
	if abs == idx {
		return ""
	}
	return p
}

// sqlTags is every labeled folder ('d') and file ('f') in one walk of the
// index.
const sqlTags = `SELECT 'd', rpath(sname, sroll), CAST(x.value AS TEXT) FROM vrsummary JOIN xattrs_pwd x ON vrsummary.inode = x.inode WHERE CAST(x.name AS TEXT) = '` + TagXattr + `'` +
	` UNION ALL SELECT 'f', rpath(sname, sroll)||'/'||v.name, CAST(x.value AS TEXT) FROM vrpentries v JOIN xattrs_pwd x ON v.inode = x.inode WHERE CAST(x.name AS TEXT) = '` + TagXattr + `';`

func (t *Tags) maps(ctx context.Context) *tagMaps {
	l, c := t.start(ctx)
	if c != nil {
		return c
	}
	<-l.done
	return l.m
}

// start gives the fresh maps, or the read that will give them, starting
// one when none is in flight. The read outlives ctx, so one request's
// end leaves no partial maps for the others that wait on it.
func (t *Tags) start(ctx context.Context) (*tagLoad, *tagMaps) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if c := t.cache; c != nil && time.Since(c.at) < time.Minute {
		return nil, c
	}
	if t.load != nil {
		return t.load, nil
	}
	l := &tagLoad{done: make(chan struct{})}
	t.load = l
	gen := t.gen
	go func() {
		l.m = t.read(context.WithoutCancel(ctx))
		t.mu.Lock()
		if t.load == l {
			t.load = nil
		}
		if t.gen == gen {
			t.cache = l.m
		}
		t.mu.Unlock()
		close(l.done)
	}()
	return l, nil
}

// tagRows is the index's labeled folders, then its labeled files, each
// row a path and its labels.
func (t *Tags) tagRows(ctx context.Context) (dirs, files [][]string) {
	dirs, files, _, _ = t.tagRowsRead(ctx)
	return dirs, files
}

// tagRowsRead is tagRows, what of the index was not read, and why it was
// not read at all.
func (t *Tags) tagRowsRead(ctx context.Context) (dirs, files [][]string, left unreadRows, err error) {
	rows, left, err := t.rowsRead(ctx, sqlTags)
	for _, r := range rows {
		if len(r) < 3 {
			continue
		}
		switch r[0] {
		case "d":
			dirs = append(dirs, r[1:])
		case "f":
			files = append(files, r[1:])
		}
	}
	return dirs, files, left, err
}

func (t *Tags) read(ctx context.Context) *tagMaps {
	m := &tagMaps{dirs: map[string][]string{}, files: map[string][]string{}}
	if t.gufiOK() && !t.folderMaps(ctx, m) {
		t.walkMaps(ctx, m)
	}
	if h := t.readHook.Load(); h != nil && *h != nil {
		(*h)()
	}
	// Overlay entries win over index rows, and give labels before a
	// reindex or without GUFI.
	if !t.Overlay.Empty() {
		for _, e := range t.Overlay.AtPath() {
			m.set(e.Dir, e.Path, e.Tags)
			if !e.Dir {
				m.over = append(m.over, gufi.LabelEntry{Rel: e.Path, Tags: e.Tags})
			}
		}
		slices.SortFunc(m.over, func(a, b gufi.LabelEntry) int { return strings.Compare(a.Rel, b.Rel) })
	}
	if m.err == nil && t.Overlay.Unread() != nil {
		m.err = errOverlay
	}
	m.at = time.Now()
	return m
}

// walkMaps reads the label maps' rows by one walk of the whole index.
func (t *Tags) walkMaps(ctx context.Context, m *tagMaps) {
	dirs, files, left, err := t.tagRowsRead(ctx)
	if err != nil {
		m.err = errLabels("its index could not be read for them")
	} else {
		m.part = left.said()
	}
	for _, r := range dirs {
		m.set(true, t.relOf(r[0]), splitTags(r[1]))
	}
	for _, r := range files {
		m.set(false, t.relOf(r[0]), splitTags(r[1]))
	}
}

// ReadTags is readTags: the xattr labels of one file.
func ReadTags(abs string) []string {
	v, ok := getXattr(abs, TagXattr)
	if !ok {
		return []string{}
	}
	return splitTags(v)
}

// ReadBatch is readTagsBatch: each path's own labels from its xattr, the
// overlay's where it has some.
func (t *Tags) ReadBatch(abs []string) map[string][]string {
	out := map[string][]string{}
	for _, p := range abs {
		if v, ok := getXattr(p, TagXattr); ok {
			out[p] = splitTags(v)
		}
	}
	if !t.Overlay.Empty() {
		for _, p := range abs {
			if ov, ok := t.Overlay.GetAbs(p); ok {
				out[p] = ov
			}
		}
	}
	return out
}

// Effective is effectiveTags: a main-library path's own labels and those
// it inherits from the folders above it.
func (t *Tags) Effective(ctx context.Context, rel string) *Obj {
	if file, dir, ok := t.hitLookup([]string{rel}, true); ok {
		return effectiveOf(rel, file, dir)
	}
	m := t.maps(ctx)
	return effectiveOf(rel, m.file, m.dir)
}

func effectiveOf(rel string, file, dir func(string) ([]string, bool)) *Obj {
	own, ok := file(rel)
	if !ok {
		own, ok = dir(rel)
	}
	if !ok || own == nil {
		own = []string{}
	}
	ownSet := setOf(own)
	inherited := []string{}
	seen := map[string]bool{}
	for _, a := range withAncestors(rel) {
		v, _ := dir(a)
		for _, x := range v {
			if !seen[x] {
				seen[x] = true
				if !ownSet[x] {
					inherited = append(inherited, x)
				}
			}
		}
	}
	return O("own", own, "inherited", inherited)
}

// LabelsFor is annotateHits's labels for main-library paths: each path's
// own labels and every ancestor folder's. They are read for those paths
// alone (hitLookup), so a search costs its hits, not the library; the
// label maps answer when that cannot.
func (t *Tags) LabelsFor(ctx context.Context, paths []string) [][]string {
	if file, dir, ok := t.hitLookup(paths, false); ok {
		return labelsOf(paths, file, dir)
	}
	m := t.maps(ctx)
	return labelsOf(paths, m.file, m.dir)
}

func labelsOf(paths []string, file, dir func(string) ([]string, bool)) [][]string {
	out := make([][]string, len(paths))
	for i, p := range paths {
		var tags []string
		seen := map[string]bool{}
		add := func(v []string) {
			for _, x := range v {
				if !seen[x] {
					seen[x] = true
					tags = append(tags, x)
				}
			}
		}
		v, _ := file(p)
		add(v)
		for _, a := range withAncestors(p) {
			v, _ := dir(a)
			add(v)
		}
		if tags == nil {
			tags = []string{}
		}
		out[i] = tags
	}
	return out
}

// AnnotateHits is tags.ts's annotateHits for any hit type: path reads a
// hit's main-library path, with sets its labels. With filter, only the
// hits carrying one of those labels are kept.
func AnnotateHits[T any](ctx context.Context, t *Tags, hits []T, path func(T) string, with func(T, []string) T, filter []string) []T {
	paths := make([]string, len(hits))
	for i, h := range hits {
		paths[i] = path(h)
	}
	labels := t.LabelsFor(ctx, paths)
	return keepLabeled(hits, labels, with, filter)
}

// AnnotateLibraryHits is libraryLabels.ts's annotateLibraryHits: hits of
// libraries other than the main one with the labels kept for them, added
// to the hit's own (have). With filter, only those carrying one.
func AnnotateLibraryHits[T any](t *Tags, hits []T, library func(T) string, path func(T) string, have func(T) []string, with func(T, []string) T, filter []string) []T {
	maps := map[string]map[string][]string{}
	labels := make([][]string, len(hits))
	for i, h := range hits {
		id := library(h)
		m, ok := maps[id]
		if !ok {
			m = t.Library.Map(id)
			maps[id] = m
		}
		var tags []string
		seen := map[string]bool{}
		add := func(v []string) {
			for _, x := range v {
				if !seen[x] {
					seen[x] = true
					tags = append(tags, x)
				}
			}
		}
		add(have(h))
		add(m[path(h)])
		parts := strings.Split(path(h), "/")
		for j := 0; j < len(parts); j++ {
			add(m[strings.Join(parts[:j], "/")])
		}
		if tags == nil {
			tags = []string{}
		}
		labels[i] = tags
	}
	return keepLabeled(hits, labels, with, filter)
}

func keepLabeled[T any](hits []T, labels [][]string, with func(T, []string) T, filter []string) []T {
	var want []string
	for _, f := range filter {
		if n := NormalizeTag(f); n != "" {
			want = append(want, n)
		}
	}
	out := make([]T, 0, len(hits))
	for i, h := range hits {
		if len(filter) > 0 {
			has := setOf(labels[i])
			ok := false
			for _, w := range want {
				if has[w] {
					ok = true
					break
				}
			}
			if !ok {
				continue
			}
		}
		out = append(out, with(h, labels[i]))
	}
	return out
}

// Vocabulary is GET /api/tags's counts: the main library's labels from its
// index, then the other libraries', most used first.
func (t *Tags) Vocabulary(ctx context.Context, others []Library) []*Obj {
	return t.VocabularyKeeping(ctx, others, nil)
}

// VocabularyKeeping is Vocabulary with the main library's labels counted
// only on the folders and files keep says (nil: every one).
func (t *Tags) VocabularyKeeping(ctx context.Context, others []Library, keep func(rel string, dir bool) bool) []*Obj {
	return t.vocabularyOf(t.maps(ctx), others, keep)
}

// VocabularyFrom is Vocabulary with the main library's labels from m (a
// person's reading of it, PersonLabelsOf), the others' as kept.
func (t *Tags) VocabularyFrom(m *LabelMap, others []Library) []*Obj {
	return t.vocabularyOf(m, others, nil)
}

func (t *Tags) vocabularyOf(m *tagMaps, others []Library, keep func(rel string, dir bool) bool) []*Obj {
	counts := &orderedCounts{}
	for _, p := range m.dirOrd {
		if keep != nil && !keep(p, true) {
			continue
		}
		for _, x := range m.dirs[p] {
			counts.add(x, 1)
		}
	}
	for _, p := range m.fileOrd {
		if keep != nil && !keep(p, false) {
			continue
		}
		for _, x := range m.files[p] {
			counts.add(x, 1)
		}
	}
	ids := make([]string, len(others))
	for i, l := range others {
		t.Library.Prune(l, false)
		ids[i] = l.StateKey()
	}
	t.Library.Counts(ids, counts)
	keys := append([]string(nil), counts.keys...)
	// Most used first, then by name. Node leaves labels used equally often
	// in the order GUFI's threads returned their rows, which changes from
	// one visit to the next; here the order is fixed (docs/GO-PORT.md).
	sort.SliceStable(keys, func(i, j int) bool {
		if ni, nj := counts.n[keys[i]], counts.n[keys[j]]; ni != nj {
			return ni > nj
		}
		return keys[i] < keys[j]
	})
	out := make([]*Obj, len(keys))
	for i, k := range keys {
		out[i] = O("tag", k, "count", counts.n[k])
	}
	return out
}

// Apply is applyTagsCore: add and remove labels on main-library paths, on
// each file's xattr or, where the filesystem refuses, in the overlay; then
// the index's label rows are updated in place, and a path where that
// fails is re-indexed. It answers each path's labels after.
func (t *Tags) Apply(ctx context.Context, rawPaths, addRaw, removeRaw []string) (*Obj, error) {
	// Every path is in the shared library: a request the gate closed, or
	// one it never saw while the setting is on, changes none (foldergate).
	if err := foldergate.Require(ctx, t.FoldersOn != nil && t.FoldersOn()); err != nil {
		return nil, err
	}
	paths := rawPaths[:min(len(rawPaths), 1000)]
	add, remove := normalizeAll(addRaw), normalizeAll(removeRaw)
	if len(paths) == 0 || (len(add) == 0 && len(remove) == 0) {
		return nil, Error(400, "paths and add or remove required")
	}
	if LabelsChanged != nil {
		// Before the labels are read, and after: a folder may be indexed
		// again in between.
		rels := make([]string, len(paths))
		for i, p := range paths {
			rels[i] = trimSlashes(p)
		}
		LabelsChanged(rels, true)
		defer LabelsChanged(rels, false)
	}
	updated := O()
	values := map[string][]string{}
	cleanedAll := make([]string, 0, len(paths))
	removeSet := setOf(remove)
	for _, rel := range paths {
		cleaned := trimSlashes(rel)
		if protected(cleaned) {
			return nil, Error(400, "not taggable: %s", cleaned)
		}
		abs, err := Resolve(cleaned, t.Roots.KBRoot)
		if err != nil {
			return nil, err
		}
		if _, err := reach.Stat(t.Roots.KBRoot, abs); err != nil {
			return nil, Error(404, "no such file: %s", cleaned)
		}
		// The file labelled is the one opened; one that cannot be opened
		// keeps its labels in the overlay.
		at := ""
		f, err := reach.Open(t.Roots.KBRoot, abs)
		if reach.Refused(err) {
			return nil, err
		} else if err == nil {
			at = f.Path()
		}
		current, ok := t.Overlay.Get(cleaned)
		if !ok {
			current = ReadTags(at)
		}
		var next []string
		for _, x := range current {
			if !removeSet[x] {
				next = append(next, x)
			}
		}
		next = uniq(append(next, add...))
		var onFs bool
		if len(next) == 0 {
			removeXattr(at, TagXattr)
			onFs = true
		} else {
			onFs = putXattr(at, next)
		}
		if f != nil {
			f.Close()
		}
		if onFs {
			t.Overlay.Set(cleaned, nil)
		} else {
			t.Overlay.Set(cleaned, next)
		}
		updated.Set(cleaned, next)
		values[cleaned] = next
		cleanedAll = append(cleanedAll, cleaned)
	}
	failed, _ := t.upsertIndexTags(cleanedAll, values)
	for _, rel := range failed {
		// Best effort: the label is already kept; a reindex that fails (no
		// GUFI yet) does not fail the apply.
		abs, _ := Resolve(rel, t.Roots.KBRoot)
		if st, err := os.Stat(abs); err == nil && st.IsDir() {
			ReindexForDir(ctx, t.Indexer, rel)
		} else {
			ReindexForFile(ctx, t.Indexer, rel)
		}
	}
	t.Invalidate(ctx)
	return updated, nil
}

func normalizeAll(v []string) []string {
	out := []string{}
	for _, x := range v {
		if n := NormalizeTag(x); n != "" {
			out = append(out, n)
		}
	}
	return out
}

// LabelWithheld is index's: for a change of labels, which files' labels stay
// out of their folder's database, db, since more people can read that than
// the file (docs/ACCESS-CONTROL.md), asked of the file and its folder
// opened. Nil, or a nil answer, is none.
var LabelWithheld func() func(dir, file *os.File, db string) bool

// LabelsChanged is index's: a person changes the labels of rels, so none
// noted of the files there before is carried over to them (CarryOver).
// before is whether the labels are still to be read.
var LabelsChanged func(rels []string, before bool)

// PathsAsked, for tests, is called as PathsOf asks the index.
var PathsAsked func()

// RefuseXattrs, for tests, makes every disk one that takes no labels.
var RefuseXattrs atomic.Bool

func putXattr(at string, tags []string) bool {
	return !RefuseXattrs.Load() && setXattr(at, TagXattr, strings.Join(tags, ","))
}

// CarryOver puts tags, the labels of the file rel was before a program saved
// it as a new one (was: the old file's inode), on the file there now, which
// must be id. indexed is whether the index has them too.
func (t *Tags) CarryOver(rel string, tags []string, id Identity, was string) (indexed bool, err error) {
	abs, err := Resolve(rel, t.Roots.KBRoot)
	if err != nil {
		return false, err
	}
	f, err := reach.Open(t.Roots.KBRoot, abs)
	if err != nil {
		return false, err
	}
	defer f.Close()
	at := f.Path()
	if now, ok := Identify(at); !ok || now != id {
		return false, errors.New("it changed again meanwhile")
	}
	if putXattr(at, tags) {
		t.Overlay.replace(rel, nil, was)
	} else if err := t.Overlay.replace(rel, tags, was); err != nil {
		return false, err
	}
	failed, _ := t.upsertIndexTags([]string{rel}, map[string][]string{rel: tags})
	return len(failed) == 0, nil
}

// PathsOf is where the index has each of inodes, and whether all of the
// index was read for them.
func (t *Tags) PathsOf(ctx context.Context, inodes []string) (at map[string][]string, all bool) {
	if PathsAsked != nil {
		PathsAsked()
	}
	at = map[string][]string{}
	for some := range slices.Chunk(inodes, 500) {
		rows, left, err := t.rowsRead(ctx, "SELECT rpath(sname, sroll)||'/'||name, CAST(inode AS TEXT) FROM vrpentries WHERE CAST(inode AS TEXT) IN ('"+strings.Join(some, "','")+"');")
		if err != nil || left.said() != "" {
			return at, false
		}
		for _, r := range rows {
			if len(r) >= 2 {
				at[r[1]] = append(at[r[1]], t.relOf(r[0]))
			}
		}
	}
	return at, true
}

// upsertIndexTags writes the label rows straight into the per-directory
// index dbs, under the inode the index has for the path (a folder copied
// or restored since it was indexed has new inodes on disk). It returns
// the paths that could not be updated in place, and how many it wrote: one
// whose row holds its labels already is left as it is.
func (t *Tags) upsertIndexTags(rels []string, tags map[string][]string) (failed []string, wrote int) {
	var withheld func(dir, file *os.File, db string) bool
	if LabelWithheld != nil {
		withheld = LabelWithheld()
	}
	for _, rel := range rels {
		put, ok := t.upsertOne(rel, strings.Join(tags[rel], ","), withheld)
		if !ok {
			failed = append(failed, rel)
		} else if put {
			wrote++
		}
	}
	return failed, wrote
}

// LabelAsked, for tests, is called once whether a label may go into the
// database db was asked, before it is written.
var LabelAsked func(db string)

func (t *Tags) upsertOne(rel, value string, withheld func(dir, file *os.File, db string) bool) (wrote, ok bool) {
	abs, err := Resolve(rel, t.Roots.KBRoot)
	if err != nil {
		return false, false
	}
	st, err := os.Stat(abs)
	if err != nil {
		return false, false
	}
	dir := filepath.Dir(rel)
	if dir == "." {
		dir = ""
	}
	db := filepath.Join(t.Roots.GufiIndex, dir, "db.db")
	if st.IsDir() {
		db = filepath.Join(t.Roots.GufiIndex, rel, "db.db")
	}
	if !exists(db) {
		return false, false
	}
	// Where a label may be withheld, it is of the file opened in its folder
	// opened, and goes on its own row alone (below).
	var opened, checked os.FileInfo
	if withheld != nil {
		// The database asked about: the one written below must be it
		// (checked again once its write lock is held).
		if checked, err = os.Stat(db); err != nil {
			return false, false
		}
	}
	if !st.IsDir() && withheld != nil {
		dir, err := reach.OpenDir(t.Roots.KBRoot, filepath.Dir(abs))
		if err != nil {
			return false, false
		}
		defer dir.Close()
		file, err := dir.OpenIn(filepath.Base(abs))
		if err != nil {
			return false, false
		}
		defer file.Close()
		if opened, err = file.Stat(); err != nil || !opened.Mode().IsRegular() {
			return false, false
		}
		if value != "" && withheld(dir.File.File, file.File, db) {
			value = ""
		}
	}
	if withheld != nil && LabelAsked != nil {
		LabelAsked(db)
	}
	opts := "_pragma=busy_timeout(5000)"
	if withheld != nil {
		// A label taken off leaves the pages it was on, and the write lock
		// is taken at once, for PrivateJournal.
		opts += "&_pragma=secure_delete(1)&" + sqliteuri.Immediate
	}
	conn, err := sql.Open("sqlite", sqliteuri.File(db, opts))
	if err != nil {
		return false, false
	}
	defer conn.Close()
	var inode string
	if st.IsDir() {
		err = conn.QueryRow("SELECT CAST(inode AS TEXT) FROM summary WHERE isroot = 1 LIMIT 1").Scan(&inode)
	} else {
		err = conn.QueryRow("SELECT CAST(inode AS TEXT) FROM entries WHERE name = ? LIMIT 1", filepath.Base(rel)).Scan(&inode)
	}
	if err != nil {
		return false, false
	}
	if opened != nil && inode != strconv.FormatUint(fileIno(abs, opened), 10) {
		// Another file than the one the index has there: the next sync
		// indexes it, and the overlay's label goes on its row then.
		return false, false
	}
	if hasLabels(conn, inode, value) {
		// Nothing to write, where the database read is still the one asked
		// about (below).
		if withheld != nil {
			if now, err := os.Stat(db); err != nil || !os.SameFile(checked, now) {
				return false, false
			}
		}
		return false, true
	}
	tx, err := conn.Begin()
	if err != nil {
		return false, false
	}
	unused := func() {}
	if withheld != nil {
		// The connection opened the database by its path, which a sync may
		// have swapped since it was asked about. With the write lock held (the
		// transaction is IMMEDIATE), the database at the path is still the one
		// asked about, so the one opened before is too: a tree swapped out is
		// never swapped back. SQLite cannot be handed the file opened for
		// the question (/proc/self/fd/N would put its journal in /proc).
		if now, err := os.Stat(db); err != nil || !os.SameFile(checked, now) {
			tx.Rollback()
			return false, false
		}
		// Other accounts read this database by its access list.
		if unused, err = sqliteuri.PrivateJournal(db); err != nil {
			tx.Rollback()
			return false, false
		}
	}
	if _, err := tx.Exec("DELETE FROM xattrs_pwd WHERE CAST(inode AS TEXT) = ? AND CAST(name AS TEXT) = 'user.studio.tags'", inode); err != nil {
		unused()
		tx.Rollback()
		return false, false
	}
	if value != "" {
		if _, err := tx.Exec("INSERT INTO xattrs_pwd (inode, name, value) VALUES (?, 'user.studio.tags', ?)", inode, value); err != nil {
			unused()
			tx.Rollback()
			return false, false
		}
	}
	unused()
	if tx.Commit() != nil {
		return false, false
	}
	return true, true
}

// hasLabels is whether the index row of inode holds the labels in value and
// no others.
func hasLabels(conn *sql.DB, inode, value string) bool {
	rows, err := conn.Query("SELECT CAST(value AS TEXT) FROM xattrs_pwd WHERE CAST(inode AS TEXT) = ? AND CAST(name AS TEXT) = '"+TagXattr+"'", inode)
	if err != nil {
		return false
	}
	defer rows.Close()
	var held []string
	for rows.Next() {
		var v string
		if rows.Scan(&v) != nil {
			return false
		}
		held = append(held, v)
	}
	if rows.Err() != nil {
		return false
	}
	if value == "" {
		return len(held) == 0
	}
	return len(held) == 1 && slices.Equal(splitTags(held[0]), splitTags(value))
}

type indexRow struct {
	rel, inode string
	dir        bool
}

// ReapplyOverlay is reapplyTagOverlay, for the index track to run after an
// index job (indexing.ts's afterChange): overlay labels re-attached to a
// rebuilt index by inode, below prefix ("" is the whole index, which also
// prunes the overlay). It returns how many paths were written: those whose
// labels the index lacked or had otherwise.
func (t *Tags) ReapplyOverlay(ctx context.Context, prefix string, leftOut bool) int {
	if t.Overlay.Empty() || !t.gufiOK() {
		return 0
	}
	var rows []indexRow
	dirs, dirsLeft, dirsErr := t.rowsRead(ctx, "SELECT rpath(sname, sroll), CAST(inode AS TEXT) FROM vrsummary;")
	for _, r := range dirs {
		if len(r) >= 2 {
			rows = append(rows, indexRow{t.relOf(r[0]), r[1], true})
		}
	}
	files, filesLeft, filesErr := t.rowsRead(ctx, "SELECT rpath(sname, sroll)||'/'||name, CAST(inode AS TEXT) FROM vrpentries;")
	for _, r := range files {
		if len(r) >= 2 {
			rows = append(rows, indexRow{t.relOf(r[0]), r[1], false})
		}
	}
	whole := !leftOut && dirsErr == nil && filesErr == nil && dirsLeft.said() == "" && filesLeft.said() == ""
	updated := t.Overlay.reapply(rows, trimSlashes(prefix), whole)
	rels := make([]string, 0, len(updated))
	for r := range updated {
		rels = append(rels, r)
	}
	sort.Strings(rels)
	_, wrote := t.upsertIndexTags(rels, updated)
	t.Invalidate(ctx)
	return wrote
}

var recoverSplit = regexp.MustCompile(`[,` + jsWS + `]+`)

// Recover is recoverOverlayFromIndex: overlay entries rebuilt from the
// label rows the index still carries, when the overlay was lost.
func (t *Tags) Recover(ctx context.Context) int {
	if !t.gufiOK() {
		return 0
	}
	dirs, files := t.tagRows(ctx)
	adopted := 0
	for _, r := range append(dirs, files...) {
		if len(r) < 2 {
			continue
		}
		var tags []string
		for _, x := range recoverSplit.Split(r[1], -1) {
			if n := NormalizeTag(x); n != "" {
				tags = append(tags, n)
			}
		}
		if len(tags) > 0 && t.Overlay.Adopt(t.relOf(r[0]), tags) {
			adopted++
		}
	}
	if adopted > 0 {
		t.Invalidate(ctx)
	}
	return adopted
}

// Counts is each label in the main library and how many folders and files
// carry it, in first-seen order over folders, then files (the chat's
// get_labels and labeling.ts's vocabulary).
func (t *Tags) Counts(ctx context.Context) (labels []string, counts map[string]int) {
	m := t.maps(ctx)
	counts = map[string]int{}
	add := func(tags []string) {
		for _, tag := range tags {
			if _, ok := counts[tag]; !ok {
				labels = append(labels, tag)
			}
			counts[tag]++
		}
	}
	for _, p := range m.dirOrd {
		add(m.dirs[p])
	}
	for _, p := range m.fileOrd {
		add(m.files[p])
	}
	return labels, counts
}

// ApplyLabelsIn is tags.ts's applyLabelsIn for a library this host knows,
// by id ("" is the main one): each path's labels after the change, in the
// order applied, and where they are kept ("files" or "studio"). known is
// false for a library only Node knows (a viewer's own, over ssh or pw).
func (m *Module) ApplyLabelsIn(ctx context.Context, id string, rels, add, remove []string) (keys []string, updated map[string][]string, stored, label string, known bool, err error) {
	lib, ok, err := m.Libs.Get(id)
	if err != nil || !ok {
		return nil, nil, "", "", ok, err
	}
	keys, updated, stored, err = m.ApplyLabelsInLibrary(ctx, lib, rels, add, remove)
	return keys, updated, stored, lib.Label, true, err
}

// ApplyLabelsInLibrary is applyLabelsIn for a library already resolved, such
// as a viewer's own library on another system, which Libs does not hold.
func (m *Module) ApplyLabelsInLibrary(ctx context.Context, lib Library, rels, add, remove []string) (keys []string, updated map[string][]string, stored string, err error) {
	updated = map[string][]string{}
	if lib.ID == PrimaryID {
		o, err := m.Tags.Apply(ctx, rels, add, remove)
		if err != nil {
			return nil, nil, "", err
		}
		for _, k := range o.keys {
			updated[k] = o.vals[k].([]string)
		}
		return o.keys, updated, "files", nil
	}
	got, err := m.applyLibraryLabels(lib, rels, add, remove)
	if err != nil {
		return nil, nil, "", err
	}
	for _, rel := range rels {
		if _, ok := got[rel]; ok && !slices.Contains(keys, rel) {
			keys = append(keys, rel)
		}
	}
	return keys, got, "studio", nil
}
