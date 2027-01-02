package extract

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	gpdf "github.com/giraffesyo/pdf"

	"github.com/parallelworks/activate-studio/server-go/internal/extract/ocrmark"
	"github.com/parallelworks/activate-studio/server-go/internal/extract/pagesread"
	"github.com/parallelworks/activate-studio/server-go/internal/extract/pytext"
	"github.com/parallelworks/activate-studio/server-go/internal/extract/render"
)

// OCR budgets, as enrich.py and preextract.ts set them.
const (
	ocrMaxPages     = pagesread.ScannedLimit // pages OCR'd per document
	ocrCharsPerPage = 120                    // below this per page a PDF's text layer is thin
	ocrTextCeiling  = ocrCharsPerPage * ocrMaxPages
	ocrRenderDPI    = "200" // pdftoppm -r
	dmMinGlyphs     = 50    // downmark's "thin" policy floor
)

// Helper timeouts, variables so the tests can shorten them.
var (
	ocrRenderTimeout = 600 * time.Second // pdftoppm, the whole document
	ocrPageTimeout   = 180 * time.Second // tesseract, one rendered page
	ocrImageTimeout  = 120 * time.Second // tesseract, one image
	dmPageTimeout    = 120 * time.Second // downmark's OCR, one page
	dmTotalTimeout   = 300 * time.Second // downmark's OCR, one document
	pdftotextTimeout = 180 * time.Second
	pdfinfoTimeout   = 60 * time.Second
)

// downmarkOCRMarker is what downmark writes on a page its OCR filled in;
// a document carrying it has already been read as ink. IndexText leaves
// the mark out, so it is looked for in the entry's text as written.
const downmarkOCRMarker = ocrmark.Phrase

// OCRHeader opens the text enrich.py's OCR pass appends to a thin PDF.
const OCRHeader = "Text read from scanned pages (OCR):"

// acquire takes an OCR slot, or fails when ctx ends first.
func (x *Extractor) acquire(ctx context.Context) error {
	select {
	case x.sem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (x *Extractor) release() { <-x.sem }

// boundedOCR holds an OCR slot for each page downmark asks about, so the
// documents of a pass together run at most Jobs tesseract processes.
// downmark reads a document's pages on a worker per CPU, and without this
// each of Jobs documents could start that many at once.
type boundedOCR struct {
	x     *Extractor
	inner gpdf.OCR
}

func (b boundedOCR) ExtractPage(ctx context.Context, req gpdf.OCRRequest) ([]gpdf.Glyph, error) {
	if err := b.x.acquire(ctx); err != nil {
		return nil, err
	}
	defer b.x.release()
	// A picture a PDF holds as JPEG is handed to tesseract as it is stored:
	// only where it is one (pictureKind).
	req.Page.Images = slices.DeleteFunc(slices.Clone(req.Page.Images), func(im gpdf.Image) bool {
		return im.Filter == "DCTDecode" && pictureKind(im.Data) != "jpg"
	})
	return b.inner.ExtractPage(ctx, req)
}

// tesseract reads one image file: `tesseract <path> stdout --psm 3`, its
// output stripped. Python reads the output as strict UTF-8 and treats
// output that is not as a failure; so does this.
func (x *Extractor) tesseract(ctx context.Context, path string, timeout time.Duration) (string, error) {
	if err := x.acquire(ctx); err != nil {
		return "", err
	}
	defer x.release()
	cmd, hctx, cancel := helper(ctx, timeout, x.tools.Tesseract, path, "stdout", "--psm", "3")
	defer cancel()
	var out, stderr bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &limitWriter{w: &stderr, n: 4096}
	err := cmd.Run()
	if err != nil && hctx.Err() != nil {
		return "", hctx.Err()
	}
	// A picture with no text in it is no failure; only a tesseract that
	// failed is logged, so that one that cannot open its file is not silent.
	if err != nil && pytext.Strip(out.String()) == "" {
		why := err.Error()
		if line, _, _ := strings.Cut(strings.TrimSpace(stderr.String()), "\n"); line != "" {
			why += ": " + line
		}
		x.log("tesseract read no text from %s (%s)", path, why)
	}
	// enrich.py keeps whatever tesseract printed, whatever its exit status.
	if !utf8.Valid(out.Bytes()) {
		return "", errors.New("tesseract: output is not UTF-8")
	}
	return pytext.Newlines(out.String()), nil
}

// ocrIfThin appends OCR text to a PDF's text when its text layer is thin
// for its page count (enrich.py's ocr_if_thin): fewer than 120 characters
// a page, on at most 30 pages, read by rendering each page with pdftoppm
// and running tesseract on it. Text downmark's OCR or an earlier pass
// already read as ink is left as it is. pages is the record of the pages
// the OCR did not read, zero where it read them all; ran says whether the
// text was thin and the OCR ran to its end, so that what it gave stands.
func (x *Extractor) ocrIfThin(ctx context.Context, path, text string) (out string, pages pagesread.Record, ran bool) {
	n, some, thin := x.thinPages(ctx, path, text)
	if !thin {
		return text, pagesread.Record{}, false
	}
	ocr, unread := x.pdfOCR(ctx, path, n, some)
	if unread == nil {
		// The OCR did not run, or the pass stopped: nothing was learnt.
		return text, pagesread.Record{}, false
	}
	pages = pagesread.Build(n, unread)
	if ocr == "" {
		return text, pages, true
	}
	// Keep both: the text layer may hold a header the scan blurs.
	if pytext.Strip(text) != "" {
		return text + "\n\n" + ocr, pages, true
	}
	return ocr, pages, true
}

// thinText reports whether ocrIfThin reads a PDF with OCR, and its page
// count when it does.
func (x *Extractor) thinText(ctx context.Context, path, text string) (pages int, thin bool) {
	pages, _, thin = x.thinPages(ctx, path, text)
	return pages, thin
}

// thinPages is thinText with which pages have something on them (nil for
// all): only those count, as a page with nothing on it has nothing to
// read, so a few typed lines and many blank pages are not taken for a
// scan. The provenance and stamp lines are metadata, not text: an entry
// is no thicker for carrying them.
func (x *Extractor) thinPages(ctx context.Context, path, text string) (pages int, some []bool, thin bool) {
	if strings.Contains(text, downmarkOCRMarker) || strings.Contains(text, OCRHeader) {
		return 0, nil, false
	}
	// The entry's provenance and stamp lines are not the document's text; a
	// stamp is long enough to make a thin page look full.
	n := pytext.Len(pytext.Strip(IndexText(text)))
	if n >= ocrTextCeiling {
		return 0, nil, false
	}
	pages = x.pageCount(ctx, path)
	if n >= ocrCharsPerPage*pages {
		return pages, nil, false
	}
	some, ok := pagesWithSomething(ctx, path, pages)
	if !ok {
		return pages, nil, true
	}
	count := 0
	for _, s := range some[1:] {
		if s {
			count++
		}
	}
	return pages, some, n < ocrCharsPerPage*count
}

// pageCount is a PDF's page count: pdfinfo's where poppler is installed,
// as enrich.py asks it first, else the PDF reader's here, else 1.
func (x *Extractor) pageCount(ctx context.Context, path string) int {
	if x.tools.Pdfinfo != "" {
		if n, ok := pdfinfoPages(ctx, x.tools.Pdfinfo, path); ok {
			return n
		}
	}
	if n, err := PDFPageCount(ctx, path); err == nil && n > 0 {
		return n
	}
	return 1
}

func pdfinfoPages(ctx context.Context, bin, path string) (int, bool) {
	cmd, _, cancel := helper(ctx, pdfinfoTimeout, bin, path)
	defer cancel()
	out, _ := cmd.Output()
	for _, line := range strings.Split(string(out), "\n") {
		if v, ok := strings.CutPrefix(line, "Pages:"); ok {
			return pytext.ParseInt(v)
		}
	}
	return 0, false
}

// pdfOCR renders the first pages of a PDF and reads them with tesseract
// (enrich.py's _pdf_ocr). The pages are read side by side within the
// pass's OCR slots and joined in page order. Where some says which pages
// have something on them (nil for all), the others are neither read nor
// in the record, nor count against the page limit: the pages read are the
// first ocrMaxPages with something, drawn in one render to the last of
// them. unread are the pages of the document's pages it did not read, and
// why; nil where it did not run, or the pass stopped.
func (x *Extractor) pdfOCR(ctx context.Context, path string, pages int, some []bool) (string, map[int]pagesread.Why) {
	if !x.ocr {
		return "", nil
	}
	unread := map[int]pagesread.Why{}
	chosen := map[int]bool{}
	limit := 0
	for p := 1; p <= pages; p++ {
		switch {
		case some != nil && !some[p]:
		case len(chosen) < ocrMaxPages:
			chosen[p], limit = true, p
		default:
			unread[p] = pagesread.PageLimit
		}
	}
	if limit == 0 {
		return "", unread // nothing to read
	}
	tmp, err := tempFolder("studio-ocr-")
	if err != nil {
		return "", nil
	}
	defer os.RemoveAll(tmp)
	err = x.render(ctx, path, limit, filepath.Join(tmp, "page"))
	if ctx.Err() != nil {
		return "", nil // the pass stopped
	}
	pngs, _ := filepath.Glob(filepath.Join(tmp, "page*.png"))
	sort.Strings(pngs)
	pngs = slices.DeleteFunc(pngs, func(png string) bool { return !chosen[pageOfPNG(png)] })
	// Pages not drawn: out of time where the render ran out of it, else
	// pages the renderer could not draw.
	notDrawn := pagesread.Failed
	if err != nil {
		// The render ran out of time: the pages it drew are read, and the
		// one it was writing only where it is whole.
		pngs = drawnPages(pngs)
		notDrawn = pagesread.TimeLimit
		x.log("the pages of %s took more than %s to draw: %d of %d are read", path, ocrRenderTimeout, len(pngs), len(chosen))
	}
	drawn := map[int]bool{}
	for _, png := range pngs {
		drawn[pageOfPNG(png)] = true
	}
	for p := range chosen {
		if !drawn[p] {
			unread[p] = notDrawn
		}
	}
	parts := make([]string, len(pngs))
	failed := make([]bool, len(pngs))
	var wg sync.WaitGroup
	for i, png := range pngs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if t, err := x.tesseract(ctx, png, ocrPageTimeout); err == nil {
				parts[i] = pytext.Strip(t)
			} else {
				failed[i] = true
			}
		}()
	}
	wg.Wait()
	if ctx.Err() != nil {
		return "", nil // the pass stopped: the pages were not read, nor failed
	}
	for i, png := range pngs {
		if failed[i] {
			if p := pageOfPNG(png); p > 0 {
				unread[p] = pagesread.Failed
			}
		}
	}
	var keep []string
	for _, p := range parts {
		if p != "" {
			keep = append(keep, p)
		}
	}
	if len(keep) == 0 {
		return "", unread
	}
	return OCRHeader + "\n" + strings.Join(keep, "\n\n"), unread
}

// pageOfPNG is the page number of a rendered page, prefix-NN.png: 0 where
// the name carries none.
func pageOfPNG(path string) int {
	name := strings.TrimSuffix(filepath.Base(path), ".png")
	i := strings.LastIndexByte(name, '-')
	if i < 0 {
		return 0
	}
	n, err := strconv.Atoi(name[i+1:])
	if err != nil {
		return 0
	}
	return n
}

// drawnPages are the pages a render that ran out of time left whole: every
// page but the last it wrote, which it may have been writing when it was
// stopped, and that one too where it is a whole PNG.
func drawnPages(pngs []string) []string {
	if len(pngs) == 0 {
		return nil
	}
	last := pngs[len(pngs)-1]
	if b, err := os.ReadFile(last); err == nil && bytes.HasSuffix(b, pngEnd) {
		return pngs
	}
	return pngs[:len(pngs)-1]
}

// pngEnd is the chunk a PNG ends with: IEND, empty, and its checksum.
var pngEnd = []byte{0, 0, 0, 0, 'I', 'E', 'N', 'D', 0xae, 0x42, 0x60, 0x82}

// render writes pages 1 to last of a PDF as PNGs at 200 dpi, prefix-NN.png,
// with pdftoppm, or with the built-in renderer where poppler is not
// installed. pdftoppm's exit status does not matter: enrich.py reads
// whatever pages it wrote. Out of time, it returns the timeout and leaves
// the pages drawn by then (drawnPages). It takes an OCR slot, since it is
// as heavy as a tesseract.
func (x *Extractor) render(ctx context.Context, path string, last int, prefix string) error {
	if err := x.acquire(ctx); err != nil {
		return err
	}
	defer x.release()
	if x.tools.Pdftoppm == "" {
		return renderBuiltin(ctx, path, last, prefix)
	}
	cmd, hctx, cancel := helper(ctx, ocrRenderTimeout, x.tools.Pdftoppm, "-r", ocrRenderDPI, "-f", "1", "-l", fmt.Sprint(last), "-png", path, prefix)
	defer cancel()
	_ = cmd.Run()
	return hctx.Err()
}

// renderPageTimeout bounds the built-in renderer on one page.
var renderPageTimeout = 60 * time.Second

// renderBuiltin is render without poppler: each page drawn by the
// built-in renderer within renderPageTimeout, the whole within
// ocrRenderTimeout. A page that fails or runs out of time is written as
// far as it was drawn, or left out when nothing was.
func renderBuiltin(ctx context.Context, path string, last int, prefix string) error {
	return renderBuiltinPages(ctx, path, 1, last, prefix)
}

// renderBuiltinPages is renderBuiltin of pages first to last.
func renderBuiltinPages(ctx context.Context, path string, first, last int, prefix string) error {
	ctx, cancel := context.WithTimeout(ctx, ocrRenderTimeout)
	defer cancel()
	d, err := render.Open(ctx, path)
	if err != nil {
		return nil // as pdftoppm writing nothing
	}
	defer d.Close()
	dpi, _ := strconv.ParseFloat(ocrRenderDPI, 64)
	for n := max(first, 1); n <= min(last, d.PageCount()); n++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		pctx, pcancel := context.WithTimeout(ctx, renderPageTimeout)
		img, _ := d.Page(pctx, n, dpi)
		pcancel()
		if img == nil {
			continue
		}
		var buf bytes.Buffer
		if png.Encode(&buf, img) == nil {
			os.WriteFile(fmt.Sprintf("%s-%03d.png", prefix, n), buf.Bytes(), 0o600)
		}
	}
	return ctx.Err()
}
