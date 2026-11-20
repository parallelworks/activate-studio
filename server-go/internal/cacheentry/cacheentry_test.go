package cacheentry

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEntries(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "sub", "a.pdf.txt")
	text := "<!-- extracted by downmark 0.10.0 -->\n\n" + strings.Repeat("Passages of a paper, ünïcödé. ", 400)

	if Exists(name) {
		t.Fatal("an entry before one was written")
	}
	if err := Write(name, text); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(name); err == nil {
		t.Fatal("the plain name was written")
	}
	zst, err := os.Stat(name + Gz)
	if err != nil || zst.Size() >= int64(len(text))/4 || zst.Mode().Perm() != 0o600 { // CreateTemp makes it 0600, as enrich.py writes plain entries
		t.Fatalf("gzipped entry %v %v", zst, err)
	}
	if b, err := Read(name); err != nil || string(b) != text {
		t.Fatalf("read back %d bytes, %v", len(b), err)
	}
	if mtime, size, zipped, err := Stat(name); err != nil || size != int64(len(text)) || !mtime.Equal(zst.ModTime()) || !zipped {
		t.Fatalf("stat %v %d %v %v", mtime, size, zipped, err)
	}
	if h, err := Head(name, 200); err != nil || string(h) != text[:200] {
		t.Fatalf("head %q %v", h, err)
	}
	if h, err := Head(name, 1<<20); err != nil || string(h) != text {
		t.Fatalf("whole head: %d bytes, %v", len(h), err)
	}

	// A plain entry, from a cache written before or by a reader that
	// writes plain text, reads as it is, and the newer of two forms wins.
	plain := filepath.Join(dir, "b.docx.txt")
	os.WriteFile(plain, []byte("plain text\r\n"), 0o644)
	old := time.Now().Add(-48 * time.Hour).Truncate(time.Second)
	os.Chtimes(plain, old, old)
	if b, _ := Read(plain); string(b) != "plain text\r\n" {
		t.Fatalf("plain entry %q", b)
	}
	if m, size, zipped, _ := Stat(plain); size != 12 || !m.Equal(old) || zipped {
		t.Fatalf("plain stat %v %d %v", m, size, zipped)
	}
	if err := Compress(plain); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(plain); err == nil {
		t.Fatal("the plain entry stayed beside its gzipped form")
	}
	if b, _ := Read(plain); string(b) != "plain text\r\n" {
		t.Fatalf("compressed entry %q", b)
	}
	if m, size, zipped, _ := Stat(plain); size != 12 || !m.Equal(old) || !zipped {
		t.Fatalf("compressing changed the entry's time or size: %v %d %v", m, size, zipped)
	}
	if err := Compress(plain); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(plain, []byte("newer plain"), 0o644)
	if b, _ := Read(plain); string(b) != "newer plain" {
		t.Fatalf("a newer plain entry: %q", b)
	}
	os.Chtimes(plain, old, old)
	if b, _ := Read(plain); string(b) != "newer plain" {
		t.Fatalf("a plain entry as old as the gzipped one: %q", b)
	}
	os.Chtimes(plain, old.Add(-time.Hour), old.Add(-time.Hour))
	if b, _ := Read(plain); string(b) != "plain text\r\n" {
		t.Fatalf("an older plain entry: %q", b)
	}

	// An empty entry (an image with no text) has no size.
	empty := filepath.Join(dir, "c.png.txt")
	if err := Write(empty, ""); err != nil {
		t.Fatal(err)
	}
	if _, size, _, err := Stat(empty); err != nil || size != 0 {
		t.Fatalf("empty entry: %d %v", size, err)
	}
	if b, err := Read(empty); err != nil || len(b) != 0 {
		t.Fatalf("empty entry read %q %v", b, err)
	}

	to := filepath.Join(dir, "moved", "b.docx.txt")
	os.WriteFile(plain, []byte("both"), 0o644)
	Rename(plain, to)
	if Exists(plain) {
		t.Fatal("an entry stayed behind its move")
	}
	if _, err := os.Stat(to); err != nil {
		t.Fatal("the plain form was not moved")
	}
	if _, err := os.Stat(to + Gz); err != nil {
		t.Fatal("the gzipped form was not moved")
	}
	Remove(to)
	if Exists(to) {
		t.Fatal("an entry stayed after Remove")
	}
	if _, err := Read(to); err == nil {
		t.Fatal("read a removed entry")
	}
	if _, _, _, err := Stat(to); err == nil {
		t.Fatal("stat a removed entry")
	}
	left, _ := filepath.Glob(filepath.Join(dir, "*", "*.tmp"))
	if more, _ := filepath.Glob(filepath.Join(dir, "*.tmp")); len(left)+len(more) != 0 {
		t.Fatalf("temporary files left: %v %v", left, more)
	}
}
