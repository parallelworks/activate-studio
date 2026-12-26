package kb

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/ownfile"
)

// Several items picked in the Library download as one zip. The page names
// them in a POST, so a long selection is never a long address; the Studio
// lists what the zip holds, as the viewer and under the folder zip's
// limits, and answers with its size and an id. The page then downloads
// GET /api/kb/download-items/{id}, a plain link a browser or the app's
// window saves as it streams. One file picked alone is answered as a file,
// which the page downloads as itself.

// selectionTTL is how long a listed selection waits for its download.
const selectionTTL = 5 * time.Minute

// selection is a listed selection waiting for its download.
type selection struct {
	owner string
	// shared: a file of the shared library is in it (foldergate).
	shared bool
	// sharedHere: one of them is read on this host, with the Studio's
	// account, as before the shared library followed its folders'
	// permissions.
	sharedHere bool
	name       string
	files      []zipFile
	expires    time.Time
}

type selections struct {
	mu   sync.Mutex
	open map[string]*selection
}

func (s *selections) put(sel *selection) string {
	b := make([]byte, 16)
	rand.Read(b)
	id := hex.EncodeToString(b)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.open == nil {
		s.open = map[string]*selection{}
	}
	now := time.Now()
	for k, v := range s.open {
		if now.After(v.expires) {
			delete(s.open, k)
		}
	}
	s.open[id] = sel
	return id
}

func (s *selections) get(id, owner string) *selection {
	s.mu.Lock()
	defer s.mu.Unlock()
	sel := s.open[id]
	if sel == nil || sel.owner != owner || time.Now().After(sel.expires) {
		return nil
	}
	return sel
}

// errSelectionTooBig is a selection over the zip's limits.
func errSelectionTooBig(files, bytes int, where string) error {
	return Error(413, "these items are over %s files or %d GB together, too large to download as one zip%s; copy them with Transfers, or download fewer at a time", apierr.Count(files), bytes, where)
}

// downloadItems is POST /api/kb/download-items: {paths} in the library the
// request names (or across libraries, "<library id>/<path>" each, for All).
func (m *Module) downloadItems(w http.ResponseWriter, r *http.Request) error {
	b, err := readBody(r)
	if err != nil {
		return err
	}
	if err := b.need(); err != nil {
		return err
	}
	paths := capPaths(b.list("paths"))
	if len(paths) == 0 {
		return Error(400, "paths required")
	}
	type item struct {
		lib Library
		sub string
	}
	var items []item
	id, _ := libraryParam(r, b)
	all := strings.ToLower(id) == All
	for _, p := range paths {
		var it item
		if all {
			if it.lib, it.sub, err = m.splitAll(r, p); err != nil {
				return err
			}
		} else {
			if it.lib, err = m.lib(r, b); err != nil {
				return err
			}
			it.sub = p
		}
		clean, err := SanitizeRelPath(JSTrim(it.sub))
		if err != nil {
			return err
		}
		it.sub = clean
		items = append(items, it)
	}

	var files []zipFile
	taken := map[string]bool{}
	var localN, remoteN int
	var localBytes, remoteBytes int64
	for _, it := range items {
		lib := it.lib
		top := uniqueName(zipName(lib, it.sub), taken)
		var got []zipFile
		var dir bool
		if lib.Elsewhere() {
			if LibraryResolver == nil {
				return Error(409, "%s has no files on this host", lib.Label)
			}
			if dir, err = m.remoteIsDir(r, lib, it.sub); err != nil {
				return err
			}
			if dir {
				if got, err = m.remoteFolderFiles(r, lib, it.sub, top); err != nil {
					return err
				}
			} else {
				e, err := m.remoteEntry(r, lib, it.sub)
				if err != nil {
					return err
				}
				f := zipFile{name: top, rel: it.sub, size: e.Size}
				if e.Mtime > 0 {
					f.mod = time.Unix(e.Mtime, 0)
				}
				got = []zipFile{f}
			}
			l := lib
			for i := range got {
				got[i].lib = &l
				remoteN++
				remoteBytes += got[i].size
			}
		} else {
			root := lib.SourceRoot
			if root == "" {
				return Error(409, "%s has no files on this host", lib.Label)
			}
			abs, err := Resolve(it.sub, root)
			if err != nil {
				return err
			}
			if err := insideRoot(abs, root); err != nil {
				return err
			}
			st, err := os.Lstat(abs)
			if err != nil {
				return Error(404, "%s is not there; it may have been moved or deleted", path.Base(it.sub))
			}
			switch {
			case st.IsDir():
				dir = true
				if got, err = localFolderFiles(root, abs, top); err != nil {
					return err
				}
			case st.Mode().IsRegular() && !HiddenName(st.Name()) && !ownfile.At(abs):
				got = []zipFile{{name: top, abs: abs, root: root, size: st.Size(), mod: st.ModTime()}}
			default:
				return Error(400, "%s is not a file or folder that can be downloaded", path.Base(it.sub))
			}
			for _, f := range got {
				localN++
				localBytes += f.size
			}
		}
		// One file picked alone downloads as itself.
		if len(items) == 1 && !dir {
			writeJSON(w, 200, map[string]any{"file": true, "name": path.Base(it.sub), "files": 1, "bytes": got[0].size})
			return nil
		}
		files = append(files, got...)
		if localN > zipMaxFiles || localBytes > zipMaxBytes {
			return errSelectionTooBig(zipMaxFiles, zipMaxBytes>>30, "")
		}
		if remoteN > zipMaxRemoteFiles || remoteBytes > zipMaxRemoteBytes {
			return errSelectionTooBig(zipMaxRemoteFiles, zipMaxRemoteBytes>>30, " from "+lib.Label)
		}
	}
	name := selectionName(items[0].lib, items[0].sub, len(items))
	for _, it := range items[1:] {
		if it.lib.ID != items[0].lib.ID || path.Dir(it.sub) != path.Dir(items[0].sub) {
			name = "Selected items"
			break
		}
	}
	shared, here := false, false
	for _, it := range items {
		shared = shared || it.lib.Primary
		here = here || it.lib.Primary && !it.lib.AsPerson
	}
	key := m.sel.put(&selection{owner: uploadOwner(r), shared: shared, sharedHere: here, name: name, files: files, expires: time.Now().Add(selectionTTL)})
	writeJSON(w, 200, map[string]any{"id": key, "name": name + ".zip", "files": len(files), "bytes": localBytes + remoteBytes})
	return nil
}

// downloadSelection is GET /api/kb/download-items/{id}: the zip of a
// selection the same person listed, each file read as they read it.
func (m *Module) downloadSelection(w http.ResponseWriter, r *http.Request) error {
	sel := m.sel.get(r.PathValue("id"), uploadOwner(r))
	if sel == nil {
		return Error(404, "this download has expired; download the items again")
	}
	if sel.sharedHere && m.A.FolderGateOn() {
		// Listed before the shared library followed its folders'
		// permissions: its files were found with the Studio's account.
		return Error(409, "This download was listed before the shared library followed its folders' permissions: download the items again.")
	}
	return m.sendZip(w, r, Library{}, sel.name, sel.files)
}

// selectionName is the zip's name for items in one folder: the folder's
// name, or the library's at its top.
func selectionName(lib Library, sub string, n int) string {
	parent := path.Dir(sub)
	if parent == "." {
		parent = ""
	}
	if n == 1 {
		return zipName(lib, sub)
	}
	return zipName(lib, parent)
}

// uniqueName is name, or "name (2)" and on where two picked items share
// one, so neither is lost in the zip.
func uniqueName(name string, taken map[string]bool) string {
	out := name
	ext := path.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for n := 2; taken[out]; n++ {
		out = fmt.Sprintf("%s (%d)%s", base, n, ext)
	}
	taken[out] = true
	return out
}

// insideRoot refuses a path that a link takes out of the library's folder.
func insideRoot(abs, root string) error {
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return Error(409, "the library's folder is not reachable")
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return Error(404, "%s is not there; it may have been moved or deleted", filepath.Base(abs))
	}
	if real != realRoot && !strings.HasPrefix(real, realRoot+string(filepath.Separator)) {
		return Error(400, "path escapes the knowledge base root")
	}
	return nil
}

// remoteEntry is the entry for rel in a library on another system, from a
// listing of its folder as the viewer.
func (m *Module) remoteEntry(r *http.Request, lib Library, rel string) (Entry, error) {
	parent := path.Dir(rel)
	if parent == "." {
		parent = ""
	}
	list, err := m.remoteTree(r, lib, parent, false)
	if err != nil {
		return Entry{}, err
	}
	for _, e := range list {
		if e.Name == path.Base(rel) {
			return e, nil
		}
	}
	return Entry{}, Error(404, "%s is not there; it may have been moved or deleted", path.Base(rel))
}

// remoteIsDir is whether rel is a folder: the library's top is.
func (m *Module) remoteIsDir(r *http.Request, lib Library, rel string) (bool, error) {
	if rel == "" {
		return true, nil
	}
	e, err := m.remoteEntry(r, lib, rel)
	if err != nil {
		return false, err
	}
	return e.Type == "dir", nil
}
