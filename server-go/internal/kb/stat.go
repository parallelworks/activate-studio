package kb

import (
	"errors"
	"io/fs"
	"net/http"
	"syscall"

	"github.com/parallelworks/activate-studio/server-go/internal/reach"
)

// stat is GET /api/kb/stat?path=: a file's size and time, without its
// contents, for the page that shows it to follow (internal/live): when
// either changes, the page reads the file again. A file in a library on
// another system is as its folder lists it there. ns is the time to the
// nanosecond where it is known, so a file rewritten within a second at
// the same size is seen to change too.
func (m *Module) stat(w http.ResponseWriter, r *http.Request) error {
	rel := qs(r, "path")
	lib := Library{}
	if inAll(r) {
		l, sub, err := m.splitAll(r, rel)
		if err != nil {
			return err
		}
		lib, rel = l, sub
	} else {
		l, err := m.lib(r, body{})
		if err != nil {
			return err
		}
		lib = l
	}
	if lib.Site != "" || lib.Bucket {
		e, err := m.remoteEntry(r, lib, rel)
		if err != nil {
			return err
		}
		writeJSON(w, 200, O("type", e.Type, "size", e.Size, "mtime", e.Mtime))
		return nil
	}
	if lib.Elsewhere() {
		f, err := m.remoteFile(r, lib, rel)
		if err != nil {
			return err
		}
		size, _ := f.Get("size")
		mtime, _ := f.Get("mtime")
		writeJSON(w, 200, O("type", "file", "size", size, "mtime", mtime))
		return nil
	}
	root := lib.SourceRoot
	if !inAll(r) {
		var err error
		if root, err = m.source(lib); err != nil {
			return err
		}
	}
	if root == "" {
		return Error(409, "%s has no files on this host; it can be searched and described but not opened", lib.Label)
	}
	abs, err := Resolve(rel, root)
	if err != nil {
		return err
	}
	st, err := reach.Stat(root, abs)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return Error(404, "no such file")
	}
	if err != nil {
		return err
	}
	kind := "file"
	if st.IsDir() {
		kind = "dir"
	}
	writeJSON(w, 200, O("type", kind, "size", st.Size(), "mtime", mtimeSec(st), "ns", st.ModTime().UnixNano()))
	return nil
}
