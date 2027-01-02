package extract

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/extract/pagesread"
	"github.com/parallelworks/activate-studio/server-go/internal/extract/pytext"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// How v1.240 reads and writes an entry's first line, as it is in that
// release, so that an entry this version writes is tested against what
// the release before it does with it (a roll back), and the other way.

func v1240WithoutFirstLine(text string) string {
	text = pytext.Newlines(text)
	if strings.HasPrefix(text, ProvenancePrefix) {
		nl := strings.IndexByte(text, '\n')
		if nl < 0 {
			return ""
		}
		return strings.TrimLeft(text[nl+1:], "\n")
	}
	if strings.HasPrefix(text, kb.StampPrefix) {
		nl := strings.IndexByte(text, '\n')
		if nl < 0 {
			return ""
		}
		return text[nl+1:]
	}
	return text
}

func v1240StampFromHead(head string) (string, bool) {
	line := head
	if nl := strings.IndexByte(line, '\n'); nl >= 0 {
		line = line[:nl]
	}
	if !strings.HasPrefix(line, ProvenancePrefix) && !strings.HasPrefix(line, kb.StampPrefix) {
		return "", false
	}
	i := strings.Index(line, kb.StampPrefix)
	if i < 0 {
		return "", false
	}
	rest := line[i+len(kb.StampPrefix):]
	end := strings.Index(rest, kb.StampEnd)
	if end < 0 {
		return "", false
	}
	return rest[:end], true
}

func v1240WithStamp(text, stamp string) string {
	if stamp == "" {
		return text
	}
	line := kb.StampPrefix + stamp + kb.StampEnd
	if strings.HasPrefix(text, ProvenancePrefix) {
		nl := strings.IndexByte(text, '\n')
		if nl < 0 {
			return text + " " + line
		}
		first, cr := text[:nl], ""
		if strings.HasSuffix(first, "\r") {
			first, cr = first[:len(first)-1], "\r"
		}
		return first + " " + line + cr + text[nl:]
	}
	return line + "\n" + text
}

func v1240StripStamp(text string) string {
	s, ok := v1240StampFromHead(text)
	if !ok || s == "" {
		return text
	}
	nl := strings.IndexByte(text, '\n')
	if strings.HasPrefix(text, ProvenancePrefix) {
		if nl < 0 {
			return ""
		}
		first := text[:nl]
		if i := strings.Index(first, kb.StampPrefix); i >= 0 {
			first = strings.TrimRight(first[:i], " ")
		}
		return first + text[nl:]
	}
	if nl < 0 {
		return ""
	}
	return text[nl+1:]
}

// v1240Head is what v1.240 reads of an entry to judge it: its first 256
// bytes, in which the first line must end (entryHasText) and the stamp
// must close (decide).
func v1240Head(entry string) string { return entry[:min(len(entry), 256)] }

// TestAnEntryReadWholeIsWhatV1240Writes: an entry of a document read
// whole, downmark's or another reader's, is byte for byte the one v1.240
// writes for it, so no library is read again for the update.
func TestAnEntryReadWholeIsWhatV1240Writes(t *testing.T) {
	stamp := "3286 1798858916703427434 1798858916703427434 9a74cc885222b8bbd8682ff1610a1a879be6d8316f41a642d96f955171a36ef8"
	for _, entry := range []string{
		provenanceLine("0.10.0") + "\n\n<!-- downmark: page 2 includes OCR text -->\n\nHarbour survey\n",
		"Text read from scanned pages (OCR):\nink\n",
		"plain text\n\nof a sheet",
	} {
		prov, body := readerEntry(entry)
		if strings.HasPrefix(entry, ProvenancePrefix) {
			prov, body = entryParts(entry)
		}
		if got, want := composeEntry(prov, body, stamp, pagesread.Record{}), v1240WithStamp(entry, stamp); got != want {
			t.Errorf("got %q, v1.240 writes %q", got, want)
		}
	}
}

// TestAPassKeepsTheEntriesV1240Wrote: over a cache v1.240 wrote, of a PDF
// read whole, one read in part and a spreadsheet, a pass reads nothing,
// and the look over older entries changes only the first line of the one
// read in part, never its text.
func TestAPassKeepsTheEntriesV1240Wrote(t *testing.T) {
	kbRoot, cache := t.TempDir(), t.TempDir()
	put(t, filepath.Join(kbRoot, "whole.pdf"), scanned(12))
	put(t, filepath.Join(kbRoot, "long.pdf"), scanned(40))
	marks := func(from, to int) string {
		var b strings.Builder
		b.WriteString("Harbour survey\n")
		for p := from; p <= to; p++ {
			fmt.Fprintf(&b, "\n<!-- downmark: page %d includes OCR text -->\n\nink %d\n", p, p)
		}
		return b.String()
	}
	v1240 := map[string]string{
		"whole.pdf": provenanceLine("0.10.0") + "\n\n" + marks(2, 13),
		"long.pdf":  provenanceLine("0.10.0") + "\n\n" + marks(2, 31),
	}
	for rel, text := range v1240 {
		src := filepath.Join(kbRoot, rel)
		sum, _ := hashFile(src)
		entry := v1240WithStamp(text, stampFor(stat(t, src), sum))
		put(t, CacheFile(cache, rel), []byte(entry))
		v1240[rel] = entry
	}
	x := newX(t, Options{OCR: true, Tools: &Tools{Tesseract: tsvTesseract(t)}})
	s, err := x.Run(context.Background(), PassOptions{KBRoot: kbRoot, CacheRoot: cache})
	if err != nil || s.Reused != 2 || s.Written != 0 {
		t.Fatalf("%+v %v", s, err)
	}
	for rel, entry := range v1240 {
		if got := read(t, CacheFile(cache, rel)); got != entry {
			t.Errorf("%s: the pass changed the entry", rel)
		}
	}
	n, err := NotePages(context.Background(), NoteOptions{KBRoot: kbRoot, CacheRoot: cache})
	if err != nil || n.Partial != 1 || n.Marked != 1 || !n.Complete || len(n.Files) != 1 || n.Files[0].Path != "long.pdf" {
		t.Fatalf("%+v %v", n, err)
	}
	if got := read(t, CacheFile(cache, "whole.pdf")); got != v1240["whole.pdf"] {
		t.Error("the look changed an entry read whole")
	}
	got := read(t, CacheFile(cache, "long.pdf"))
	_, gotBody, _ := strings.Cut(got, "\n")
	_, wantBody, _ := strings.Cut(v1240["long.pdf"], "\n")
	if gotBody != wantBody || IndexText(got) != IndexText(v1240["long.pdf"]) {
		t.Error("the look changed the text of an entry read in part")
	}
	rec, ok := EntryPages(CacheFile(cache, "long.pdf"))
	if !ok || rec.Pages != 41 || len(rec.NotRead) != 1 || rec.NotRead[0] != (pagesread.Span{First: 32, Last: 41, Why: pagesread.PageLimit}) {
		t.Errorf("record %+v", rec)
	}
	if s, _ := x.Run(context.Background(), PassOptions{KBRoot: kbRoot, CacheRoot: cache}); s.Reused != 2 || s.Written != 0 {
		t.Errorf("after the look: %+v", s)
	}
	// A second look reads no entry again and counts the same.
	if n, _ := NotePages(context.Background(), NoteOptions{KBRoot: kbRoot, CacheRoot: cache}); n.Partial != 1 || n.Marked != 0 || n.Unread != 10 {
		t.Errorf("again: %+v", n)
	}
}

// TestRollBackAndForward: v1.240 reads an entry this version wrote as it
// reads its own, stamps it again keeping the record where the provenance
// line carries it, and writes a new one without it; this version then
// gives those their record again at its next look.
func TestRollBackAndForward(t *testing.T) {
	kbRoot, cache := t.TempDir(), t.TempDir()
	rec := pagesread.Record{Pages: 45, NotRead: []pagesread.Span{{First: 31, Last: 45, Why: pagesread.PageLimit}}}
	texts := map[string]string{
		"a.pdf": provenanceLine("0.10.0") + "\n\nHarbour survey\n\n<!-- downmark: page 2 includes OCR text -->\n\nink\n",
		"b.pdf": "Harbour survey\n\n" + OCRHeader + "\nink",
	}
	for rel, text := range texts {
		src := filepath.Join(kbRoot, rel)
		put(t, src, scanned(44))
		prov, body := readerEntry(text)
		if strings.HasPrefix(text, ProvenancePrefix) {
			prov, body = entryParts(text)
		}
		if err := writeEntry(CacheFile(cache, rel), prov, body, src, stat(t, src), rec); err != nil {
			t.Fatal(err)
		}
		entry := read(t, CacheFile(cache, rel))
		// v1.240 reads it.
		head := v1240Head(entry)
		if !strings.Contains(head, "\n") {
			t.Errorf("%s: the first line is past the 256 bytes v1.240 reads", rel)
		}
		stamp, ok := v1240StampFromHead(head)
		if !ok || stamp != EntryStamp(CacheFile(cache, rel)) || len(strings.Fields(stamp)) != 4 {
			t.Errorf("%s: v1.240 reads the stamp %q", rel, stamp)
		}
		if got := v1240WithoutFirstLine(entry); got != withoutFirstLine(entry) || strings.Contains(got, "studio pages") {
			t.Errorf("%s: v1.240 indexes %q", rel, got)
		}
		// v1.240 stamps it again (the file's times moved).
		again := v1240WithStamp(v1240StripStamp(entry), stamp)
		put(t, CacheFile(cache, rel), []byte(again))
		_, kept := EntryPages(CacheFile(cache, rel))
		if want := rel == "a.pdf"; kept != want {
			t.Errorf("%s: record kept through v1.240's restamp: %v", rel, kept)
		}
		if v1240WithoutFirstLine(again) != v1240WithoutFirstLine(entry) {
			t.Errorf("%s: v1.240's restamp changed the text", rel)
		}
		// This version reads the entry as current.
		if ok, _ := Current(CacheFile(cache, rel), src, stat(t, src)); !ok {
			t.Errorf("%s: not current", rel)
		}
	}
	// v1.240 writes a third, of a long scan, without a record.
	src := filepath.Join(kbRoot, "c.pdf")
	put(t, src, scanned(50))
	sum, _ := hashFile(src)
	put(t, CacheFile(cache, "c.pdf"), []byte(v1240WithStamp("Harbour survey\n\n"+OCRHeader+"\nink", stampFor(stat(t, src), sum))))
	// Forward again: the look gives b and c their record.
	time.Sleep(10 * time.Millisecond)
	n, err := NotePages(context.Background(), NoteOptions{KBRoot: kbRoot, CacheRoot: cache})
	if err != nil || n.Partial != 3 || n.Marked != 2 {
		t.Fatalf("%+v %v", n, err)
	}
	for rel, pages := range map[string]int{"a.pdf": 45, "b.pdf": 45, "c.pdf": 51} {
		if r, ok := EntryPages(CacheFile(cache, rel)); !ok || r.Pages != pages || r.NotRead[0].First != 31 {
			t.Errorf("%s: %+v", rel, r)
		}
	}
}

// TestTheLookLeavesWhatItCannotVouchFor: an entry whose source changed
// since, one with no OCR, and a look that is stopped write nothing.
func TestTheLookLeavesWhatItCannotVouchFor(t *testing.T) {
	kbRoot, cache := t.TempDir(), t.TempDir()
	for rel, text := range map[string]string{"changed.pdf": "a\n\n" + OCRHeader + "\nink", "typed.pdf": "typed words"} {
		src := filepath.Join(kbRoot, rel)
		put(t, src, scanned(40))
		if err := writeEntryText(CacheFile(cache, rel), text, src, stat(t, src)); err != nil {
			t.Fatal(err)
		}
	}
	put(t, filepath.Join(kbRoot, "changed.pdf"), scanned(41))
	later := time.Now().Add(2 * time.Second)
	os.Chtimes(filepath.Join(kbRoot, "changed.pdf"), later, later)
	stopped, _ := NotePages(context.Background(), NoteOptions{KBRoot: kbRoot, CacheRoot: cache, Stop: func() bool { return true }})
	if stopped.Complete {
		t.Error("a stopped look is complete")
	}
	if _, err := os.Stat(filepath.Join(cache, notedFile)); err == nil {
		t.Error("a stopped look kept its time")
	}
	n, _ := NotePages(context.Background(), NoteOptions{KBRoot: kbRoot, CacheRoot: cache})
	if n.Partial != 0 || n.Marked != 0 || !n.Complete {
		t.Errorf("%+v", n)
	}
	if n, _ := NotePages(context.Background(), NoteOptions{KBRoot: kbRoot, CacheRoot: filepath.Join(cache, "gone")}); n.Partial != 0 || n.Complete {
		t.Errorf("a cache that is not there: %+v", n)
	}
}
