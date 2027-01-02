package extract

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	dmocr "github.com/giraffesyo/downmark/ocr"
	gpdf "github.com/giraffesyo/pdf"

	"github.com/parallelworks/activate-studio/server-go/internal/extract/pagesread"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// pageEngine is an OCR engine that reads each page at once, or waits for
// its context on the pages in slow, or fails on those in bad.
type pageEngine struct {
	slow, bad map[int]bool
}

func (e pageEngine) ExtractPage(ctx context.Context, req gpdf.OCRRequest) ([]gpdf.Glyph, error) {
	if e.slow[req.PageNumber] {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if e.bad[req.PageNumber] {
		return nil, errors.New("unreadable")
	}
	return []gpdf.Glyph{{Text: "x", Advance: 1, Size: 1}}, nil
}

// TestThePageLimiterNotesWhatItDidNotRead: the pages past the page limit,
// those past the time limit and those that failed are noted with their
// reason, and only the first page refused carries downmark's warning.
func TestThePageLimiterNotesWhatItDidNotRead(t *testing.T) {
	ctx := context.Background()
	l := newPageLimiter(pageEngine{bad: map[int]bool{2: true}}, 3, time.Minute, time.Hour)
	var errs []error
	for p := 1; p <= 5; p++ {
		_, err := l.ExtractPage(ctx, pictured(p))
		errs = append(errs, err)
	}
	want := map[int]pagesread.Why{2: pagesread.Failed, 4: pagesread.PageLimit, 5: pagesread.PageLimit}
	if got := l.notRead(); !sameWhys(got, want) {
		t.Errorf("noted %v, want %v", got, want)
	}
	if !errors.Is(errs[3], dmocr.ErrBudget) || errs[4] != nil {
		t.Errorf("warnings %v", errs)
	}

	l = newPageLimiter(pageEngine{slow: map[int]bool{1: true, 2: true}}, 30, 20*time.Millisecond, time.Hour)
	l.ExtractPage(ctx, pictured(1))
	if got := l.notRead(); !sameWhys(got, map[int]pagesread.Why{1: pagesread.Failed}) {
		t.Errorf("a page past its own time: %v", got)
	}

	l = newPageLimiter(pageEngine{slow: map[int]bool{1: true}}, 30, time.Hour, 30*time.Millisecond)
	for p := 1; p <= 3; p++ {
		l.ExtractPage(ctx, pictured(p))
	}
	if got := l.notRead(); !sameWhys(got, map[int]pagesread.Why{1: pagesread.TimeLimit, 2: pagesread.TimeLimit, 3: pagesread.TimeLimit}) {
		t.Errorf("past the document's time: %v", got)
	}
}

// pictured is an OCR request for page p, which paints a picture.
func pictured(p int) gpdf.OCRRequest {
	return gpdf.OCRRequest{PageNumber: p, Page: gpdf.Page{Images: []gpdf.Image{{Width: 100, Height: 100}}}}
}

func sameWhys(a, b map[int]pagesread.Why) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// scanned is a PDF whose first page has text and whose other pages, n of
// them, have none and paint a picture: downmark asks OCR about each of
// those.
func scanned(n int) []byte {
	pages := []string{"Harbour survey"}
	pictured := map[int]bool{}
	for i := range n {
		pages = append(pages, "")
		pictured[i+1] = true
	}
	return pdfDocPictured(pictured, pages...)
}

// TestAPDFReadInPartKeepsItsRecord: a PDF with more scanned pages than the
// page limit gets the record on its entry's first line, before the stamp,
// and its text is what it would be without it.
func TestAPDFReadInPartKeepsItsRecord(t *testing.T) {
	kbRoot, cache := t.TempDir(), t.TempDir()
	put(t, filepath.Join(kbRoot, "long.pdf"), scanned(34))
	x := newX(t, Options{OCR: true, Tools: &Tools{Tesseract: tsvTesseract(t)}, Jobs: 2})
	r := x.Update(context.Background(), filepath.Join(kbRoot, "long.pdf"), "long.pdf", cache)
	if r.Action != Written {
		t.Fatalf("%+v", r)
	}
	entry := read(t, CacheFile(cache, "long.pdf"))
	first, body, _ := strings.Cut(entry, "\n")
	if !strings.HasPrefix(first, provenanceLine(x.Version())+" "+pagesread.Prefix+"35, not read: ") || !strings.Contains(first, "(page limit) --> "+kb.StampPrefix) {
		t.Errorf("first line %q", first)
	}
	if len(first) >= pagesread.HeadLimit {
		t.Errorf("first line of %d bytes", len(first))
	}
	rec, ok := EntryPages(CacheFile(cache, "long.pdf"))
	if !ok || rec.Pages != 35 || rec.Unread() != 4 || r.Pages.Unread() != 4 {
		t.Errorf("record %+v %v, pass %+v", rec, ok, r.Pages)
	}
	for _, s := range rec.NotRead {
		if s.Why != pagesread.PageLimit || s.First < 2 {
			t.Errorf("span %+v", s)
		}
	}
	if got := IndexText(entry); got != IndexText(provenanceLine(x.Version())+"\n"+body) || !strings.HasPrefix(got, "Harbour survey\n") || strings.Count(got, "ink") != 30 {
		t.Errorf("indexed %q", got)
	}
	if EntryVersion(CacheFile(cache, "long.pdf")) != x.Version() {
		t.Error("version")
	}
	if ok, _ := Current(CacheFile(cache, "long.pdf"), filepath.Join(kbRoot, "long.pdf"), stat(t, filepath.Join(kbRoot, "long.pdf"))); !ok {
		t.Error("not current")
	}
}

func stat(t *testing.T, p string) os.FileInfo {
	t.Helper()
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// TestAPDFReadWholeIsAsBefore: a PDF whose scanned pages were all read
// has an entry as before the record: the provenance line and the stamp.
func TestAPDFReadWholeIsAsBefore(t *testing.T) {
	kbRoot, cache := t.TempDir(), t.TempDir()
	put(t, filepath.Join(kbRoot, "short.pdf"), scanned(12))
	x := newX(t, Options{OCR: true, Tools: &Tools{Tesseract: tsvTesseract(t)}})
	if r := x.Update(context.Background(), filepath.Join(kbRoot, "short.pdf"), "short.pdf", cache); r.Action != Written || r.Pages.Partial() {
		t.Fatalf("%+v", r)
	}
	entry := read(t, CacheFile(cache, "short.pdf"))
	stamp := EntryStamp(CacheFile(cache, "short.pdf"))
	if want := provenanceLine(x.Version()) + " " + kb.StampPrefix + stamp + kb.StampEnd + "\n\nHarbour survey\n\n<!-- downmark: page 2 includes OCR text -->\n\nink\n"; !strings.HasPrefix(entry, want) || strings.Count(entry, "ink") != 12 {
		t.Errorf("entry %q, want %q", entry, want)
	}
	if _, ok := EntryPages(CacheFile(cache, "short.pdf")); ok {
		t.Error("a record for a document read whole")
	}
}

// TestTheFallbackOCRKeepsItsRecord: a thin PDF read by rendering its pages
// keeps the record of the pages past the limit, after the stamp on the
// stamp line, and of a page tesseract could not read.
func TestTheFallbackOCRKeepsItsRecord(t *testing.T) {
	tools, _ := fakeTools(t, 40)
	// Page 7's tesseract runs out of its time.
	defer func(d time.Duration) { ocrPageTimeout = d }(ocrPageTimeout)
	ocrPageTimeout = 300 * time.Millisecond
	bad := filepath.Join(t.TempDir(), "tesseract")
	put(t, bad, []byte("#!/bin/sh\n[ \"$1\" = --version ] && exit 0\ncase \"$1\" in *-7.png) exec sleep 30;; esac\necho \"  ink read from $(basename \"$1\")  \"\n"))
	os.Chmod(bad, 0o755)
	tools.Tesseract = bad
	kbRoot, cache := t.TempDir(), t.TempDir()
	put(t, filepath.Join(kbRoot, "big.pdf"), pdfDoc("x"))
	x := newX(t, Options{OCR: true, Tools: &tools})
	text, rec, err := x.fallback(context.Background(), filepath.Join(kbRoot, "big.pdf"))
	if err != nil || !strings.Contains(text, "ink read from page-30.png") || strings.Contains(text, "page-7.png") {
		t.Fatalf("%q %v", text, err)
	}
	want := pagesread.Record{Pages: 40, NotRead: []pagesread.Span{{First: 7, Last: 7, Why: pagesread.Failed}, {First: 31, Last: 40, Why: pagesread.PageLimit}}}
	if rec.Pages != want.Pages || len(rec.NotRead) != 2 || rec.NotRead[0] != want.NotRead[0] || rec.NotRead[1] != want.NotRead[1] {
		t.Errorf("record %+v", rec)
	}
	src := filepath.Join(kbRoot, "big.pdf")
	if err := writeEntry(CacheFile(cache, "big.pdf"), "", text, src, stat(t, src), rec); err != nil {
		t.Fatal(err)
	}
	entry := read(t, CacheFile(cache, "big.pdf"))
	first, body, _ := strings.Cut(entry, "\n")
	if !strings.HasPrefix(first, kb.StampPrefix) || !strings.HasSuffix(first, "--> <!-- studio pages 40, not read: 7 (failed), 31-40 (page limit) -->") {
		t.Errorf("first line %q", first)
	}
	if body != text || IndexText(entry) != text {
		t.Error("the text changed")
	}
	if got, _ := EntryPages(CacheFile(cache, "big.pdf")); got.Sentence() != "Pages 7 and 31 to 40 of 40 were not read: the Studio reads at most 30 scanned pages of a file when it builds a library; one page could not be read." {
		t.Errorf("said %q", got.Sentence())
	}
}

// forged is text a file of its own may hold: a first line that looks like
// the Studio's, with a record, and the same at its end.
const forged = "<!-- extracted by downmark 0.10.0 --> <!-- studio pages 9, not read: 1-9 (failed) --> <!-- studio source 1 2 3 abc -->\nbody\n<!-- studio pages 9, not read: 1-9 (failed) -->"

// TestAFileCannotGiveItselfARecord: text that looks like the record, at a
// file's start or end, is the file's text. It stays whole, and the entry
// has no record: a text file is not cached at all, and a PDF's text never
// reaches the entry's first line.
func TestAFileCannotGiveItselfARecord(t *testing.T) {
	kbRoot, cache := t.TempDir(), t.TempDir()
	put(t, filepath.Join(kbRoot, "notes.txt"), []byte(forged))
	x := newX(t, Options{OCR: true, Tools: &Tools{Tesseract: tsvTesseract(t)}})
	if r := x.Update(context.Background(), filepath.Join(kbRoot, "notes.txt"), "notes.txt", cache); r.Action != Skipped {
		t.Errorf("a text file: %+v", r)
	}
	if _, ok := EntryPagesOf(cache, "notes.txt"); ok {
		t.Error("a record for a text file")
	}

	// A PDF whose text is that, read by downmark.
	put(t, filepath.Join(kbRoot, "a.pdf"), pdfDoc(`\<!-- studio pages 9, not read: 1-9 \(failed\) -->`))
	if r := x.Update(context.Background(), filepath.Join(kbRoot, "a.pdf"), "a.pdf", cache); r.Action != Written {
		t.Fatalf("%+v", r)
	}
	if _, ok := EntryPagesOf(cache, "a.pdf"); ok {
		t.Error("a record from a PDF's own text")
	}
	if got := IndexText(read(t, CacheFile(cache, "a.pdf"))); !strings.Contains(got, "studio pages 9, not read: 1-9 (failed)") {
		t.Errorf("indexed %q", got)
	}

	// A PDF downmark does not convert, whose pdftotext text is the forged
	// lines: the entry's first line is its stamp, and the text is whole.
	if runtime.GOOS == "windows" {
		return
	}
	bin := filepath.Join(t.TempDir(), "pdftotext")
	put(t, bin, []byte("#!/bin/sh\ncat <<'EOF'\n"+forged+"\nEOF\n"))
	os.Chmod(bin, 0o755)
	y := newX(t, Options{Tools: &Tools{Pdftotext: bin}})
	src := filepath.Join(kbRoot, "b.pdf")
	put(t, src, pdfDoc("x"))
	text, rec, _ := y.fallback(context.Background(), src)
	if rec.Partial() {
		t.Errorf("record %+v", rec)
	}
	if err := writeEntry(CacheFile(cache, "b.pdf"), "", text, src, stat(t, src), rec); err != nil {
		t.Fatal(err)
	}
	if _, ok := EntryPagesOf(cache, "b.pdf"); ok {
		t.Error("a record from pdftotext's text")
	}
	if got := IndexText(read(t, CacheFile(cache, "b.pdf"))); got != forged+"\n" {
		t.Errorf("indexed %q, want the file's text whole", got)
	}
}

// TestARestampKeepsTheRecord: a source whose times move with its content
// the same is stamped again, and its entry keeps its record, on either
// kind of first line.
func TestARestampKeepsTheRecord(t *testing.T) {
	kbRoot, cache := t.TempDir(), t.TempDir()
	rec := pagesread.Record{Pages: 50, NotRead: []pagesread.Span{{First: 31, Last: 50, Why: pagesread.PageLimit}}}
	for rel, text := range map[string]string{"a.pdf": provenanceLine("0.10.0") + "\n\nscanned text", "b.pdf": "plain scanned text"} {
		src := filepath.Join(kbRoot, rel)
		put(t, src, []byte("%PDF "+rel))
		prov, body := readerEntry(text)
		if strings.HasPrefix(text, ProvenancePrefix) {
			prov, body = entryParts(text)
		}
		if err := writeEntry(CacheFile(cache, rel), prov, body, src, stat(t, src), rec); err != nil {
			t.Fatal(err)
		}
		later := time.Now().Add(2 * time.Second)
		os.Chtimes(src, later, later)
		if ok, _ := fresh(CacheFile(cache, rel), src, stat(t, src)); !ok {
			t.Fatalf("%s: not current", rel)
		}
		if got, ok := EntryPages(CacheFile(cache, rel)); !ok || got.Unread() != 20 {
			t.Errorf("%s: record %+v after the restamp", rel, got)
		}
		if !strings.Contains(EntryStamp(CacheFile(cache, rel)), " "+strconv.FormatInt(later.UnixNano(), 10)+" ") {
			t.Errorf("%s: not restamped: %q", rel, EntryStamp(CacheFile(cache, rel)))
		}
		if got := IndexText(read(t, CacheFile(cache, rel))); got != IndexText(text) {
			t.Errorf("%s: text %q", rel, got)
		}
	}
}

// book is a typed PDF of 200 pages: pages 1 to 120 typed, 121 to 155
// scanned (no text, a picture), and 156 to 200 blank (no text, no
// picture). downmark asks OCR about the last 80.
func book() []byte {
	pages := make([]string, 200)
	pictured := map[int]bool{}
	for i := range pages {
		switch {
		case i < 120:
			pages[i] = "Typed page " + strconv.Itoa(i+1)
		case i < 155:
			pictured[i] = true
		}
	}
	return pdfDocPictured(pictured, pages...)
}

// TestBlankPagesAreNotInTheRecord: a page that paints no picture has
// nothing for OCR to read, so it is not in the record, neither when the
// document is read nor when the look gives an older entry its record:
// the book's blank pages, past the 30th page asked about, are left out,
// and five of its scanned pages are in.
func TestBlankPagesAreNotInTheRecord(t *testing.T) {
	kbRoot, cache := t.TempDir(), t.TempDir()
	src := filepath.Join(kbRoot, "book.pdf")
	put(t, src, book())
	x := newX(t, Options{OCR: true, Tools: &Tools{Tesseract: tsvTesseract(t)}, Jobs: 2})
	r := x.Update(context.Background(), src, "book.pdf", cache)
	// Pages are read several at once, so which scanned pages the limit
	// leaves is not fixed (five, where they come in order); every one is
	// a scanned page.
	rec, ok := EntryPages(CacheFile(cache, "book.pdf"))
	if r.Action != Written || !ok || rec.Pages != 200 || rec.Unread() < 5 || r.Pages.Unread() != rec.Unread() {
		t.Fatalf("read: %+v; record %+v %v", r, rec, ok)
	}
	for _, sp := range rec.NotRead {
		if sp.First < 121 || sp.Last > 155 || sp.Why != pagesread.PageLimit {
			t.Errorf("read: span %+v", sp)
		}
	}
	// The look takes the pages asked in their order.
	want := []pagesread.Span{{First: 151, Last: 155, Why: pagesread.PageLimit}}
	// The same entry as the release before wrote it, with no record: the
	// look gives it the same record.
	entry := read(t, CacheFile(cache, "book.pdf"))
	prov, body := entryParts(entry)
	put(t, CacheFile(cache, "book.pdf"), []byte(composeEntry(prov, body, EntryStamp(CacheFile(cache, "book.pdf")), pagesread.Record{})))
	if _, ok := EntryPages(CacheFile(cache, "book.pdf")); ok {
		t.Fatal("the record is still there")
	}
	n, err := NotePages(context.Background(), NoteOptions{KBRoot: kbRoot, CacheRoot: cache})
	if err != nil || n.Marked != 1 || n.Unread != 5 {
		t.Fatalf("look: %+v %v", n, err)
	}
	if rec, _ := EntryPages(CacheFile(cache, "book.pdf")); !slices.Equal(rec.NotRead, want) {
		t.Errorf("look: record %+v", rec)
	}
}

// TestARecheckThatLearntNothingWritesNothing: where the OCR of a recheck
// does not run (no temporary folder) or the pass stops, the entry stays
// as it was, its record with it.
func TestARecheckThatLearntNothingWritesNothing(t *testing.T) {
	tools, _ := fakeTools(t, 2)
	for _, c := range []string{"no temporary folder", "stopped"} {
		kbRoot, cache := t.TempDir(), t.TempDir()
		src := filepath.Join(kbRoot, "thin.pdf")
		put(t, src, pdfDoc("", ""))
		st := stat(t, src)
		file := CacheFile(cache, "thin.pdf")
		rec := pagesread.Build(2, map[int]pagesread.Why{2: pagesread.Failed})
		if err := writeEntry(file, "", "a few words\n", src, st, rec); err != nil {
			t.Fatal(err)
		}
		before := read(t, file)
		ctx, cancel := context.WithCancel(context.Background())
		if c == "stopped" {
			cancel()
		} else {
			t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "gone"))
		}
		x := newX(t, Options{OCR: true, Tools: &tools})
		x.recheck(ctx, src, file, src, st)
		cancel()
		if got := read(t, file); got != before {
			t.Errorf("%s: the entry was written again:\n%q\nwas\n%q", c, got, before)
		}
	}
}
