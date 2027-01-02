//go:build unix

package extract

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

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
