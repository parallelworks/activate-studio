// Package reach is what a library's paths may open. A library is a folder
// and what is in it. A link in it may lead elsewhere: never to the
// Studio's own files (Policy.Own), in any mode, and on a Studio people sign
// in to (Policy.Hold) only to the folders its administrators name
// (Policy.Allow).
//
// What is judged is the file opened, not the path: the file is opened
// first, the system is asked where it is, and that place is compared, so a
// folder or file swapped for a link in between gains nothing.
//
//   - Linux: the file is opened without being read (O_PATH), the kernel
//     names its place (/proc/self/fd), and it is then opened for reading
//     through the same handle. A folder written in is held the same way,
//     and what is written goes through the handle. Without /proc nothing
//     is opened.
//   - macOS (F_GETPATH) and Windows (GetFinalPathNameByHandle): reads are
//     judged by the opened handle too. Writes, and the programs that draw a
//     page (poppler), go by the place found, so a folder swapped for a link
//     between the check and the write is followed there.
//
// With no policy set, as in the index passes that run on a person's own
// cluster as that person, paths open as they always did.
package reach

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
)

// Policy is what the paths of every library here may open.
type Policy struct {
	// Own are the Studio's own folders and files: its state, its settings
	// and its sign-ins.
	Own []string `json:"own"`
	// Hold keeps links inside the library, Allow apart.
	Hold bool `json:"hold"`
	// Allow are the folders outside it that links may lead to, as their
	// places were when they were named.
	Allow []string `json:"allow,omitempty"`
}

var (
	// ErrOutside is the answer for a link that leads out of the library.
	ErrOutside = apierr.New(403, "This leads to a file or folder outside the library, which this Studio does not open. An administrator can allow the folder it leads to in Settings, Indexing, Libraries.")
	// ErrOwn is the answer for the Studio's own files.
	ErrOwn = apierr.New(403, "These are the Studio's own files, which are not part of the library.")
)

// Refused says whether err is one of the two.
func Refused(err error) bool { return errors.Is(err, ErrOutside) || errors.Is(err, ErrOwn) }

// mark is one of the Studio's own files, to know it by another path.
type mark struct {
	at string
	st os.FileInfo
}

type state struct {
	Policy
	mu    sync.Mutex
	at    time.Time
	own   []string          // Own, as written and where each is
	marks []mark            // those that are there
	roots map[string]string // where the libraries' folders are
}

var cur atomic.Pointer[state]

// Set is called as the Studio starts.
func Set(p Policy) { cur.Store(&state{Policy: p}) }

// Reset takes the policy away (tests).
func Reset() { cur.Store(nil) }

// SetAllow changes the folders links may lead to.
func SetAllow(dirs []string) {
	if s := cur.Load(); s != nil {
		p := s.Policy
		p.Allow = slices.Clone(dirs)
		Set(p)
	}
}

// Current is the policy, and false where none is set.
func Current() (Policy, bool) {
	if s := cur.Load(); s != nil {
		return s.Policy, true
	}
	return Policy{}, false
}

// Rule is what decides which links are opened, written out: the main
// library's index is in step with the rule it was last brought in step with.
func Rule() string {
	p, _ := Current()
	b, _ := json.Marshal(struct {
		Hold  bool     `json:"hold"`
		Allow []string `json:"allow"`
	}{p.Hold, p.Allow})
	return string(b)
}

// EnvName is the variable a child process reads its policy from.
const EnvName = "STUDIO_LIBRARY_REACH"

// Env is the policy for a child's environment, "" where none is set.
func Env() string {
	s := cur.Load()
	if s == nil {
		return ""
	}
	b, _ := json.Marshal(s.Policy)
	return EnvName + "=" + string(b)
}

// FromEnv sets the policy the parent process has.
func FromEnv() error {
	v := os.Getenv(EnvName)
	if v == "" {
		return nil
	}
	os.Unsetenv(EnvName)
	var p Policy
	if err := json.Unmarshal([]byte(v), &p); err != nil {
		return err
	}
	Set(p)
	return nil
}

// ownRefresh is how long the places of the Studio's own files are kept.
const ownRefresh = 5 * time.Second

func (s *state) owned() ([]string, []mark) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.own != nil && time.Since(s.at) < ownRefresh {
		return s.own, s.marks
	}
	own, marks := make([]string, 0, 2*len(s.Own)), []mark{}
	for _, p := range s.Own {
		if p == "" {
			continue
		}
		p, _ = filepath.Abs(p)
		own = append(own, p)
		if real, st := place(p); real != "" {
			if real != p {
				own = append(own, real)
			}
			if st != nil {
				marks = append(marks, mark{real, st})
			}
		}
	}
	s.own, s.marks, s.at, s.roots = own, marks, time.Now(), map[string]string{}
	return own, marks
}

// rootOf is where the library's folder is.
func (s *state) rootOf(root string) string {
	abs, err := filepath.Abs(root)
	if err != nil {
		return root
	}
	s.owned()
	s.mu.Lock()
	real := s.roots[abs]
	s.mu.Unlock()
	if real != "" {
		return real
	}
	real, st := place(abs)
	if real == "" {
		return abs
	}
	if st != nil {
		s.mu.Lock()
		s.roots[abs] = real
		s.mu.Unlock()
	}
	return real
}

// place is where p is, or would be: the place of the nearest folder above
// it that is there, and the rest. st is nil for what is not there.
func place(p string) (string, os.FileInfo) {
	h, err := hold(p)
	if err == nil {
		h, err = enter(h, p)
	}
	if err == nil {
		defer h.close()
		return h.real, h.st
	}
	up := filepath.Dir(p)
	if up == p {
		return "", nil
	}
	if real, _ := place(up); real != "" {
		return filepath.Join(real, filepath.Base(p)), nil
	}
	return "", nil
}

// Place is where the folder p is on this host, for an administrator who
// names it: the place is kept, so a link put at p later changes nothing.
func Place(p string) (string, error) {
	if !filepath.IsAbs(p) {
		return "", apierr.New(400, "%s is not the whole path of a folder on the Studio's host", p)
	}
	h, err := hold(p)
	if err != nil {
		return "", apierr.New(400, "%s cannot be opened on the Studio's host", p)
	}
	defer h.close()
	if !h.st.IsDir() {
		return "", apierr.New(400, "%s is not a folder", p)
	}
	if filepath.Dir(h.real) == h.real {
		return "", apierr.New(400, "name a folder, not the whole disk")
	}
	if s := cur.Load(); s != nil {
		if s.judgeOwn("", h.real) != nil {
			return "", apierr.New(400, "%s holds the Studio's own files", p)
		}
	}
	return h.real, nil
}

var foldCase = runtime.GOOS == "darwin" || runtime.GOOS == "windows"

// under says whether p is dir or in it.
func under(p, dir string) bool {
	if foldCase {
		p, dir = strings.ToLower(p), strings.ToLower(dir)
	}
	sep := string(filepath.Separator)
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, sep)+sep)
}

// judge says whether the library whose folder is at root may open what is
// at real.
func (s *state) judge(root, real string) error {
	if err := s.judgeOwn(root, real); err != nil {
		return err
	}
	if !s.Hold || under(real, root) {
		return nil
	}
	for _, a := range s.Allow {
		if under(real, a) {
			return nil
		}
	}
	return ErrOutside
}

// judgeOwn refuses the Studio's own files. A library kept inside one of
// its folders is a library all the same, and what is in it is not the
// Studio's unless another of its folders is in there.
func (s *state) judgeOwn(root, real string) error {
	if runtime.GOOS == "linux" && under(real, "/proc") {
		return ErrOwn
	}
	in := root != "" && under(real, root)
	own, marks := s.owned()
	for _, o := range own {
		if under(real, o) && !(in && under(root, o)) {
			return ErrOwn
		}
	}
	// The same folders reached by another path, as a second mount of them.
	for at := real; len(marks) > 0 && !(in && samePath(at, root)); {
		if st, err := os.Lstat(at); err == nil {
			if s.marked(st) {
				return ErrOwn
			}
		}
		up := filepath.Dir(at)
		if up == at {
			break
		}
		at = up
	}
	return nil
}

// marked says whether st is one of the Studio's own files.
func (s *state) marked(st os.FileInfo) bool {
	_, marks := s.owned()
	for _, m := range marks {
		if !os.SameFile(m.st, st) {
			continue
		}
		// Still that file: the number of one removed is given to the next
		// one made.
		if now, err := os.Lstat(m.at); err == nil && os.SameFile(now, st) {
			return true
		}
	}
	return false
}

func samePath(a, b string) bool { return under(a, b) && under(b, a) }

// holdsOwn says whether one of the Studio's own files is in the folder at
// real: it is not moved, renamed or removed with it.
func (s *state) holdsOwn(real string) bool {
	own, _ := s.owned()
	return slices.ContainsFunc(own, func(o string) bool { return under(o, real) })
}

// File is an opened file or folder of a library.
type File struct {
	*os.File
	// Real is where it is.
	Real string
}

// Path is a path that opens this very file, in this process and in a
// program it starts as the same account, for as long as f is open.
func (f *File) Path() string { return handlePath(f.File, f.Real) }

// open holds what is at abs, judged; the caller closes it.
func open(root, abs string) (*held, error) {
	s := cur.Load()
	h, err := hold(abs)
	if err != nil {
		// A link that leads nowhere, or where this account may not look:
		// what can be said of its place is judged, so the answer is the
		// same whatever is there.
		if real, _ := place(linkEnd(abs)); real != "" {
			if jerr := s.judge(s.rootOf(root), real); jerr != nil {
				return nil, jerr
			}
		}
		return nil, at(err, abs)
	}
	if err := s.judge(s.rootOf(root), h.real); err != nil {
		h.close()
		return nil, err
	}
	return h, nil
}

// linkEnd follows the links at p itself, as far as they go.
func linkEnd(p string) string {
	for range 40 {
		to, err := os.Readlink(p)
		if err != nil {
			break
		}
		if !filepath.IsAbs(to) {
			to = filepath.Join(filepath.Dir(p), to)
		}
		p = to
	}
	return p
}

// at is err naming p, whatever path the call used.
func at(err error, p string) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return &fs.PathError{Op: pe.Op, Path: p, Err: pe.Err}
	}
	return err
}

// Open opens a file or folder of the library at root for reading.
func Open(root, abs string) (*File, error) {
	if cur.Load() == nil {
		f, err := os.Open(abs)
		if err != nil {
			return nil, err
		}
		return &File{f, abs}, nil
	}
	h, err := open(root, abs)
	if err != nil {
		return nil, err
	}
	if h.st.IsDir() {
		if h, err = enter(h, abs); err != nil {
			return nil, at(err, abs)
		}
		if s := cur.Load(); s != nil {
			if err := s.judge(s.rootOf(root), h.real); err != nil {
				h.close()
				return nil, err
			}
		}
	}
	f, err := h.reader(abs)
	if err != nil {
		return nil, at(err, abs)
	}
	return &File{f, h.real}, nil
}

// Stat is os.Stat of a path of the library at root.
func Stat(root, abs string) (os.FileInfo, error) {
	if cur.Load() == nil {
		return os.Stat(abs)
	}
	h, err := open(root, abs)
	if err != nil {
		return nil, err
	}
	defer h.close()
	return h.st, nil
}

// Check says whether the library at root may open what is at abs now, or
// would be there; it is nil for what is simply not there. It is for a path
// not opened here: what is read or written is judged again as it is opened.
func Check(root, abs string) error {
	s := cur.Load()
	if s == nil {
		return nil
	}
	if h, err := hold(abs); err == nil {
		defer h.close()
		return s.judge(s.rootOf(root), h.real)
	}
	if real, _ := place(linkEnd(abs)); real != "" {
		return s.judge(s.rootOf(root), real)
	}
	return nil
}

// ReadFile is os.ReadFile of a path of the library at root.
func ReadFile(root, abs string) ([]byte, error) {
	f, err := Open(root, abs)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// Entry is a name in a folder of a library. Info is the entry's own, as
// os.DirEntry's is.
type Entry struct {
	fs.DirEntry
	dir *Dir
}

// Info is the entry's own, read from the folder held.
func (e Entry) Info() (fs.FileInfo, error) {
	if e.dir == nil {
		return e.DirEntry.Info()
	}
	return os.Lstat(e.dir.At(e.Name()))
}

// ReadDir is os.ReadDir of a folder of the library at root, without the
// Studio's own files.
func ReadDir(root, abs string) ([]fs.DirEntry, error) {
	if cur.Load() == nil {
		return os.ReadDir(abs)
	}
	d, err := OpenDir(root, abs)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	list, err := d.Entries()
	out := make([]fs.DirEntry, len(list))
	for i, e := range list {
		out[i] = e.DirEntry
	}
	return out, err
}

// Dir is a folder of a library, held open: what it was when it was judged,
// whatever is put at its path since.
type Dir struct {
	File
	root string
	abs  string
}

// OpenDir holds a folder of the library at root.
func OpenDir(root, abs string) (*Dir, error) {
	f, err := Open(root, abs)
	if err != nil {
		return nil, err
	}
	if st, err := f.Stat(); err != nil || !st.IsDir() {
		f.Close()
		if err == nil {
			err = &fs.PathError{Op: "open", Path: abs, Err: notADir}
		}
		return nil, err
	}
	return &Dir{*f, root, abs}, nil
}

// At is the path of a name in the folder.
func (d *Dir) At(name string) string { return filepath.Join(d.Path(), name) }

// Entries are the names in the folder, in order, without the Studio's own.
func (d *Dir) Entries() ([]Entry, error) {
	list, err := d.ReadDir(-1)
	slices.SortFunc(list, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	s := cur.Load()
	root := ""
	if s != nil {
		root = s.rootOf(d.root)
	}
	out := make([]Entry, 0, len(list))
	for _, e := range list {
		if s != nil && e.Type()&fs.ModeSymlink == 0 && s.ownName(root, filepath.Join(d.Real, e.Name())) {
			continue
		}
		out = append(out, Entry{e, d})
	}
	return out, err
}

// ownName is judgeOwn for a name in a folder already judged.
func (s *state) ownName(root, real string) bool {
	own, _ := s.owned()
	return slices.ContainsFunc(own, func(o string) bool { return samePath(real, o) && !under(root, o) })
}

// OpenIn opens name in the folder, judged as a path of its library is.
func (d *Dir) OpenIn(name string) (*File, error) {
	f, err := Open(d.root, d.At(name))
	return f, at2(err, filepath.Join(d.abs, name))
}

// StatIn is os.Stat of name in the folder, judged the same.
func (d *Dir) StatIn(name string) (os.FileInfo, error) {
	// What is not a link is in the folder held, which was judged: only the
	// Studio's own files are left to look for.
	if s := cur.Load(); s != nil {
		if st, err := os.Lstat(d.At(name)); err == nil && st.Mode()&fs.ModeSymlink == 0 {
			if s.ownName(s.rootOf(d.root), filepath.Join(d.Real, name)) || s.marked(st) {
				return nil, ErrOwn
			}
			return st, nil
		}
	}
	st, err := Stat(d.root, d.At(name))
	return st, at2(err, filepath.Join(d.abs, name))
}

func at2(err error, p string) error {
	if err == nil {
		return nil
	}
	return at(err, p)
}

// Change runs fn with the path of abs through its folder, held open, so
// what fn makes, renames or removes there is in the library at root. The
// name itself is not followed. The Studio's own files, and a folder that
// holds them, are refused.
func Change(root, abs string, fn func(p string) error) error {
	s := cur.Load()
	if s == nil {
		return fn(abs)
	}
	abs = filepath.Clean(abs)
	d, err := OpenDir(root, filepath.Dir(abs))
	if err != nil {
		return err
	}
	defer d.Close()
	name := filepath.Base(abs)
	real := filepath.Join(d.Real, name)
	if err := s.judgeOwn(s.rootOf(root), real); err != nil {
		return err
	}
	if s.holdsOwn(real) {
		return ErrOwn
	}
	return plain(fn(d.At(name)), d.Path(), filepath.Dir(abs))
}

// plain is err with the held folder's path written as the caller's.
func plain(err error, held, dir string) error {
	var pe *fs.PathError
	var le *os.LinkError
	fix := func(p string) string {
		if under(p, held) {
			return dir + strings.TrimPrefix(p, held)
		}
		return p
	}
	switch {
	case errors.As(err, &pe):
		pe.Path = fix(pe.Path)
	case errors.As(err, &le):
		le.Old, le.New = fix(le.Old), fix(le.New)
	}
	return err
}

// MkdirAll is os.MkdirAll of a folder of the library at root.
func MkdirAll(root, abs string, perm os.FileMode) error {
	if cur.Load() == nil {
		return os.MkdirAll(abs, perm)
	}
	abs = filepath.Clean(abs)
	d, err := OpenDir(root, abs)
	if err == nil {
		d.Close()
		return nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if r, rerr := filepath.Abs(root); rerr != nil || !under(abs, r) || samePath(abs, r) {
		return os.MkdirAll(abs, perm)
	}
	if err := MkdirAll(root, filepath.Dir(abs), perm); err != nil {
		return err
	}
	err = Change(root, abs, func(p string) error { return os.Mkdir(p, perm) })
	if err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	if d, err = OpenDir(root, abs); err == nil {
		d.Close()
	}
	return err
}

// WriteFile is os.WriteFile of a path of the library at root: a new file,
// or over the plain file there. A link there is written through only where
// it may be opened.
func WriteFile(root, abs string, data []byte, perm os.FileMode) error {
	if cur.Load() == nil {
		return os.WriteFile(abs, data, perm)
	}
	return Change(root, abs, func(p string) error {
		st, err := os.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			return writeTo(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm, nil, data)
		}
		if err != nil {
			return err
		}
		if m := st.Mode(); m&fs.ModeSymlink == 0 && !m.IsRegular() {
			return apiNotPlain()
		}
		if st.Mode()&fs.ModeSymlink != 0 {
			// The file it leads to, opened and judged, is the one written.
			f, err := Open(root, abs)
			if err != nil {
				return err
			}
			defer f.Close()
			if st, err = f.Stat(); err != nil {
				return err
			}
			p = f.Path()
		}
		return writeTo(p, os.O_WRONLY, perm, st, data)
	})
}

// writeTo writes data to the file at p; want, where set, is the file it
// has to be. Opening does not wait on a named pipe put there meanwhile.
func writeTo(p string, flag int, perm os.FileMode, want os.FileInfo, data []byte) error {
	f, err := os.OpenFile(p, flag|syscall.O_NONBLOCK, perm)
	if err != nil {
		return err
	}
	if want != nil {
		if now, err := f.Stat(); err != nil || !now.Mode().IsRegular() || !os.SameFile(want, now) {
			f.Close()
			return apierr.New(409, "the file changed while it was opened")
		}
		if err := f.Truncate(0); err != nil {
			f.Close()
			return err
		}
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

func apiNotPlain() error { return apierr.New(400, "this is not a plain file") }

// CheckFile says whether the library at root may hold f, opened by other
// means.
func CheckFile(root string, f *os.File) error {
	s := cur.Load()
	if s == nil {
		return nil
	}
	real, err := placeOf(f)
	if err != nil {
		return err
	}
	return s.judge(s.rootOf(root), real)
}

// Lstat is os.Lstat of a path of the library at root: the name itself is
// not followed, and the folder it is in is judged.
func Lstat(root, abs string) (os.FileInfo, error) {
	s := cur.Load()
	abs = filepath.Clean(abs)
	if s == nil || samePath(abs, filepath.Clean(root)) {
		return os.Lstat(abs)
	}
	d, err := OpenDir(root, filepath.Dir(abs))
	if err != nil {
		return nil, err
	}
	defer d.Close()
	if s.ownName(s.rootOf(root), filepath.Join(d.Real, filepath.Base(abs))) {
		return nil, ErrOwn
	}
	st, err := os.Lstat(d.At(filepath.Base(abs)))
	return st, at2(err, abs)
}

// WalkDir is filepath.WalkDir of a folder of the library at root: links in
// it are named and not followed, and the Studio's own files are left out.
func WalkDir(root, abs string, fn fs.WalkDirFunc) error {
	if cur.Load() == nil {
		return filepath.WalkDir(abs, fn)
	}
	st, err := Lstat(root, abs)
	if err != nil {
		err = fn(abs, nil, err)
	} else {
		err = walkDir(root, abs, fs.FileInfoToDirEntry(st), fn)
	}
	if err == fs.SkipDir || err == fs.SkipAll {
		return nil
	}
	return err
}

func walkDir(root, abs string, e fs.DirEntry, fn fs.WalkDirFunc) error {
	if err := fn(abs, e, nil); err != nil || !e.IsDir() {
		if err == fs.SkipDir && e.IsDir() {
			err = nil
		}
		return err
	}
	var list []Entry
	d, err := OpenDir(root, abs)
	if err == nil {
		defer d.Close()
		list, err = d.Entries()
	}
	if err != nil {
		if err = fn(abs, e, err); err != nil {
			if err == fs.SkipDir {
				err = nil
			}
			return err
		}
	}
	for _, c := range list {
		if err := walkDir(root, filepath.Join(abs, c.Name()), c, fn); err != nil {
			if err == fs.SkipDir {
				break
			}
			return err
		}
	}
	return nil
}

// Narrows says whether a policy leaves anything out of the library at root
// that is in its folder or that a link in it leads to: links are held, or
// some of the Studio's own files are in there.
func Narrows(root string) bool {
	s := cur.Load()
	if s == nil {
		return false
	}
	real := s.rootOf(root)
	own, _ := s.owned()
	return s.Hold || slices.ContainsFunc(own, func(o string) bool { return under(o, real) && !samePath(o, real) })
}

// Outside says whether abs, a path of the library at root, leads to a
// place outside it.
func Outside(root, abs string) bool {
	s := cur.Load()
	if s == nil {
		s = &state{}
	}
	real, _ := place(linkEnd(abs))
	return real != "" && !under(real, s.rootOf(root))
}

// OwnIn is the Studio's own folders and files in the library at root, by
// their paths in it.
func OwnIn(root string) []string {
	s := cur.Load()
	if s == nil {
		return nil
	}
	real := s.rootOf(root)
	own, _ := s.owned()
	var out []string
	for _, o := range own {
		if rel, err := filepath.Rel(real, o); err == nil && under(o, real) && !samePath(o, real) && !slices.Contains(out, rel) {
			out = append(out, rel)
		}
	}
	return out
}
