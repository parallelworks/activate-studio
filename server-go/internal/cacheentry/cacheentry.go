// Package cacheentry keeps the text of extract cache entries compressed
// while leaving their stamp line plain. An entry is still <name>.txt and
// still opens with the line that names its source's stats,
//
//	<!-- studio source <size> <mtime> <ctime> <sha256> -->
//
// (after downmark's provenance line where there is one), so whatever only
// asks whether an entry is current reads that line as before and decodes
// nothing. An entry whose text is compressed says so on that line, with the
// encoding and the length of the text it holds,
//
//	<!-- studio source <size> <mtime> <ctime> <sha256> br <length> -->
//
// and what follows the line is that text, brotli-compressed. An entry with
// no encoding is plain text, as every entry written before was, so a cache
// written by an earlier version stays valid. Another encoding later is
// another value of that field; a reader that does not know it treats the
// entry as having no text it can read.
package cacheentry

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"math/bits"
	"os"
	"strconv"
	"strings"

	"github.com/andybalholm/brotli"
)

// StampPrefix opens the stamp line, and StampEnd closes it.
const (
	StampPrefix = "<!-- studio source "
	StampEnd    = " -->"
)

// Br is the encoding of a brotli-compressed entry.
const Br = "br"

// stampFields are the four fields a stamp names its source by; an
// encoded entry's stamp has two more, the encoding and the text's length.
const stampFields = 4

// quality is the brotli level entries are written at: on a 25 MB cache of
// converted documents it kept 37% of the bytes, read back as fast as gzip.
const quality = 5

// minCompress is the shortest text worth compressing: below it the saving
// is a few bytes and every read pays for a decoder.
const minCompress = 256

// maxLine is the longest first line read as a stamp line. A stamp line,
// with downmark's provenance before it, is well under it.
const maxLine = 512

// Encoding is the encoding the first line of an entry names and the
// length of the text it holds, or "" when the entry is plain.
func Encoding(head []byte) (enc string, n int64) {
	line := head
	if i := bytes.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	f, ok := fields(string(line))
	if !ok || len(f) != stampFields+2 {
		return "", 0
	}
	n, err := strconv.ParseInt(f[stampFields+1], 10, 64)
	if err != nil || n < 0 {
		return "", 0
	}
	return f[stampFields], n
}

// Size is the size of the plain entry an encoded one stands for, from its
// first line alone, ok false for a plain entry, whose file's size is that.
func Size(head []byte) (int64, bool) {
	enc, n := Encoding(head)
	if enc == "" {
		return 0, false
	}
	nl := bytes.IndexByte(head, '\n')
	return int64(len(plainLine(head[:nl+1]))) + n, true
}

// fields are the fields of the stamp on line, ok false where it has none.
func fields(line string) ([]string, bool) {
	i := strings.Index(line, StampPrefix)
	if i < 0 {
		return nil, false
	}
	rest := line[i+len(StampPrefix):]
	end := strings.Index(rest, StampEnd)
	if end < 0 {
		return nil, false
	}
	return strings.Fields(rest[:end]), true
}

// Compress is what an entry holding text is written as: the text itself
// where it has no stamp line, is short, or does not get smaller; otherwise
// its first line, with the encoding and length added to its stamp, and the
// rest of the text compressed.
func Compress(text string) []byte {
	nl := strings.IndexByte(text, '\n')
	if nl < 0 || nl > maxLine {
		return []byte(text)
	}
	line, body := text[:nl], text[nl+1:]
	f, ok := fields(line)
	if !ok || len(f) != stampFields || len(body) < minCompress {
		return []byte(text)
	}
	var buf bytes.Buffer
	w := brotli.NewWriterOptions(&buf, brotli.WriterOptions{Quality: quality, LGWin: window(len(body))})
	io.WriteString(w, body)
	if w.Close() != nil {
		return []byte(text)
	}
	at := strings.Index(line, StampPrefix) + len(StampPrefix)
	at += strings.Index(line[at:], StampEnd)
	head := line[:at] + " " + Br + " " + strconv.Itoa(len(body)) + line[at:] + "\n"
	if len(head)+buf.Len() >= len(text) {
		return []byte(text)
	}
	return append([]byte(head), buf.Bytes()...)
}

// window is the smallest brotli window that holds n bytes, so a reader's
// ring buffer is the text's size rather than brotli's default 4 MB.
func window(n int) int {
	return min(max(bits.Len(uint(n+16)), 10), 24)
}

// ErrEncoding is the error for an entry in an encoding this version does
// not know.
var ErrEncoding = errors.New("the cache entry is in an encoding this version does not read")

// Decode is an entry's text from what is on disk: as it is for a plain
// entry; for an encoded one, its first line without the encoding and
// length, and the text decompressed, so it is the plain entry it stands
// for, which a writer can write back as it is.
func Decode(b []byte) ([]byte, error) {
	enc, n := Encoding(b[:min(len(b), maxLine+1)])
	switch enc {
	case "":
		return b, nil
	case Br:
	default:
		return nil, ErrEncoding
	}
	nl := bytes.IndexByte(b, '\n')
	out := make([]byte, 0, int64(nl+1)+n)
	out = append(out, plainLine(b[:nl+1])...)
	text, err := io.ReadAll(brotli.NewReader(bytes.NewReader(b[nl+1:])))
	if err != nil {
		return nil, err
	}
	return append(out, text...), nil
}

// Read is the text of the entry in file, decoded.
func Read(file string) ([]byte, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	return Decode(b)
}

// Head is up to n bytes from the start of the entry in file, decoded. Only
// as much of an encoded entry as those bytes need is decoded.
func Head(file string, n int) ([]byte, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 4<<10)
	peek, _ := r.Peek(maxLine + 1)
	enc, _ := Encoding(peek)
	nl := bytes.IndexByte(peek, '\n')
	switch enc {
	case "":
		return readUpTo(r, n)
	case Br:
	default:
		return nil, ErrEncoding
	}
	line := make([]byte, nl+1)
	io.ReadFull(r, line)
	line = plainLine(line)
	if n <= len(line) {
		return line[:n], nil
	}
	text, err := readUpTo(brotli.NewReader(sliced{r}), n-len(line))
	if err != nil {
		return nil, err
	}
	return append(line, text...), nil
}

// plainLine is an encoded entry's first line without the encoding and
// length its stamp ends with.
func plainLine(line []byte) []byte {
	at := bytes.Index(line, []byte(StampPrefix))
	end := at + bytes.Index(line[at:], []byte(StampEnd))
	f := bytes.Fields(line[at+len(StampPrefix) : end])
	stamp := bytes.Join(f[:stampFields], []byte(" "))
	out := append([]byte{}, line[:at+len(StampPrefix)]...)
	out = append(out, stamp...)
	return append(out, line[end:]...)
}

// readUpTo is up to n bytes of r.
func readUpTo(r io.Reader, n int) ([]byte, error) {
	b := make([]byte, n)
	k, err := io.ReadFull(r, b)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return b[:k], nil
}

// sliced feeds the decoder 2 KB at a time. The decoder hands back text only
// when its ring buffer fills or its input runs out, and the window is sized
// to the text, so given the whole file at once it would decode all of it
// before returning the first byte that Head asked for.
type sliced struct{ r io.Reader }

func (s sliced) Read(p []byte) (int, error) { return s.r.Read(p[:min(len(p), 2<<10)]) }
