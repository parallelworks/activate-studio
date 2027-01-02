package extract

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/extract/mail"
	"github.com/parallelworks/activate-studio/server-go/internal/extract/odf"
	"github.com/parallelworks/activate-studio/server-go/internal/extract/pagesread"
	"github.com/parallelworks/activate-studio/server-go/internal/extract/ppt"
	"github.com/parallelworks/activate-studio/server-go/internal/extract/pytext"
	"github.com/parallelworks/activate-studio/server-go/internal/extract/xls"
	"github.com/parallelworks/activate-studio/server-go/internal/memlimit"
	"github.com/parallelworks/activate-studio/server-go/internal/posixaccess"
	"github.com/parallelworks/activate-studio/server-go/internal/reach"
	"github.com/parallelworks/activate-studio/server-go/internal/skipfile"
	"github.com/parallelworks/activate-studio/server-go/internal/staging"
)

// Action is what a pass did with one file's cache entry.
type Action string

const (
	Reused  Action = "reused"  // the entry was current
	Written Action = "written" // a new entry was written
	Failed  Action = "failed"  // no text, or no reader could read it: no entry
	Skipped Action = "skipped" // nothing here reads it (an image with OCR and captions off)
	// Online only: a cloud storage placeholder not read, since reading it
	// would download it (Options.Download is off).
	OnlineOnly Action = "online-only"
)

// FileResult is one file's outcome.
type FileResult struct {
	Rel    string
	Kind   Kind
	Action Action
	// Converted is true when downmark converted the file in this pass.
	Converted bool
	// Warnings counts what downmark reported losing.
	Warnings int
	// Text is the file's text when it was read but could not be cached
	// (an image whose caption request failed, an entry that could not be
	// written), for an index writer to use in this pass.
	Text string
	Err  error
	// Pages is the record of a PDF written in this pass whose pages were
	// not all read: zero for one read whole, and for an entry kept.
	Pages pagesread.Record
	// Reason is why a file that was not read was not, in plain words
	// (ReasonFor), when Action is Failed and there is no Text.
	Reason string
	// keep is set where the failure was this computer's (a copy or a
	// write), not the file's: its entry is not dropped.
	keep bool
}

// Update brings the cache entry for one file up to date, as today's two
// steps do in turn: for a PDF or Office document, preextract.ts converts
// it with downmark unless its entry is current and from this downmark,
// then enrich.py reads it with its own readers if there is still no
// current entry, and reads a thin PDF's pages with OCR; for the other
// formats, enrich.py's step alone. src is the file, rel its path in the
// knowledge base (slash separated), cacheRoot the extract cache.
func (x *Extractor) Update(ctx context.Context, src, rel, cacheRoot string) (r FileResult) {
	r.Rel = rel
	name := path.Base(rel)
	r.Kind = x.KindOf(name)
	useCache(cacheRoot, x.opt.Log)
	cache := CacheFile(cacheRoot, rel)
	orig := src
	var st os.FileInfo
	shut := func() {}
	defer func() {
		if r.Action == Failed {
			if r.Text == "" {
				r.Reason = ReasonFor(orig, r.Err)
			}
			// Only the text of an earlier version goes: a reader missing
			// or failing today says nothing against an entry that still
			// matches the file, and nothing new replaces it until the
			// folder changes again.
			if st != nil && !r.keep && stale(cache, st) {
				x.dropEntry(cache, rel)
			}
		}
		shut()
	}()
	switch r.Kind {
	case KindNone, KindText:
		r.Action = Skipped
		return r
	}
	at, held, done, err := hold(rootOf(src, rel), src)
	if err != nil {
		r.Action, r.Err = Failed, err
		return r
	}
	src, st, shut = at, held, done
	// What is read, hashed and stamped from here on is the file held.
	orig = src
	if x.onlineOnly(src, st) {
		r.Action = OnlineOnly
		return r
	}
	if r.Kind == KindImage {
		return x.updateImage(ctx, src, cache, st, r)
	}
	if LockFile(name) {
		r.Action = Skipped
		return r
	}
	if r.Kind == KindDownmark {
		if !x.downmarkCurrent(cache, orig, st) {
			var done func()
			src, done, err = x.local(src, st)
			defer done()
			if err != nil {
				r.Action, r.Err, r.keep = Failed, err, true
				return r
			}
		}
		x.updateDownmark(ctx, src, cache, orig, st, &r)
	}
	// enrich.py's step: a current entry is kept (and a thin PDF's pages
	// read again by OCR), anything else is read here.
	ok, size := fresh(cache, orig, st)
	if ok {
		if r.Action == "" {
			r.Action = Reused
		}
		if x.rechecks(name, size) {
			x.recheck(ctx, src, cache, orig, st)
		}
		return r
	}
	if r.Kind != KindDownmark {
		var done func()
		src, done, err = x.local(src, st)
		defer done()
		if err != nil {
			r.Action, r.Err, r.keep = Failed, err, true
			return r
		}
	}
	var text string
	var pages pagesread.Record
	switch r.Kind {
	case KindExternal:
		e := x.external[Suffix(name)]
		text, err = x.RunExternal(ctx, e, src)
		if err != nil && !errors.Is(err, errNoText) {
			r.Err = err
		}
	case KindDownmark:
		var why error
		if text, pages, why = x.fallback(ctx, src); why != nil {
			r.Err = why
		}
	case KindNative:
		text = x.native(src)
		if text == "" {
			// LibreOffice, where configured, for a file the reader here
			// could not read.
			text, r.Err = x.Legacy(ctx, src)
		}
	}
	text = pytext.Head(text, MaxText)
	if pytext.Strip(text) == "" {
		// Documents do not cache empty: an empty result usually means the
		// reader was missing, and caching it would hide the file from
		// every later pass, including the one after it is installed.
		r.Action = Failed
		if r.Err == nil {
			r.Err = errNoText
		}
		return r
	}
	prov, body := readerEntry(text)
	if err := writeEntry(cache, prov, body, orig, st, pages); err != nil {
		if errors.Is(err, errSourceChanged) {
			x.changedDuringRead(&r, cache)
			return r
		}
		x.log("cache write failed %s: %v", cache, err)
		r.Action, r.Text, r.Err, r.keep = Failed, text, err, true
		return r
	}
	r.Action, r.Pages = Written, pages
	return r
}

// dropEntry removes the entry of a file that could not be read: it holds
// the text of an earlier version, which search and the viewer would
// otherwise go on showing.
func (x *Extractor) dropEntry(cache, rel string) {
	if withEntries(context.Background(), cache, false, func() error { return os.Remove(cache) }) == nil {
		x.log("%s: could not be read; the text of its earlier version is dropped", rel)
	}
}

// rootOf is the library's folder: src without rel.
func rootOf(src, rel string) string {
	root, ok := strings.CutSuffix(src, string(filepath.Separator)+filepath.FromSlash(rel))
	if !ok {
		return filepath.Dir(src)
	}
	return root
}

// hold opens src, a file of the library at root, and is a path that reads
// the file opened, whatever is put at src meanwhile, until shut is called.
// The path keeps the file's name, which picks its reader: it is a link to
// the open file in a folder of this account's own.
func hold(root, src string) (at string, st os.FileInfo, shut func(), err error) {
	if _, ok := reach.Current(); !ok {
		st, err = os.Stat(src)
		return src, st, func() {}, err
	}
	f, err := reach.Open(root, src)
	if err != nil {
		return src, nil, nil, err
	}
	if st, err = f.Stat(); err != nil {
		f.Close()
		return src, nil, nil, err
	}
	if filepath.Base(f.Path()) == filepath.Base(src) {
		return f.Path(), st, func() { f.Close() }, nil
	}
	dir, err := os.MkdirTemp("", "studio-read-")
	if err != nil {
		f.Close()
		return src, nil, nil, err
	}
	shut = func() { os.RemoveAll(dir); f.Close() }
	at = filepath.Join(dir, filepath.Base(src))
	if os.Symlink(f.Path(), at) != nil {
		// Windows makes links only for some accounts.
		if err := copyWhole(f.Path(), at); err != nil {
			shut()
			return src, nil, nil, err
		}
		os.Chtimes(at, st.ModTime(), st.ModTime())
	}
	return at, st, shut, nil
}

// owned is a copy of src at a path of its own, for a program that looks up
// where a file is and opens that place again; src itself where nothing is
// held (hold).
func owned(src string) (string, func(), error) {
	if st, err := os.Lstat(src); err != nil || st.Mode()&fs.ModeSymlink == 0 {
		return src, func() {}, nil
	}
	if _, ok := reach.Current(); !ok {
		return src, func() {}, nil
	}
	dir, err := os.MkdirTemp("", "studio-read-")
	if err != nil {
		return "", nil, err
	}
	at := filepath.Join(dir, filepath.Base(src))
	if err := copyWhole(src, at); err != nil {
		os.RemoveAll(dir)
		return "", nil, err
	}
	return at, func() { os.RemoveAll(dir) }, nil
}

// updateDownmark is preextract.ts's step for one document.
func (x *Extractor) updateDownmark(ctx context.Context, src, cache, orig string, st os.FileInfo, r *FileResult) {
	if x.downmarkCurrent(cache, orig, st) {
		r.Action = Reused
		return
	}
	entry, pages, warnings, err := x.Downmark(ctx, src)
	r.Warnings = len(warnings)
	if err != nil {
		x.log("preextract: %s: %.200s", r.Rel, err)
		r.Err = err
		return
	}
	for i, w := range warnings {
		if i == 5 {
			x.log("preextract: %s: %d more warnings", r.Rel, len(warnings)-5)
			break
		}
		loc := ""
		if w.Location != "" {
			loc = " (" + w.Location + ")"
		}
		x.log("preextract: %s: %s%s: %s", r.Rel, w.Code, loc, w.Error())
	}
	// The first line of what Downmark gives is its provenance line.
	prov, body := entryParts(entry)
	if err := writeEntry(cache, prov, body, orig, st, pages); err != nil {
		if errors.Is(err, errSourceChanged) {
			x.changedDuringRead(r, cache)
			return
		}
		x.log("preextract: %s: %.200s", r.Rel, err)
		r.Err, r.keep = err, true
		return
	}
	r.Action, r.Converted, r.Err, r.Pages = Written, true, nil, pages
}

// changedDuringRead records a source that changed while it was read: the
// text read is of a version no longer on disk, so it is not cached and the
// old entry, where there is one, stands as it was. The next pass sees the
// source newer than the entry and reads it again, so this is not a failure.
func (x *Extractor) changedDuringRead(r *FileResult, cache string) {
	r.Err, r.Text = nil, ""
	if _, err := os.Stat(cache); err == nil {
		r.Action = Reused
	} else {
		r.Action = Skipped
	}
}

// downmarkCurrent reports whether an entry is current and written by this
// converter: nothing to redo. A version mismatch reconverts this one file,
// which is what makes an upgrade reach a deployment that only ever indexes
// subtrees.
func (x *Extractor) downmarkCurrent(cache, orig string, st os.FileInfo) bool {
	ok, size := fresh(cache, orig, st)
	return ok && size > 0 && x.ownEntry(cache)
}

// ownEntry reports whether this converter wrote an entry.
func (x *Extractor) ownEntry(cache string) bool {
	was := EntryVersion(cache)
	return was == x.version || (was == x.version+noOCR && !x.ocr)
}

// rechecks reports whether Update reads a current entry of this size again.
func (x *Extractor) rechecks(name string, size int64) bool {
	return Suffix(name) == ".pdf" && x.ocr && size < ocrTextCeiling*4
}

// recheck reads a current PDF entry whose text is thin for its page count
// again with OCR, keeping the result (enrich.py's 'recheck' task). This is
// how text drawn as vector outlines, which downmark's OCR cannot see (it
// reads the images a page paints), gets read: pdftoppm renders the page.
func (x *Extractor) recheck(ctx context.Context, src, cache, orig string, st os.FileInfo) {
	b, err := os.ReadFile(cache)
	if err != nil {
		return
	}
	text := pytext.ReadText(b, MaxText)
	had, _ := pagesread.FromHead(text)
	thick, pages, ran := x.ocrIfThin(ctx, src, text)
	if !ran {
		return
	}
	thick = pytext.Head(thick, MaxText)
	if thick != text || pages.Partial() != had.Partial() {
		// What the OCR read follows the entry's text, whose first line is
		// the Studio's.
		prov, body := entryParts(thick)
		if err := writeEntry(cache, prov, body, orig, st, pages); err != nil && !errors.Is(err, errSourceChanged) {
			x.log("cache write failed %s: %v", cache, err)
		}
	}
}

// fallback is enrich.py's reader for a PDF or Office document downmark
// did not convert.
func (x *Extractor) fallback(ctx context.Context, src string) (string, pagesread.Record, error) {
	none := pagesread.Record{}
	switch Suffix(src) {
	case ".pdf":
		text, pages := x.pdfText(ctx, src)
		return text, pages, nil
	case ".doc":
		text, err := x.Legacy(ctx, src)
		return text, none, err
	}
	f, err := os.Open(src)
	if err != nil {
		return "", none, nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", none, nil
	}
	switch Suffix(src) {
	case ".docx":
		return ooxmlDocx(f, st.Size()), none, nil
	case ".pptx":
		return ooxmlPptx(f, st.Size()), none, nil
	case ".xlsx":
		return ooxmlXlsx(f, st.Size()), none, nil
	}
	return "", none, nil
}

// native reads an OpenDocument, .xls, .ppt or mail file with the reader
// here.
func (x *Extractor) native(src string) string {
	if mail.Suffixes[Suffix(src)] {
		text, _ := mail.ReadFile(src, MaxText)
		return text
	}
	f, err := os.Open(src)
	if err != nil {
		return ""
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return ""
	}
	var text string
	switch Suffix(src) {
	case ".xls":
		text, _ = xls.Text(f, st.Size(), MaxText)
	case ".ppt":
		text, _ = ppt.Text(f, st.Size(), MaxText)
	default:
		text, _ = odf.Text(f, st.Size(), MaxText)
	}
	return text
}

func (x *Extractor) updateImage(ctx context.Context, src, cache string, st os.FileInfo, r FileResult) FileResult {
	if x.imageCurrent(cache, src, st, true) {
		r.Action = Reused
		return r
	}
	if !x.imagesUseful() {
		r.Action = Skipped
		return r
	}
	text, complete, err := x.Image(ctx, src, r.Rel)
	if err != nil {
		r.Action, r.Err = Failed, err
		return r
	}
	text = pytext.Head(text, MaxText)
	// Images cache even when empty: OCR and captions are expensive and a
	// picture with no text is a real answer, unless the caption request
	// failed, which the next pass retries.
	if !complete {
		r.Action, r.Text, r.Err = Failed, text, errCaption
		return r
	}
	prov, body := readerEntry(text)
	if err := writeEntry(cache, prov, body, src, st, pagesread.Record{}); err != nil {
		if errors.Is(err, errSourceChanged) {
			x.changedDuringRead(&r, cache)
			return r
		}
		x.log("cache write failed %s: %v", cache, err)
		r.Action, r.Text, r.Err, r.keep = Failed, text, err, true
		return r
	}
	r.Action = Written
	return r
}

// imageCurrent reports whether an image's entry is kept.
func (x *Extractor) imageCurrent(cache, src string, st os.FileInfo, restamp bool) bool {
	var ok bool
	if restamp {
		ok, _ = fresh(cache, src, st)
	} else {
		ok, _ = Current(cache, src, st)
	}
	// An empty entry while a vision model is configured was written by a
	// failed request or before captions were switched on.
	return ok && (x.opt.Vision.Model == "" || entryHasText(cache))
}

// kept is a file whose entry stat calls found current, which Update may
// still read: its entry's converter or a short PDF's thin text decide.
type kept struct {
	src, name, cache string
	downmark         bool
	size             int64
}

// stated takes Update's steps for rel as far as stat calls decide them: ok
// is false where Update reads the file, and k is the entry still to read
// where they leave it open.
func (x *Extractor) stated(src, rel, cacheRoot string) (k *kept, ok bool) {
	name := path.Base(rel)
	kind := x.KindOf(name)
	st, err := reach.Stat(rootOf(src, rel), src)
	if err != nil {
		return nil, false
	}
	cache := CacheFile(cacheRoot, rel)
	switch kind {
	case KindNone, KindText:
		return nil, true
	}
	if x.onlineOnly(src, st) {
		return nil, true
	}
	if kind == KindImage {
		return nil, x.imageCurrent(cache, src, st, false)
	}
	if LockFile(name) {
		return nil, true
	}
	ok, size := Current(cache, src, st)
	downmark := kind == KindDownmark
	if !ok || downmark && size == 0 {
		return nil, false
	}
	return &kept{src: src, name: name, cache: cache, downmark: downmark, size: size}, true
}

// thinAgain reports whether Update reads a current entry with OCR again.
func (x *Extractor) thinAgain(ctx context.Context, k *kept) bool {
	if !x.rechecks(k.name, k.size) {
		return false
	}
	b, err := os.ReadFile(k.cache)
	if err != nil {
		return true
	}
	_, thin := x.thinText(ctx, k.src, pytext.ReadText(b, MaxText))
	return thin
}

// SkipDirs are the folder names a pass with no PassOptions.Skip does not
// enter: what a new index skip file lists.
var SkipDirs = set(skipfile.Default...)

// PassOptions scope a pass.
type PassOptions struct {
	KBRoot    string
	CacheRoot string
	// Subdir restricts the pass to this KB-relative folder.
	Subdir string
	// NoRecurse reads only Subdir itself, not the folders in it.
	NoRecurse bool
	// Skip are the folder names the pass does not enter, the index's skip
	// file's. Nil is SkipDirs.
	Skip map[string]bool
	// SkipTypes are the file types (skipfile.CleanTypes) whose files are
	// passed by unread: they keep their names in the index alone.
	SkipTypes []string
	// Progress is called with the files done of those found.
	Progress func(done, total int)
	// Budget is the pass's share of the Studio's memory limit: a worker
	// takes its next file when the budget has room for it. Nil is none.
	Budget *memlimit.Budget
	// InFlight is a file kept naming the files being read (memory.go).
	InFlight string
	// LeftOut are files not read for the memory limit (memory.go).
	LeftOut LeftOut
}

// KindCount is a pass's count for one suffix.
type KindCount struct {
	Files   int `json:"files"`
	Written int `json:"written"`
	Reused  int `json:"reused"`
	Failed  int `json:"failed"`
}

// Summary is what a pass did. The first six fields are preextract.ts's
// summary, for the documents downmark reads.
type Summary struct {
	Scanned   int                   `json:"scanned"`
	Converted int                   `json:"converted"`
	Reused    int                   `json:"reused"`
	Warned    int                   `json:"warned"`
	Failed    int                   `json:"failed"`
	Ms        int64                 `json:"ms"`
	Files     int                   `json:"files"`
	Written   int                   `json:"written"`
	OCR       bool                  `json:"ocr"`
	Kinds     map[string]*KindCount `json:"kinds"`
	// OnlineOnly counts the files of the pass, text files included, left
	// unread as online only (Options.Download off).
	OnlineOnly int `json:"onlineOnly,omitempty"`
	// UnreadCount counts the files no reader could read; Unread names the
	// first UnreadMax of them, by path, with why.
	UnreadCount int      `json:"unreadCount"`
	Unread      []Unread `json:"unread,omitempty"`
}

// Run brings the extract cache up to date for every file in scope that
// is read into it, Jobs at a time.
func (x *Extractor) Run(ctx context.Context, p PassOptions) (Summary, error) {
	t0 := time.Now()
	s := Summary{OCR: x.ocr, Kinds: map[string]*KindCount{}}
	if p.CacheRoot != "" {
		// The cache mirrors the source's names and holds the text of every
		// file read: the builder's alone, whatever an earlier version made.
		// Under a root build that is required; otherwise a cache on storage
		// that cannot be changed is used as it is, as its writes are.
		if err := posixaccess.PrivateDir(p.CacheRoot); err != nil && posixaccess.FileLevel() {
			return s, fmt.Errorf("extract: %w", err)
		}
	}
	var files []string
	err := x.walkAll(p, func(rel string) bool { files = append(files, rel); return true }, func(abs string) {
		if st, err := os.Stat(abs); err == nil && x.onlineOnly(abs, st) {
			s.OnlineOnly++
		}
	})
	if err != nil {
		return s, err
	}
	sort.Strings(files)
	total := len(files)
	if p.Progress != nil {
		p.Progress(0, total)
	}
	results := make([]FileResult, total)
	order := handOutOrder(p.KBRoot, files, x.jobs)
	work := make(chan int)
	flight := &inFlight{file: p.InFlight}
	var wg sync.WaitGroup
	var mu sync.Mutex
	done := 0
	for range min(x.jobs, max(total, 1)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range work {
				rel := files[i]
				abs := filepath.Join(p.KBRoot, filepath.FromSlash(rel))
				need := x.need(abs)
				switch {
				case p.LeftOut.Has(rel, abs) && !x.current(abs, rel, p.CacheRoot):
					results[i] = FileResult{Rel: rel, Kind: x.KindOf(filepath.Base(abs)), Action: Failed, Reason: ReasonMemory}
				case need <= lightNeed || p.Budget == nil:
					results[i] = x.Update(ctx, abs, rel, p.CacheRoot)
				default:
					if release, ok := p.Budget.Room(ctx, need); ok {
						flight.set(rel, true)
						results[i] = x.Update(ctx, abs, rel, p.CacheRoot)
						flight.set(rel, false)
						release()
					}
				}
				mu.Lock()
				done++
				if p.Progress != nil {
					p.Progress(done, total)
				}
				mu.Unlock()
			}
		}()
	}
feed:
	for _, i := range order {
		select {
		case work <- i:
		case <-ctx.Done():
			break feed
		}
	}
	close(work)
	wg.Wait()
	for _, r := range results {
		if r.Action == OnlineOnly {
			s.OnlineOnly++
		}
		if r.Rel != "" && r.Action == Failed && r.Text == "" {
			s.UnreadCount++
			if len(s.Unread) < UnreadMax {
				s.Unread = append(s.Unread, Unread{Path: r.Rel, Reason: r.Reason})
			}
			detail := ""
			if r.Err != nil && ownMessage(r.Err.Error()) != r.Reason {
				detail = " (" + ownMessage(r.Err.Error()) + ")"
			}
			x.log("cannot read %s: %s%s", r.Rel, r.Reason, detail)
		}
		if r.Rel == "" || r.Action == Skipped || r.Action == OnlineOnly {
			continue
		}
		suffix := Suffix(r.Rel)
		k := s.Kinds[suffix]
		if k == nil {
			k = &KindCount{}
			s.Kinds[suffix] = k
		}
		s.Files++
		k.Files++
		switch r.Action {
		case Written:
			s.Written++
			k.Written++
		case Reused:
			k.Reused++
		case Failed:
			k.Failed++
		}
		if r.Kind == KindDownmark {
			s.Scanned++
			switch {
			case r.Converted:
				s.Converted++
				if r.Warnings > 0 {
					s.Warned++
				}
			case r.Action == Reused && r.Err == nil:
				s.Reused++
			default:
				s.Failed++
			}
		}
	}
	s.Ms = time.Since(t0).Milliseconds()
	return s, ctx.Err()
}

// handOutOrder is the order the workers take files in: the biggest first,
// so a big document met late does not leave the pass waiting on one worker
// while the others sit idle. A file's size is a fair guess at its work.
// With no more files than workers, every file starts at once anyway.
func handOutOrder(root string, files []string, jobs int) []int {
	order := make([]int, len(files))
	for i := range order {
		order[i] = i
	}
	if jobs < 2 || len(files) <= jobs {
		return order
	}
	size := make([]int64, len(files))
	for i, rel := range files {
		if st, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err == nil {
			size[i] = st.Size()
		}
	}
	sort.SliceStable(order, func(a, b int) bool { return size[order[a]] > size[order[b]] })
	return order
}

// Plan lists the files in scope that the cache holds text for, as
// KB-relative slash-separated paths in sorted order. Folders named in
// PassOptions.Skip are not entered, a symbolic link to a file in the
// knowledge base is read as the file (LinkInside), and one to a folder is
// not followed.
func (x *Extractor) Plan(p PassOptions) ([]string, error) {
	var files []string
	if err := x.walk(p, func(rel string) bool { files = append(files, rel); return true }); err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

// Unchanged reports whether a pass would read nothing: Update would keep
// the entry of every file Plan lists as it is. reused is how many of those
// files downmark reads, the count a pass's summary gives. A new or changed
// file shows in stat calls, so those come first, for every file, and stop
// at the first file a pass would read; then the entries' versions; then
// the page counts, which can start pdfinfo for each short PDF.
func (x *Extractor) Unchanged(ctx context.Context, p PassOptions) (reused int, ok bool, err error) {
	reused, _, ok, err = x.UnchangedOnline(ctx, p)
	return reused, ok, err
}

// UnchangedOnline is Unchanged, with the count a pass would give of the
// files left online only (Summary.OnlineOnly) where ok.
func (x *Extractor) UnchangedOnline(ctx context.Context, p PassOptions) (reused, online int, ok bool, err error) {
	if p.CacheRoot == "" {
		return 0, 0, false, nil
	}
	var all []*kept
	ok = true
	countText := func(abs string) {
		if st, err := os.Stat(abs); err == nil && x.onlineOnly(abs, st) {
			online++
		}
	}
	err = x.walkAll(p, func(rel string) bool {
		src := filepath.Join(p.KBRoot, filepath.FromSlash(rel))
		if x.checksOnline() {
			if st, err := os.Stat(src); err == nil && x.onlineOnly(src, st) {
				online++
				return true
			}
		}
		// Left out for the memory limit: a pass would leave it out again,
		// or keep the text it has.
		if p.LeftOut.Has(rel, src) {
			return true
		}
		k, cur := x.stated(src, rel, p.CacheRoot)
		if !cur {
			ok = false
			return false
		}
		if k != nil {
			all = append(all, k)
			if k.downmark {
				reused++
			}
		}
		return true
	}, countText)
	if err != nil || !ok {
		return 0, 0, false, err
	}
	for _, k := range all {
		if k.downmark && !x.ownEntry(k.cache) {
			return 0, 0, false, nil
		}
	}
	for _, k := range all {
		if x.thinAgain(ctx, k) {
			return 0, 0, false, nil
		}
	}
	return reused, online, true, nil
}

// walk calls each with the KB-relative slash-separated path of every file
// Plan lists, in walk order, until each returns false.
func (x *Extractor) walk(p PassOptions, each func(rel string) bool) error {
	return x.walkAll(p, each, nil)
}

// walkAll is walk, calling text, where online only files can be (see
// onlineOnly), with each text file it passes by: the words pass reads
// those, and a count of what was left online only includes them.
func (x *Extractor) walkAll(p PassOptions, each func(rel string) bool, text func(abs string)) error {
	if !x.checksOnline() {
		text = nil
	}
	skip := p.Skip
	if skip == nil {
		skip = SkipDirs
	}
	sub := strings.Trim(filepath.ToSlash(p.Subdir), "/")
	start := p.KBRoot
	if sub != "" {
		for _, part := range strings.Split(sub, "/") {
			if part == ".." {
				return errors.New("extract: subdir escapes the knowledge base")
			}
			if skip[part] || staging.Name(part) {
				return nil
			}
		}
		start = filepath.Join(p.KBRoot, filepath.FromSlash(sub))
	}
	root := RealRoot(p.KBRoot)
	err := reach.WalkDir(p.KBRoot, start, func(abs string, d fs.DirEntry, err error) error {
		if err != nil {
			if abs == start {
				return err
			}
			x.log("cannot read %s: %v", abs, err)
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if abs == start {
				return nil
			}
			if p.NoRecurse || skip[d.Name()] || staging.Name(d.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		if skipfile.TypeOf(d.Name(), p.SkipTypes) {
			return nil
		}
		k := x.KindOf(d.Name())
		if k == KindText && text != nil {
			text(abs)
		}
		if k == KindNone || k == KindText {
			return nil
		}
		if !d.Type().IsRegular() {
			if d.Type()&fs.ModeSymlink == 0 {
				return nil
			}
			st, err := reach.Stat(p.KBRoot, abs)
			if err != nil || !st.Mode().IsRegular() || !LinkRead(abs, root) {
				return nil
			}
		}
		rel, err := filepath.Rel(p.KBRoot, abs)
		if err != nil {
			return nil
		}
		if !each(filepath.ToSlash(rel)) {
			return fs.SkipAll
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("extract: %w", err)
	}
	return nil
}

// RealRoot is a library's folder with the symbolic links in its path
// resolved, for LinkInside.
func RealRoot(root string) string {
	if real, err := filepath.EvalSymlinks(root); err == nil {
		return real
	}
	return filepath.Clean(root)
}

// LinkInside reports whether the symbolic link abs resolves to a path inside
// the library whose folder RealRoot gave as root. It does not check that the
// path is a file: the callers stat it and require a regular file. The text of
// a link's target outside the library (a link to ~/.ssh/id_rsa) is never read,
// and a link that loops resolves to nothing.
func LinkInside(abs, root string) bool {
	target, err := filepath.EvalSymlinks(abs)
	return err == nil && strings.HasPrefix(target, root+string(filepath.Separator))
}

// LinkRead says whether the text of the symbolic link abs is read: of one
// that leads into the library, and where links are held to folders
// (internal/reach) of any the caller's reach.Stat let through.
func LinkRead(abs, root string) bool {
	if p, _ := reach.Current(); p.Hold {
		return true
	}
	return LinkInside(abs, root)
}
