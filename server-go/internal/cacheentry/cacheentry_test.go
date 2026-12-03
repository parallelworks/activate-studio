package cacheentry

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
	zst, err := os.Stat(name + Br)
	if err != nil || zst.Size() >= int64(len(text))/4 || zst.Mode().Perm() != 0o600 {
		t.Fatalf("brotli entry %v %v", zst, err)
	}
	if b, err := Read(name); err != nil || string(b) != text {
		t.Fatalf("read back %d bytes, %v", len(b), err)
	}
	if mtime, size, current, err := Stat(name, 1<<20); err != nil || size != int64(len(text)) || !mtime.Equal(zst.ModTime()) || !current {
		t.Fatalf("stat %v %d %v %v", mtime, size, current, err)
	}
	// Brotli records no size, so a brotli entry's is counted only as far
	// as the caller asks.
	if _, size, _, _ := Stat(name, 300); size != 300 {
		t.Fatalf("stat up to 300: %d", size)
	}
	if mtime, size, current, err := Stat(name, 0); err != nil || size != 0 || !mtime.Equal(zst.ModTime()) || !current {
		t.Fatalf("stat for the time only: %v %d %v %v", mtime, size, current, err)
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
	if m, size, current, _ := Stat(plain, 0); size != 12 || !m.Equal(old) || current {
		t.Fatalf("plain stat %v %d %v", m, size, current)
	}
	if err := Compress(plain); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(plain); err == nil {
		t.Fatal("the plain entry stayed beside its compressed form")
	}
	if b, _ := Read(plain); string(b) != "plain text\r\n" {
		t.Fatalf("compressed entry %q", b)
	}
	if m, size, current, _ := Stat(plain, 1<<20); size != 12 || !m.Equal(old) || !current {
		t.Fatalf("compressing changed the entry's time or size: %v %d %v", m, size, current)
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
		t.Fatalf("a plain entry as old as the compressed one: %q", b)
	}
	os.Chtimes(plain, old.Add(-time.Hour), old.Add(-time.Hour))
	if b, _ := Read(plain); string(b) != "plain text\r\n" {
		t.Fatalf("an older plain entry: %q", b)
	}

	// A gzipped entry, as an earlier build wrote it, reads as it is, takes
	// its size from its trailer, and is rewritten as brotli with its time
	// kept; a compressed form newer than the other wins.
	zipped := filepath.Join(dir, "d.pdf.txt")
	var zb bytes.Buffer
	zw := gzip.NewWriter(&zb)
	zw.Write([]byte("gzipped text"))
	zw.Close()
	os.WriteFile(zipped+Gz, zb.Bytes(), 0o644)
	os.Chtimes(zipped+Gz, old, old)
	if b, err := Read(zipped); err != nil || string(b) != "gzipped text" {
		t.Fatalf("gzipped entry %q %v", b, err)
	}
	if h, err := Head(zipped, 7); err != nil || string(h) != "gzipped" {
		t.Fatalf("gzipped head %q %v", h, err)
	}
	if m, size, current, _ := Stat(zipped, 0); size != 12 || !m.Equal(old) || current {
		t.Fatalf("gzipped stat %v %d %v", m, size, current)
	}
	if err := Compress(zipped); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(zipped + Gz); err == nil {
		t.Fatal("the gzipped form stayed beside its brotli form")
	}
	if m, size, current, _ := Stat(zipped, 1<<20); size != 12 || !m.Equal(old) || !current {
		t.Fatalf("rewriting changed the entry's time or size: %v %d %v", m, size, current)
	}
	zb.Reset()
	zw.Reset(&zb)
	zw.Write([]byte("newer gzip"))
	zw.Close()
	os.WriteFile(zipped+Gz, zb.Bytes(), 0o644)
	if b, _ := Read(zipped); string(b) != "newer gzip" {
		t.Fatalf("a newer gzipped form: %q", b)
	}
	os.Remove(zipped + Gz)

	// A corrupt entry fails to read, and the readers it used still read
	// the next entry; a large entry reads whole between small ones.
	bad := filepath.Join(dir, "e.pdf.txt")
	os.WriteFile(bad+Br, []byte("not brotli at all, not at all"), 0o644)
	if _, err := Read(bad); err == nil {
		t.Fatal("read a corrupt entry")
	}
	big := filepath.Join(dir, "f.pdf.txt")
	large := strings.Repeat("A long document, line after line, 0123456789.\n", 32000)
	if err := Write(big, large); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{name, big, plain, big, zipped} {
		b, err := Read(n)
		if err != nil {
			t.Fatalf("%s after a corrupt entry: %v", filepath.Base(n), err)
		}
		if n == big && string(b) != large {
			t.Fatalf("large entry: %d bytes of %d", len(b), len(large))
		}
	}
	os.Remove(bad + Br)

	// An empty entry (an image with no text) has no size.
	empty := filepath.Join(dir, "c.png.txt")
	if err := Write(empty, ""); err != nil {
		t.Fatal(err)
	}
	if _, size, _, err := Stat(empty, 1<<20); err != nil || size != 0 {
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
	if _, err := os.Stat(to + Br); err != nil {
		t.Fatal("the compressed form was not moved")
	}
	Remove(to)
	if Exists(to) {
		t.Fatal("an entry stayed after Remove")
	}
	if _, err := Read(to); err == nil {
		t.Fatal("read a removed entry")
	}
	if _, _, _, err := Stat(to, 0); err == nil {
		t.Fatal("stat a removed entry")
	}
	left, _ := filepath.Glob(filepath.Join(dir, "*", "*.tmp"))
	if more, _ := filepath.Glob(filepath.Join(dir, "*.tmp")); len(left)+len(more) != 0 {
		t.Fatalf("temporary files left: %v %v", left, more)
	}
}

func TestHeadDecodesOnlyTheStart(t *testing.T) {
	var b strings.Builder
	rng := rand.New(rand.NewPCG(1, 2))
	for b.Len() < 400_000 {
		fmt.Fprintf(&b, "w%d ", rng.IntN(50_000))
	}
	text := b.String()
	name := filepath.Join(t.TempDir(), "big.pdf.txt")
	if err := Write(name, text); err != nil {
		t.Fatal(err)
	}
	if h, err := Head(name, 1000); err != nil || string(h) != text[:1000] {
		t.Fatalf("head %q %v", h, err)
	}
	// The decoder returns text only when its input runs out or its ring
	// buffer, as big as the entry, fills: handed the whole file it would
	// decode all of it before the first byte.
	z, err := os.ReadFile(name + Br)
	if err != nil {
		t.Fatal(err)
	}
	src := bytes.NewReader(z)
	r := newBrReader()
	r.reset(src)
	if _, err := io.ReadFull(r, make([]byte, 1000)); err != nil {
		t.Fatal(err)
	}
	if used := len(z) - src.Len() - r.in.Buffered(); used > 2*inSlice {
		t.Fatalf("decoded %d of %d bytes for 1000 of text", used, len(z))
	}
}

// An extraction that writes an entry while the prune's Compress rewrites
// the old one keeps its own time: the new entry with the old one's would
// read as older than its source and be extracted again. The two race, so
// they are started together many times, the extraction a little later
// each time.
func TestCompressLeavesANewEntryItsTime(t *testing.T) {
	name := filepath.Join(t.TempDir(), "a.pdf.txt")
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	for i := range 3000 {
		Remove(name)
		if err := os.WriteFile(name, []byte("the old text"), 0o600); err != nil {
			t.Fatal(err)
		}
		os.Chtimes(name, old, old)
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Go(func() {
			<-start
			Compress(name)
		})
		wg.Go(func() {
			<-start
			for t0, lag := time.Now(), time.Duration(i%60)*time.Microsecond; time.Since(t0) < lag; {
			}
			if err := Write(name, "the new text"); err != nil {
				t.Error(err)
			}
		})
		close(start)
		wg.Wait()
		text, err := Read(name)
		m, _, _, serr := Stat(name, 0)
		if err != nil || serr != nil {
			t.Fatalf("round %d: %v %v", i, err, serr)
		}
		if string(text) == "the new text" && m.Equal(old) {
			t.Fatalf("round %d: the extraction's entry has the old entry's time", i)
		}
	}
}

// The same with the plain entry the Node server and enrich.py write (a
// temporary file renamed into place): Compress takes the time of the file
// it reads, so new text never goes out with the old entry's time.
func TestCompressGivesAPlainEntrysTextItsOwnTime(t *testing.T) {
	name := filepath.Join(t.TempDir(), "a.docx.txt")
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	for i := range 3000 {
		Remove(name)
		if err := os.WriteFile(name, []byte("the old text"), 0o600); err != nil {
			t.Fatal(err)
		}
		os.Chtimes(name, old, old)
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Go(func() {
			<-start
			Compress(name)
		})
		wg.Go(func() {
			<-start
			for t0, lag := time.Now(), time.Duration(i%60)*time.Microsecond; time.Since(t0) < lag; {
			}
			tmp := name + ".1.tmp"
			if err := os.WriteFile(tmp, []byte("the new text"), 0o600); err != nil {
				t.Error(err)
			}
			if err := os.Rename(tmp, name); err != nil {
				t.Error(err)
			}
		})
		close(start)
		wg.Wait()
		text, err := Read(name)
		m, _, _, serr := Stat(name, 0)
		if err != nil || serr != nil {
			t.Fatalf("round %d: %v %v", i, err, serr)
		}
		if string(text) == "the new text" && m.Equal(old) {
			t.Fatalf("round %d: the new text has the old entry's time", i)
		}
	}
}
