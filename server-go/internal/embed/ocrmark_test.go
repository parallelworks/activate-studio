package embed

import (
	"strings"
	"testing"
)

// A scanned PDF's passages hold its text, not downmark's mark that OCR
// read the page.
func TestPassagesLeaveOutDownmarksOCRMark(t *testing.T) {
	text := "<!-- extracted by downmark 0.10.0 -->\n\n" +
		"<!-- downmark: page 1 includes OCR text -->\n\nInvoice for the tapir enclosure.\n\n" +
		"<!-- downmark: page 2 includes OCR text -->\n\nPaid in full."
	p := passages{win: OfflineCut(0)}
	p.cut("1", "scan.pdf", text, 12)
	if len(p.rows) == 0 {
		t.Fatal("no passages")
	}
	for _, r := range p.rows {
		if strings.Contains(r.text, "downmark") || strings.Contains(r.text, "<!--") {
			t.Errorf("passage %d holds the mark: %q", r.seq, r.text)
		}
	}
	if !strings.HasPrefix(p.rows[0].text, "Invoice for the tapir enclosure.\n\nPaid in full.") {
		t.Errorf("first passage %q", p.rows[0].text)
	}
}
