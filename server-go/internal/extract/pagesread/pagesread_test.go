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

// TestTheTextLimitIsAReason: pages past the text the Studio keeps of a
// file are recorded as such, read back from the first line and from the
// comment an index keeps, and said.
func TestTheTextLimitIsAReason(t *testing.T) {
	whys := map[int]pagesread.Why{7: pagesread.Failed}
	for p := 231; p <= 260; p++ {
		whys[p] = pagesread.TextLimit
	}
	r := pagesread.Build(260, whys)
	c := r.Comment(200)
	if c != "<!-- studio pages 260, not read: 7 (failed), 231-260 (text limit) -->" {
		t.Fatalf("%q", c)
	}
	for _, head := range []string{
		extract.ProvenancePrefix + "0.10.0 --> " + c + " " + kb.StampPrefix + "1 2 3 x -->\ntext",
		kb.StampPrefix + "1 2 3 x --> " + c + "\ntext",
	} {
		got, ok := pagesread.FromHead(head)
		if !ok || got.Unread() != 31 || got.NotRead[1] != (pagesread.Span{First: 231, Last: 260, Why: pagesread.TextLimit}) {
			t.Errorf("%q: %+v %v", head, got, ok)
		}
	}
	if got, ok := pagesread.FromComment(c); !ok || got.Unread() != 31 {
		t.Errorf("comment: %+v %v", got, ok)
	}
	want := "Pages 7 and 231 to 260 of 260 were not read: the Studio keeps at most 500,000 characters of a file's text; one page could not be read."
	if got := r.Sentence(); got != want {
		t.Errorf("%q\nwant %q", got, want)
	}
}

// A record goes on the first line and comes back as it was; where its
// spans do not fit the room, each reason is taken from its first page to
// its last, and where that does not fit either, there is none.
func TestARecordComesBackFromTheFirstLine(t *testing.T) {
	r := pagesread.Build(180, map[int]pagesread.Why{7: pagesread.Failed, 31: pagesread.PageLimit, 32: pagesread.PageLimit, 33: pagesread.PageLimit, 181: pagesread.Failed})
	c := r.Comment(200)
	if c != "<!-- studio pages 180, not read: 7 (failed), 31-33 (page limit) -->" {
		t.Fatalf("%q", c)
	}
	for _, head := range []string{
		extract.ProvenancePrefix + "0.10.0 --> " + c + " " + kb.StampPrefix + "1 2 3 x -->\ntext",
		kb.StampPrefix + "1 2 3 x --> " + c + "\ntext",
	} {
		got, ok := pagesread.FromHead(head)
		if !ok || got.Comment(200) != c || got.Unread() != 4 {
			t.Errorf("%q: %+v %v", head, got, ok)
		}
	}
	// Not the Studio's first line, or on a later line: no record.
	for _, head := range []string{c + "\ntext", "text\n" + extract.ProvenancePrefix + "0.10.0 --> " + c, kb.StampPrefix + "1 2 3 x -->\n" + c} {
		if _, ok := pagesread.FromHead(head); ok {
			t.Errorf("a record in %q", head)
		}
	}
	// A page past the count is no record.
	if _, ok := pagesread.FromHead(kb.StampPrefix + "x --> <!-- studio pages 10, not read: 31-40 (page limit) -->\n"); ok {
		t.Error("pages past the count")
	}
	many := map[int]pagesread.Why{}
	for p := 1; p <= 60; p += 2 {
		many[p] = pagesread.Failed
	}
	m := pagesread.Build(60, many)
	if c := m.Comment(60); c != "<!-- studio pages 60, not read: 1-59 (failed) -->" {
		t.Errorf("coarse: %q", c)
	}
	if c := m.Comment(20); c != "" {
		t.Errorf("no room: %q", c)
	}
}

func TestTheSentenceSaysWhichAndWhy(t *testing.T) {
	for _, c := range []struct {
		whys map[int]pagesread.Why
		want string
	}{
		{map[int]pagesread.Why{45: pagesread.PageLimit}, "Page 45 of 50 was not read: the Studio reads at most 30 scanned pages of a file when it builds a library."},
		{map[int]pagesread.Why{31: pagesread.TimeLimit, 32: pagesread.TimeLimit, 40: pagesread.Failed}, "Pages 31 to 32 and 40 of 50 were not read: reading the scanned pages took longer than the time the Studio gives a file; one page could not be read."},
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
