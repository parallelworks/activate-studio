package kb

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/parallelworks/activate-studio/server-go/internal/appstore"
	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/reach"
)

// A library the Studio builds of a folder on this computer is read only,
// unless, on a Studio nobody signs in to, the person chose Read and write
// for it (libraries.WriteChoice). Then the Library writes its files here,
// as the main library's are written, through the same Files with the
// library's own folder, index and caches (Local, LocalFiles): never over
// something there, a copy named only once whole, a write the stop waits
// for. Its index follows each write by itself (LocalFollow).

// LocalHooks are what the module that keeps the libraries (libapi) tells
// this package about them, set once it is up (SetLocalHooks); any left
// nil does nothing, and none may be written.
type LocalHooks struct {
	// Allowed says whether a library may be written here at all: a
	// Studio nobody signs in to.
	Allowed func() bool
	// Follow asks the index of lib, and of every other library here that
	// holds the same files, to follow a write at rels (paths in lib),
	// soon and joined with the writes about it.
	Follow func(lib Library, rels []string)
	// MainFollowed is told the top-level folders of the main library, and
	// whether its own files, that its index re-indexes after a write, so
	// the other indexes here that hold them follow too.
	MainFollowed func(rels []string, top bool)
	// Landed is told the files a transfer wrote in, or removed from, a
	// library other than the main one (by id).
	Landed func(id string, rels []string)
	// Writable says whether the library id, built here, was chosen Read
	// and write and may be (libraries.WriteChoice).
	Writable func(id string) bool
	// Roots are the folders of the libraries built here, which a copy may
	// have been made in.
	Roots func() []string
	// Holds is, for one call that renames, moves or deletes in the
	// library lib, the check of each folder or link abs it would take
	// away: why it may not be, since it is or holds the folder of another
	// library of this Studio, or that folder, as the library was given it,
	// goes through the link. who is who asks, nil where nobody is known.
	// The libraries' folders are read once, when the call first asks. ""
	// where none holds.
	Holds func(lib Library, who *auth.User) func(abs string, link bool) string
	// Held is why nothing may be written in the folder of library id (the
	// main one or one built here) now, "" where it may
	// (libraries.Registry.HeldWhy): a folder a sync found empty that is not
	// the one indexed, so most likely a drive not connected. The libraries
	// this module hands out carry it as their ReadOnlyWhy, so every write
	// through them refuses with it.
	Held func(id string) string
	// HeldAt is Held for a write at rel in library id's folder: also a
	// folder in it that a sync keeps and found another than the one indexed
	// (libraries.Registry.HeldWhyAt). The places that resolve the path a
	// write lands at ask it (heldAt).
	HeldAt func(id, rel string) string
}

// heldAt refuses a write at rel in library id's folder where HeldAt says
// so. Asked where a write's path is resolved: an upload's folder and each
// file in it, a move's or copy's folder, a text saved, and every write in
// a library of a folder on this computer (localFiles.abs).
func heldAt(id, rel string) error { return HeldAt(id, rel) }

// HeldAt is heldAt, for writes that resolve their path outside this
// package (the assistant's in the main library).
func HeldAt(id, rel string) error {
	h := hooks()
	if h.HeldAt == nil {
		return nil
	}
	if why := h.HeldAt(id, rel); why != "" {
		return Error(403, "%s", why)
	}
	return nil
}

// held is LocalHooks.Held of lib, "" where unset or for a library not on
// this computer.
func held(lib Library) string {
	h := hooks()
	if h.Held == nil || lib.Site != "" || lib.SourceRoot == "" {
		return ""
	}
	return h.Held(lib.ID)
}

// withHeld is lib, read only with the reason where held says so.
func withHeld(lib Library) Library {
	if why := held(lib); why != "" {
		lib.Writable, lib.Local, lib.AddOnly, lib.ReadOnlyWhy, lib.Held = false, false, false, why, true
	}
	return lib
}

// localHooks is read from requests and from index work that may outlive
// them, so it changes as a whole.
var localHooks atomic.Pointer[LocalHooks]

// SetLocalHooks sets the hooks.
func SetLocalHooks(h *LocalHooks) { localHooks.Store(h) }

func hooks() LocalHooks {
	if h := localHooks.Load(); h != nil {
		return *h
	}
	return LocalHooks{}
}

// LocalAllowed is LocalHooks.Allowed, false where unset.
func LocalAllowed() bool { h := hooks(); return h.Allowed != nil && h.Allowed() }

// LocalFollow is LocalHooks.Follow.
func LocalFollow(lib Library, rels []string) {
	if h := hooks(); h.Follow != nil {
		h.Follow(lib, rels)
	}
}

// LocalLanded is LocalHooks.Landed.
func LocalLanded(id string, rels []string) {
	if h := hooks(); h.Landed != nil {
		h.Landed(id, rels)
	}
}

func mainFollowed(rels []string, top bool) {
	if h := hooks(); h.MainFollowed != nil {
		h.MainFollowed(rels, top)
	}
}

// followingIndexer is the main library's Indexer, which tells
// MainFollowed what it re-indexes after a write.
type followingIndexer struct{ Indexer }

func (f followingIndexer) IndexDir(ctx context.Context, rel string) (int64, error) {
	ms, err := f.Indexer.IndexDir(ctx, rel)
	mainFollowed([]string{rel}, false)
	return ms, err
}

func (f followingIndexer) IndexRootDB(ctx context.Context) (int64, error) {
	ms, err := f.Indexer.IndexRootDB(ctx)
	mainFollowed(nil, true)
	return ms, err
}

// LocalFiles is the SpaceFS (and Copier, and TextFS) of such a library;
// set by the module.
var LocalFiles interface {
	SpaceFS
	Copier
	TextFS
}

type localFiles struct{ m *Module }

// files is the Files that writes in lib, or why it may not.
func (l localFiles) files(lib Library) (*Files, error) {
	if !lib.Local || lib.SourceRoot == "" || lib.Elsewhere() || !LocalAllowed() {
		return nil, Error(403, "%s is read only", lib.Label)
	}
	m := l.m
	roots := m.Roots
	roots.KBRoot, roots.GufiIndex = lib.SourceRoot, lib.IndexRoot
	return &Files{Roots: roots, Previews: m.Previews, Indexer: NoIndexer{}, Links: m.Links, Lib: lib.ID, Cache: lib.CacheRoot}, nil
}

// abs is rel in lib's folder, refused where a write there would reach an
// app's own store, or a folder held (heldAt).
func (l localFiles) abs(f *Files, rel string) (string, error) {
	abs, err := f.abs(rel)
	if err != nil {
		return "", err
	}
	if err := heldAt(f.libID(), rel); err != nil {
		return "", err
	}
	if why := appstore.Store(abs); why != "" {
		return "", Error(403, "%s", why)
	}
	return abs, nil
}

// cannotWrite is err, where the file system refused a write: that the
// account cannot write in the folder, where a bare refusal would say it
// cannot open it (apierr.PermissionMessage).
func cannotWrite(err error) error {
	if err != nil && errors.Is(err, fs.ErrPermission) {
		return Error(403, "Permission denied: the account the Studio runs as cannot write in this folder.")
	}
	return err
}

// ownFolder refuses the library's own folder, which is never renamed,
// moved or deleted.
const ownFolder = "This is the library's own folder, which Studio does not rename, move or delete."

// keep refuses a rename, move or delete of the library's own folder. An
// app's store and a folder that holds another library's are refused by
// Files itself (Files.Keep), as in the main library.
func (l localFiles) keep(f *Files, rel string) error {
	if strings.Trim(path.Clean("/"+filepath.ToSlash(rel)), "/") == "" {
		return Error(400, "%s", ownFolder)
	}
	abs, err := f.abs(rel)
	switch {
	case reach.Refused(err):
		// A link the library does not follow, deleted as the link it is
		// (linkOr); the call itself judges it.
		return nil
	case err != nil:
		return err
	case filepath.Clean(abs) == filepath.Clean(f.Roots.KBRoot):
		return Error(400, "%s", ownFolder)
	}
	return nil
}

// keeping is the check of one call's renames, moves and deletes in the
// library id: an app's store, for any path, and another library's folder,
// for a folder or a link alone, which is all that may hold one. The
// libraries' folders are read once, when the call first needs them.
type keeping struct {
	id    string
	who   *auth.User
	once  sync.Once
	holds func(abs string, link bool) string
}

// why is why abs may not be renamed, moved or deleted, and the status a
// refusal has: 403 for an app's store, 409 for another library. A link is
// looked at as the link it is, not as what it points at. "" where none
// holds, and for a path not there.
func (k *keeping) why(abs string) (string, int) {
	st, err := os.Lstat(abs)
	if errors.Is(err, fs.ErrNotExist) {
		return "", 0
	}
	link := err == nil && st.Mode()&os.ModeSymlink != 0
	why := ""
	if link {
		why = appstore.KeepLink(abs)
	} else {
		why = appstore.Keep(abs)
	}
	if why != "" {
		return why, 403
	}
	if err == nil && !link && !st.IsDir() {
		return "", 0
	}
	k.once.Do(func() {
		if h := hooks(); h.Holds != nil {
			k.holds = h.Holds(Library{ID: k.id}, k.who)
		}
	})
	if k.holds == nil {
		return "", 0
	}
	if why := k.holds(abs, link); why != "" {
		return why, 409
	}
	return "", 0
}

// LocalKeeper is, for one transfer's plan or run, why it may not take rel
// out of the library id (the main library or one built here) at root, or
// delete in it what its source does not have: own says rel is moved
// itself, so the library's own folder is refused too. who is who asks, as
// for LocalHooks.Holds. "" where none holds.
func LocalKeeper(id, root string, who *auth.User) func(rel string, own bool) string {
	k := &keeping{id: id, who: who}
	return func(rel string, own bool) string {
		rel = strings.Trim(path.Clean("/"+filepath.ToSlash(rel)), "/")
		if own && rel == "" {
			return ownFolder
		}
		why, _ := k.why(filepath.Join(root, filepath.FromSlash(rel)))
		return why
	}
}

func (l localFiles) List(r *http.Request, lib Library, rel string) ([]Entry, error) {
	f, err := l.files(lib)
	if err != nil {
		return nil, err
	}
	if _, err := f.abs(rel); err != nil {
		return nil, err
	}
	return ListDir(trimSlashes(rel), f.Roots.KBRoot, false)
}

func (l localFiles) Mkdir(r *http.Request, lib Library, rel string) (err error) {
	defer func() { err = cannotWrite(err) }()
	f, err := l.files(lib)
	if err != nil {
		return err
	}
	if _, err := l.abs(f, rel); err != nil {
		return err
	}
	_, _, err = f.TargetDir(r.Context(), rel)
	return err
}

func (l localFiles) Put(r *http.Request, lib Library, rel string, src io.Reader, max int64) (err error) {
	defer func() { err = cannotWrite(err) }()
	f, err := l.files(lib)
	if err != nil {
		return err
	}
	dest, err := l.abs(f, rel)
	if err != nil {
		return err
	}
	if _, _, err := f.TargetDir(r.Context(), trimSlashes(path.Dir("/"+rel))); err != nil {
		return err
	}
	if st, err := os.Lstat(dest); err == nil && st.IsDir() {
		return Error(409, "%s is already there and is a folder", rel)
	}
	rewrote := f.rewriting(rel, dest)
	err = f.change(dest, func(p string) error { return saveLimited(p, src, max, false) })
	if errors.Is(err, errInternal) && strings.Contains(err.Error(), "too large") {
		return Error(413, "%s is larger than the most a file added here may be", path.Base(rel))
	}
	if err != nil {
		return err
	}
	rewrote()
	return nil
}

// partsDir is dir, a place StartParts made in lib's folder, or a refusal.
func (l localFiles) partsDir(f *Files, dir string) (string, error) {
	dir = filepath.Clean(dir)
	rel, err := filepath.Rel(f.Roots.KBRoot, dir)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") || !strings.HasPrefix(filepath.Base(dir), partsPrefix) {
		return "", Error(400, "not a place for the parts of a file")
	}
	return dir, nil
}

func (l localFiles) StartParts(r *http.Request, lib Library, rel string, size, need int64) (_ string, err error) {
	defer func() { err = cannotWrite(err) }()
	f, err := l.files(lib)
	if err != nil {
		return "", err
	}
	dest, err := l.abs(f, rel)
	if err != nil {
		return "", err
	}
	if st, err := os.Lstat(dest); err == nil && st.IsDir() {
		return "", Error(409, "%s is already there and is a folder", rel)
	}
	at := filepath.Dir(dest)
	for !statOK(at) && filepath.Dir(at) != at {
		at = filepath.Dir(at)
	}
	if free, ok := FreeBytes(at); ok && free < need {
		return "", NoRoom(size, free-(need-size))
	}
	if _, _, err := f.TargetDir(r.Context(), trimSlashes(path.Dir("/"+rel))); err != nil {
		return "", err
	}
	var dir string
	err = f.change(dest, func(p string) error {
		d, err := os.MkdirTemp(filepath.Dir(p), partsPrefix+"*")
		if err != nil {
			return err
		}
		data, err := os.OpenFile(filepath.Join(d, "data"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
		if err != nil {
			os.Remove(d)
			return err
		}
		data.Close()
		dir = filepath.Join(filepath.Dir(dest), filepath.Base(d))
		return nil
	})
	return dir, err
}

func (l localFiles) WritePart(r *http.Request, lib Library, dir string, off, n int64, src io.Reader) (err error) {
	defer func() { err = cannotWrite(err) }()
	f, err := l.files(lib)
	if err != nil {
		return err
	}
	if dir, err = l.partsDir(f, dir); err != nil {
		return err
	}
	return f.change(filepath.Join(dir, "data"), func(p string) error {
		data, err := os.OpenFile(p, os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		got, err := io.Copy(io.NewOffsetWriter(data, off), io.LimitReader(src, n))
		if cerr := data.Close(); err == nil {
			err = cerr
		}
		if err == nil && got != n {
			err = io.ErrUnexpectedEOF
		}
		return err
	})
}

func (l localFiles) LandParts(r *http.Request, lib Library, dir, rel string, size int64) (err error) {
	defer func() { err = cannotWrite(err) }()
	f, err := l.files(lib)
	if err != nil {
		return err
	}
	if dir, err = l.partsDir(f, dir); err != nil {
		return err
	}
	dest, err := l.abs(f, rel)
	if err != nil {
		return err
	}
	data := filepath.Join(dir, "data")
	st, err := os.Lstat(data)
	if err != nil {
		return err
	}
	if st.Size() != size {
		return fmt.Errorf("the file has %d bytes of %d", st.Size(), size)
	}
	if st, err := os.Lstat(dest); err == nil && st.IsDir() {
		return Error(409, "%s is already there and is a folder", rel)
	}
	rewrote := f.rewriting(rel, dest)
	if err := f.rename(data, dest); err != nil {
		return err
	}
	rewrote()
	f.change(dir, os.Remove)
	return nil
}

func (l localFiles) DropParts(r *http.Request, lib Library, dir string) error {
	f, err := l.files(lib)
	if err != nil {
		return err
	}
	if dir, err = l.partsDir(f, dir); err != nil {
		return err
	}
	if err := f.change(dir, os.RemoveAll); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (l localFiles) Rename(r *http.Request, lib Library, rel, name string) (_ string, err error) {
	defer func() { err = cannotWrite(err) }()
	f, err := l.files(lib)
	if err != nil {
		return "", err
	}
	if err := l.keep(f, rel); err != nil {
		return "", err
	}
	o, err := f.Rename(r.Context(), rel, name)
	if err != nil {
		return "", err
	}
	if len(o.Moved) == 0 {
		if len(o.Skipped) > 0 {
			return "", Error(409, "%s", o.Skipped[0].Reason)
		}
		return "", Error(409, "%s was not renamed", path.Base(rel))
	}
	return o.Moved[0].To, nil
}

func (l localFiles) Move(r *http.Request, lib Library, rels []string, dest string) (_ []Moved, _ []Skipped, err error) {
	defer func() { err = cannotWrite(err) }()
	f, err := l.files(lib)
	if err != nil {
		return nil, nil, err
	}
	if _, err := l.abs(f, dest); err != nil {
		return nil, nil, err
	}
	var go_ []string
	var skipped []Skipped
	for _, rel := range rels {
		if err := l.keep(f, rel); err != nil {
			skipped = append(skipped, Skipped{trimSlashes(rel), errMessage(err)})
			continue
		}
		go_ = append(go_, rel)
	}
	if len(go_) == 0 {
		return nil, skipped, nil
	}
	o, err := f.Move(r.Context(), go_, dest, nil)
	if err != nil {
		return nil, nil, err
	}
	// Where each went, which the caller, naming only the folder, cannot.
	l.Changed(r, lib, movedPaths(o.Moved, true))
	return o.Moved, append(skipped, o.Skipped...), nil
}

func (l localFiles) Copy(r *http.Request, lib Library, rels []string, dest string) (_ []Moved, _ []Skipped, err error) {
	defer func() { err = cannotWrite(err) }()
	f, err := l.files(lib)
	if err != nil {
		return nil, nil, err
	}
	if _, err := l.abs(f, dest); err != nil {
		return nil, nil, err
	}
	o, err := f.Copy(r.Context(), rels, dest, nil)
	if err != nil {
		return nil, nil, err
	}
	l.Changed(r, lib, movedPaths(o.Moved, false))
	return o.Moved, o.Skipped, nil
}

// movedPaths is where each item went, and where it was when from says so.
func movedPaths(ms []Moved, from bool) []string {
	out := make([]string, 0, 2*len(ms))
	for _, m := range ms {
		out = append(out, m.To)
		if from {
			out = append(out, m.From)
		}
	}
	return out
}

func (l localFiles) Delete(r *http.Request, lib Library, rels []string) (_ []string, _ []Skipped, err error) {
	defer func() { err = cannotWrite(err) }()
	f, err := l.files(lib)
	if err != nil {
		return nil, nil, err
	}
	deleted := []string{}
	var skipped []Skipped
	keep := f.keeper(r.Context())
	for _, rel := range rels {
		cleaned := trimSlashes(rel)
		if err := l.keep(f, cleaned); err != nil {
			skipped = append(skipped, Skipped{cleaned, errMessage(err)})
			continue
		}
		abs, link, err := f.linkOr(cleaned)
		if err != nil {
			skipped = append(skipped, Skipped{cleaned, errMessage(err)})
			continue
		}
		if st, err := os.Lstat(abs); err == nil && st.IsDir() && !link && !protected(cleaned) {
			if err := f.deleteDir(r.Context(), cleaned, abs, keep); err != nil {
				skipped = append(skipped, Skipped{cleaned, errMessage(err)})
				continue
			}
			deleted = append(deleted, cleaned)
			continue
		}
		d, err := f.deletePaths(r.Context(), []string{cleaned}, nil, keep)
		if err != nil {
			return deleted, skipped, err
		}
		deleted = append(deleted, d.Deleted...)
		skipped = append(skipped, d.Skipped...)
	}
	return deleted, skipped, nil
}

func (l localFiles) Changed(r *http.Request, lib Library, rels []string) {
	if lib.Local {
		LocalFollow(lib, rels)
	}
}

func (l localFiles) Get(r *http.Request, lib Library, rel string, max int64) ([]byte, error) {
	f, err := l.files(lib)
	if err != nil {
		return nil, err
	}
	abs, err := f.abs(rel)
	if err != nil {
		return nil, err
	}
	st, err := os.Lstat(abs)
	switch {
	case missing(err):
		return nil, Error(404, "no such file")
	case err != nil:
		return nil, err
	case !st.Mode().IsRegular():
		return nil, Error(409, "%s is not a plain file", path.Base(rel))
	case st.Size() > max:
		return nil, Error(413, "%s is too large", path.Base(rel))
	}
	file, err := reach.Open(f.Roots.KBRoot, abs)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	b, err := io.ReadAll(io.LimitReader(file, max+1))
	if err == nil && int64(len(b)) > max {
		return nil, Error(413, "%s is too large", path.Base(rel))
	}
	return b, err
}

func (l localFiles) OpenText(r *http.Request, lib Library, rel string, max int) ([]byte, error) {
	f, err := l.files(lib)
	if err != nil {
		return nil, err
	}
	return readLocalText(f.Roots.KBRoot, rel)
}

func (l localFiles) CreateText(r *http.Request, lib Library, rel string, data []byte) (err error) {
	defer func() { err = cannotWrite(err) }()
	f, err := l.files(lib)
	if err != nil {
		return err
	}
	if _, err := l.abs(f, rel); err != nil {
		return err
	}
	if err := f.reach(r.Context()); err != nil {
		return err
	}
	return createLocalText(f.Roots.KBRoot, rel, data, lib.Primary)
}

func (l localFiles) SaveText(r *http.Request, lib Library, rel string, data []byte, base string) (err error) {
	defer func() { err = cannotWrite(err) }()
	f, err := l.files(lib)
	if err != nil {
		return err
	}
	abs, err := l.abs(f, rel)
	if err != nil {
		return err
	}
	rewrote := f.rewriting(rel, abs)
	if err := saveLocalText(f.Roots.KBRoot, rel, data, base); err != nil {
		return err
	}
	rewrote()
	return nil
}
