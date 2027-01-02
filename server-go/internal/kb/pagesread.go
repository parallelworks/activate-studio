package kb

import (
	"errors"
	"io/fs"
	"net/http"
	"syscall"

	"github.com/parallelworks/activate-studio/server-go/internal/reach"
)

// PagesState is what the reader of remaining pages does with one file,
// for the person who may read it: nothing of other files but how many
// come before it.
type PagesState struct {
	// Asked: the file waits or is read; Reading: it is read now.
	Asked   bool `json:"asked"`
	Reading bool `json:"reading"`
	// Ahead is how many files are read before it.
	Ahead int `json:"ahead"`
	// Read is how many of its pages were read since it was asked, Left
	// how many are left, where a batch has said.
	Read int `json:"read,omitempty"`
	Left int `json:"left,omitempty"`
	// Waiting says why the reader waits: "battery", "building".
	Waiting string `json:"waiting,omitempty"`
	// SecondsPerPage is this computer's pace, 0 before any page.
	SecondsPerPage float64 `json:"secondsPerPage"`
	// Ended is how its last ask ended, where that is kept.
	Ended *PagesEnded `json:"ended,omitempty"`
}

// PagesEnded is how a file's last ask ended.
type PagesEnded struct {
	Why    string `json:"why"`
	Failed int    `json:"failed,omitempty"`
	Again  int    `json:"again,omitempty"`
	At     string `json:"at"`
}

// PagesReader reads the remaining pages of scanned documents read in part
// when a person asks (set by the libraries track; nil where there is
// none). Has says whether a library's files can be read so here; Off,
// in a person's words, why they cannot be now (OCR off for the library,
// no tesseract on this computer), "" where they can.
var PagesReader interface {
	Has(library string) bool
	Off(library string) string
	Ask(library, rel string, failed bool) error
	Stop(library, rel string) bool
	State(library, rel string) PagesState
}

// MayIndex says whether the person in r may have lib indexed (built, read
// again), and why not: the right a press to read the remaining pages asks
// for (set by the libraries track; nil lets everyone).
var MayIndex func(r *http.Request, lib Library) (bool, string)

// PressHere says whether the person in r may press Read the remaining
// pages for the files of the library id (primary for the main one): the
// Studio reads them here, now, and the person has the right to have the
// library indexed. Where it does not, nothing tells them to press.
func PressHere(r *http.Request, id string, primary bool) bool {
	if PagesReader == nil || r == nil || !PagesReader.Has(id) || PagesReader.Off(id) != "" {
		return false
	}
	if MayIndex == nil {
		return true
	}
	may, _ := MayIndex(r, Library{ID: id, Primary: primary})
	return may
}

// pagesRead is GET, POST and DELETE /api/pages/read: a file's state with
// the reader of remaining pages, a person's press to read them, and Stop.
// The file must be one the person may open in the library, as the file
// view opens it; a press and Stop also need the right to have the library
// indexed.
func (m *Module) pagesRead(w http.ResponseWriter, r *http.Request) error {
	var b body
	if r.Method == http.MethodPost {
		var err error
		if b, err = readBody(r); err != nil {
			return err
		}
	}
	rel, _ := q(r, "path")
	if v, ok := b.str("path"); ok && rel == "" {
		rel = v
	}
	if rel == "" {
		return Error(400, "path is required")
	}
	lib, err := m.lib(r, b)
	if err != nil {
		return err
	}
	if lib.Elsewhere() || lib.SourceRoot == "" || PagesReader == nil || !PagesReader.Has(lib.ID) {
		return Error(409, "The remaining pages of %s's files are read only where the Studio builds that library.", lib.Label)
	}
	abs, err := Resolve(rel, lib.SourceRoot)
	if err != nil {
		return err
	}
	// The file by the path Resolve found: "a//b.pdf" and "x/../b.pdf" are
	// "b.pdf", one ask, one child's argument, one entry.
	if rel = InRoot(abs, lib.SourceRoot, rel); rel == "." {
		return Error(400, "not a file of the library")
	}
	f, err := reach.Open(lib.SourceRoot, abs)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return Error(404, "no such file")
	}
	if err != nil {
		return err
	}
	f.Close()
	may, why := true, ""
	if MayIndex != nil {
		may, why = MayIndex(r, lib)
	}
	off := PagesReader.Off(lib.ID)
	answer := func() {
		writeJSON(w, 200, O("state", PagesReader.State(lib.ID, rel), "may", may, "mayWhy", nullIfEmpty(why), "off", nullIfEmpty(off), "readable", m.readable(lib, rel)))
	}
	switch r.Method {
	case http.MethodGet:
		answer()
		return nil
	case http.MethodPost:
		if !may {
			return Error(403, "%s", why)
		}
		if off != "" {
			return Error(409, "%s", off)
		}
		if m.readable(lib, rel) == 0 {
			return Error(409, "No page of %s is left that the Studio can read.", rel)
		}
		if err := PagesReader.Ask(lib.ID, rel, b.truthy("failed")); err != nil {
			return err
		}
	case http.MethodDelete:
		if !may {
			return Error(403, "%s", why)
		}
		PagesReader.Stop(lib.ID, rel)
	}
	answer()
	return nil
}

// readable is how many pages of rel a press would read (Record.Readable).
func (m *Module) readable(lib Library, rel string) int {
	rec, partial := CachedPages(rel, m.cacheRoot(lib))
	if !partial {
		return 0
	}
	return rec.Readable()
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}
