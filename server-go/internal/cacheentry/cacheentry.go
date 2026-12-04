// Package cacheentry keeps extract cache entries compressed. An entry is
// named as before, <rel>.txt, and its text lives brotli-compressed in
// <rel>.txt.br beside that name, so a reader that knows only the plain name
// sees a miss and extracts again rather than reading compressed bytes as
// text. A plain entry (a cache written before, or by a reader that writes
// plain text) and a gzipped one (<rel>.txt.gz) are still read.
package cacheentry

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"math/bits"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/andybalholm/brotli"
)

// Br and Gz are the suffixes the compressed forms add to an entry's plain
// name; Write writes Br.
const (
	Br = ".br"
	Gz = ".gz"
)

// Forms are the suffixes an entry's files can carry.
var Forms = []string{Br, Gz, ""}

// quality is the brotli level entries are written at.
const quality = 5

var (
	brReaders sync.Pool
	gzReaders sync.Pool
)

// brReader decodes an entry fed to it inSlice bytes at a time. The decoder
// hands back text only when its ring buffer fills or its input runs out,
// and Write sizes the window to the entry, so given the whole file it
// would decode the whole entry before returning the first byte: Head and
// a passage read would pay for all of it.
type brReader struct {
	*brotli.Reader
	in *bufio.Reader
}

const inSlice = 2 << 10

func newBrReader() *brReader {
	return &brReader{brotli.NewReader(nil), bufio.NewReaderSize(nil, 32<<10)}
}

func (r *brReader) reset(src io.Reader) {
	r.in.Reset(src)
	r.Reset(sliced{r.in})
}

type sliced struct{ r *bufio.Reader }

func (s sliced) Read(p []byte) (int, error) {
	return s.r.Read(p[:min(len(p), inSlice)])
}

type entry struct {
	path string
	st   fs.FileInfo
	form string
}

// find is the file holding name's entry: the newer compressed form (Br on
// a tie), unless a plain entry is at least as new. Write leaves no other
// form behind, so a plain entry beside a compressed one was written after
// it, by a reader that writes plain text, even when a coarse clock gives
// both the same time.
func find(name string) (entry, error) {
	var z entry
	for _, s := range []string{Br, Gz} {
		if st, err := os.Stat(name + s); err == nil && (z.st == nil || st.ModTime().After(z.st.ModTime())) {
			z = entry{name + s, st, s}
		}
	}
	pst, perr := os.Stat(name)
	switch {
	case z.st != nil && (perr != nil || z.st.ModTime().After(pst.ModTime())):
		return z, nil
	case perr == nil:
		return entry{name, pst, ""}, nil
	}
	return entry{}, perr
}

// open is a reader of e's text and the function that ends it.
func open(e entry) (io.Reader, func(), error) {
	f, err := os.Open(e.path)
	if err != nil {
		return nil, nil, err
	}
	switch e.form {
	case Br:
		r, _ := brReaders.Get().(*brReader)
		if r == nil {
			r = newBrReader()
		}
		r.reset(f)
		return r, func() { r.in.Reset(nil); r.Reset(nil); brReaders.Put(r); f.Close() }, nil
	case Gz:
		r, _ := gzReaders.Get().(*gzip.Reader)
		if r == nil {
			r, err = gzip.NewReader(f)
		} else {
			err = r.Reset(f)
		}
		if err != nil {
			f.Close()
			return nil, nil, err
		}
		return r, func() { gzReaders.Put(r); f.Close() }, nil
	}
	return f, func() { f.Close() }, nil
}

func read(e entry) ([]byte, error) {
	if e.form == "" {
		return os.ReadFile(e.path)
	}
	r, done, err := open(e)
	if err != nil {
		return nil, err
	}
	defer done()
	return io.ReadAll(r)
}

// Read is name's entry, its text as written.
func Read(name string) ([]byte, error) {
	e, err := find(name)
	if err != nil {
		return nil, err
	}
	return read(e)
}

// Head is up to n bytes from the start of name's entry.
func Head(name string, n int) ([]byte, error) {
	e, err := find(name)
	if err != nil {
		return nil, err
	}
	r, done, err := open(e)
	if err != nil {
		return nil, err
	}
	defer done()
	b := make([]byte, n)
	k, err := io.ReadFull(r, b)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return b[:k], nil
}

// Stat is name's entry's modification time; the size of its text, as a
// plain entry's file size was, except that a brotli entry's, which brotli
// does not record, is counted by decoding at most atMost bytes (0 when
// only the time is wanted); and whether the entry is in the form Write
// writes.
func Stat(name string, atMost int64) (mtime time.Time, size int64, current bool, err error) {
	e, err := find(name)
	if err != nil {
		return time.Time{}, 0, false, err
	}
	mtime = e.st.ModTime()
	switch e.form {
	case "":
		return mtime, e.st.Size(), false, nil
	case Gz:
		size, err = gzSize(e)
		return mtime, size, false, err
	}
	if atMost <= 0 {
		return mtime, 0, true, nil
	}
	r, done, err := open(e)
	if err != nil {
		return time.Time{}, 0, false, err
	}
	defer done()
	size, err = io.Copy(io.Discard, io.LimitReader(r, atMost))
	return mtime, size, true, err
}

// gzSize is a gzipped entry's text size, from its trailer.
func gzSize(e entry) (int64, error) {
	if e.st.Size() < 18 {
		return 0, nil
	}
	f, err := os.Open(e.path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	var t [4]byte
	if _, err := f.ReadAt(t[:], e.st.Size()-4); err != nil {
		return 0, err
	}
	return int64(binary.LittleEndian.Uint32(t[:])), nil
}

// Name is the entry a file of the cache belongs to: file without the
// suffix of a compressed form.
func Name(file string) string {
	for _, s := range []string{Br, Gz} {
		if strings.HasSuffix(file, s) {
			return strings.TrimSuffix(file, s)
		}
	}
	return file
}

// Exists reports whether name has an entry in any form.
func Exists(name string) bool {
	_, err := find(name)
	return err == nil
}

// Write makes text name's entry, whole or not at all: a temporary file in
// the same directory renamed into place, so a pass stopped part way never
// leaves half an entry that a later pass would take as current. The
// temporary name ends in .tmp, which the server's cache prune sweeps when
// a killed pass leaves one behind. Entries in other forms are removed.
func Write(name, text string) error { return write(name, text, time.Time{}) }

// write is Write, the entry given mtime (unless zero) before it is in
// place.
func write(name, text string, mtime time.Time) error {
	var buf bytes.Buffer
	w := brotli.NewWriterOptions(&buf, brotli.WriterOptions{Quality: quality, LGWin: window(len(text))})
	_, err := io.WriteString(w, text)
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err := writeFile(name+Br, buf.Bytes(), mtime); err != nil {
		return err
	}
	for _, s := range []string{Gz, ""} {
		if err := os.Remove(name + s); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// window is the smallest brotli window that holds n bytes, so a reader's
// ring buffer is the entry's size rather than brotli's default 4 MB.
func window(n int) int {
	return min(max(bits.Len(uint(n+16)), 10), 24)
}

func writeFile(file string, b []byte, mtime time.Time) error {
	// The cache mirrors the source's names and holds the text of every
	// file read, so its folders are the builder's alone (as enrich.py's
	// private_dir makes them), whoever else can reach the index.
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	if d, err := os.Stat(filepath.Dir(file)); err == nil && d.Mode().Perm()&0o077 != 0 {
		os.Chmod(filepath.Dir(file), 0o700)
	}
	tmp, err := os.CreateTemp(filepath.Dir(file), filepath.Base(file)+".*.tmp")
	if err != nil {
		return err
	}
	tname := tmp.Name()
	_, werr := tmp.Write(b)
	werr = errors.Join(werr, tmp.Close())
	if werr == nil && !mtime.IsZero() {
		werr = os.Chtimes(tname, mtime, mtime)
	}
	if werr == nil {
		werr = os.Rename(tname, file)
	}
	if werr != nil {
		os.Remove(tname)
	}
	return werr
}

// Compress rewrites name's entry in the form Write writes where it is in
// another, keeping its modification time, which is what says the entry is
// current. The time is the file's it reads, not the name's a moment
// before, and is set before the entry is in place, so an entry an
// extraction writes meanwhile keeps its own time.
func Compress(name string) error {
	e, err := find(name)
	if err != nil || e.form == Br {
		return err
	}
	text, mtime, err := readTimed(e)
	if err != nil {
		return err
	}
	return write(name, string(text), mtime)
}

// readTimed is e's text and the time of the file it was read from, which
// is closed before it returns: Windows removes no file that is open.
func readTimed(e entry) ([]byte, time.Time, error) {
	f, err := os.Open(e.path)
	if err != nil {
		return nil, time.Time{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, time.Time{}, err
	}
	var r io.Reader = f
	if e.form == Gz {
		if r, err = gzip.NewReader(f); err != nil {
			return nil, time.Time{}, err
		}
	}
	text, err := io.ReadAll(r)
	return text, st.ModTime(), err
}

// Remove removes name's entry in every form.
func Remove(name string) {
	for _, s := range Forms {
		os.Remove(name + s)
	}
}

// Rename moves name's entry in every form that exists.
func Rename(from, to string) {
	for _, s := range Forms {
		if _, err := os.Lstat(from + s); err == nil {
			os.MkdirAll(filepath.Dir(to), 0o700)
			os.Rename(from+s, to+s)
		}
	}
}
