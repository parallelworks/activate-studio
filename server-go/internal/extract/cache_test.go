package extract

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
