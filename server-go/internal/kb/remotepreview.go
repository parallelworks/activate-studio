package kb

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// A library on another system has no files on this host, so its PDFs
// (and Office files, where LibreOffice is here) are previewed from a copy
// fetched with the same download the Download button uses. The copy is
// kept under the index base, by library and path, and fetched again each
// time the viewer opens the file (pdf-info); a page request uses the copy
// when there is one; for the shared library read as the person, once the
// file there was read as that viewer lately (viewerChecks). A copy whose bytes have not changed is not rewritten,
// so the page images rendered from it stay valid.

// copyLocks are a lock for each kept copy, by its path: one copy is
// fetched and written by one request at a time, and a slow or hung system
// holds up only the requests for that copy.
var copyLocks = struct {
	sync.Mutex
	m map[string]*copyLock
}{m: map[string]*copyLock{}}

type copyLock struct {
	sync.Mutex
	users int
}

// lockCopy takes the lock of the copy at abs; the func it returns gives it
// back.
func lockCopy(abs string) func() {
	copyLocks.Lock()
	l := copyLocks.m[abs]
	if l == nil {
		l = &copyLock{}
		copyLocks.m[abs] = l
	}
	l.users++
	copyLocks.Unlock()
	l.Lock()
	return func() {
		l.Unlock()
		copyLocks.Lock()
		if l.users--; l.users == 0 {
			delete(copyLocks.m, abs)
		}
		copyLocks.Unlock()
	}
}

// viewerCheckFor is how long a viewer's answer about a kept copy is used
// before they are asked again, as other answers read as the viewer are
// kept for a short while.
const viewerCheckFor = 90 * time.Second

// clock is the time now, for tests.
var clock = time.Now

// viewerChecks are, for the shared library read as the person, the viewers the file of a kept
// copy was last read for, with the copy's size and time then (its .seen)
// and when: a kept copy is used for a viewer only after the file there was
// read as them, so a copy fetched for one person is never served to another
// the file is closed to. Its lock is never held over the network.
var viewerChecks = struct {
	sync.Mutex
	m map[string]viewerCheck
}{m: map[string]viewerCheck{}}

type viewerCheck struct {
	seen string
	at   time.Time
}

func viewerCheckKey(r *http.Request, abs string) string { return uploadOwner(r) + "\x00" + abs }

// checkedFor reports whether the file of the copy at abs was read as r's
// viewer lately, at the copy's size and time.
func checkedFor(r *http.Request, abs string) bool {
	seen := string(readFileOr(abs + ".seen"))
	viewerChecks.Lock()
	defer viewerChecks.Unlock()
	c, ok := viewerChecks.m[viewerCheckKey(r, abs)]
	return ok && clock().Sub(c.at) < viewerCheckFor && c.seen == seen
}

// checked notes that the file of the copy at abs was read as r's viewer.
func checked(r *http.Request, abs string) {
	seen := string(readFileOr(abs + ".seen"))
	now := clock()
	viewerChecks.Lock()
	defer viewerChecks.Unlock()
	for k, c := range viewerChecks.m {
		if now.Sub(c.at) >= viewerCheckFor {
			delete(viewerChecks.m, k)
		}
	}
	viewerChecks.m[viewerCheckKey(r, abs)] = viewerCheck{seen: seen, at: now}
}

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
	defer lockCopy(abs)()
	// A page of a file already open comes from the copy: at once, as
	// before the setting; for the shared library read as the person (the
	// setting on), once the file there was read as this viewer lately.
	if !fresh && exists(abs) && (!lib.AsPerson || checkedFor(r, abs)) {
		return lib, rel, abs, nil
	}
	// The file's size and time, read as the viewer in one round trip: a
	// copy kept from the same size and time is used again, so opening a
	// file seen before does not fetch it whole. A file the viewer can no
	// longer read is refused here, copy or not.
	seen := ""
	size, mtime := int64(-1), int64(0)
	if st, ok := LibraryResolver.(Stater); ok {
		if size, mtime, err = st.Stat(r, lib, rel); err != nil {
			return Library{}, "", "", err
		}
	}
	if size < 0 && lib.AsPerson {
		// The shared library read as the person is neither its owner's
		// alone nor read the same for everyone: a copy is used only where
		// the file was read as them.
		return Library{}, "", "", Error(502, "%s could not be asked about this file as you just now. Try again in a moment.", lib.Label)
	}
	if size >= 0 {
		seen = fmt.Sprintf("%d %d", size, mtime)
		if exists(abs) && string(readFileOr(abs+".seen")) == seen {
			checked(r, abs)
			return lib, rel, abs, nil
		}
	} else if !fresh && exists(abs) {
		// The system cannot say (a bucket, a library read through another
		// host with the Studio's own ssh, a system with no shell): each of
		// those is its owner's alone or read the same for everyone, so the
		// copy cannot be another person's.
		checked(r, abs)
		return lib, rel, abs, nil
	}
	_, data, err := LibraryResolver.Download(r, lib, rel)
	if err != nil {
		return Library{}, "", "", err
	}
	if old, err := os.ReadFile(abs); err == nil && bytes.Equal(old, data) {
		writeSeen(abs, seen)
		checked(r, abs)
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
	checked(r, abs)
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
