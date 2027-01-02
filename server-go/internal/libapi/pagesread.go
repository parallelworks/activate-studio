package libapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path"
	"path/filepath"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/extract"
	"github.com/parallelworks/activate-studio/server-go/internal/index"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libraries"
	"github.com/parallelworks/activate-studio/server-go/internal/mainlib"
	"github.com/parallelworks/activate-studio/server-go/internal/pagesrest"
	"github.com/parallelworks/activate-studio/server-go/internal/power"
)

// pagesReadFile is the file at the top of INDEX_BASE the reader of
// remaining pages keeps what is asked in: it names the main library's
// files (posixaccess.OwnNames).
const pagesReadFile = "pages-read.json"

// pagesReader is the Studio's one reader of the remaining pages of
// scanned documents read in part (internal/pagesrest), for the main
// library and the libraries built here, whoever asks.
type pagesReader struct {
	s *Service
	r *pagesrest.Reader
}

func (s *Service) newPagesReader() *pagesReader {
	p := &pagesReader{s: s}
	a := s.a
	p.r = pagesrest.New(pagesrest.Options{
		State:     filepath.Join(a.Cfg.IndexBase, pagesReadFile),
		IndexBase: a.Cfg.IndexBase,
		Places:    p.place,
		OnBattery: power.OnBattery,
		// A Mac's look runs pmset: every 30 s there.
		BatteryEvery: power.Every(),
		Log:          func(f string, args ...any) { a.Log.Info(fmt.Sprintf(f, args...)) },
		OnEnd:        pagesEnded,
	})
	return p
}

// place is where a library's file is read: the main library's through its
// indexer, a library built here through its builds.
func (p *pagesReader) place(library, rel string) (pagesrest.Place, error) {
	dir := path.Dir(rel)
	if dir == "." {
		dir = ""
	}
	if library == libraries.PrimaryID {
		ix := index.Of(p.s.a)
		return pagesrest.Place{
			Rest: func(ctx context.Context, o extract.RestOptions) (extract.RestResult, error) {
				return ix.ReadRest(ctx, rel, o)
			},
			Busy: ix.Running,
			Reindex: func(ctx context.Context, rel string) error {
				_, err := ix.IndexFolderAlone(ctx, dir)
				return err
			},
			Folder: library + ":" + dir,
			Said:   restSaid,
		}, nil
	}
	b := p.s.builds
	d := p.s.Reg.BuiltDef(library)
	if d == nil || d.Build == nil || d.SourceRoot == nil || *d.SourceRoot == "" || d.Build.CacheRoot == "" || d.Bucket != nil || d.CopyOf != nil {
		return pagesrest.Place{}, errors.New("not a library built from a folder here")
	}
	return pagesrest.Place{
		Rest: func(ctx context.Context, o extract.RestOptions) (extract.RestResult, error) {
			d := p.s.Reg.BuiltDef(library)
			if d == nil || d.Build == nil {
				return extract.RestResult{}, errors.New("the library is gone")
			}
			s := b.ix().Settings.Built(library)
			return b.work(d, 0, s).ReadRest(ctx, rel, o)
		},
		Busy: func() bool { return b.jobOf(library) != nil },
		Reindex: func(ctx context.Context, rel string) error {
			return b.indexFolderAlone(library, dir)
		},
		Folder: library + ":" + dir,
		Said:   restSaid,
	}, nil
}

// restSaid is why a batch failed, where the index knows it, in a person's
// words.
func restSaid(err error) string {
	switch {
	case errors.Is(err, index.ErrOCROff):
		return "reading scanned pages (OCR) is off for this library"
	case errors.Is(err, index.ErrRestNoAnswer):
		return "the reading stopped before it answered"
	}
	return ""
}

// indexFolderAlone indexes again the own files of a built library's folder,
// under the library's lock (after a build or sync that holds it), as a
// sync does for a folder that changed.
func (b *builds) indexFolderAlone(id, rel string) error {
	unlock := b.lock(id)
	defer unlock()
	d := b.s.Reg.BuiltDef(id)
	if d == nil || d.Build == nil || d.Build.State != "ready" || d.SourceRoot == nil {
		return nil
	}
	s := b.ix().Settings.Built(id)
	if err := b.indexAlone(b.work(d, 0, s), d, rel, s); err != nil {
		return err
	}
	b.remapAfterMeaning(id, s, 10*time.Minute)
	b.extChanged(id)
	return nil
}

// Has says whether a library's files can have their remaining pages read
// here.
func (p *pagesReader) Has(library string) bool {
	_, err := p.place(library, "x")
	return err == nil
}

// Off says why a library's files cannot have their remaining pages read
// now, in a person's words with where to change it: its index depth reads
// no scanned pages, or this computer has no tesseract. "" where they can.
func (p *pagesReader) Off(library string) string {
	var ocr bool
	if library == libraries.PrimaryID {
		ocr = index.Of(p.s.a).Settings.Get("kb").OCR
	} else {
		ocr = p.s.builds.ix().Settings.Built(library).OCR
	}
	switch {
	case !ocr:
		where := "on its card in Settings, Indexing, Libraries"
		if library == libraries.PrimaryID {
			where = "in Settings, Indexing, Building"
		}
		return "This library does not read scanned pages. Set its index depth to Text + OCR or deeper " + where + "."
	case !index.TesseractAvailable():
		return "This computer has no OCR (tesseract) to read scanned pages with."
	}
	return ""
}

// Ask is a person's press (the file's button, or a card in a chat):
// before a library's files, and a file attached in that chat first.
func (p *pagesReader) Ask(library, rel string, o kb.PagesAsk) error {
	why := pagesrest.OneFile
	if o.AttachedHere {
		why = pagesrest.Attached
	}
	err := p.r.Add(pagesrest.Ask{Library: library, Path: rel, By: o.By, Chat: o.Chat, Why: why, Failed: o.Failed})
	if errors.Is(err, pagesrest.ErrTooMany) {
		return kb.Error(429, "%s", err.Error())
	}
	return err
}

func (p *pagesReader) Stop(library, rel string) bool { return p.r.Stop(library, rel) }

func (p *pagesReader) NotedIn(chat, by string) int { return p.r.NotedIn(chat, by) }

// pagesEnded hands the chat's track how an ask from a chat ended, for its
// note there.
func pagesEnded(e pagesrest.Ending, done func()) bool {
	f := kb.PagesNoted.Load()
	if f == nil {
		return false
	}
	(*f)(kb.PagesNote{Chat: e.Chat, By: e.By, Library: e.Library, Path: e.Path, Why: e.Why, Failed: e.Failed, Read: e.Read, At: e.At}, done)
	return true
}

// State is the file's state, with how many files come before it and no
// name of another.
func (p *pagesReader) State(library, rel string) kb.PagesState {
	st := p.r.Status()
	out := kb.PagesState{SecondsPerPage: st.SecondsPerPage}
	for i, a := range st.Asks {
		if a.Library == library && a.Path == rel {
			out.Asked, out.Ahead = true, i
			break
		}
	}
	if out.Asked && st.Now != nil && st.Now.Library == library && st.Now.Path == rel {
		out.Reading, out.Read, out.Left, out.Waiting = true, st.Read, st.Left, st.Waiting
	} else if out.Asked && st.Waiting != "" {
		out.Waiting = st.Waiting
	}
	if e, ok := p.r.EndedOf(library, rel); ok && !out.Asked {
		out.Ended = &kb.PagesEnded{Why: e.Why, Failed: e.Failed, Again: e.Again, At: e.At.UTC().Format(time.RFC3339)}
	}
	return out
}

// mayIndex is who may have a library indexed: the main library, one who
// may change its files; a library built from a folder here, anyone, as
// only a Studio with sign-in off builds one.
func (s *Service) mayIndex(r *http.Request, lib kb.Library) (bool, string) {
	if lib.Primary {
		return mainlib.Request(s.a, r)
	}
	if !s.localBuildOffered(r) {
		return false, singleUserBuild
	}
	return true, ""
}
