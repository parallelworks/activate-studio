// Package cacheentry keeps extract cache entries gzipped. An entry is named
// as before, <rel>.txt, and its text lives in <rel>.txt.gz beside that name,
// so a reader that knows only the plain name sees a miss and extracts again
// rather than reading compressed bytes as text. A plain entry, from a cache
// written before or by a reader that writes plain text, is still read.
package cacheentry

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Gz is the suffix the gzipped form adds to an entry's plain name.
const Gz = ".gz"

var writers = sync.Pool{New: func() any { w, _ := gzip.NewWriterLevel(io.Discard, gzip.DefaultCompression); return w }}

// find is the file holding name's entry: the plain one, unless only the
// gzipped one exists or it is newer. Write leaves no plain entry behind, so
// one beside a gzipped entry was written after it, by a reader that writes
// plain text, even when a coarse clock gives both the same time.
func find(name string) (path string, st fs.FileInfo, zipped bool, err error) {
	zst, zerr := os.Stat(name + Gz)
	pst, perr := os.Stat(name)
	switch {
	case zerr == nil && (perr != nil || zst.ModTime().After(pst.ModTime())):
		return name + Gz, zst, true, nil
	case perr == nil:
		return name, pst, false, nil
	}
	return "", nil, false, perr
}

// Read is name's entry, its text as written.
func Read(name string) ([]byte, error) {
	path, _, zipped, err := find(name)
	if err != nil {
		return nil, err
	}
	if !zipped {
		return os.ReadFile(path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	return io.ReadAll(r)
}

// Head is up to n bytes from the start of name's entry.
func Head(name string, n int) ([]byte, error) {
	path, _, zipped, err := find(name)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var r io.Reader = f
	if zipped {
		if r, err = gzip.NewReader(f); err != nil {
			return nil, err
		}
	}
	b := make([]byte, n)
	k, err := io.ReadFull(r, b)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return b[:k], nil
}

// Stat is name's entry's modification time, the size of its text, as a
// plain entry's file size was (a gzipped entry's from its trailer), and
// whether it is gzipped.
func Stat(name string) (mtime time.Time, size int64, zipped bool, err error) {
	path, st, zipped, err := find(name)
	if err != nil {
		return time.Time{}, 0, false, err
	}
	if !zipped {
		return st.ModTime(), st.Size(), false, nil
	}
	if st.Size() < 18 {
		return st.ModTime(), 0, true, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return time.Time{}, 0, false, err
	}
	defer f.Close()
	var t [4]byte
	if _, err := f.ReadAt(t[:], st.Size()-4); err != nil {
		return time.Time{}, 0, false, err
	}
	return st.ModTime(), int64(binary.LittleEndian.Uint32(t[:])), true, nil
}

// Exists reports whether name has an entry in either form.
func Exists(name string) bool {
	_, _, _, err := find(name)
	return err == nil
}

// Write makes text name's entry, whole or not at all: a temporary file in
// the same directory renamed into place, so a pass stopped part way never
// leaves half an entry that a later pass would take as current. The
// temporary name ends in .tmp, which the server's cache prune sweeps when
// a killed pass leaves one behind. A plain entry it replaces is removed.
func Write(name, text string) error {
	var buf bytes.Buffer
	w := writers.Get().(*gzip.Writer)
	w.Reset(&buf)
	_, err := io.WriteString(w, text)
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	writers.Put(w)
	if err != nil {
		return err
	}
	if err := writeFile(name+Gz, buf.Bytes()); err != nil {
		return err
	}
	if err := os.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func writeFile(file string, b []byte) error {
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
	if werr == nil {
		werr = os.Rename(tname, file)
	}
	if werr != nil {
		os.Remove(tname)
	}
	return werr
}

// Compress gzips name's entry where it is still a plain file, keeping its
// modification time, which is what says the entry is current.
func Compress(name string) error {
	path, st, zipped, err := find(name)
	if err != nil || zipped {
		return err
	}
	text, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := Write(name, string(text)); err != nil {
		return err
	}
	return os.Chtimes(name+Gz, st.ModTime(), st.ModTime())
}

// Remove removes name's entry in both forms.
func Remove(name string) {
	os.Remove(name + Gz)
	os.Remove(name)
}

// Rename moves name's entry in both forms, where they exist.
func Rename(from, to string) {
	for _, s := range []string{Gz, ""} {
		if _, err := os.Lstat(from + s); err == nil {
			os.MkdirAll(filepath.Dir(to), 0o700)
			os.Rename(from+s, to+s)
		}
	}
}
