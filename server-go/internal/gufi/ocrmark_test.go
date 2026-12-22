package gufi

import "testing"

// A snippet from an index built before the words left downmark's OCR mark
// out shows without it: whole, with the newlines a snippet flattens, cut
// short at either end, or with a word in it highlighted.
func TestSnippetsLeaveOutDownmarksOCRMark(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"<!-- downmark: page 1 includes OCR text -->  Invoice for the tapir enclosure.", "Invoice for the tapir enclosure."},
		{"Invoice for the tapir.  <!-- downmark: page 2 includes OCR text -->  Paid in full.", "Invoice for the tapir.  Paid in full."},
		{"<!-- extracted by downmark 0.10.0 -->  <!-- downmark: page 1 includes OCR text -->  Invoice", "Invoice"},
		{"page 3 includes OCR text -->  Paid in full.", "Paid in full."},
		{"OCR text -->  Paid in full.", "Paid in full."},
		{" … includes OCR text -->  Paid in [full].", " … Paid in [full]."},
		{"Invoice for the tapir.  <!-- downmark: page 2 incl", "Invoice for the tapir."},
		{"Invoice for the tapir.  <!--", "Invoice for the tapir."},
		{"… the [tapir].  <!-- downmark: page 2 includes [OCR] text -->  Paid", "… the [tapir].  Paid"},
		// Text of the document's own stays as it is.
		{"See the comment <!-- keep me --> in the HTML.", "See the comment <!-- keep me --> in the HTML."},
		{"The scan includes OCR text from page 1.", "The scan includes OCR text from page 1."},
		{"the plain text --> arrow", "the plain text --> arrow"},
	} {
		if got := WithoutProvenance(c.in); got != c.want {
			t.Errorf("WithoutProvenance(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
