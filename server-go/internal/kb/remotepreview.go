package kb

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
)

// A library on another system has no files on this host, so its PDFs
// (and Office files, where LibreOffice is here) are previewed from a copy
// fetched with the same download the Download button uses. The copy is
// kept under the index base, by library and path, and fetched again each
// time the viewer opens the file (pdf-info); a page request uses the copy
// when there is one. A copy whose bytes have not changed is not rewritten,
// so the page images rendered from it stay valid.

var remoteCopyMu sync.Mutex

// remoteCopies is where the fetched copies are kept.
func (r Roots) remoteCopies(libID string) string {
	return filepath.Join(r.IndexBase, "remote-previews", libID)
}

// previewSource is the file a preview route reads: the file itself on
// this host, or for a library on another system the fetched copy. fresh
// fetches it again even when a copy is kept.
func (m *Module) previewSource(r *http.Request, fresh bool) (*Source, error) {
	lib, err := m.lib(r, body{})
	if err != nil {
		return nil, err
	}
	if !lib.Elsewhere() {
		return m.sourceFile(r)
	}
	lib, rel, abs, err := m.remoteCopy(r, lib, fresh)
	if err != nil {
		return nil, err
	}
	return openSource(lib, rel, abs, m.Roots.remoteCopies(lib.StateKey()))
}

// remoteCopy is previewSource's copy of a file on another system.
func (m *Module) remoteCopy(r *http.Request, lib Library, fresh bool) (Library, string, string, error) {
	if LibraryResolver == nil {
		return Library{}, "", "", Error(409, "%s has no files on this host", lib.Label)
	}
	rel := qs(r, "path")
	abs, err := Resolve(rel, m.Roots.remoteCopies(lib.StateKey()))
	if err != nil {
		return Library{}, "", "", err
	}
	remoteCopyMu.Lock()
	defer remoteCopyMu.Unlock()
	if !fresh && exists(abs) {
		return lib, rel, abs, nil
	}
	// The file's size and time, read as the viewer in one round trip: a
	// copy kept from the same size and time is used again, so opening a
	// file seen before does not fetch it whole. A file the viewer can no
	// longer read is refused here, copy or not.
	seen := ""
	if st, ok := LibraryResolver.(Stater); ok {
		size, mtime, err := st.Stat(r, lib, rel)
		if err != nil {
			return Library{}, "", "", err
		}
		if size >= 0 {
			seen = fmt.Sprintf("%d %d", size, mtime)
			if exists(abs) && string(readFileOr(abs+".seen")) == seen {
				return lib, rel, abs, nil
			}
		}
	}
	_, data, err := LibraryResolver.Download(r, lib, rel)
	if err != nil {
		return Library{}, "", "", err
	}
	if old, err := os.ReadFile(abs); err == nil && bytes.Equal(old, data) {
		writeSeen(abs, seen)
		return lib, rel, abs, nil
	}
	// The copies are closed to other accounts on this host, whatever the
	// index base's own mode: they are whole files from libraries elsewhere.
	top := filepath.Join(m.Roots.IndexBase, "remote-previews")
	if err := os.MkdirAll(top, 0o700); err != nil {
		return Library{}, "", "", err
	}
	os.Chmod(top, 0o700)
	if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
		return Library{}, "", "", err
	}
	tmp := abs + ".part"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return Library{}, "", "", err
	}
	if err := os.Rename(tmp, abs); err != nil {
		os.Remove(tmp)
		return Library{}, "", "", err
	}
	writeSeen(abs, seen)
	return lib, rel, abs, nil
}

// Stater is a Resolver that reads a file's size and modification time on
// another system as the viewer; size -1 when it cannot say, for a library
// whose files are not reached that way.
type Stater interface {
	Stat(r *http.Request, lib Library, rel string) (size, mtime int64, err error)
}

// writeSeen keeps the size and time a copy was fetched at, beside it.
func writeSeen(abs, seen string) {
	if seen == "" {
		os.Remove(abs + ".seen")
		return
	}
	os.WriteFile(abs+".seen", []byte(seen), 0o600)
}
