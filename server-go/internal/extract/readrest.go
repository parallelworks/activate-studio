package extract

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	gpdf "github.com/giraffesyo/pdf"
	"github.com/giraffesyo/pdf/ocr/tesseract"

	"github.com/parallelworks/activate-studio/server-go/internal/extract/ocrmark"
	"github.com/parallelworks/activate-studio/server-go/internal/extract/pagesread"
	"github.com/parallelworks/activate-studio/server-go/internal/extract/pytext"
)

// A scanned document read in part (pagesread) has its remaining pages
// read when a person asks, a few at a time: ReadRest reads the next
// RestBatch of them and writes the entry again whole, with their text
// after the text it had and the record of what is left, so that a reader
// stopped at any point (Stop, the Studio stopping, an update, the computer
// asleep) goes on from the record and reads nothing twice beyond the
// batch it was in.
//
// The pages are read as the build reads them, at a low priority: downmark's
// entry by the PDF reader and tesseract engine downmark uses, one page at
// a time, each page's text as downmark writes a page, under its mark, and
// put where it stands: before the mark of the next page read by OCR, or
// after the text where there is none. A document scanned throughout then
// ends byte for byte as one read with no page limit, whichever pages the
// build read first. Typed pages have no mark: in a document with typed
// and scanned pages, an added page stands after the typed text before
// the next scanned page. The fallback reader's pages go after its OCR
// text, drawn and read as its OCR reads them.
//
// A page that paints no picture has nothing to read, costs nothing and
// leaves the record. A page that fails, or does not finish in its time,
// is recorded as failed and the reader goes on: it is read again only
// when a person asks (RestOptions.Failed). Past the text the Studio keeps
// (MaxText), the pages left are recorded for the text limit. The last
// page read leaves the other form of the record, read to the end.

// RestBatch is how many pages ReadRest reads at once.
const RestBatch = 8

// restPictureCap is the memory cap of the reading: the most a picture of a
// page may take decoded (4 bytes a pixel). A page with a larger one is
// recorded as failed, not read.
var restPictureCap int64 = 256 << 20

// restPageTimeout is the most one page may take; restBatchSlack is what a
// batch may take past its pages' time, for the PDF reader.
var (
	restPageTimeout = dmPageTimeout
	restBatchSlack  = 60 * time.Second
)

// restBatchTime is the most a reading of n pages by the PDF reader may take.
var restBatchTime = func(n int) time.Duration { return time.Duration(n)*restPageTimeout + restBatchSlack }

// RestOptions say which pages ReadRest reads.
type RestOptions struct {
	// Failed also reads the pages that failed before, as a person's press
	// asks; the reader alone never does.
	Failed bool
	// Tried are the pages this press read already that failed, for the
	// first time or again: none is read a second time.
	Tried []int
	// Batch is how many pages, RestBatch where 0.
	Batch int
}

// wants says whether page p, left unread for w, is to be read.
func (o RestOptions) wants(w pagesread.Why, p int) bool {
	switch w {
	case pagesread.PageLimit, pagesread.TimeLimit:
		return true
	case pagesread.Failed:
		return o.Failed && !slices.Contains(o.Tried, p)
	}
	return false
}

// RestResult is what one ReadRest did.
type RestResult struct {
	// Pages is the record after: Partial while pages are left, ReadToEnd
	// when none is (and zero for a document that was whole before).
	Pages pagesread.Record
	// Read is how many pages were read now (their text added, where they
	// had any); NoPicture those left for painting none; Failed those that
	// failed now; Left those still to read.
	Read, NoPicture, Failed, Left int
	// OCRTime is what the pages read took, for the pace.
	OCRTime time.Duration
	// Written: the entry was written again.
	Written bool
	// Retried are the failed pages read again now, read or not; FailedNow
	// the pages that failed now, for the first time or again, which the
	// same press does not read again (RestOptions.Tried).
	Retried, FailedNow []int
}

// Whole says whether the document has nothing left to read.
func (r RestResult) Whole() bool { return r.Left == 0 }

// ErrRestStale is ReadRest's answer for a file that changed since its
// entry was written, or an entry that changed while its pages were read:
// the next build reads the file again, and writes its record.
var ErrRestStale = errors.New("the file changed since it was read")

// ErrRestNoProgress is ReadRest's answer for a batch from which nothing
// was learnt though nobody stopped it: no page read, failed or found
// without a picture.
var ErrRestNoProgress = errors.New("none of the pages asked for could be read or marked")

// RestLeft is how many pages of rec ReadRest would read with o: those
// left for the page or the time limit, and on a press the failed ones not
// tried again yet.
func RestLeft(rec pagesread.Record, o RestOptions) int {
	n := 0
	for _, s := range rec.NotRead {
		for p := s.First; p <= s.Last; p++ {
			if o.wants(s.Why, p) {
				n++
			}
		}
	}
	return n
}

// ReadRest reads the next pages of the PDF src left unread in its entry in
// cacheRoot (rel is its path in the library), and writes the entry again.
func (x *Extractor) ReadRest(ctx context.Context, src, rel, cacheRoot string, o RestOptions) (RestResult, error) {
	var res RestResult
	if !x.ocr {
		return res, errors.New("OCR is off or tesseract is not installed")
	}
	useCache(cacheRoot, x.opt.Log)
	file := CacheFile(cacheRoot, rel)
	st, err := os.Stat(src)
	if err != nil {
		return res, err
	}
	if ok, _ := Current(file, src, st); !ok {
		return res, ErrRestStale
	}
	before, err := os.Stat(file)
	if err != nil {
		return res, err
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return res, err
	}
	text := pytext.Newlines(pytext.Decode(raw))
	rec, partial := pagesread.FromHead(text)
	if !partial {
		res.Pages = rec
		return res, nil
	}
	batch := o.Batch
	if batch <= 0 {
		batch = RestBatch
	}
	var todo []int
	for _, s := range rec.NotRead {
		for p := s.First; p <= s.Last && len(todo) < batch; p++ {
			if o.wants(s.Why, p) {
				todo = append(todo, p)
			}
		}
	}
	if len(todo) == 0 {
		res.Pages = rec
		return res, nil
	}
	makeEntriesLock(cacheRoot)
	prov, body := entryParts(text)
	if restFull(prov, body) {
		// The text was full already: the pages left would add nothing.
		whys := map[int]pagesread.Why{}
		for _, s := range rec.NotRead {
			for p := s.First; p <= s.Last; p++ {
				whys[p] = s.Why
				if s.Why != pagesread.TextLimit {
					whys[p] = pagesread.TextLimit
				}
			}
		}
		return x.restWrite(ctx, res, file, src, st, before, text, prov, body, pagesread.Build(rec.Pages, whys), o)
	}
	var got map[int]restPage
	if prov != "" {
		got, res.OCRTime, err = x.restDownmark(ctx, src, todo)
	} else {
		got, res.OCRTime, err = x.restRendered(ctx, src, todo)
	}
	if err != nil {
		return res, err
	}

	// The record after: the pages read, and those that paint no picture,
	// leave it; the pages not reached stay as they were.
	whys := map[int]pagesread.Why{}
	for _, s := range rec.NotRead {
		for p := s.First; p <= s.Last; p++ {
			whys[p] = s.Why
		}
	}
	var added []addedPage
	for _, p := range todo {
		g, reached := got[p]
		if reached && whys[p] == pagesread.Failed {
			res.Retried = append(res.Retried, p)
		}
		switch {
		case !reached:
		case g.failed:
			whys[p] = pagesread.Failed
			res.Failed++
			res.FailedNow = append(res.FailedNow, p)
		case g.noPicture:
			delete(whys, p)
			res.NoPicture++
		default:
			delete(whys, p)
			res.Read++
			if g.text != "" {
				added = append(added, addedPage{p, g.text})
			}
		}
	}
	if res.Read+res.NoPicture+res.Failed == 0 {
		// Nothing was learnt: nothing is written. Where nobody stopped the
		// reading, the same pages would be asked for ever: an error, on
		// which the reader stops and says so.
		res.Pages = rec
		res.Left = RestLeft(rec, o)
		if err := ctx.Err(); err != nil {
			return res, err
		}
		return res, ErrRestNoProgress
	}
	newBody, full, cutOut := restBody(prov, body, added)
	for _, p := range cutOut {
		whys[p] = pagesread.TextLimit
	}
	if full {
		// The text is full: reading the pages left would add nothing.
		for p, w := range whys {
			if w != pagesread.TextLimit {
				whys[p] = pagesread.TextLimit
			}
		}
	}
	return x.restWrite(ctx, res, file, src, st, before, text, prov, newBody, pagesread.Build(rec.Pages, whys), o)
}

// restFull says whether an entry's text is as long as the Studio keeps.
func restFull(prov, body string) bool {
	if prov != "" {
		return utf16Len(prov+"\n"+body) >= MaxText
	}
	return pytext.Len(body) >= MaxText
}

// restWrite writes the entry again with newBody and the record next
// (read to the end where nothing is left), if it is still the one read
// of the file as it was.
func (x *Extractor) restWrite(ctx context.Context, res RestResult, file, src string, st, before os.FileInfo, text, prov, newBody string, next pagesread.Record, o RestOptions) (RestResult, error) {
	if !next.Partial() {
		next = pagesread.Record{Pages: next.Pages, ReadToEnd: true}
	}
	stamp, _ := stampFromHead(text)
	out := composeEntry(prov, newBody, stamp, next)
	if r, ok := pagesread.FromHead(out); ok != next.Partial() || r.ReadToEnd != next.ReadToEnd {
		// The first line has no room for the record (its spans do not fit
		// even taken together): an entry with none would be taken for one
		// read whole, so the reading stops here.
		return res, errors.New("the record of the pages left does not fit on the entry's first line")
	}
	// The entry must still be the one read, of the file as it was, when
	// it is replaced: the lock keeps every other write out meanwhile.
	err := withEntries(ctx, file, true, func() error {
		if now, err := os.Stat(src); err != nil || !sameStat(now, st) {
			return ErrRestStale
		}
		if now, err := os.Stat(file); err != nil || !now.ModTime().Equal(before.ModTime()) || now.Size() != before.Size() {
			return ErrRestStale
		}
		restBeforeWrite()
		return writeHeld(file, out)
	})
	if err != nil {
		return res, err
	}
	res.Written = true
	res.Pages = next
	o.Tried = append(slices.Clone(o.Tried), res.FailedNow...)
	res.Left = RestLeft(next, o)
	return res, nil
}

// restBeforeWrite runs holding the entries' lock, before the entry is
// replaced: a test's pause.
var restBeforeWrite = func() {}

// sameStat says whether two stats of a file are of the same version.
func sameStat(a, b os.FileInfo) bool {
	return a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && lastChange(a).Equal(lastChange(b))
}

// addedPage is a page read now, with its text as the entry holds it.
type addedPage struct {
	page int
	text string
}

// dmMarkRE finds downmark's mark of a page read by OCR, at a line's start.
var dmMarkRE = regexp.MustCompile(`(?m)^<!-- downmark: page (\d+) ` + regexp.QuoteMeta(ocrmark.Phrase) + ` -->`)

// restBody is an entry's body with the pages added, cut to the text the
// Studio keeps as the build cuts it; full says the text reached it, and
// cutOut are the pages whose text the cut left out whole (the text limit's).
func restBody(prov, body string, added []addedPage) (newBody string, full bool, cutOut []int) {
	if len(added) == 0 {
		return body, false, nil
	}
	slices.SortFunc(added, func(a, b addedPage) int { return a.page - b.page })
	if prov != "" {
		// downmark joins its pages with a blank line, in page order, and
		// then gives the whole its form (dmNormalize); the body is the line
		// after the provenance line, then the Markdown.
		md := strings.TrimPrefix(body, "\n")
		whole := prov + "\n\n" + pytext.JSONSafe(dmNormalize(placePages(md, added)))
		cut := pytext.HeadUTF16(whole, MaxText)
		full = len(cut) < len(whole) || utf16Len(whole) >= MaxText
		if len(cut) < len(whole) {
			kept := map[int]bool{}
			for _, p := range marked(cut) {
				kept[p] = true
			}
			for _, p := range marked(whole) {
				if !kept[p] {
					cutOut = append(cutOut, p)
				}
			}
		}
		return cut[len(prov)+1:], full, cutOut
	}
	// The fallback reader's OCR text follows its header, the pages joined
	// with a blank line, after the text layer where there is one. Its pages
	// have no marks: they go after the text there.
	var b strings.Builder
	b.WriteString(body)
	switch {
	case strings.Contains(body, OCRHeader):
		b.WriteString("\n\n")
	case pytext.Strip(body) != "":
		b.WriteString("\n\n" + OCRHeader + "\n")
	default:
		b.Reset()
		b.WriteString(OCRHeader + "\n")
	}
	starts := make([]int, len(added))
	for i, a := range added {
		if i > 0 {
			b.WriteString("\n\n")
		}
		starts[i] = b.Len()
		b.WriteString(a.text)
	}
	whole := b.String()
	cut := pytext.Head(whole, MaxText)
	for i, a := range added {
		if starts[i] >= len(cut) {
			cutOut = append(cutOut, a.page)
		}
	}
	return cut, len(cut) < len(whole) || pytext.Len(whole) >= MaxText, cutOut
}

// placePages puts each page added into downmark's Markdown md where it
// stands: before the mark of the next page after it that md holds, or
// after the text where none does. A document scanned throughout then
// has its pages in order whichever the build read first; a page after
// typed pages (which have no mark) goes after them.
func placePages(md string, added []addedPage) string {
	var b strings.Builder
	i, from := 0, 0
	for _, l := range dmMarkRE.FindAllStringSubmatchIndex(md, -1) {
		q, _ := strconv.Atoi(md[l[2]:l[3]])
		if i >= len(added) || added[i].page > q {
			continue
		}
		b.WriteString(md[from:l[0]])
		for ; i < len(added) && added[i].page < q; i++ {
			b.WriteString(added[i].text + "\n\n")
		}
		from = l[0]
	}
	b.WriteString(md[from:])
	for ; i < len(added); i++ {
		b.WriteString("\n\n" + added[i].text)
	}
	return b.String()
}

// marked are the pages whose marks s holds whole.
func marked(s string) []int {
	var out []int
	for _, m := range dmMarkRE.FindAllStringSubmatch(s, -1) {
		if p, err := strconv.Atoi(m[1]); err == nil {
			out = append(out, p)
		}
	}
	return out
}

// utf16Len is how many UTF-16 units s holds.
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n++
		if r >= 0x10000 {
			n++
		}
	}
	return n
}

// restPage is what became of one page.
type restPage struct {
	text      string // as the entry holds it, "" for none
	noPicture bool
	failed    bool
}

// restOCR reads the pages of a batch for downmark's engine, one at a time,
// and notes what became of each. It stands where the build's limiter
// stands, inside boundedOCR. It keeps what it read of each page, so that
// the batch read again without a page that hung takes nothing of the OCR
// again, and the page it is on, where the batch's time ends.
type restOCR struct {
	x     *Extractor
	inner gpdf.OCR
	mu    sync.Mutex
	pages map[int]restPage
	read  map[int][]gpdf.Glyph
	on    int
	took  time.Duration
}

func (o *restOCR) ExtractPage(ctx context.Context, req gpdf.OCRRequest) ([]gpdf.Glyph, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p := req.PageNumber
	if !paintsPicture(req.Page) {
		// A picture that could not be read is a failed page, as in a build.
		o.set(p, restPage{noPicture: req.Page.ImageCount <= len(req.Page.Images), failed: req.Page.ImageCount > len(req.Page.Images)})
		return nil, nil
	}
	for _, im := range req.Page.Images {
		if int64(im.Width)*int64(im.Height)*4 > restPictureCap {
			o.set(p, restPage{failed: true})
			o.x.log("page %d: a picture of %d by %d pixels is larger than the reading of remaining pages takes", p, im.Width, im.Height)
			return nil, fmt.Errorf("page %d: picture too large to read", p)
		}
	}
	o.mu.Lock()
	glyphs, kept := o.read[p]
	if !kept {
		o.on = p
	}
	o.mu.Unlock()
	if kept {
		return glyphs, nil
	}
	pctx, cancel := context.WithTimeout(ctx, restPageTimeout)
	defer cancel()
	start := time.Now()
	glyphs, err := o.inner.ExtractPage(pctx, req)
	took := time.Since(start)
	if ctx.Err() != nil {
		// Stopped, or the batch's time ended: the page was neither read
		// nor failed, and on still names it.
		return nil, ctx.Err()
	}
	o.mu.Lock()
	o.took += took
	o.mu.Unlock()
	if err != nil && len(glyphs) == 0 {
		o.set(p, restPage{failed: true})
		return nil, err
	}
	o.mu.Lock()
	o.read[p] = glyphs
	o.mu.Unlock()
	o.set(p, restPage{})
	return glyphs, err
}

func (o *restOCR) set(p int, g restPage) {
	o.mu.Lock()
	o.pages[p] = g
	if o.on == p {
		o.on = 0
	}
	o.mu.Unlock()
}

// restDownmark reads pages of a PDF downmark converted, as downmark reads
// them. Where the batch's time ends on a page that hangs, that page is
// recorded as failed, and the batch is read again without it and without
// the pages not reached: the pages read before it keep their text, from
// what the OCR read of them. A page asked for that the PDF reader did not
// give, though it came to its end, is failed.
func (x *Extractor) restDownmark(ctx context.Context, src string, pages []int) (map[int]restPage, time.Duration, error) {
	data, err := os.ReadFile(src)
	if err != nil {
		return nil, 0, err
	}
	tess := &tesseract.Engine{Command: x.tools.Tesseract, Run: runLow}
	ocr := &restOCR{x: x, inner: tess, pages: map[int]restPage{}, read: map[int][]gpdf.Glyph{}}
	out := map[int]restPage{}
	ask := pages
	for range len(pages) + 1 {
		if len(ask) == 0 {
			break
		}
		doc, timedOut, err := x.restDownmarkRun(ctx, data, ask, ocr)
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
		if err == nil && doc != nil {
			given := map[int]bool{}
			for _, page := range doc.Pages {
				given[page.Number] = true
				g, asked := ocr.pages[page.Number]
				if !asked {
					// Not a page downmark asks OCR about: its text, if any,
					// is in the entry already.
					out[page.Number] = restPage{noPicture: true}
					continue
				}
				if !g.noPicture && !g.failed {
					g.text = downmarkPage(page)
				}
				out[page.Number] = g
			}
			for _, p := range ask {
				if !given[p] {
					out[p] = restPage{failed: true}
					x.log("page %d of %s: the PDF reader gave no such page", p, src)
				}
			}
			return out, ocr.took, nil
		}
		if !timedOut {
			return nil, 0, fmt.Errorf("the PDF could not be read: %v", err)
		}
		// The batch's time ended: the page the OCR was on is failed, and
		// the batch is read again with the pages read well only. Where it
		// was on none (the time ended in the PDF reader), no page is
		// blamed; what was read is kept the same way.
		ask = nil
		ocr.mu.Lock()
		hung := ocr.on
		ocr.on = 0
		for _, p := range pages {
			g, ok := ocr.pages[p]
			switch {
			case !ok:
			case g.noPicture || g.failed:
				out[p] = g
			default:
				ask = append(ask, p)
			}
		}
		ocr.mu.Unlock()
		if hung != 0 {
			out[hung] = restPage{failed: true}
			x.log("page %d of %s did not finish in its time", hung, src)
		}
	}
	// Pages left without their text are not reached: the next batch asks
	// them again.
	return out, ocr.took, nil
}

// restDownmarkRun is one reading of pages by the PDF reader downmark uses,
// within the batch's time; timedOut says that time ended it.
func (x *Extractor) restDownmarkRun(ctx context.Context, data []byte, pages []int, ocr *restOCR) (*gpdf.Document, bool, error) {
	var ranges []gpdf.PageRange
	for _, p := range pages {
		ranges = append(ranges, gpdf.PageRange{First: p, Last: p})
	}
	bctx, cancel := context.WithTimeout(ctx, restBatchTime(len(pages)))
	defer cancel()
	var doc *gpdf.Document
	err := guard(func() error {
		var err error
		doc, err = gpdf.ExtractWithOptions(bctx, bytes.NewReader(data), int64(len(data)), gpdf.Options{
			Pages:       ranges,
			OCR:         boundedOCR{x: x, inner: ocr},
			OCRSelect:   dmThinPage,
			Concurrency: 1,
		})
		return err
	})
	if err == nil && doc == nil && bctx.Err() != nil && ctx.Err() == nil {
		// Ended by the time with no error said: not a whole reading.
		err = bctx.Err()
	}
	return doc, err != nil && bctx.Err() != nil && ctx.Err() == nil, err
}

// dmThinPage is downmark's choice of the pages it asks OCR about (the
// "thin" policy with a floor of dmMinGlyphs): a page with no text, or
// with little text that paints an image.
func dmThinPage(page gpdf.Page) bool {
	return len(page.Glyphs) == 0 || len(page.Glyphs) < dmMinGlyphs && page.ImageCount > 0
}

// downmarkPage is a page's text as downmark writes it: under its mark
// where OCR filled any of it in, "" for a page with no text.
func downmarkPage(page gpdf.Page) string {
	text := page.Text()
	if text == "" {
		return ""
	}
	if page.OCRGlyphs > 0 {
		text = fmt.Sprintf("<!-- downmark: page %d %s -->\n\n", page.Number, ocrmark.Phrase) + text
	}
	return text
}

// restRendered reads pages of a PDF the fallback reader read, as its OCR
// reads them: each page drawn at 200 dpi and read by tesseract. A page
// with nothing on it (hasSomething) has nothing to read, and leaves the
// record as one that paints no picture does.
func (x *Extractor) restRendered(ctx context.Context, src string, pages []int) (map[int]restPage, time.Duration, error) {
	pictured, given, err := pagesWithSomethingOf(ctx, src, pages)
	if err != nil {
		return nil, 0, err
	}
	tmp, err := tempFolder("studio-ocr-")
	if err != nil {
		return nil, 0, err
	}
	defer os.RemoveAll(tmp)
	out := map[int]restPage{}
	var took time.Duration
	for _, p := range pages {
		if ctx.Err() != nil {
			return out, took, nil
		}
		if !given[p] {
			// Asked for, and not given by a reader that came to its end.
			out[p] = restPage{failed: true}
			x.log("page %d of %s: the PDF reader gave no such page", p, src)
			continue
		}
		if !pictured[p] {
			out[p] = restPage{noPicture: true}
			continue
		}
		start := time.Now()
		prefix := filepath.Join(tmp, fmt.Sprintf("p%d", p))
		x.renderPage(ctx, src, p, prefix)
		if ctx.Err() != nil {
			return out, took, nil
		}
		// Only a whole PNG is read: one pdftoppm was stopped on is not.
		png := ""
		pngs, _ := filepath.Glob(prefix + "-*.png")
		for _, f := range pngs {
			if b, err := os.ReadFile(f); pageOfPNG(f) == p && err == nil && bytes.HasSuffix(b, pngEnd) {
				png = f
			}
		}
		if png == "" {
			out[p] = restPage{failed: true}
			continue
		}
		t, err := x.lowTesseract(ctx, png)
		for _, f := range pngs {
			os.Remove(f)
		}
		if ctx.Err() != nil {
			return out, took, nil
		}
		took += time.Since(start)
		if err != nil {
			out[p] = restPage{failed: true}
			continue
		}
		out[p] = restPage{text: pytext.Strip(t)}
	}
	return out, took, nil
}

// pagesWithSomethingOf says which of a PDF's pages have something on them
// (hasSomething), and which the PDF reader gave.
func pagesWithSomethingOf(ctx context.Context, src string, pages []int) (map[int]bool, map[int]bool, error) {
	f, err := os.Open(src)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	var ranges []gpdf.PageRange
	for _, p := range pages {
		ranges = append(ranges, gpdf.PageRange{First: p, Last: p})
	}
	out, given := map[int]bool{}, map[int]bool{}
	err = guard(func() error {
		doc, err := gpdf.ExtractWithOptions(ctx, f, st.Size(), gpdf.Options{Pages: ranges, Concurrency: 1, IncludeAnnotations: true})
		if err != nil {
			return err
		}
		for _, p := range doc.Pages {
			out[p.Number] = hasSomething(p)
			given[p.Number] = true
		}
		return nil
	})
	return out, given, err
}

// renderPage draws one page as prefix-N.png at a low priority, as render
// draws the first pages.
func (x *Extractor) renderPage(ctx context.Context, src string, page int, prefix string) {
	if x.tools.Pdftoppm == "" {
		renderBuiltinPages(ctx, src, page, page, prefix)
		return
	}
	n := fmt.Sprint(page)
	cmd, _, cancel := lowHelper(ctx, restPageTimeout, x.tools.Pdftoppm, "-r", ocrRenderDPI, "-f", n, "-l", n, "-png", src, prefix)
	defer cancel()
	_ = cmd.Run()
}

// lowTesseract is tesseract at a low priority, as the fallback reader's
// OCR runs it on a drawn page. Unlike the build's, which takes what a
// tesseract that failed printed and only logs it, an exit that is not 0
// with no text is a failed page: a person asked for it.
func (x *Extractor) lowTesseract(ctx context.Context, path string) (string, error) {
	cmd, hctx, cancel := lowHelper(ctx, restPageTimeout, x.tools.Tesseract, path, "stdout", "--psm", "3")
	defer cancel()
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	if err != nil && hctx.Err() != nil {
		return "", hctx.Err()
	}
	if err != nil && strings.TrimSpace(out.String()) == "" {
		return "", fmt.Errorf("tesseract: %w", err)
	}
	if !utf8.Valid(out.Bytes()) {
		return "", errors.New("tesseract: output is not UTF-8")
	}
	return pytext.Newlines(out.String()), nil
}

// dmNormalize gives Markdown the form downmark gives its whole output:
// line ends as LF, no spaces or tabs at a line's end, at most one blank
// line in a row, none before or after, and one newline at the end.
func dmNormalize(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := strings.Split(s, "\n")
	var out strings.Builder
	blank := 0
	for _, l := range lines {
		l = strings.TrimRight(l, " \t")
		if l == "" {
			blank++
			continue
		}
		if out.Len() > 0 {
			out.WriteString(strings.Repeat("\n", min(blank+1, 2)))
		}
		blank = 0
		out.WriteString(l)
	}
	if out.Len() == 0 {
		return ""
	}
	out.WriteByte('\n')
	return out.String()
}
