package extract

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/giraffesyo/downmark"
	"github.com/giraffesyo/downmark/all"
	dmpdf "github.com/giraffesyo/downmark/convert/pdf"
	gpdf "github.com/giraffesyo/pdf"
	"github.com/giraffesyo/pdf/ocr/tesseract"

	"github.com/parallelworks/activate-studio/server-go/internal/extract/pagesread"
)

// pdfScan is a PDF of n pages, each painting a 32 by 32 grey picture of
// its own shade (so each reads as other text), but those in blank, which
// paint nothing; a page in typed shows that text too.
func pdfScan(n int, blank map[int]bool, typed map[int]string) []byte {
	var b bytes.Buffer
	var offs []int
	obj := func(s string) {
		offs = append(offs, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", len(offs), s)
	}
	b.WriteString("%PDF-1.4\n")
	kids := ""
	for i := range n {
		kids += fmt.Sprintf("%d 0 R ", 4+3*i)
	}
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	obj(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids, n))
	obj("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	for i := range n {
		p := i + 1
		content := ""
		if !blank[p] {
			content = "q 200 0 0 200 100 300 cm /Im1 Do Q "
		}
		if t := typed[p]; t != "" {
			content += fmt.Sprintf("BT /F1 12 Tf 72 700 Td (%s) Tj ET", t)
		}
		obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 3 0 R >> /XObject << /Im1 %d 0 R >> >> /Contents %d 0 R >>", 6+3*i, 5+3*i))
		obj(fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content))
		obj("<< /Type /XObject /Subtype /Image /Width 32 /Height 32 /ColorSpace /DeviceGray /BitsPerComponent 8 /Length 1024 >>\nstream\n" + strings.Repeat(string(rune(p%250+1)), 1024) + "\nendstream")
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offs)+1)
	for _, o := range offs {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offs)+1, xref)
	return b.Bytes()
}

// shadeTesseract is a stand-in tesseract that reads, of each picture it is
// given on stdin, one word named by the picture's checksum, in the TSV
// downmark's engine reads, and logs each call. A picture whose word is in
// fail fails; one in hang does not answer.
func shadeTesseract(t *testing.T, fail, hang string) (bin, log string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("a shell stand-in")
	}
	dir := t.TempDir()
	bin, log = filepath.Join(dir, "tesseract"), filepath.Join(dir, "calls.log")
	script := fmt.Sprintf(`#!/bin/sh
[ "$1" = --version ] && { echo tesseract 5.3.0; exit 0; }
w=ink$(cksum | cut -d' ' -f1)
echo "$w" >> %s
case " %s " in *" $w "*) echo failed >&2; exit 1;; esac
case " %s " in *" $w "*) exec sleep 30;; esac
printf 'level\tpage_num\tblock_num\tpar_num\tline_num\tword_num\tleft\ttop\twidth\theight\tconf\ttext\n5\t1\t1\t1\t1\t1\t1\t1\t20\t10\t96\t%%s\n' "$w"
`, log, fail, hang)
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, log
}

// calls are the words the stand-in was asked for, in order.
func calls(t *testing.T, log string) []string {
	b, err := os.ReadFile(log)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return strings.Fields(string(b))
}

// unlimited is the entry downmark writes of a PDF with no page limit: what
// a document scanned throughout must end as.
func unlimited(t *testing.T, x *Extractor, data []byte) string {
	t.Helper()
	tess := &tesseract.Engine{Command: x.tools.Tesseract}
	e := all.New(all.Options{PDF: dmpdf.Options{
		OCR:          boundedOCR{x: x, inner: newPageLimiter(tess, 0, dmPageTimeout, 0)},
		OCRPolicy:    gpdf.OCRTextlessPages,
		OCRMinGlyphs: dmMinGlyphs,
	}})
	res, err := e.Convert(context.Background(), bytes.NewReader(data), downmark.StreamInfo{Extension: ".pdf"})
	if err != nil {
		t.Fatal(err)
	}
	return provenanceLine(x.entryVersion(true)) + "\n\n" + res.Markdown
}

// readToEnd reads the rest of rel until nothing is left, and the batches
// it took.
func readToEnd(t *testing.T, x *Extractor, src, rel, cache string, o RestOptions) (batches int, last RestResult) {
	t.Helper()
	for batches < 100 {
		r, err := x.ReadRest(context.Background(), src, rel, cache, o)
		if err != nil {
			t.Fatalf("batch %d: %v", batches+1, err)
		}
		if !r.Written {
			return batches, last
		}
		batches++
		last = r
		o.Tried = append(o.Tried, r.FailedNow...)
		if r.Whole() {
			return batches, r
		}
	}
	t.Fatal("no end")
	return
}

// withoutRecord is an entry as it would be with no record on its first
// line.
func withoutRecord(entry string) string {
	prov, body := entryParts(entry)
	return composeEntry(prov, body, "", pagesread.Record{})
}

// TestTheRestOfAScanEndsAsAScanReadWhole: a scan of 45 pages, read in
// part by a build (30 pages), has its 15 other pages read in batches of 8,
// each page read once, and ends byte for byte as the entry of a read with
// no page limit, its record read to the end; the look leaves it so. A
// reader that starts again goes on from the record.
func TestTheRestOfAScanEndsAsAScanReadWhole(t *testing.T) {
	bin, log := shadeTesseract(t, "", "")
	kbRoot, cache := t.TempDir(), t.TempDir()
	src := filepath.Join(kbRoot, "scan.pdf")
	data := pdfScan(45, nil, nil)
	put(t, src, data)
	x := newX(t, Options{OCR: true, Tools: &Tools{Tesseract: bin}, Jobs: 2})
	if r := x.Update(context.Background(), src, "scan.pdf", cache); r.Action != Written || r.Pages.Unread() != 15 {
		t.Fatalf("build: %+v", r)
	}
	built := len(calls(t, log))
	// One batch, then a reader of its own goes on from the record.
	first, err := x.ReadRest(context.Background(), src, "scan.pdf", cache, RestOptions{})
	if err != nil || first.Read != 8 || first.Left != 7 || !first.Written {
		t.Fatalf("first batch: %+v %v", first, err)
	}
	rec, _ := EntryPages(CacheFile(cache, "scan.pdf"))
	if rec.NotReadSaid() != "39-45 (page limit)" {
		t.Errorf("after the first batch: %q", rec.NotReadSaid())
	}
	y := newX(t, Options{OCR: true, Tools: &Tools{Tesseract: bin}, Jobs: 1})
	n, last := readToEnd(t, y, src, "scan.pdf", cache, RestOptions{})
	if n != 1 || last.Read != 7 || !last.Pages.ReadToEnd || last.OCRTime <= 0 {
		t.Fatalf("rest: %d batches, %+v", n, last)
	}
	if got := len(calls(t, log)) - built; got != 15 {
		t.Errorf("%d pages read after the build, want 15", got)
	}
	entry := read(t, CacheFile(cache, "scan.pdf"))
	if want := unlimited(t, x, data); withoutRecord(stripStamp(entry)) != want {
		t.Errorf("the entry is not that of a read with no limit:\n%q\nwant\n%q", tail(entry), tail(want))
	}
	if !strings.Contains(strings.SplitN(entry, "\n", 2)[0], "<!-- studio pages 45, read to the end -->") {
		t.Errorf("first line %q", strings.SplitN(entry, "\n", 2)[0])
	}
	// Nothing is left: a batch more writes nothing, and the look leaves it.
	if r, err := x.ReadRest(context.Background(), src, "scan.pdf", cache, RestOptions{}); err != nil || r.Written || !r.Pages.ReadToEnd {
		t.Errorf("after the end: %+v %v", r, err)
	}
	os.Remove(filepath.Join(cache, notedFile))
	if nt, _ := NotePages(context.Background(), NoteOptions{KBRoot: kbRoot, CacheRoot: cache}); nt.Partial != 0 || nt.Marked != 0 || read(t, CacheFile(cache, "scan.pdf")) != entry {
		t.Errorf("look: %+v", nt)
	}
}

// stripStamp is an entry without the stamp on its first line.
func stripStamp(entry string) string {
	first, rest, _ := strings.Cut(entry, "\n")
	if i := strings.Index(first, " <!-- studio source "); i >= 0 {
		first = first[:i]
	}
	return first + "\n" + rest
}

func tail(s string) string {
	if len(s) > 300 {
		return "…" + s[len(s)-300:]
	}
	return s
}

// TestTheRestLeavesBlankPagesAndGoesOnPastAFailure: a page that paints no
// picture leaves the record with no OCR; a page that fails, and one that
// does not finish in its time, are recorded as failed and the reading goes
// on to the end of the rest; the reader alone never reads them again, and a
// person's press (Failed) does.
func TestTheRestLeavesBlankPagesAndGoesOnPastAFailure(t *testing.T) {
	kbRoot, cache := t.TempDir(), t.TempDir()
	src := filepath.Join(kbRoot, "scan.pdf")
	blank := map[int]bool{33: true, 34: true, 41: true}
	data := pdfScan(44, blank, nil)
	put(t, src, data)
	// The words the stand-in gives pages 35 and 38, from a reading of every
	// page, one at a time (the build asks about several at once).
	bin0, _ := shadeTesseract(t, "", "")
	x0 := newX(t, Options{OCR: true, Tools: &Tools{Tesseract: bin0}, Jobs: 1})
	every := make([]int, 44)
	for i := range every {
		every[i] = i + 1
	}
	got, _, err := x0.restDownmark(context.Background(), src, every)
	if err != nil {
		t.Fatal(err)
	}
	wordOf := map[int]string{}
	for p, g := range got {
		if f := strings.Fields(g.text); len(f) > 0 && !g.noPicture {
			wordOf[p] = f[len(f)-1]
		}
	}
	if len(wordOf) != 44-len(blank) || wordOf[35] == wordOf[38] {
		t.Fatalf("words %v", wordOf)
	}
	bin, log := shadeTesseract(t, wordOf[35], wordOf[38])
	restPageTimeout = 2 * time.Second
	t.Cleanup(func() { restPageTimeout = dmPageTimeout })
	x := newX(t, Options{OCR: true, Tools: &Tools{Tesseract: bin}, Jobs: 1})
	// The build's record, as a build before blank pages stopped counting
	// wrote it: pages 31 to 44.
	file := CacheFile(cache, "scan.pdf")
	var marks []string
	for p := 1; p <= 30; p++ {
		marks = append(marks, fmt.Sprintf("<!-- downmark: page %d includes OCR text -->\n\n%s", p, wordOf[p]))
	}
	whys := map[int]pagesread.Why{}
	for p := 31; p <= 44; p++ {
		whys[p] = pagesread.PageLimit
	}
	if err := writeEntry(file, provenanceLine(x.entryVersion(true)), "\n"+strings.Join(marks, "\n\n"), src, stat(t, src), pagesread.Build(44, whys)); err != nil {
		t.Fatal(err)
	}
	n, last := readToEnd(t, x, src, "scan.pdf", cache, RestOptions{})
	if n != 2 || last.Left != 0 {
		t.Fatalf("%d batches, %+v", n, last)
	}
	rec, _ := EntryPages(file)
	if rec.NotReadSaid() != "35,38 (failed)" || !last.Pages.Partial() {
		t.Errorf("record %q", rec.NotReadSaid())
	}
	body := read(t, file)
	for p := 31; p <= 44; p++ {
		has := strings.Contains(body, fmt.Sprintf("page %d includes", p))
		if has != (!blank[p] && p != 35 && p != 38) {
			t.Errorf("page %d in the text: %v", p, has)
		}
	}
	// The blank pages were never given to the OCR; 35 and 38 once each.
	asked := calls(t, log)
	if len(asked) != 14-3 {
		t.Errorf("asked %d times: %q", len(asked), asked)
	}
	// The reader alone stops there.
	if r, err := x.ReadRest(context.Background(), src, "scan.pdf", cache, RestOptions{}); err != nil || r.Written || r.Left != 0 {
		t.Errorf("the reader read failed pages again: %+v %v", r, err)
	}
	// A press whose pages fail again tries each once, and ends.
	n, last = readToEnd(t, x, src, "scan.pdf", cache, RestOptions{Failed: true})
	if n != 1 || !slices.Equal(last.Retried, []int{35, 38}) || last.Left != 0 || last.Failed != 2 {
		t.Errorf("a press failing again: %d batches, %+v", n, last)
	}
	if rec, _ := EntryPages(file); rec.NotReadSaid() != "35,38 (failed)" {
		t.Errorf("record after the press %q", rec.NotReadSaid())
	}
	// A person's press reads them again; now they read.
	ok, _ := shadeTesseract(t, "", "")
	z := newX(t, Options{OCR: true, Tools: &Tools{Tesseract: ok}, Jobs: 1})
	r, err := z.ReadRest(context.Background(), src, "scan.pdf", cache, RestOptions{Failed: true})
	if err != nil || r.Read != 2 || !r.Pages.ReadToEnd {
		t.Errorf("press: %+v %v", r, err)
	}

	// A press from the start: pages that fail in its first batch are not
	// read again by its second, and none of them failed again.
	if err := writeEntry(file, provenanceLine(x.entryVersion(true)), "\n"+strings.Join(marks, "\n\n"), src, stat(t, src), pagesread.Build(44, whys)); err != nil {
		t.Fatal(err)
	}
	before := len(calls(t, log))
	var retried, failedNow []int
	o := RestOptions{Failed: true}
	for n := 0; ; n++ {
		r, err := x.ReadRest(context.Background(), src, "scan.pdf", cache, o)
		if err != nil || n > 5 {
			t.Fatalf("a press from the start, batch %d: %+v %v", n+1, r, err)
		}
		retried, failedNow = append(retried, r.Retried...), append(failedNow, r.FailedNow...)
		o.Tried = append(o.Tried, r.FailedNow...)
		if r.Whole() {
			break
		}
	}
	if asked := calls(t, log)[before:]; len(asked) != 14-3 || len(retried) != 0 || !slices.Equal(failedNow, []int{35, 38}) {
		t.Errorf("a press from the start: asked %d times, retried %v, failed %v", len(asked), retried, failedNow)
	}
}

// TestTheRestStopsAtTheTextLimit: where the text the Studio keeps is full,
// the pages left are recorded for the text limit and no more is read; an
// entry full before is not read at all.
func TestTheRestStopsAtTheTextLimit(t *testing.T) {
	bin, log := shadeTesseract(t, "", "")
	kbRoot, cache := t.TempDir(), t.TempDir()
	src := filepath.Join(kbRoot, "scan.pdf")
	put(t, src, pdfScan(40, nil, nil))
	x := newX(t, Options{OCR: true, Tools: &Tools{Tesseract: bin}, Jobs: 1})
	file := CacheFile(cache, "scan.pdf")
	prov := provenanceLine(x.entryVersion(true))
	whys := map[int]pagesread.Why{}
	for p := 31; p <= 40; p++ {
		whys[p] = pagesread.PageLimit
	}
	// Room for a little more than one page.
	room := len("\n\n<!-- downmark: page 31 includes OCR text -->\n\nink0000000000") + 10
	body := "\n" + strings.Repeat("a", MaxText-len(prov)-2-room)
	if err := writeEntry(file, prov, body, src, stat(t, src), pagesread.Build(40, whys)); err != nil {
		t.Fatal(err)
	}
	r, err := x.ReadRest(context.Background(), src, "scan.pdf", cache, RestOptions{})
	if err != nil || r.Left != 0 || r.Read != 8 {
		t.Fatalf("%+v %v", r, err)
	}
	// Page 31 fits; those after it, read or not, are the text limit's.
	rec, _ := EntryPages(file)
	if rec.NotReadSaid() != "32-40 (text limit)" {
		t.Errorf("record %q", rec.NotReadSaid())
	}
	if got := utf16Len(withoutRecord(stripStamp(read(t, file)))); got != MaxText {
		t.Errorf("%d characters", got)
	}
	// Full before: nothing is read.
	put(t, file, nil)
	if err := writeEntry(file, prov, "\n"+strings.Repeat("a", MaxText), src, stat(t, src), pagesread.Build(40, whys)); err != nil {
		t.Fatal(err)
	}
	asked := len(calls(t, log))
	r, err = x.ReadRest(context.Background(), src, "scan.pdf", cache, RestOptions{})
	if rec, _ := EntryPages(file); err != nil || rec.NotReadSaid() != "31-40 (text limit)" || len(calls(t, log)) != asked {
		t.Errorf("full before: %+v %v, record %q", r, err, rec.NotReadSaid())
	}
}

// TestTheRestOfTheFallbackReader: an entry of the fallback reader has its
// pages drawn and read after its OCR text, as its OCR reads them.
func TestTheRestOfTheFallbackReader(t *testing.T) {
	tools, log := fakeTools(t, 40)
	wholePNGs(t, &tools, log, 0)
	kbRoot, cache := t.TempDir(), t.TempDir()
	src := filepath.Join(kbRoot, "scan.pdf")
	put(t, src, pdfScan(40, map[int]bool{32: true}, nil))
	x := newX(t, Options{OCR: true, Tools: &tools, Jobs: 1})
	file := CacheFile(cache, "scan.pdf")
	whys := map[int]pagesread.Why{}
	for p := 31; p <= 40; p++ {
		whys[p] = pagesread.PageLimit
	}
	if err := writeEntry(file, "", "typed\n\n"+OCRHeader+"\nink read from page-01.png", src, stat(t, src), pagesread.Build(40, whys)); err != nil {
		t.Fatal(err)
	}
	n, last := readToEnd(t, x, src, "scan.pdf", cache, RestOptions{})
	if n != 2 || !last.Pages.ReadToEnd {
		t.Fatalf("%d batches, %+v", n, last)
	}
	_, body := entryParts(read(t, file))
	want := "typed\n\n" + OCRHeader + "\nink read from page-01.png"
	for p := 31; p <= 40; p++ {
		if p != 32 {
			want += fmt.Sprintf("\n\nink read from p%d-%d.png", p, p)
		}
	}
	if body != want {
		t.Errorf("%q\nwant %q", tail(body), tail(want))
	}
	b, _ := os.ReadFile(log)
	if strings.Contains(string(b), "p32") {
		t.Error("the blank page was drawn")
	}
}

// TestTheRestWritesNothingWhenTheFileChangedOrItStopped: a file changed
// since its entry was written is left to the next build, and a reading
// stopped part way writes nothing.
func TestTheRestWritesNothingWhenTheFileChangedOrItStopped(t *testing.T) {
	bin, _ := shadeTesseract(t, "", "")
	kbRoot, cache := t.TempDir(), t.TempDir()
	src := filepath.Join(kbRoot, "scan.pdf")
	put(t, src, pdfScan(40, nil, nil))
	x := newX(t, Options{OCR: true, Tools: &Tools{Tesseract: bin}, Jobs: 1})
	x.Update(context.Background(), src, "scan.pdf", cache)
	file := CacheFile(cache, "scan.pdf")
	before := read(t, file)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if r, err := x.ReadRest(ctx, src, "scan.pdf", cache, RestOptions{}); r.Written || read(t, file) != before {
		t.Errorf("stopped: %+v %v", r, err)
	}
	put(t, src, pdfScan(41, nil, nil))
	if _, err := x.ReadRest(context.Background(), src, "scan.pdf", cache, RestOptions{}); !errors.Is(err, ErrRestStale) || read(t, file) != before {
		t.Errorf("changed: %v", err)
	}
}

// TestBlankPagesCountAgainstNoLimit: a build reads the 30 scanned pages of
// a document whose 20 blank pages stand among them, where the blank pages
// once used up the limit; none of the blank pages goes to the OCR, and
// the document, read whole though more than 30 pages were asked about,
// says so (read to the end), so that the look leaves it.
func TestBlankPagesCountAgainstNoLimit(t *testing.T) {
	bin, log := shadeTesseract(t, "", "")
	kbRoot, cache := t.TempDir(), t.TempDir()
	src := filepath.Join(kbRoot, "scan.pdf")
	blank := map[int]bool{}
	for p := 1; p <= 39; p += 2 {
		blank[p] = true
	}
	put(t, src, pdfScan(50, blank, nil))
	x := newX(t, Options{OCR: true, Tools: &Tools{Tesseract: bin}, Jobs: 2})
	r := x.Update(context.Background(), src, "scan.pdf", cache)
	if r.Action != Written || r.Pages.Partial() || !r.Pages.ReadToEnd {
		t.Fatalf("%+v", r)
	}
	if n := len(calls(t, log)); n != 30 {
		t.Errorf("%d pages to the OCR, want the 30 scanned", n)
	}
	entry := read(t, CacheFile(cache, "scan.pdf"))
	if !strings.Contains(strings.SplitN(entry, "\n", 2)[0], "<!-- studio pages 50, read to the end -->") {
		t.Errorf("first line %q", strings.SplitN(entry, "\n", 2)[0])
	}
	if nt, _ := NotePages(context.Background(), NoteOptions{KBRoot: kbRoot, CacheRoot: cache}); nt.Partial != 0 || nt.Marked != 0 {
		t.Errorf("look: %+v", nt)
	}
}

// TestAnEntryIsNeverMadeOfTwoReadings: a person's Re-read of the file while
// its remaining pages are read (their answers held back) leaves the entry
// the Re-read wrote, and ReadRest writes nothing; a Re-read that comes
// while ReadRest replaces the entry waits for it, then replaces it whole.
func TestAnEntryIsNeverMadeOfTwoReadings(t *testing.T) {
	bin, _ := shadeTesseract(t, "", "")
	dir := t.TempDir()
	gate, waiting, held := filepath.Join(dir, "gate"), filepath.Join(dir, "waiting"), filepath.Join(dir, "tesseract")
	script := fmt.Sprintf("#!/bin/sh\nif [ \"$1\" != --version ]; then touch %s; while [ -e %s ]; do sleep 0.02; done; fi\nexec %s \"$@\"\n", waiting, gate, bin)
	if err := os.WriteFile(held, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	kbRoot, cache := t.TempDir(), t.TempDir()
	src := filepath.Join(kbRoot, "scan.pdf")
	put(t, src, pdfScan(40, nil, nil))
	build := newX(t, Options{OCR: true, Tools: &Tools{Tesseract: bin}, Jobs: 1})
	file := CacheFile(cache, "scan.pdf")
	reRead := func() FileResult {
		build.dropEntry(file, "scan.pdf")
		return build.Update(context.Background(), src, "scan.pdf", cache)
	}
	if r := build.Update(context.Background(), src, "scan.pdf", cache); r.Pages.NotReadSaid() != "31-40 (page limit)" {
		t.Fatalf("the build: %+v", r)
	}
	reader := newX(t, Options{OCR: true, Tools: &Tools{Tesseract: held}, Jobs: 1})
	type answer struct {
		r   RestResult
		err error
	}
	rest := func() chan answer {
		c := make(chan answer, 1)
		go func() {
			r, err := reader.ReadRest(context.Background(), src, "scan.pdf", cache, RestOptions{})
			c <- answer{r, err}
		}()
		return c
	}

	// 1. The Re-read while page 31 is held.
	put(t, gate, nil)
	c := rest()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(waiting); err == nil {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the OCR was not asked")
		}
	}
	if r := reRead(); r.Action != Written {
		t.Fatalf("the Re-read: %+v", r)
	}
	reread := read(t, file)
	os.Remove(gate)
	if a := <-c; !errors.Is(a.err, ErrRestStale) || a.r.Written {
		t.Errorf("ReadRest after a Re-read: %+v %v", a.r, a.err)
	}
	if read(t, file) != reread {
		t.Error("the Re-read's entry was changed")
	}

	// 2. The Re-read while ReadRest holds the entry.
	inLock, release := make(chan struct{}), make(chan struct{})
	restBeforeWrite = func() { close(inLock); <-release }
	t.Cleanup(func() { restBeforeWrite = func() {} })
	c = rest()
	<-inLock
	wrote := make(chan FileResult, 1)
	go func() { wrote <- reRead() }()
	select {
	case r := <-wrote:
		t.Fatalf("the Re-read went in while ReadRest held the entry: %+v", r)
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	if a := <-c; a.err != nil || !a.r.Written || a.r.Read != 8 {
		t.Errorf("ReadRest holding the entry: %+v %v", a.r, a.err)
	}
	if r := <-wrote; r.Action != Written {
		t.Errorf("the Re-read after: %+v", r)
	}
	if got := read(t, file); got != reread {
		t.Errorf("the entry is not the Re-read's whole:\n%s", tail(got))
	}
}

// TestAPageTheBuildLeftGoesInItsPlace: where the build read page 31 before
// page 29 (it asks about several pages at once), the rest ends with page
// 29 between 28 and 30, byte for byte as a read with no limit; and where
// putting a page in its place pushes read pages past the text the Studio
// keeps, those pages are recorded for the text limit.
func TestAPageTheBuildLeftGoesInItsPlace(t *testing.T) {
	bin, _ := shadeTesseract(t, "", "")
	kbRoot, cache := t.TempDir(), t.TempDir()
	src := filepath.Join(kbRoot, "scan.pdf")
	data := pdfScan(40, nil, nil)
	put(t, src, data)
	x := newX(t, Options{OCR: true, Tools: &Tools{Tesseract: bin}, Jobs: 1})
	every := make([]int, 40)
	for i := range every {
		every[i] = i + 1
	}
	got, _, err := x.restDownmark(context.Background(), src, every)
	if err != nil {
		t.Fatal(err)
	}
	prov := provenanceLine(x.entryVersion(true))
	file := CacheFile(cache, "scan.pdf")
	var pages []string
	whys := map[int]pagesread.Why{29: pagesread.PageLimit}
	for p := 1; p <= 40; p++ {
		switch {
		case p == 29 || p > 31:
			whys[p] = pagesread.PageLimit
		default:
			pages = append(pages, got[p].text)
		}
	}
	if err := writeEntry(file, prov, "\n"+strings.Join(pages, "\n\n"), src, stat(t, src), pagesread.Build(40, whys)); err != nil {
		t.Fatal(err)
	}
	if n, last := readToEnd(t, x, src, "scan.pdf", cache, RestOptions{}); n != 2 || !last.Pages.ReadToEnd {
		t.Fatalf("%d batches, %+v", n, last)
	}
	entry := read(t, file)
	if want := unlimited(t, x, data); withoutRecord(stripStamp(entry)) != want {
		t.Errorf("not in page order:\n%q\nwant\n%q", entry[:min(len(entry), 600)], want[:min(len(want), 600)])
	}

	// Page 2 left, a long page 3, and page 4 at the very end: page 2 in
	// its place pushes page 4 out.
	put(t, file, nil)
	p4 := got[4].text
	head := prov + "\n\n" + got[1].text + "\n\n" + got[3].text + " "
	tail := "\n\n" + p4 + "\n"
	filler := strings.Repeat("a", MaxText-10-utf16Len(head)-utf16Len(tail))
	body := "\n" + got[1].text + "\n\n" + got[3].text + " " + filler + "\n\n" + p4
	whys = map[int]pagesread.Why{2: pagesread.PageLimit}
	for p := 5; p <= 40; p++ {
		whys[p] = pagesread.PageLimit
	}
	if err := writeEntry(file, prov, body, src, stat(t, src), pagesread.Build(40, whys)); err != nil {
		t.Fatal(err)
	}
	r, err := x.ReadRest(context.Background(), src, "scan.pdf", cache, RestOptions{Batch: 1})
	if err != nil || !r.Written {
		t.Fatalf("%+v %v", r, err)
	}
	rec, _ := EntryPages(file)
	if rec.NotReadSaid() != "4-40 (text limit)" {
		t.Errorf("record %q", rec.NotReadSaid())
	}
	if e := read(t, file); !strings.Contains(e, got[2].text+"\n\n"+got[3].text) || strings.Contains(e, "page 4 includes") {
		t.Errorf("page 2 not in its place, or page 4 still there")
	}
}

// wordsOf are the words the stand-in tesseract gives pages of src, each
// page read alone.
func wordsOf(t *testing.T, src string, pages ...int) map[int]string {
	t.Helper()
	bin, _ := shadeTesseract(t, "", "")
	x := newX(t, Options{OCR: true, Tools: &Tools{Tesseract: bin}, Jobs: 1})
	got, _, err := x.restDownmark(context.Background(), src, pages)
	if err != nil {
		t.Fatal(err)
	}
	out := map[int]string{}
	for p, g := range got {
		if f := strings.Fields(g.text); len(f) > 0 {
			out[p] = f[len(f)-1]
		}
	}
	return out
}

// scanBuilt writes the entry a build leaves of a scan of total pages: its
// first 30 read, the others left for the page limit.
func scanBuilt(t *testing.T, x *Extractor, file, src string, total int) {
	t.Helper()
	var marks []string
	whys := map[int]pagesread.Why{}
	for p := 1; p <= total; p++ {
		if p <= 30 {
			marks = append(marks, fmt.Sprintf("<!-- downmark: page %d includes OCR text -->\n\nbuilt%d", p, p))
		} else {
			whys[p] = pagesread.PageLimit
		}
	}
	if err := writeEntry(file, provenanceLine(x.entryVersion(true)), "\n"+strings.Join(marks, "\n\n"), src, stat(t, src), pagesread.Build(total, whys)); err != nil {
		t.Fatal(err)
	}
}

// TestAPageThatHangsPastTheBatchIsTheOneFailed: a page the OCR hangs on
// past the batch's own time is the page recorded as failed, not the first
// page of the batch; the pages read before it keep their text without
// being read again, and the pages after it are read by the next batch.
func TestAPageThatHangsPastTheBatchIsTheOneFailed(t *testing.T) {
	kbRoot, cache := t.TempDir(), t.TempDir()
	src := filepath.Join(kbRoot, "scan.pdf")
	put(t, src, pdfScan(40, nil, nil))
	w := wordsOf(t, src, 31, 32, 33)
	bin, log := shadeTesseract(t, "", w[33])
	// The page's own time (the stand-in sleeps 30 s) outlasts the batch's.
	restPageTimeout = 25 * time.Second
	restBatchTime = func(int) time.Duration { return 4 * time.Second }
	t.Cleanup(func() {
		restPageTimeout = dmPageTimeout
		restBatchTime = func(n int) time.Duration { return time.Duration(n)*restPageTimeout + restBatchSlack }
	})
	x := newX(t, Options{OCR: true, Tools: &Tools{Tesseract: bin}, Jobs: 1})
	file := CacheFile(cache, "scan.pdf")
	scanBuilt(t, x, file, src, 40)
	r, err := x.ReadRest(context.Background(), src, "scan.pdf", cache, RestOptions{})
	if err != nil || r.Read != 2 || r.Failed != 1 || !r.Written {
		t.Fatalf("%+v %v", r, err)
	}
	if got := r.Pages.NotReadSaid(); got != "33 (failed), 34-40 (page limit)" {
		t.Errorf("record %q", got)
	}
	body := read(t, file)
	for _, p := range []int{31, 32} {
		if !strings.Contains(body, fmt.Sprintf("page %d includes OCR text -->\n\n%s", p, w[p])) {
			t.Errorf("page %d lost its text", p)
		}
	}
	n, last := readToEnd(t, x, src, "scan.pdf", cache, RestOptions{})
	if n != 1 || last.Left != 0 || last.Pages.NotReadSaid() != "33 (failed)" {
		t.Errorf("%d batches, %+v", n, last)
	}
	// Each page was given to the OCR once.
	if asked := calls(t, log); len(asked) != 10 {
		t.Errorf("asked %d times: %q", len(asked), asked)
	}
}

// TestAFailureWithNoTextIsAFailedPage: for pages a person asked for, the
// fallback reader's tesseract that exits with an error and no text, and
// a page pdftoppm was stopped on (no whole PNG), are failed pages, not
// pages read; the document does not end read to the end.
func TestAFailureWithNoTextIsAFailedPage(t *testing.T) {
	tools, _ := fakeTools(t, 40)
	dir := t.TempDir()
	tools.Tesseract = filepath.Join(dir, "tesseract")
	tools.Pdftoppm = filepath.Join(dir, "pdftoppm")
	put(t, tools.Tesseract, []byte(`#!/bin/sh
[ "$1" = --version ] && exit 0
case "$1" in *p33-33.png) exit 1;; esac
echo "ink read from $(basename "$1")"
`))
	os.Chmod(tools.Tesseract, 0o755)
	wholePNGs(t, &tools, filepath.Join(dir, "calls.log"), 35)
	kbRoot, cache := t.TempDir(), t.TempDir()
	src := filepath.Join(kbRoot, "scan.pdf")
	put(t, src, pdfScan(40, nil, nil))
	x := newX(t, Options{OCR: true, Tools: &tools, Jobs: 1})
	file := CacheFile(cache, "scan.pdf")
	whys := map[int]pagesread.Why{}
	for p := 31; p <= 40; p++ {
		whys[p] = pagesread.PageLimit
	}
	if err := writeEntry(file, "", "typed", src, stat(t, src), pagesread.Build(40, whys)); err != nil {
		t.Fatal(err)
	}
	n, last := readToEnd(t, x, src, "scan.pdf", cache, RestOptions{})
	if n != 2 || last.Pages.ReadToEnd || last.Pages.NotReadSaid() != "33,35 (failed)" {
		t.Fatalf("%d batches, %+v", n, last)
	}
	_, body := entryParts(read(t, file))
	if strings.Contains(body, "p33-33") || strings.Contains(body, "p35-35") || !strings.Contains(body, "p34-34") {
		t.Errorf("text %q", tail(body))
	}
}

// TestAPageNotGivenIsFailedAndNoProgressIsAnError: pages the PDF reader
// does not give, though it came to its end, are failed, so the reader
// does not ask for them for ever; a batch from which nothing was learnt,
// though nobody stopped it, is an error and writes nothing.
func TestAPageNotGivenIsFailedAndNoProgressIsAnError(t *testing.T) {
	bin, _ := shadeTesseract(t, "", "")
	kbRoot, cache := t.TempDir(), t.TempDir()
	src := filepath.Join(kbRoot, "scan.pdf")
	put(t, src, pdfScan(40, nil, nil))
	x := newX(t, Options{OCR: true, Tools: &Tools{Tesseract: bin}, Jobs: 1})
	file := CacheFile(cache, "scan.pdf")
	// A record of 45 pages, of a PDF of 40.
	scanBuilt(t, x, file, src, 45)
	n, last := readToEnd(t, x, src, "scan.pdf", cache, RestOptions{})
	if n != 2 || last.Left != 0 || last.Pages.NotReadSaid() != "41-45 (failed)" {
		t.Errorf("%d batches, %+v", n, last)
	}

	// The batch's time over before the PDF reader gave anything.
	scanBuilt(t, x, file, src, 40)
	before := read(t, file)
	restBatchTime = func(int) time.Duration { return 0 }
	t.Cleanup(func() {
		restBatchTime = func(n int) time.Duration { return time.Duration(n)*restPageTimeout + restBatchSlack }
	})
	r, err := x.ReadRest(context.Background(), src, "scan.pdf", cache, RestOptions{})
	if !errors.Is(err, ErrRestNoProgress) || r.Written || r.Left != 10 || read(t, file) != before {
		t.Errorf("no progress: %+v %v", r, err)
	}
}

// wholePNGs makes tools' pdftoppm draw each page as a whole PNG, logging
// its calls in log, but for page cut, which it is stopped on.
func wholePNGs(t *testing.T, tools *Tools, log string, cut int) {
	t.Helper()
	tools.Pdftoppm = filepath.Join(t.TempDir(), "pdftoppm")
	put(t, tools.Pdftoppm, []byte(fmt.Sprintf(`#!/bin/sh
echo "pdftoppm $*" >> %s
last=$6; for a in "$@"; do prefix=$a; done
if [ "$last" = %d ]; then printf 'png' > "$prefix-$last.png"; exit 0; fi
printf 'png\000\000\000\000IEND\256\102\140\202' > "$prefix-$last.png"
`, log, cut)))
	if err := os.Chmod(tools.Pdftoppm, 0o755); err != nil {
		t.Fatal(err)
	}
}

// TestASharedWriteWaitsForTheLockAtMostItsLimit: an entry written while
// the lock is held alone, by one stopped or on a file system that hangs,
// waits its limit, then is written as before the lock, and the log says so.
func TestASharedWriteWaitsForTheLockAtMostItsLimit(t *testing.T) {
	cache := t.TempDir()
	var logged []string
	var mu sync.Mutex
	useCache(cache, func(s string) { mu.Lock(); logged = append(logged, s); mu.Unlock() })
	makeEntriesLock(cache)
	f, err := os.OpenFile(filepath.Join(cache, entriesLockFile), os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := lockEntries(f, true, true); err != nil {
		t.Skipf("no lock here: %v", err)
	}
	defer unlockEntries(f)
	entriesSharedMost = 300 * time.Millisecond
	t.Cleanup(func() { entriesSharedMost = 10 * time.Second })
	file := CacheFile(cache, "a.pdf")
	began := time.Now()
	if err := writeAs(file, "text\n"); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(began); took < 300*time.Millisecond || took > 5*time.Second {
		t.Errorf("waited %s", took)
	}
	if read(t, file) != "text\n" {
		t.Error("not written")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(logged) != 1 || !strings.Contains(logged[0], "without it") {
		t.Errorf("log %q", logged)
	}
}
