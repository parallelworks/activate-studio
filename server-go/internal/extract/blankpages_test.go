package extract

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/extract/pagesread"
)

// pierPages are three typed pages of two short lines and 45 blank ones: a
// text layer and not one scanned page.
func pierPages() []string {
	pages := []string{"Pier 7 deck sound", "Piles checked", "Signed off"}
	for range 45 {
		pages = append(pages, "")
	}
	return pages
}

// TestAPageWithNothingOnItIsNotRead: of a few typed lines and many blank
// pages, thin by its page count, the typed pages alone are read with OCR
// and nothing is said not read. Of 40 pages, scanned but for a page that
// draws and five blank ones among them, the first 30 with something on
// them are read and the 5 after them left for the page limit; the blank
// ones count against no limit and are never in the record.
func TestAPageWithNothingOnItIsNotRead(t *testing.T) {
	tools, log := fakeTools(t, 48)
	src := filepath.Join(t.TempDir(), "pier.pdf")
	put(t, src, pdfDoc(pierPages()...))
	x := newX(t, Options{OCR: true, Tools: &tools})
	text, rec, err := x.fallback(context.Background(), src)
	if err != nil || !strings.Contains(text, "ink read from page-3.png") || strings.Contains(text, "page-4.png") {
		t.Fatalf("%q %v", text, err)
	}
	if rec.Pages != 48 || rec.Partial() {
		t.Errorf("record %+v", rec)
	}
	if calls := read(t, log); !strings.Contains(calls, "pdftoppm -r 200 -f 1 -l 3 -png") {
		t.Errorf("calls:\n%s", calls)
	}

	tools, _ = fakeTools(t, 40)
	pictured, drawn := map[int]bool{}, map[int]bool{1: true}
	for i := range 40 {
		pictured[i] = i != 1 && (i+1)%5 != 0 || i >= 25
	}
	pages := make([]string, 40)
	put(t, src, pdfDocDrawn(pictured, drawn, pages...))
	x = newX(t, Options{OCR: true, Tools: &tools})
	text, rec, err = x.fallback(context.Background(), src)
	if err != nil || !strings.Contains(text, "ink read from page-2.png") || strings.Contains(text, "page-5.png") || !strings.Contains(text, "page-35.png") {
		t.Fatalf("%q %v", text, err)
	}
	if got := rec.NotReadSaid(); got != "36-40 (page limit)" {
		t.Errorf("record %q", got)
	}
}

// TestTheLookLeavesBlankPagesOut: an entry of the fallback reader written
// before the record, of the typed pages and the blank ones, is given no
// record: past the first 30 pages, which it read, there is nothing on any
// page to read.
func TestTheLookLeavesBlankPagesOut(t *testing.T) {
	kbRoot, cache := t.TempDir(), t.TempDir()
	src := filepath.Join(kbRoot, "pier.pdf")
	put(t, src, pdfDoc(pierPages()...))
	file := CacheFile(cache, "pier.pdf")
	if err := writeEntry(file, "", "Pier 7 deck sound\n\n"+OCRHeader+"\nink read from page-1.png", src, stat(t, src), pagesread.Record{}); err != nil {
		t.Fatal(err)
	}
	n, err := NotePages(context.Background(), NoteOptions{KBRoot: kbRoot, CacheRoot: cache})
	if _, ok := EntryPages(file); err != nil || n.Marked != 0 || ok {
		t.Errorf("look: %+v %v, record %v", n, err, ok)
	}
}

// TestTheRestOfBlankPagesAndADrawing: the rest of the typed pages' entry,
// whose record names the blank pages as a release before wrote it, reads
// none of them and leaves none in the record; a page that only draws has
// something on it, and is drawn and read.
func TestTheRestOfBlankPagesAndADrawing(t *testing.T) {
	tools, log := fakeTools(t, 48)
	wholePNGs(t, &tools, log, 0)
	kbRoot, cache := t.TempDir(), t.TempDir()
	src := filepath.Join(kbRoot, "pier.pdf")
	pages := pierPages()
	put(t, src, pdfDocDrawn(nil, map[int]bool{39: true}, pages...))
	x := newX(t, Options{OCR: true, Tools: &tools, Jobs: 1})
	file := CacheFile(cache, "pier.pdf")
	whys := map[int]pagesread.Why{}
	for p := 31; p <= 48; p++ {
		whys[p] = pagesread.PageLimit
	}
	if err := writeEntry(file, "", "Pier 7 deck sound\n\n"+OCRHeader+"\nink read from page-1.png", src, stat(t, src), pagesread.Build(48, whys)); err != nil {
		t.Fatal(err)
	}
	_, last := readToEnd(t, x, src, "pier.pdf", cache, RestOptions{})
	if last.Pages.Partial() {
		t.Fatalf("%+v", last)
	}
	_, body := entryParts(read(t, file))
	if want := "Pier 7 deck sound\n\n" + OCRHeader + "\nink read from page-1.png\n\nink read from p40-40.png"; body != want {
		t.Errorf("%q\nwant %q", body, want)
	}
	b, _ := os.ReadFile(log)
	for p := 31; p <= 48; p++ {
		if p != 40 && strings.Contains(string(b), fmt.Sprintf("p%d-", p)) {
			t.Errorf("blank page %d was drawn", p)
		}
	}
}

// brokenScan is a scan of n pages, each painting a grey picture but page
// broken, whose picture is damaged: it cannot be decoded.
func brokenScan(n, broken int) []byte {
	var b bytes.Buffer
	var offs []int
	obj := func(s string) {
		offs = append(offs, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", len(offs), s)
	}
	b.WriteString("%PDF-1.4\n")
	kids := ""
	for i := range n {
		kids += fmt.Sprintf("%d 0 R ", 5+2*i)
	}
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	obj(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids, n))
	obj("<< /Type /XObject /Subtype /Image /Width 32 /Height 32 /ColorSpace /DeviceGray /BitsPerComponent 8 /Length 1024 >>\nstream\n" + strings.Repeat("\x80", 1024) + "\nendstream")
	obj("<< /Type /XObject /Subtype /Image /Width 32 /Height 32 /ColorSpace /DeviceGray /BitsPerComponent 8 /Filter /DCTDecode /Length 12 >>\nstream\nnot a jpeg!!\nendstream")
	for i := range n {
		im := 3
		if i+1 == broken {
			im = 4
		}
		content := "q 200 0 0 200 100 300 cm /Im1 Do Q"
		obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /XObject << /Im1 %d 0 R >> >> /Contents %d 0 R >>", im, 6+2*i))
		obj(fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content))
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offs)+1)
	for _, o := range offs {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offs)+1, xref)
	return b.Bytes()
}

// TestADamagedPictureIsAFailedPage: a scanned page whose picture cannot be
// decoded has something on it. In a build it takes its turn under the
// page limit and is named as failed, not left out as a page with nothing
// to read; the rest of the file reads it again and names it so again.
func TestADamagedPictureIsAFailedPage(t *testing.T) {
	kbRoot, cache := t.TempDir(), t.TempDir()
	src := filepath.Join(kbRoot, "scan.pdf")
	put(t, src, brokenScan(35, 12))
	x := newX(t, Options{OCR: true, Tools: &Tools{Tesseract: tsvTesseract(t)}, Jobs: 1})
	if r := x.Update(context.Background(), src, "scan.pdf", cache); r.Action != Written {
		t.Fatalf("%+v", r)
	}
	rec, _ := EntryPages(CacheFile(cache, "scan.pdf"))
	if got := rec.NotReadSaid(); got != "12 (failed), 31-35 (page limit)" {
		t.Fatalf("build: %q", got)
	}
	res, err := x.ReadRest(context.Background(), src, "scan.pdf", cache, RestOptions{Failed: true})
	if err != nil || res.Read != 5 || res.Failed != 1 || res.Pages.NotReadSaid() != "12 (failed)" {
		t.Errorf("rest: %+v %v, record %q", res, err, res.Pages.NotReadSaid())
	}
}
