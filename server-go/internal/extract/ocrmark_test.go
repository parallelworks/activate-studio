package extract

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// downmarkScan is the entry downmark writes for a two-page scan its OCR
// read: its provenance line, then each page under the mark saying OCR
// filled it in.
const downmarkScan = "<!-- extracted by downmark 0.10.0 -->\n\n" +
	"<!-- downmark: page 1 includes OCR text -->\n\nInvoice for the tapir enclosure.\n\n" +
	"<!-- downmark: page 2 includes OCR text -->\n\nPaid in full."

// downmark's OCR mark is how the extractor tells a scan was already read
// as ink, not text of the document: the words and passages leave it out.
func TestIndexTextLeavesOutDownmarksOCRMark(t *testing.T) {
	got := IndexText(downmarkScan)
	if want := "Invoice for the tapir enclosure.\n\nPaid in full."; got != want {
		t.Fatalf("IndexText = %q, want %q", got, want)
	}
}

// Leaving the mark out of the indexed text does not make a scan downmark
// read look thin: it is not rendered and read again.
func TestAScanDownmarkReadIsNotReadAgain(t *testing.T) {
	dir := t.TempDir()
	pdf := filepath.Join(dir, "scan.pdf")
	put(t, pdf, pdfDoc("", ""))
	if _, err := os.Stat(pdf); err != nil {
		t.Fatal(err)
	}
	x := newX(t, Options{})
	if pages, thin := x.thinText(context.Background(), pdf, downmarkScan); thin {
		t.Fatalf("thinText: %d pages, thin", pages)
	}
	if !strings.Contains(downmarkScan, downmarkOCRMarker) {
		t.Fatal("the scan lacks the mark")
	}
}
