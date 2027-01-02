package extract

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/giraffesyo/downmark"
	"github.com/giraffesyo/downmark/all"
	dmpdf "github.com/giraffesyo/downmark/convert/pdf"
	gpdf "github.com/giraffesyo/pdf"
	"github.com/giraffesyo/pdf/ocr/tesseract"

	"github.com/parallelworks/activate-studio/server-go/internal/extract/pagesread"
	"github.com/parallelworks/activate-studio/server-go/internal/extract/pytext"
)

// engineFor is the downmark engine for one document. A PDF read with OCR
// gets an engine of its own, because downmark's OCR budget (ocr.Limit)
// counts every page the engine reads: shared by a pass, it would stop
// reading scans 30 pages into the pass rather than into each document.
// The options are the ones preextract.ts gives the binary: tesseract,
// the "thin" policy (pages with fewer than 50 glyphs that paint an
// image, as well as pages with none), at most 30 pages, 120 s a page and
// 300 s a document.
//
// The limiter is the Studio's own (pageLimiter), which reads what
// downmark's ocr.Limit reads and notes the pages it did not; nil where
// nothing is read with OCR.
func (x *Extractor) engineFor(pdf bool) (*downmark.Engine, *pageLimiter) {
	if !pdf || !x.ocr {
		return x.shared, nil
	}
	tess := &tesseract.Engine{Command: x.tools.Tesseract}
	limited := newPageLimiter(tess, ocrMaxPages, dmPageTimeout, dmTotalTimeout)
	return all.New(all.Options{PDF: dmpdf.Options{
		OCR:          boundedOCR{x: x, inner: limited},
		OCRPolicy:    gpdf.OCRTextlessPages,
		OCRMinGlyphs: dmMinGlyphs,
	}}), limited
}

// entryVersion is what this extractor writes after the provenance prefix
// for a document of this kind.
func (x *Extractor) entryVersion(pdf bool) string {
	if pdf && !x.ocr {
		return x.version + noOCR
	}
	return x.version
}

// Downmark converts one document as preextract.ts does and returns its
// cache entry: the provenance line, a blank line and the Markdown, cut to
// MaxText UTF-16 units as JavaScript cuts it. An empty result is
// errNoText. warnings are what the conversion reported losing. pages is
// the record of a PDF whose scanned pages were not all read, zero for a
// document read whole.
func (x *Extractor) Downmark(ctx context.Context, path string) (entry string, pages pagesread.Record, warnings []downmark.Warning, err error) {
	ext := Suffix(path)
	st, err := os.Stat(path)
	if err != nil {
		return "", pages, nil, err
	}
	if st.Size() > MaxInputBytes {
		return "", pages, nil, errTooLarge
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", pages, nil, err
	}
	pdf := ext == ".pdf"
	ctx, cancel := context.WithTimeout(ctx, DocumentTimeout)
	defer cancel()
	var res *downmark.Result
	engine, limiter := x.engineFor(pdf)
	err = guard(func() error {
		var err error
		// The npm package hands the binary the document on stdin with the
		// extension as its only hint, so no file name reaches downmark.
		res, err = engine.Convert(ctx, bytes.NewReader(data), downmark.StreamInfo{Extension: ext})
		return err
	})
	if err != nil {
		return "", pages, nil, err
	}
	// The binary writes its result as JSON, which replaces invalid UTF-8.
	md := pytext.JSONSafe(res.Markdown)
	if pytext.TrimJS(md) == "" {
		return "", pages, res.Warnings, errNoText
	}
	if limiter != nil {
		if unread := limiter.notRead(); len(unread) > 0 || limiter.askedMore() {
			if n, err := pdfPageCountOf(ctx, bytes.NewReader(data), int64(len(data))); err == nil {
				pages = pagesread.Build(n, unread)
				if !pages.Partial() {
					pages = pagesread.Record{Pages: n, ReadToEnd: true}
				}
			}
		}
	}
	entry = pytext.HeadUTF16(provenanceLine(x.entryVersion(pdf))+"\n\n"+md, MaxText)
	return entry, pages, res.Warnings, nil
}

var errTooLarge = errors.New("exceeds the converter's input limit")

// pdfText is enrich.py's extract_pdf for a PDF downmark did not convert:
// pdftotext -layout where installed and allowed, then, where that gave
// nothing, the PDF reader downmark is built on, in pypdf's place, then the
// OCR of a thin text layer. A pdftotext that runs out of time keeps the
// pages it wrote, and the reader, where allowed, goes on from the next.
func (x *Extractor) pdfText(ctx context.Context, path string) (string, pagesread.Record) {
	text, from := "", 1
	if x.tools.Pdftotext != "" && (x.opt.PDFReader == "auto" || x.opt.PDFReader == "pdftotext") {
		// -layout keeps columns and table cells apart.
		cmd, hctx, cancel := helper(ctx, pdftotextTimeout, x.tools.Pdftotext, "-layout", "-q", path, "-")
		var out bytes.Buffer
		cmd.Stdout = &out
		switch err := cmd.Run(); {
		case err == nil:
			text = pytext.Newlines(pytext.Decode(out.Bytes()))
		case hctx.Err() != nil && ctx.Err() == nil:
			// Out of time: the pages it wrote whole are kept. pdftotext
			// ends each page with a form feed.
			if i := bytes.LastIndexByte(out.Bytes(), '\f'); i >= 0 {
				text = pytext.Newlines(pytext.Decode(out.Bytes()[:i+1]))
				from += bytes.Count(out.Bytes()[:i+1], []byte{'\f'})
			}
			x.log("pdftotext took more than %s on %s: it wrote %d pages", pdftotextTimeout, path, from-1)
		}
		cancel()
	}
	if x.opt.PDFReader == "auto" || x.opt.PDFReader == "pypdf" {
		if from > 1 {
			text += readerText(ctx, path, from)
		} else if pytext.Strip(text) == "" {
			text = readerText(ctx, path, 1)
		}
	}
	text, pages, _ := x.ocrIfThin(ctx, path, text)
	return text, pages
}

// readerPages is how many pages readerText reads at a time, so that it can
// stop at the text limit or its time without reading the rest.
const readerPages = 32

// readerText is a PDF's text layer by github.com/giraffesyo/pdf, page by
// page in reading order, with no input size limit: enrich.py's pypdf step,
// which reads the PDFs downmark leaves (those over its 64 MB input limit
// among them) where there is no pdftotext. Like that step it stops past
// MaxText characters or after pdftotext's timeout, keeping the pages read.
// It begins at page first.
func readerText(ctx context.Context, path string, first int) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, pdftotextTimeout)
	defer cancel()
	var parts []string
	size := 0
	for total := -1; total < 0 || first <= total; first += readerPages {
		var doc *gpdf.Document
		err := guard(func() error {
			var err error
			doc, err = gpdf.ExtractWithOptions(ctx, f, st.Size(), gpdf.Options{
				Pages: []gpdf.PageRange{{First: first, Last: first + readerPages - 1}}, Concurrency: 1})
			return err
		})
		if err != nil || doc == nil {
			break
		}
		total = doc.PageCount
		for _, p := range doc.Pages {
			t := p.Text()
			parts = append(parts, t)
			size += pytext.Len(t)
		}
		if size > MaxText || ctx.Err() != nil || len(doc.Pages) == 0 {
			break
		}
	}
	return strings.Join(parts, "\n")
}

// PDFPageCount is a PDF's page count by the PDF reader downmark uses.
func PDFPageCount(ctx context.Context, path string) (n int, err error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return 0, err
	}
	return pdfPageCountOf(ctx, f, st.Size())
}

// pdfPageCountOf is PDFPageCount of a PDF held in r.
func pdfPageCountOf(ctx context.Context, r io.ReaderAt, size int64) (n int, err error) {
	err = guard(func() error {
		doc, err := gpdf.ExtractWithOptions(ctx, r, size, gpdf.Options{Pages: []gpdf.PageRange{{First: 1, Last: 1}}, Concurrency: 1})
		if err != nil {
			return err
		}
		n = doc.PageCount
		return nil
	})
	return n, err
}
