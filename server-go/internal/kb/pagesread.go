package kb

import (
	"errors"
	"io/fs"
	"net/http"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/auth"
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
	Ask(library, rel string, o PagesAsk) error
	Stop(library, rel string) bool
	State(library, rel string) PagesState
	// NotedIn is how many notes of asks by by were written in chat since
	// the Studio started.
	NotedIn(chat, by string) int
}

// PagesAsk is how a file is asked: a press reads the failed pages too;
// one asked from a chat names it and the person, and goes first where it
// is attached there.
type PagesAsk struct {
	Failed       bool
	Chat, By     string
	AttachedHere bool
}

// PagesNote is how a file asked from a chat ended, for a note there.
type PagesNote struct {
	Chat, By, Library, Path, Why string
	Failed, Read                 int
	At                           time.Time
}

// PagesNoted writes a PagesNote in its chat and calls done once it is
// there or needs none (set by the chat track).
var PagesNoted atomic.Pointer[func(n PagesNote, done func())]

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
// indexed. GET with chat= is how many notes of this person's asks were
// written in that chat, and no more: the open chat reads itself again when
// the number changes. Another's chat, or none, is a chat with none.
func (m *Module) pagesRead(w http.ResponseWriter, r *http.Request) error {
	if chat, _ := q(r, "chat"); chat != "" && r.Method == http.MethodGet {
		// The person as the chat names who asked (its viewer): "local"
		// with sign-in off.
		by, n := "local", 0
		if m.A.Cfg.AuthEnabled() {
			by = ""
			if u := auth.UserOf(r); u != nil {
				by = u.ID
			}
		}
		if by != "" && PagesReader != nil {
			n = PagesReader.NotedIn(chat, by)
		}
		writeJSON(w, 200, O("noted", n))
		return nil
	}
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
	f, err := PagesFileOf(r, lib, rel, m.cacheRoot(lib))
	if err != nil {
		return err
	}
	answer := func() {
		writeJSON(w, 200, O("state", PagesReader.State(lib.ID, f.Rel), "may", f.May, "mayWhy", nullIfEmpty(f.MayWhy), "off", nullIfEmpty(f.Off), "readable", f.Readable))
	}
	switch r.Method {
	case http.MethodGet:
		answer()
		return nil
	case http.MethodPost:
		if err := f.Refused(); err != nil {
			return err
		}
		if err := PagesReader.Ask(lib.ID, f.Rel, PagesAsk{Failed: b.truthy("failed")}); err != nil {
			return err
		}
	case http.MethodDelete:
		if !f.May {
			return Error(403, "%s", f.MayWhy)
		}
		PagesReader.Stop(lib.ID, f.Rel)
	}
	answer()
	return nil
}

// PagesFile is a library's file as a press would read it for a person.
type PagesFile struct {
	// Rel is the path Resolve found, in the library: "a//b.pdf" and
	// "x/../b.pdf" are "b.pdf", one ask, one child's argument, one entry.
	Rel string
	// Readable is how many pages a press would read (Record.Readable).
	Readable int
	// May: the person has the right to have the library indexed, or
	// MayWhy says why not; Off says why the pages are not read now.
	May         bool
	MayWhy, Off string
}

// PagesFileOf is rel of lib, with its extraction cache, for the person in
// r: 409 where the Studio does not read lib's pages here, 404 where the
// file is not there. The file must be one the person may open, as the
// file view opens it.
func PagesFileOf(r *http.Request, lib Library, rel, cache string) (PagesFile, error) {
	if lib.Elsewhere() || lib.SourceRoot == "" || PagesReader == nil || !PagesReader.Has(lib.ID) {
		return PagesFile{}, Error(409, "The remaining pages of %s's files are read only where the Studio builds that library.", lib.Label)
	}
	abs, err := Resolve(rel, lib.SourceRoot)
	if err != nil {
		return PagesFile{}, err
	}
	f := PagesFile{Rel: InRoot(abs, lib.SourceRoot, rel), May: true}
	if f.Rel == "." {
		return PagesFile{}, Error(400, "not a file of the library")
	}
	o, err := reach.Open(lib.SourceRoot, abs)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return PagesFile{}, Error(404, "no such file")
	}
	if err != nil {
		return PagesFile{}, err
	}
	o.Close()
	if MayIndex != nil {
		f.May, f.MayWhy = MayIndex(r, lib)
	}
	f.Off = PagesReader.Off(lib.ID)
	if rec, partial := CachedPages(f.Rel, cache); partial {
		f.Readable = rec.Readable()
	}
	return f, nil
}

// Refused is why a press of f is refused: 403 without the right, 409 with
// the pages not read now or none left to read.
func (f PagesFile) Refused() error {
	switch {
	case !f.May:
		return Error(403, "%s", f.MayWhy)
	case f.Off != "":
		return Error(409, "%s", f.Off)
	case f.Readable == 0:
		return Error(409, "No page of %s is left that the Studio can read.", f.Rel)
	}
	return nil
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}
