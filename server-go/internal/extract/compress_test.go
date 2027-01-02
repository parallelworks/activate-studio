package extract

import (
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
