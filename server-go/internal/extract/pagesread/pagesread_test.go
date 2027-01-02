package pagesread_test

import (
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/extract"
	"github.com/parallelworks/activate-studio/server-go/internal/extract/pagesread"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
)

func TestThePrefixesAreThoseTheStudioWrites(t *testing.T) {
	if pagesread.ProvenancePrefixOf != extract.ProvenancePrefix || pagesread.StampPrefixOf != kb.StampPrefix {
		t.Errorf("%q %q", pagesread.ProvenancePrefixOf, pagesread.StampPrefixOf)
	}
	if pagesread.TextChars != extract.MaxText {
		t.Errorf("text limit %d, extract keeps %d", pagesread.TextChars, extract.MaxText)
	}
}

// heads are a comment on each kind of first line the Studio writes.
func heads(c string) []string {
	return []string{
		extract.ProvenancePrefix + "0.10.0 --> " + c + " " + kb.StampPrefix + "1 2 3 x -->\ntext",
		kb.StampPrefix + "1 2 3 x --> " + c + "\ntext",
	}
}

// TestARecordComesBackFromTheFirstLine: a record goes on either first line
// with a letter for each reason, and comes back as it was, from the line
// and from the comment an index keeps; a first line without it is what it
// was.
func TestARecordComesBackFromTheFirstLine(t *testing.T) {
	whys := map[int]pagesread.Why{7: pagesread.Failed, 12: pagesread.Failed, 31: pagesread.PageLimit, 32: pagesread.PageLimit, 33: pagesread.PageLimit, 40: pagesread.TimeLimit, 181: pagesread.Failed}
	for p := 150; p <= 180; p++ {
		whys[p] = pagesread.TextLimit
	}
	r := pagesread.Build(180, whys)
	c := r.Comment(200)
	if c != "<!-- studio pages 180, not read: f7,12 p31-33 t40 x150-180 -->" {
		t.Fatalf("%q", c)
	}
	if r.NotReadSaid() != "7,12 (failed), 31-33 (page limit), 40 (time limit), 150-180 (text limit)" || r.Unread() != 37 {
		t.Errorf("%q %d", r.NotReadSaid(), r.Unread())
	}
	for _, head := range heads(c) {
		got, ok := pagesread.FromHead(head)
		if !ok || got.Comment(200) != c || got.Unread() != 37 {
			t.Errorf("%q: %+v %v", head, got, ok)
		}
		line, _, _ := strings.Cut(head, "\n")
		stripped := pagesread.Strip(line)
		if strings.Contains(stripped, "studio pages") || strings.Contains(stripped, "  ") || !strings.Contains(stripped, kb.StampPrefix) {
			t.Errorf("strip: %q", stripped)
		}
	}
	if got, ok := pagesread.FromComment(c); !ok || got.Unread() != 37 {
		t.Errorf("comment: %+v %v", got, ok)
	}
	// Not the Studio's first line, or on a later line: no record.
	for _, head := range []string{c + "\ntext", "text\n" + extract.ProvenancePrefix + "0.10.0 --> " + c, kb.StampPrefix + "1 2 3 x -->\n" + c} {
		if _, ok := pagesread.FromHead(head); ok {
			t.Errorf("a record in %q", head)
		}
	}
	// A page or a count past the pages, a letter not known, or the words
	// of the record's first form: no record.
	for _, bad := range []string{
		"<!-- studio pages 10, not read: p31-40 -->",
		"<!-- studio pages 10, not read: f+11 -->",
		"<!-- studio pages 10, not read: q3 -->",
		"<!-- studio pages 180, not read: 31-180 (page limit) -->",
	} {
		if _, ok := pagesread.FromHead(kb.StampPrefix + "x --> " + bad + "\n"); ok {
			t.Errorf("a record of %q", bad)
		}
	}
}

// TestCountedPagesComeBackAndAreSaid: pages counted without their numbers
// come back from the line, count in Unread, and are said in words.
func TestCountedPagesComeBackAndAreSaid(t *testing.T) {
	c := "<!-- studio pages 180, not read: f+12 p46-180 -->"
	for _, head := range heads(c) {
		r, ok := pagesread.FromHead(head)
		if !ok || r.Unread() != 147 || r.Comment(200) != c {
			t.Fatalf("%q: %+v %v", head, r, ok)
		}
		if got := r.NotReadSaid(); got != "12 pages (failed), 46-180 (page limit)" {
			t.Errorf("%q", got)
		}
		want := "Pages 46 to 180 and 12 other pages of 180 were not read: the Studio reads at most 30 scanned pages of a file when it builds a library; 12 pages could not be read."
		if got := r.Sentence(); got != want {
			t.Errorf("%q\nwant %q", got, want)
		}
	}
	r, _ := pagesread.FromComment("<!-- studio pages 180, not read: f+1 -->")
	if r.Unread() != 1 || r.Sentence() != "1 page of 180 was not read: one page could not be read." {
		t.Errorf("%+v %q", r, r.Sentence())
	}
}

// TestWhatDoesNotFitIsCounted: where the pages do not fit, the failed
// ones are counted, never taken from the first to the last; then the
// limits' pages are taken from the first to the last, where that takes in
// no page of another reason (pages read between them are then counted, as
// a last resort); then the text limit's are counted; then all.
func TestWhatDoesNotFitIsCounted(t *testing.T) {
	whys := map[int]pagesread.Why{5: pagesread.Failed, 9: pagesread.Failed, 170: pagesread.Failed}
	for p := 31; p <= 60; p += 2 {
		whys[p] = pagesread.PageLimit
	}
	for p := 161; p <= 169; p++ {
		whys[p] = pagesread.TextLimit
	}
	r := pagesread.Build(180, whys)
	for _, c := range []struct {
		room int
		want string
	}{
		{200, "<!-- studio pages 180, not read: f5,9,170 p31,33,35,37,39,41,43,45,47,49,51,53,55,57,59 x161-169 -->"},
		{99, "<!-- studio pages 180, not read: f+3 p31,33,35,37,39,41,43,45,47,49,51,53,55,57,59 x161-169 -->"},
		{60, "<!-- studio pages 180, not read: f+3 p31-59 x161-169 -->"},
		{55, "<!-- studio pages 180, not read: f+3 p31-59 x+9 -->"},
		{50, "<!-- studio pages 180, not read: f+3 p+15 x+9 -->"},
		{48, ""},
	} {
		got := r.Comment(c.room)
		if got != c.want {
			t.Errorf("room %d: %q\nwant %q", c.room, got, c.want)
			continue
		}
		// From the first to the last counts the pages read between (the
		// last resort); every other form counts exactly.
		want := r.Unread()
		if strings.Contains(got, "p31-59") {
			want += 14
		}
		if back, ok := pagesread.FromComment(got); got != "" && (!ok || back.Unread() != want) {
			t.Errorf("room %d: %+v %v", c.room, back, ok)
		}
	}
	// Taken from the first to the last, the page limit's pages would take
	// in a failed page: they are counted.
	r = pagesread.Build(180, map[int]pagesread.Why{31: pagesread.PageLimit, 32: pagesread.Failed, 33: pagesread.PageLimit, 35: pagesread.PageLimit, 37: pagesread.PageLimit})
	if got := r.Comment(50); got != "<!-- studio pages 180, not read: f+1 p+4 -->" {
		t.Errorf("takes in: %q", got)
	}
}

func TestTheSentenceSaysWhichAndWhy(t *testing.T) {
	for _, c := range []struct {
		whys map[int]pagesread.Why
		want string
	}{
		{map[int]pagesread.Why{45: pagesread.PageLimit}, "Page 45 of 50 was not read: the Studio reads at most 30 scanned pages of a file when it builds a library."},
		{map[int]pagesread.Why{31: pagesread.TimeLimit, 32: pagesread.TimeLimit, 40: pagesread.Failed}, "Pages 31 to 32 and 40 of 50 were not read: reading the scanned pages took longer than the time the Studio gives a file; one page could not be read."},
		{map[int]pagesread.Why{7: pagesread.Failed, 48: pagesread.TextLimit, 49: pagesread.TextLimit, 50: pagesread.TextLimit}, "Pages 7 and 48 to 50 of 50 were not read: the Studio keeps at most 500,000 characters of a file's text; one page could not be read."},
	} {
		if got := pagesread.Build(50, c.whys).Sentence(); got != c.want {
			t.Errorf("%q\nwant %q", got, c.want)
		}
	}
	if got := (pagesread.Record{Pages: 50}).Sentence(); got != "" {
		t.Errorf("read whole: %q", got)
	}
	if !strings.HasPrefix(pagesread.Prefix, "<!-- ") {
		t.Error(pagesread.Prefix)
	}
}

// TestReadToTheEndIsAWholeRecord: the other form comes back from the first
// line as whole (not Partial, nothing said), and a first line without it
// is what it was.
func TestReadToTheEndIsAWholeRecord(t *testing.T) {
	r := pagesread.Record{Pages: 180, ReadToEnd: true}
	c := r.Comment(200)
	if c != "<!-- studio pages 180, read to the end -->" || r.Partial() || r.Sentence() != "" {
		t.Fatalf("%q", c)
	}
	for _, head := range heads(c) {
		got, ok := pagesread.FromHead(head)
		if ok || !got.ReadToEnd || got.Pages != 180 || got.Partial() {
			t.Errorf("%+v %v", got, ok)
		}
		line, _, _ := strings.Cut(head, "\n")
		if s := pagesread.Strip(line); strings.Contains(s, "studio pages") || strings.Contains(s, "  ") {
			t.Errorf("strip: %q", s)
		}
	}
	if (pagesread.Record{Pages: 180}).Comment(200) != "" {
		t.Error("a record read whole in a build has a comment")
	}
}

// TestWhatAPressWouldRead: the pages of the page and time limits and the
// failed ones, not the text limit's; the card's words say how only for
// those files, and the count it was given stays as it was.
func TestWhatAPressWouldRead(t *testing.T) {
	r := pagesread.Build(50, map[int]pagesread.Why{7: pagesread.Failed, 31: pagesread.PageLimit, 32: pagesread.PageLimit, 40: pagesread.TimeLimit, 49: pagesread.TextLimit, 50: pagesread.TextLimit})
	if n := r.Readable(); n != 4 {
		t.Errorf("readable %d", n)
	}
	if n := pagesread.Build(50, map[int]pagesread.Why{49: pagesread.TextLimit}).Readable(); n != 0 {
		t.Errorf("text limit only: %d", n)
	}
	c := &pagesread.Count{Documents: 2, Pages: 20, Files: []pagesread.FileSaid{{Path: "a.pdf", Said: "A.", Readable: true}, {Path: "b.pdf", Said: "B."}}}
	w := c.WithHow()
	if w.Files[0].Said != "A. "+pagesread.HowToReadRest || w.Files[1].Said != "B." || c.Files[0].Said != "A." {
		t.Errorf("%+v, given %+v", w.Files, c.Files)
	}
	if (*pagesread.Count)(nil).WithHow() != nil {
		t.Error("nil")
	}
}
