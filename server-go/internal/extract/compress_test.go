package extract

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/cacheentry"
)

// firstLine is the first line of the entry file as it is on disk.
func firstLine(t *testing.T, file string) string {
	t.Helper()
	b := read(t, file)
	return b[:max(strings.IndexByte(b, '\n'), 0)]
}

// A document's entry is written with its stamp line plain and its text
// compressed, is read back as the text, and stays current: a second pass
// reuses it, and a pass that finds the times moved but the content the
// same restamps it, still compressed.
func TestADocumentsEntryIsCompressedAndStaysCurrent(t *testing.T) {
	kb, cache := t.TempDir(), t.TempDir()
	src := filepath.Join(kb, "minutes.docx")
	para := strings.Repeat("The board agreed the okapi keeper's budget for the coming year. ", 40)
	put(t, src, docx(t, para, para))
	x := newX(t, Options{})
	if r := x.Update(context.Background(), src, "minutes.docx", cache); r.Action != Written {
		t.Fatalf("first pass: %+v", r)
	}
	entry := CacheFile(cache, "minutes.docx")
	if line := firstLine(t, entry); !strings.Contains(line, " br ") {
		t.Fatalf("not compressed: %q", line)
	}
	text, err := ReadEntry(entry)
	if err != nil || !strings.Contains(IndexText(text), "okapi keeper's budget") || strings.Contains(text, " br ") {
		t.Fatalf("read back %q (%v)", text[:min(len(text), 120)], err)
	}
	if st, _ := os.Stat(entry); st.Size() >= int64(len(text))/4 {
		t.Errorf("%d bytes on disk for %d of text", st.Size(), len(text))
	}
	if n := entrySize(entry, 1); n != int64(len(text)) {
		t.Errorf("entrySize %d, want %d", n, len(text))
	}
	before := read(t, entry)
	if r := x.Update(context.Background(), src, "minutes.docx", cache); r.Action != Reused || read(t, entry) != before {
		t.Fatalf("second pass: %+v", r)
	}
	laterOnDisk(t, entry)
	now := time.Now()
	os.Chtimes(src, now, now)
	if r := x.Update(context.Background(), src, "minutes.docx", cache); r.Action != Reused {
		t.Fatalf("after a touch: %+v", r)
	}
	if line := firstLine(t, entry); !strings.Contains(line, " br ") || line == before[:strings.IndexByte(before, '\n')] {
		t.Errorf("restamped as %q", line)
	}
	if again, _ := ReadEntry(entry); IndexText(again) != IndexText(text) {
		t.Error("the restamped entry reads as other text")
	}
}

// An entry written before compression is compressed in place by the
// tidy, keeping its modification time, so it is just as current as it was
// and reads as the same text. An entry with no stamp is left as it is.
func TestAnEarlierPlainEntryIsCompressedInPlace(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "report.pdf")
	put(t, src, []byte("a report"))
	st, _ := os.Stat(src)
	stamp, ok := stampOf(src, st)
	if !ok {
		t.Fatal("no stamp")
	}
	text := withStamp(strings.Repeat("Page one of the annual report on the tapir enclosure.\n", 60), stamp)
	entry := filepath.Join(dir, "cache", "report.pdf.txt")
	put(t, entry, []byte(text))
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	os.Chtimes(entry, old, old)
	CompressEntry(entry)
	if line := firstLine(t, entry); !strings.Contains(line, " br ") {
		t.Fatalf("not compressed: %q", line)
	}
	if got, err := ReadEntry(entry); err != nil || got != text {
		t.Fatalf("reads as other text (%v)", err)
	}
	if est, _ := os.Stat(entry); !est.ModTime().Equal(old) {
		t.Errorf("mtime %v, want %v", est.ModTime(), old)
	}
	if enc, _ := cacheentry.Encoding([]byte(read(t, entry))); enc != cacheentry.Br {
		t.Errorf("encoding %q", enc)
	}

	plain := filepath.Join(dir, "cache", "old.pdf.txt")
	body := strings.Repeat("no stamp on this one\n", 60)
	put(t, plain, []byte(body))
	CompressEntry(plain)
	if read(t, plain) != body {
		t.Error("an entry with no stamp was rewritten")
	}
}
