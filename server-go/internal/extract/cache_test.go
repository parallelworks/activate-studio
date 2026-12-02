package extract

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/parallelworks/activate-studio/server-go/internal/kb"
)

func mailOf(body string) []byte {
	return []byte("From: a@example.org\r\nSubject: memo\r\nContent-Type: text/plain\r\n\r\n" + body + "\r\n")
}

// A document replaced by a copy that keeps an older mtime (cp -p, rsync
// -a, a restore) is read again, not kept as the text of the one it
// replaced.
func TestAnOlderCopyOverADocumentIsReadAgain(t *testing.T) {
	kb, cache := t.TempDir(), t.TempDir()
	src := filepath.Join(kb, "memo.eml")
	put(t, src, mailOf("the first draft names the aardvark"))
	x := newX(t, Options{})
	if r := x.Update(context.Background(), src, "memo.eml", cache); r.Action != Written {
		t.Fatalf("first pass: %+v", r)
	}
	put(t, src, mailOf("the final version names the pangolin"))
	hourAgo := time.Now().Add(-time.Hour)
	os.Chtimes(src, hourAgo, hourAgo)
	if r := x.Update(context.Background(), src, "memo.eml", cache); r.Action != Written {
		t.Fatalf("second pass: %+v", r)
	}
	if got := read(t, CacheFile(cache, "memo.eml")); !strings.Contains(got, "pangolin") {
		t.Fatalf("the entry holds %q", got)
	}
	if r := x.Update(context.Background(), src, "memo.eml", cache); r.Action != Reused {
		t.Fatalf("third pass: %+v", r)
	}
}

// A document saved again in a form no reader here takes (a Word file with
// a password is an OLE container, not a zip) loses the entry of its
// earlier version: nothing goes on showing the text of a version that is
// gone.
func TestAnUnreadableNewVersionDropsTheEarlierText(t *testing.T) {
	kb, cache := t.TempDir(), t.TempDir()
	src := filepath.Join(kb, "budget.docx")
	put(t, src, docx(t, "the salary of the okapi keeper"))
	var logged []string
	x := newX(t, Options{Log: func(s string) { logged = append(logged, s) }})
	if r := x.Update(context.Background(), src, "budget.docx", cache); r.Action != Written {
		t.Fatalf("first pass: %+v", r)
	}
	put(t, src, append([]byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}, make([]byte, 4096)...))
	if r := x.Update(context.Background(), src, "budget.docx", cache); r.Action != Failed {
		t.Fatalf("second pass: %+v", r)
	}
	for _, f := range []string{CacheFile(cache, "budget.docx"), CacheFile(cache, "budget.docx") + ".src"} {
		if _, err := os.Stat(f); err == nil {
			t.Errorf("%s is left", filepath.Base(f))
		}
	}
	if !strings.Contains(strings.Join(logged, "\n"), "budget.docx: could not be read") {
		t.Errorf("the log does not name it: %q", logged)
	}
}

// A document whose name is as long as a folder takes (255 bytes on APFS
// and ext4) gets an entry and its stamp, each a name that fits, which the
// viewer reads and the next pass reuses.
func TestADocumentWithALongNameIsCached(t *testing.T) {
	dir, cache := t.TempDir(), t.TempDir()
	x := newX(t, Options{})
	for _, name := range []string{
		strings.Repeat("n", 236) + ".eml",
		strings.Repeat("n", 251) + ".eml",
		"n" + strings.Repeat("é", 125) + ".eml",
	} {
		src := filepath.Join(dir, name)
		put(t, src, mailOf("the minutes name the tapir"))
		if r := x.Update(context.Background(), src, name, cache); r.Action != Written {
			t.Fatalf("a document with a %d-byte name: %s, %v", len(name), r.Action, r.Err)
		}
		entry := CacheFile(cache, name)
		if got := read(t, entry); !strings.Contains(got, "tapir") {
			t.Errorf("the entry of a %d-byte name holds %q", len(name), got)
		}
		if got, _, _, ok := kb.CachedText(name, cache); !ok || !strings.Contains(got, "tapir") {
			t.Errorf("the viewer reads the entry of a %d-byte name as %q", len(name), got)
		}
		stamp := filepath.Base(kb.ExtractStamp(entry))
		if _, err := os.Stat(kb.ExtractStamp(entry)); err != nil || len(stamp) > 255 || !utf8.ValidString(stamp) {
			t.Errorf("the stamp of a %d-byte name: %q (%d bytes), %v", len(name), stamp, len(stamp), err)
		}
		if r := x.Update(context.Background(), src, name, cache); r.Action != Reused {
			t.Errorf("a document with a %d-byte name is read again: %s, %v", len(name), r.Action, r.Err)
		}
	}
}
