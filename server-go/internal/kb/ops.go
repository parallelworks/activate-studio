package kb

import (
	"context"
	"errors"
	"fmt"
	"github.com/parallelworks/activate-studio/server-go/internal/foldergate"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
	"github.com/parallelworks/activate-studio/server-go/internal/links"
	"github.com/parallelworks/activate-studio/server-go/internal/reach"
	"github.com/parallelworks/activate-studio/server-go/internal/staging"
)

// Files are the operations on the main library's files (move.ts and the
// delete routes): each moves the caches keyed by path with the file and
// re-indexes what it touched.
type Files struct {
	Roots    Roots
	Previews *Previews
	Indexer  Indexer
	// Links are the IDs of items here, which follow what is done to them.
	Links *links.Store
	// FoldersOn is whether the shared library follows its folders'
	// permissions, or it is not known whether it does; nil for neither.
	FoldersOn func() bool
	// Lib is the library these write in, by its id, and Cache its
	// extracted text: "" for the main library and its own cache. Set for a
	// library built here that is written here (LocalFiles).
	Lib, Cache string
}

// libID is the library's id, as links name it.
func (f *Files) libID() string {
	if f.Lib == "" {
		return PrimaryID
	}
	return f.Lib
}

// stateKey is the library as what is kept for it is named: "" for the main
// library (Renderings).
func (f *Files) stateKey() string { return f.Lib }

func (f *Files) extractCache() string {
	if f.Cache != "" {
		return f.Cache
	}
	return f.Roots.ExtractCache()
}

func (f *Files) extractPath(rel string) string {
	if f.Cache != "" {
		return filepath.Join(f.Cache, ExtractRel(rel))
	}
	return f.Roots.ExtractPath(rel)
}

// reach is nil, or the refusal where ctx may not reach the shared library
// (internal/foldergate): every change these make is to it, so each asks,
// whatever its caller checked before.
func (f *Files) reach(ctx context.Context) error {
	return foldergate.Require(ctx, f.FoldersOn != nil && f.FoldersOn())
}

// Keep is nil, or why rel may not be renamed, moved or deleted here: an
// app's own store (appstore.Keep, 403), or a folder that is or holds the
// folder of another library of this Studio, or a link that folder was
// given through (LocalHooks.Holds, 409), named where the person in ctx
// sees it. Each rename, move and delete asks, whatever way it came in;
// moves inside such a folder, and of what is in it, are not refused.
func (f *Files) Keep(ctx context.Context, rel string) error { return f.keeper(ctx)(rel) }

// keeper is Keep for the paths of one call, which reads the libraries'
// folders once, and only for a folder or a link.
func (f *Files) keeper(ctx context.Context) func(rel string) error {
	k := &keeping{id: f.libID(), who: auth.UserFromContext(ctx)}
	return func(rel string) error {
		// By the path alone, not by what the library follows: a link it
		// does not follow is still deleted as the link it is (linkOr), and
		// a path it does not reach the call itself refuses.
		abs, err := resolvePath(rel, f.Roots.KBRoot)
		if err != nil {
			return nil
		}
		if why, code := k.why(abs); why != "" {
			return Error(code, "%s", why)
		}
		return nil
	}
}

// Moved is one item a move, copy or rename did.
type Moved struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Skipped is an item left alone, with why.
type Skipped struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// Outcome is move.ts's MoveOutcome. Roots are the top-level subtrees
// touched, in first-touched order; RootDB that the root's own files were.
type Outcome struct {
	Moved   []Moved
	Skipped []Skipped
	Roots   []string
	RootDB  bool
	IndexMS int64
}

func (o *Outcome) touch(rel string) {
	if i := strings.IndexByte(rel, '/'); i >= 0 {
		r := rel[:i]
		for _, x := range o.Roots {
			if x == r {
				return
			}
		}
		o.Roots = append(o.Roots, r)
	} else {
		o.RootDB = true
	}
}

// Result is the outcome as an async job answers with it: the Set of roots
// serializes as {} in Node.
func (o *Outcome) Result() *Obj {
	return O("moved", nonNilMoved(o.Moved), "skipped", nonNilSkipped(o.Skipped), "roots", O(), "rootDb", o.RootDB, "indexMs", o.IndexMS)
}

func nonNilMoved(v []Moved) []Moved {
	if v == nil {
		return []Moved{}
	}
	return v
}

func nonNilSkipped(v []Skipped) []Skipped {
	if v == nil {
		return []Skipped{}
	}
	return v
}

func newOutcome() *Outcome { return &Outcome{Moved: []Moved{}, Skipped: []Skipped{}} }

// Progress is called before and after each item.
type ProgressFunc func(done int, current string)

func (f *Files) abs(rel string) (string, error) { return Resolve(rel, f.Roots.KBRoot) }

// change runs fn with abs's path through its folder, held open, so what fn
// writes, renames or removes is in the library (reach.Change).
func (f *Files) change(abs string, fn func(p string) error) error {
	return reach.Change(f.Roots.KBRoot, abs, fn)
}

// renameFile is os.Rename; the tests make it refuse across devices.
var renameFile = os.Rename

// renameHere renames from to to, both in the library, as the device does.
func (f *Files) renameHere(from, to string) error {
	return f.change(from, func(a string) error {
		return f.change(to, func(b string) error { return renameFile(a, b) })
	})
}

func (f *Files) rename(from, to string) error {
	err := f.renameHere(from, to)
	if f.Lib != "" && errors.Is(err, syscall.EXDEV) {
		// A library built here may hold more than one device (the home
		// folder, a synced drive that refuses such a rename): there the
		// move is a whole copy, then the delete.
		if err = f.copyWhole(from, to); err == nil {
			err = f.change(from, os.RemoveAll)
		}
	}
	return err
}

// linkOr is abs, also for a link the library does not follow, which is
// deleted as the link it is: link says so.
func (f *Files) linkOr(rel string) (abs string, link bool, err error) {
	if abs, err = f.abs(rel); err == nil || !reach.Refused(err) {
		return abs, false, err
	}
	refused := err
	if abs, err = resolvePath(rel, f.Roots.KBRoot); err != nil {
		return "", false, err
	}
	err = f.change(abs, func(p string) error {
		if st, err := os.Lstat(p); err != nil || st.Mode()&os.ModeSymlink == 0 {
			return refused
		}
		return nil
	})
	return abs, err == nil, err
}

func statOK(p string) bool { _, err := os.Stat(p); return err == nil }

// caseOnly reports a target that is the source itself under another case:
// on a filesystem that ignores case (drvfs under WSL, a macOS volume) the
// name the person typed finds the file they are renaming.
func caseOnly(fromRel, toRel, fromAbs, toAbs string) bool {
	if fromRel == toRel || !strings.EqualFold(fromRel, toRel) {
		return false
	}
	a, err1 := os.Stat(fromAbs)
	b, err2 := os.Stat(toAbs)
	return err1 == nil && err2 == nil && os.SameFile(a, b)
}

// moveCaches carries the path-keyed caches of a file, or of the files in a
// folder, to its new path: the extracted text (with the stamp in it), the
// PDF rendering, the page images, the model cache. A cache that is not
// there, or across devices, is rebuilt later.
func (f *Files) moveCaches(from, to string, st os.FileInfo) {
	mv := func(a, b string) {
		os.MkdirAll(filepath.Dir(b), 0o777)
		os.Rename(a, b)
	}
	if st.IsDir() {
		mv(filepath.Join(f.extractCache(), from), filepath.Join(f.extractCache(), to))
		for _, kind := range renderingKinds {
			mv(f.Roots.rendering(f.stateKey(), kind, from), f.Roots.rendering(f.stateKey(), kind, to))
		}
		return
	}
	if !st.Mode().IsRegular() {
		return
	}
	mv(f.extractPath(from), f.extractPath(to))
	ff, fp := f.Previews.PreviewPathsIn(f.stateKey(), from)
	tf, tp := f.Previews.PreviewPathsIn(f.stateKey(), to)
	mv(ff, tf)
	mv(fp, tp)
	mv(f.Roots.ModelCachePath(f.stateKey(), from), f.Roots.ModelCachePath(f.stateKey(), to))
}

func skipReason(err error) string { return errMessage(err) }

func (f *Files) checkDest(destRaw string) (string, error) {
	dest := trimSlashes(destRaw)
	for _, part := range strings.Split(dest, "/") {
		if part == "" {
			continue
		}
		if ExcludeDirs[part] || strings.HasPrefix(part, ".") {
			return "", Error(400, "protected destination")
		}
	}
	abs, err := f.abs(dest)
	if err != nil {
		return "", err
	}
	if err := heldAt(f.libID(), dest); err != nil {
		return "", err
	}
	if st, err := os.Stat(abs); err != nil || !st.IsDir() {
		name := dest
		if name == "" {
			name = "root"
		}
		return "", Error(400, "not a directory: %s", name)
	}
	return dest, nil
}

// Move is movePaths: each path into dest, skipping (with the reason) what
// cannot go.
func (f *Files) Move(ctx context.Context, paths []string, destRaw string, progress ProgressFunc) (*Outcome, error) {
	if err := f.reach(ctx); err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, Error(400, "paths required")
	}
	dest, err := f.checkDest(destRaw)
	if err != nil {
		return nil, err
	}
	out := newOutcome()
	keep := f.keeper(ctx)
	for done, rel := range paths {
		cleaned := trimSlashes(rel)
		if progress != nil {
			progress(done, cleaned)
		}
		if err := f.moveOne(keep, cleaned, dest, out); err != nil {
			out.Skipped = append(out.Skipped, Skipped{cleaned, skipReason(err)})
		}
		if progress != nil {
			progress(done+1, cleaned)
		}
	}
	return out, nil
}

func (f *Files) moveOne(keep func(string) error, cleaned, dest string, out *Outcome) error {
	if protected(cleaned) {
		return Error(400, "protected path")
	}
	if err := keep(cleaned); err != nil {
		return err
	}
	abs, err := f.abs(cleaned)
	if err != nil {
		return err
	}
	name := jsBasename(cleaned)
	target := name
	if dest != "" {
		target = dest + "/" + name
	}
	if target == cleaned {
		return Error(400, "already there")
	}
	st, err := os.Stat(abs)
	if err != nil {
		return err
	}
	if st.IsDir() && (dest == cleaned || strings.HasPrefix(dest, cleaned+"/")) {
		return Error(400, "cannot move a directory into itself")
	}
	targetAbs, err := f.abs(target)
	if err != nil {
		return err
	}
	if caseOnly(cleaned, target, abs, targetAbs) {
		return Error(400, "already there")
	}
	if statOK(targetAbs) {
		return Error(409, "name already exists there")
	}
	if err := f.rename(abs, targetAbs); err != nil {
		return err
	}
	f.moveCaches(cleaned, target, st)
	f.Links.Moved("", f.libID(), cleaned, target)
	out.Moved = append(out.Moved, Moved{cleaned, target})
	out.touch(cleaned)
	out.touch(target)
	return nil
}

// Rename is renamePath: a file or folder renamed where it is.
func (f *Files) Rename(ctx context.Context, rel, nameRaw string) (*Outcome, error) {
	if err := f.reach(ctx); err != nil {
		return nil, err
	}
	cleaned := trimSlashes(rel)
	trimmed := JSTrim(nameRaw)
	name := jsBasename(trimmed)
	if cleaned == "" {
		return nil, Error(400, "path required")
	}
	if name == "" || strings.HasPrefix(name, ".") || name != trimmed {
		return nil, Error(400, "unusable name: %s", nameRaw)
	}
	if strings.ContainsAny(name, `/\`) {
		return nil, Error(400, "a name cannot contain a path separator")
	}
	if protected(cleaned) {
		return nil, Error(400, "protected path")
	}
	if err := f.Keep(ctx, cleaned); err != nil {
		return nil, err
	}
	parent := ""
	if i := strings.LastIndexByte(cleaned, '/'); i >= 0 {
		parent = cleaned[:i]
	}
	target := name
	if parent != "" {
		target = parent + "/" + name
	}
	out := newOutcome()
	if target == cleaned {
		return out, nil
	}
	abs, err := f.abs(cleaned)
	if err != nil {
		return nil, err
	}
	targetAbs, err := f.abs(target)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(abs)
	if missing(err) {
		return nil, notThere(cleaned)
	}
	if err != nil {
		return nil, err
	}
	if statOK(targetAbs) && !caseOnly(cleaned, target, abs, targetAbs) {
		return nil, Error(409, "name already exists here")
	}
	if err := f.rename(abs, targetAbs); err != nil {
		return nil, err
	}
	f.moveCaches(cleaned, target, st)
	f.Links.Moved("", f.libID(), cleaned, target)
	out.Moved = append(out.Moved, Moved{cleaned, target})
	if parent != "" {
		out.Roots = append(out.Roots, strings.SplitN(parent, "/", 2)[0])
	} else {
		out.RootDB = true
	}
	return out, nil
}

// jsBasename is path.basename: the last segment, trailing slashes ignored.
func jsBasename(p string) string {
	p = strings.TrimRight(p, "/")
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[i+1:]
	}
	return p
}

// Copy is copyPaths: each path into dest, named "<stem> copy<ext>" (then
// " copy 2" and on) where the name is taken. Caches are not copied.
func (f *Files) Copy(ctx context.Context, paths []string, destRaw string, progress ProgressFunc) (*Outcome, error) {
	if err := f.reach(ctx); err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, Error(400, "paths required")
	}
	dest, err := f.checkDest(destRaw)
	if err != nil {
		return nil, err
	}
	out := newOutcome()
	for done, rel := range paths {
		cleaned := trimSlashes(rel)
		if progress != nil {
			progress(done, cleaned)
		}
		if err := f.copyOne(cleaned, dest, out); err != nil {
			out.Skipped = append(out.Skipped, Skipped{cleaned, skipReason(err)})
		}
		if progress != nil {
			progress(done+1, cleaned)
		}
	}
	return out, nil
}

func (f *Files) copyOne(cleaned, dest string, out *Outcome) error {
	if protected(cleaned) {
		return Error(400, "protected path")
	}
	abs, err := f.abs(cleaned)
	if err != nil {
		return err
	}
	st, err := os.Stat(abs)
	if err != nil {
		return err
	}
	if st.IsDir() && (dest == cleaned || strings.HasPrefix(dest, cleaned+"/")) {
		return Error(400, "cannot copy a directory into itself")
	}
	name := jsBasename(cleaned)
	ext := ""
	if st.Mode().IsRegular() {
		ext = ExtName(name)
	}
	stem := strings.TrimSuffix(name, ext)
	join := func(n string) string {
		if dest != "" {
			return dest + "/" + n
		}
		return n
	}
	target := join(name)
	for n := 2; ; n++ {
		ta, err := f.abs(target)
		if err != nil {
			return err
		}
		if !statOK(ta) {
			break
		}
		cand := fmt.Sprintf("%s copy %d%s", stem, n, ext)
		if n == 2 {
			cand = stem + " copy" + ext
		}
		target = join(cand)
		if n > 50 {
			return Error(409, "too many copies of that name")
		}
	}
	targetAbs, err := f.abs(target)
	if err != nil {
		return err
	}
	if err := f.copyWhole(abs, targetAbs); err != nil {
		return err
	}
	out.Moved = append(out.Moved, Moved{cleaned, target})
	out.touch(target)
	return nil
}

// copyTree is fs.cp with recursive: folders with their mode, files with
// their mode and new times, links as links (a relative target made
// absolute, as cp does without verbatimSymlinks). A link given as the
// source is copied as a link too. What is read and written is the library's
// at root.
func copyTree(root, src, dst string) error {
	st, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if st.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(src), target)
		}
		return reach.Change(root, dst, func(p string) error { return os.Symlink(target, p) })
	}
	if !st.IsDir() {
		return copyFile(root, src, dst, st.Mode())
	}
	return copyDir(root, src, dst, st.Mode())
}

func copyDir(root, src, dst string, mode os.FileMode) error {
	err := reach.Change(root, dst, func(p string) error { return os.Mkdir(p, mode.Perm()) })
	if err != nil && !os.IsExist(err) {
		return err
	}
	entries, err := reach.ReadDir(root, src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if staging.Name(e.Name()) {
			continue
		}
		s, d := filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())
		info, err := os.Lstat(s)
		if err != nil {
			return err
		}
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			target, err := os.Readlink(s)
			if err != nil {
				return err
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(filepath.Dir(s), target)
			}
			if err := reach.Change(root, d, func(p string) error { return os.Symlink(target, p) }); err != nil {
				return err
			}
		case info.IsDir():
			if err := copyDir(root, s, d, info.Mode()); err != nil {
				return err
			}
		default:
			if err := copyFile(root, s, d, info.Mode()); err != nil {
				return err
			}
		}
	}
	return nil
}

func copyFile(root, src, dst string, mode os.FileMode) error {
	in, err := reach.Open(root, src)
	if err != nil {
		return err
	}
	defer in.Close()
	return reach.Change(root, dst, func(p string) error {
		out, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode.Perm())
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			out.Close()
			return err
		}
		if err := out.Close(); err != nil {
			return err
		}
		return os.Chmod(p, mode.Perm())
	})
}

// Deleted is what a bulk delete did.
type Deleted struct {
	Deleted []string
	Skipped []Skipped
	Roots   []string
	RootDB  bool
}

// DeletePaths is the routes' deletePaths: files only, with their caches.
func (f *Files) DeletePaths(ctx context.Context, paths []string, progress ProgressFunc) (*Deleted, error) {
	return f.deletePaths(ctx, paths, progress, f.keeper(ctx))
}

func (f *Files) deletePaths(ctx context.Context, paths []string, progress ProgressFunc, keep func(string) error) (*Deleted, error) {
	if err := f.reach(ctx); err != nil {
		return nil, err
	}
	out := &Deleted{Deleted: []string{}, Skipped: []Skipped{}}
	o := &Outcome{}
	for i, rel := range paths {
		cleaned := trimSlashes(rel)
		if progress != nil {
			progress(i, cleaned)
		}
		reason, err := f.deleteOne(keep, cleaned)
		if err != nil {
			out.Skipped = append(out.Skipped, Skipped{cleaned, reason})
			continue
		}
		out.Deleted = append(out.Deleted, cleaned)
		o.touch(cleaned)
	}
	out.Roots, out.RootDB = o.Roots, o.RootDB
	return out, nil
}

// goneReason is a delete's skip reason for a path that is not there.
// The page reads the word (web/src/transfers.ts), so it stays as it is.
const goneReason = "not found"

func (f *Files) deleteOne(keep func(string) error, cleaned string) (string, error) {
	if protected(cleaned) {
		return "protected path", Error(400, "protected path")
	}
	if err := keep(cleaned); err != nil {
		return errMessage(err), err
	}
	abs, link, err := f.linkOr(cleaned)
	if err != nil {
		return errMessage(err), err
	}
	st, err := os.Stat(abs)
	if err != nil && !link {
		// Exactly "not found": the page reads this word and takes a path a
		// delete finds gone as done (web/src/transfers.ts), since an
		// earlier delete answered too late took it. The path is beside it
		// in the answer.
		return goneReason, err
	}
	if !link && !st.Mode().IsRegular() {
		e := Error(400, "directories are not deletable here")
		return errMessage(e), e
	}
	if err := f.change(abs, os.Remove); err != nil {
		if missing(err) {
			return goneReason, err
		}
		return errMessage(err), err
	}
	f.dropCaches(cleaned)
	f.Links.Deleted("", f.libID(), cleaned)
	return "", nil
}

func (f *Files) dropCaches(rel string) {
	os.Remove(f.extractPath(rel))
	f.Previews.RemovePreviewIn(f.stateKey(), rel)
	os.Remove(f.Roots.ModelCachePath(f.stateKey(), rel))
}

// DeleteDir is DELETE /api/kb/dir's removal: the subtree, its caches and
// its slice of the index, then the caches built from the index are told.
func (f *Files) DeleteDir(ctx context.Context, cleaned, abs string) error {
	return f.deleteDir(ctx, cleaned, abs, f.keeper(ctx))
}

// deleteDir is DeleteDir with the call's keep, nil where the caller has
// asked it already.
func (f *Files) deleteDir(ctx context.Context, cleaned, abs string, keep func(string) error) error {
	if err := f.reach(ctx); err != nil {
		return err
	}
	if keep != nil {
		if err := keep(cleaned); err != nil {
			return err
		}
	}
	if err := f.change(abs, os.RemoveAll); err != nil {
		return err
	}
	f.Links.Deleted("", f.libID(), trimSlashes(cleaned))
	if f.Cache != "" {
		os.RemoveAll(filepath.Join(f.Cache, cleaned))
	} else {
		os.RemoveAll(filepath.Join(f.Roots.IndexBase, "extract", cleaned))
	}
	f.Roots.RemoveFolderRenderingsIn(f.stateKey(), cleaned)
	os.RemoveAll(filepath.Join(f.Roots.GufiIndex, cleaned))
	f.Indexer.Changed(ctx, "dbList", "context")
	return nil
}

// DeleteFile removes one file and its caches. What covers it in the index
// is the caller's to re-index (indexAfter).
func (f *Files) DeleteFile(ctx context.Context, rel, abs string) error {
	if err := f.reach(ctx); err != nil {
		return err
	}
	if err := f.Keep(ctx, rel); err != nil {
		return err
	}
	if err := f.change(abs, os.Remove); err != nil {
		return err
	}
	f.dropCaches(rel)
	f.Links.Deleted("", f.libID(), trimSlashes(rel))
	return nil
}
