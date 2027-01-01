package kb

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
)

// GET /api/kb/which?path=&library= says which of the viewer's libraries
// have a path, among those named (ids separated by commas, the libraries a
// chat searches) or all of the viewer's. A picture of a file in a chat
// reply whose address names no library (one the model wrote itself, or one
// in a chat from before addresses named their library) asks it after the
// main library has no such file, and shows the file when exactly one
// library has it. It answers only what the viewer may open in the Library
// themselves: their own libraries, and no file's contents.

// whichWait is how long a library on another host has to answer.
const whichWait = 20 * time.Second

type whichLibrary struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

func (m *Module) which(w http.ResponseWriter, r *http.Request) error {
	rel := strings.Trim(qs(r, "path"), "/")
	clean := path.Clean(rel)
	if rel == "" || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return m.handled(w, r, Error(400, "path is required"))
	}
	libs, err := m.allLibs(r)
	if err != nil {
		return m.handled(w, r, err)
	}
	var named []string
	for _, id := range strings.Split(qs(r, "library"), ",") {
		if id = strings.ToLower(strings.TrimSpace(id)); id != "" && id != All {
			named = append(named, id)
		}
	}
	if len(named) > 0 {
		var kept []Library
		for _, l := range libs {
			for _, id := range named {
				if strings.ToLower(l.ID) == id {
					kept = append(kept, l)
					break
				}
			}
		}
		if len(kept) == 0 {
			// None of the libraries named is the viewer's: one they cannot
			// open, or one gone. Its name is the caller's own.
			writeJSON(w, 200, map[string]any{"libraries": []whichLibrary{}, "unreachable": 0, "unknown": true})
			return nil
		}
		libs = kept
	}
	c, cancel := context.WithTimeout(r.Context(), whichWait)
	defer cancel()
	rc := r.WithContext(c)
	has := make([]bool, len(libs))
	down := make([]bool, len(libs))
	var wg sync.WaitGroup
	for i, l := range libs {
		wg.Add(1)
		go func(i int, l Library) {
			defer wg.Done()
			has[i], down[i] = m.libraryHas(rc, l, clean)
		}(i, l)
	}
	wg.Wait()
	in, unreachable := []whichLibrary{}, 0
	for i, l := range libs {
		switch {
		case has[i]:
			in = append(in, whichLibrary{l.ID, l.Label})
		case down[i]:
			unreachable++
		}
	}
	writeJSON(w, 200, map[string]any{"libraries": in, "unreachable": unreachable})
	return nil
}

// libraryHas says whether lib has rel as the viewer in r sees it, and
// whether the library could not say (a host that is down).
func (m *Module) libraryHas(r *http.Request, lib Library, rel string) (has, down bool) {
	if lib.AsPerson {
		return sharedHas(r, lib, rel)
	}
	if !lib.Elsewhere() {
		if lib.SourceRoot == "" {
			return false, false
		}
		abs, err := Resolve(rel, lib.SourceRoot)
		if err != nil {
			return false, false
		}
		_, err = os.Stat(abs)
		return err == nil, false
	}
	if LibraryResolver == nil {
		return false, false
	}
	dir, name := path.Split(rel)
	entries, err := LibraryResolver.Tree(r, lib, strings.TrimSuffix(dir, "/"))
	if err != nil {
		// A folder the listing does not have is a file that is not there.
		var ae *apierr.Error
		return false, !(errors.As(err, &ae) && ae.Status == http.StatusNotFound)
	}
	for _, e := range entries {
		if e.Name == name {
			return true, false
		}
	}
	return false, false
}

// sharedHas is libraryHas for the shared library read as the person, while
// it follows its folders' permissions: a file is there where their own
// account may open it (Stater, on its system). One they may not open
// answers as one that is not there, so no one learns from this that a file
// exists that they may not see; only a reading that fails whatever the
// path (their login, the system) is a library that could not say.
func sharedHas(r *http.Request, lib Library, rel string) (has, down bool) {
	st, ok := LibraryResolver.(Stater)
	if !ok {
		return false, true
	}
	size, _, err := st.Stat(r, lib, rel)
	if err == nil {
		return size >= 0, size < 0
	}
	var ae *apierr.Error
	if errors.As(err, &ae) && (ae.Status == http.StatusForbidden || ae.Status == http.StatusNotFound) {
		return false, false
	}
	return false, true
}

// SharedHas is sharedHas for show_in_viewer (internal/chat): whether the
// person in r may open rel in the shared library, labelled label, on its
// system with their own account; down where that could not be read for
// them at all, whatever the path.
func SharedHas(r *http.Request, label, rel string) (has, down bool) {
	if SharedAsPerson == nil || LibraryResolver == nil {
		return false, true
	}
	l, err := SharedAsPerson(r, Library{ID: PrimaryID, Label: label})
	if err != nil {
		return false, true
	}
	l.AsPerson, l.Primary, l.SourceRoot, l.Writable = true, true, "", false
	return sharedHas(r, l, rel)
}
