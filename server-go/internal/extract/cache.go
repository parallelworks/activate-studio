package extract

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/extract/ocrmark"
	"github.com/parallelworks/activate-studio/server-go/internal/extract/pagesread"
	"github.com/parallelworks/activate-studio/server-go/internal/extract/pytext"
	"github.com/parallelworks/activate-studio/server-go/internal/fsctime"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// The extract cache holds one entry per document, <cache>/<rel>.txt, the
// text of <kb>/<rel> (a name too long for that is cut short with a hash,
// kb.ExtractName). An entry records what its source was when it was
// read, on the line
//
//	<!-- studio source <size> <mtime> <ctime> <sha256> -->
//
// after downmark's provenance line where the entry has one (so the readers
// that skip that line skip the stamp too), or on a line of its own before
// plain text. The three stats are the source's size, modification time and
// change time in nanoseconds, the ctime 0 where the system gives none; the
// SHA-256 is of its content, "-" where none holds (the source changed while
// it was read, and such a stamp matches no content).
//
// An entry is current while its source keeps those three stats: no read. A
// source whose size changed is read again. One of the same size whose times
// moved (a label, a share, a chmod, a save with no change, or a copy that
// kept the old times: cp -p, scp -p, touch -r) is hashed, and only a
// different content is read again. An entry from before the stamp (v1.231 and
// earlier), or one whose stamp has only a size and mtime (the stamp change on
// studio/bugfixes), is current with no read while it is newer than its
// source's last change, ctime included, and read again when not. Nothing in
// such an entry says what it was read from, so a chmod, a label or a rename
// since costs one read: stamping it with the hash of what the source holds
// now would vouch for the text of a file that a copy has replaced.
//
// An entry downmark wrote names it on its first line,
//
//	<!-- extracted by downmark 0.10.0 -->
//
// followed by a blank line and the Markdown; a PDF converted without OCR
// says "0.10.0 (no OCR)". Entries from the other readers are plain text
// with no such line. This is the format preextract.ts and enrich.py
// write and read, kept as is so that a cache either of them wrote stays
// valid.

// ProvenancePrefix opens the first line of an entry downmark wrote.
const ProvenancePrefix = "<!-- extracted by downmark "

const (
	provenanceEnd = " -->"
	noOCR         = " (no OCR)"
)

func provenanceLine(ver string) string {
	return ProvenancePrefix + ver + provenanceEnd
}

// EntryVersion is the downmark version that wrote a cache entry, from its
// first 200 bytes as preextract.ts reads it, or "" for an entry another
// reader wrote (or no entry).
func EntryVersion(file string) string {
	f, err := os.Open(file)
	if err != nil {
		return ""
	}
	defer f.Close()
	buf := make([]byte, 200)
	n, _ := f.Read(buf)
	head := buf[:n]
	if !bytes.HasPrefix(head, []byte(ProvenancePrefix)) {
		return ""
	}
	end := bytes.Index(head, []byte(provenanceEnd))
	if end < 0 {
		return ""
	}
	return string(head[len(ProvenancePrefix):end])
}

// ReadEntry is a cache entry's text. Entries enrich.py wrote on Windows
// have "\r\n" line ends (Python's text mode); they read as "\n", as
// Python reads them back, so an existing cache stays valid. Go writes
// "\n" everywhere.
func ReadEntry(file string) (string, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	return pytext.Newlines(pytext.Decode(b)), nil
}

// IndexText is a cache entry's text as it is indexed: without the
// provenance line and a stamp line of its own, so neither is searched nor
// shown in a snippet (enrich.py's index_text), and without downmark's marks
// on the pages its OCR read. "\r\n" counts as "\n".
func IndexText(text string) string {
	return ocrmark.Strip(withoutFirstLine(text))
}

// withoutFirstLine is text without the provenance line or the stamp line
// that opens it.
func withoutFirstLine(text string) string {
	text = pytext.Newlines(text)
	if strings.HasPrefix(text, ProvenancePrefix) {
		nl := strings.IndexByte(text, '\n')
		if nl < 0 {
			return ""
		}
		return strings.TrimLeft(text[nl+1:], "\n")
	}
	if strings.HasPrefix(text, kb.StampPrefix) {
		nl := strings.IndexByte(text, '\n')
		if nl < 0 {
			return ""
		}
		return text[nl+1:]
	}
	return text
}

// entryHasText reports whether an entry holds text beyond its first line,
// the stamp's line or the provenance line that carries it.
func entryHasText(file string) bool {
	est, err := os.Stat(file)
	if err != nil {
		return false
	}
	head := readHead(file, 256)
	nl := strings.IndexByte(head, '\n')
	if nl < 0 {
		return false
	}
	size := est.Size() - int64(nl+1)
	if strings.HasPrefix(head, ProvenancePrefix) {
		// IndexText trims the blank line after the provenance line.
		for i := nl + 1; i < len(head) && head[i] == '\n'; i++ {
			size--
		}
	}
	return size > 0
}

// CacheFile is the entry for the KB-relative path rel.
func CacheFile(cacheRoot, rel string) string {
	return filepath.Join(cacheRoot, filepath.FromSlash(kb.ExtractRel(rel)))
}

// writeEntry writes an entry whole or not at all: a temporary file in the
// same directory renamed into place, so a pass stopped part way never
// leaves half an entry that a later pass would take as current. The
// temporary name ends in .tmp, which the server's cache prune sweeps when
// a killed pass leaves one behind, and is short, so the longest name an
// entry has still leaves it room.
//
// An entry is the text of a file that may be private, so it is the
// builder's alone (0600, in folders of 0700) whoever else can reach the
// index: only the account that builds the index reads it back.
//
// prov is downmark's provenance line where downmark wrote the text, ""
// for another reader's text; body is what follows the first line. The
// first line is the Studio's alone, whatever body holds: body is never
// read for a provenance line, a stamp or a record. pages is the record of
// a PDF whose pages were not all read, which goes on the first line
// (pagesread); zero for a document read whole, whose entry is as it
// always was.
func writeEntry(file, prov, body, src string, st os.FileInfo, pages pagesread.Record) error {
	stamp, ok := stampOf(src, st)
	if !ok {
		// The source changed while it was read: a stamp would name a
		// version that is not the one read, so leave the entry for the
		// next pass.
		return errSourceChanged
	}
	return writeAs(file, composeEntry(prov, body, stamp, pages))
}

// readerEntry is writeEntry's parts for a reader's text: no provenance
// line, the text whole.
func readerEntry(text string) (prov, body string) { return "", text }

// rename is os.Rename, which a test makes fail as a full disk would.
var rename = os.Rename

// errSourceChanged is writeEntry's result for a source that changed while
// it was read: a stamp would name a version that is not the one read, so
// nothing is written, the old entry stands, and the next pass reads the
// source again.
var errSourceChanged = errors.New("the source changed while it was read")

// writeAs writes an entry's text whole, or leaves the entry as it was.
func writeAs(file, text string) error {
	return withEntries(context.Background(), file, false, func() error { return writeHeld(file, text) })
}

// writeHeld is writeAs by one that holds the entries' lock already.
func writeHeld(file, text string) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	closeDir(filepath.Dir(file))
	tmp, err := os.CreateTemp(filepath.Dir(file), "entry-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, werr := tmp.WriteString(text)
	cerr := tmp.Close()
	if werr == nil {
		werr = cerr
	}
	if werr == nil {
		// CreateTemp makes the file 0600, which it keeps.
		werr = rename(name, file)
	}
	if werr != nil {
		os.Remove(name)
	}
	return werr
}

// fresh reports whether an entry is current for its source's stat st, with
// the entry's size, restamping it where the content still matches.
func fresh(file, src string, st os.FileInfo) (ok bool, size int64) {
	return decide(file, src, st, true)
}

// Current reports whether an entry is current for its source's stat st,
// without restamping it: what a pass that only reads entries asks. An
// entry the content still matches but whose times moved is not current, so
// a pass is due to record them.
func Current(file, src string, st os.FileInfo) (bool, int64) {
	return decide(file, src, st, false)
}

// Of reports whether an entry is the text of the file src whose stat is st:
// Current, or an entry from before the stamp that decide would stamp.
func Of(file, src string, st os.FileInfo) bool {
	if ok, _ := Current(file, src, st); ok {
		return true
	}
	est, err := os.Stat(file)
	return err == nil && EntryStamp(file) == "" && !est.ModTime().Before(st.ModTime())
}

// decide is fresh's and Current's rule. An entry is current while it is
// newer than its source's last change (the entry is written after the
// source is read, so nothing has touched the source since), with no read.
// An entry that is older is judged by its stamp: one with the full stamp is
// current while the stats are those recorded, or the source of the same size
// hashes to the one recorded. One with no stamp, or only a size and mtime
// (studio/bugfixes), has nothing to say it came from this content, so it is
// stale, and the pass that reads the source writes the full stamp.
func decide(file, src string, st os.FileInfo, restamp bool) (bool, int64) {
	est, err := os.Stat(file)
	if err != nil {
		return false, 0
	}
	// An entry an earlier version left open to others is closed as it is
	// met, and so is its folder (made 0755 then), whose listing names the
	// files read.
	if est.Mode().Perm()&0o077 != 0 {
		os.Chmod(file, est.Mode().Perm()&0o700)
	}
	closeDir(filepath.Dir(file))
	size := est.Size()
	// Nothing has touched the source since the entry was written: no read.
	// A copy that restores the mtime still moves the ctime, so it falls
	// through to the stamp and the hash below. A system that gives no ctime
	// cannot tell by the stat alone, so its entries are read. Strictly
	// newer: Linux takes file times from a clock that moves every few
	// milliseconds, so a change in the tick the entry was written in has
	// the entry's own time, and goes to the stamp.
	if fsctime.Nanos(st) != 0 && est.ModTime().After(lastChange(st)) {
		return true, size
	}
	head := readHead(file, 256)
	s, has := stampFromHead(head)
	f := strings.Fields(s)
	if !has || len(f) != 4 {
		return false, 0
	}
	sz, err1 := strconv.ParseInt(f[0], 10, 64)
	mt, err2 := strconv.ParseInt(f[1], 10, 64)
	ct, err3 := strconv.ParseInt(f[2], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil || sz != st.Size() {
		return false, 0
	}
	if mt == st.ModTime().UnixNano() && ct == fsctime.Nanos(st) {
		return true, size
	}
	sum, ok := hashIfStable(src, st)
	if !ok || sum != f[3] {
		return false, 0
	}
	// The content still matches, so the entry stays; a pass is due to
	// record the moved times, which a reader that only asks does not.
	if !restamp {
		return false, 0
	}
	restampEntry(file, stampFor(st, sum))
	return true, size
}

// lastChange is st's last change: its mtime, or its ctime where that is
// later (0 where the system gives none).
func lastChange(st os.FileInfo) time.Time {
	t := st.ModTime()
	if c := fsctime.Of(st); c.After(t) {
		t = c
	}
	return t
}

// stampOf is the stamp an entry records for its source: its size, mtime
// and ctime in nanoseconds and a SHA-256 of its content, ok only while the
// source held the stat st through the hash.
func stampOf(src string, st os.FileInfo) (string, bool) {
	sum, ok := hashIfStable(src, st)
	if !ok {
		return "", false
	}
	return stampFor(st, sum), true
}

// stampFor is the stamp for a source stat and a content sum.
func stampFor(st os.FileInfo, sum string) string {
	return fmt.Sprintf("%d %d %d %s", st.Size(), st.ModTime().UnixNano(), fsctime.Nanos(st), sum)
}

// hashIfStable is src's hex SHA-256, ok only while src kept the stat st
// from its read to the end of the hash.
func hashIfStable(src string, st os.FileInfo) (string, bool) {
	sum, err := hashFile(src)
	if err != nil {
		return "", false
	}
	now, err := os.Stat(src)
	if err != nil || now.Size() != st.Size() || !now.ModTime().Equal(st.ModTime()) || fsctime.Nanos(now) != fsctime.Nanos(st) {
		return "", false
	}
	return sum, true
}

// hashPool reuses the read buffer of hashFile.
var hashPool = sync.Pool{New: func() any { b := make([]byte, 1<<20); return &b }}

// hashFile is a file's hex SHA-256.
var hashFile = func(name string) (string, error) {
	f, err := os.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	bp := hashPool.Get().(*[]byte)
	defer hashPool.Put(bp)
	h := sha256.New()
	if _, err := io.CopyBuffer(h, f, *bp); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// stampFromHead is the stamp in an entry's first line, "" when it has
// none. head is the entry's start, at least its first line.
func stampFromHead(head string) (string, bool) {
	line := head
	if nl := strings.IndexByte(line, '\n'); nl >= 0 {
		line = line[:nl]
	}
	if !strings.HasPrefix(line, ProvenancePrefix) && !strings.HasPrefix(line, kb.StampPrefix) {
		return "", false
	}
	i := strings.Index(line, kb.StampPrefix)
	if i < 0 {
		return "", false
	}
	rest := line[i+len(kb.StampPrefix):]
	end := strings.Index(rest, kb.StampEnd)
	if end < 0 {
		return "", false
	}
	return rest[:end], true
}

// EntryStamp is the stamp an entry records for its source, as stampOf
// writes it, or "" when it records none.
func EntryStamp(file string) string {
	s, _ := stampFromHead(readHead(file, 256))
	return s
}

// readHead is the first n bytes of a file, "" when it cannot be read.
func readHead(file string, n int) string {
	f, err := os.Open(file)
	if err != nil {
		return ""
	}
	defer f.Close()
	buf := make([]byte, n)
	k, _ := f.Read(buf)
	return string(buf[:k])
}

// restampEntry rewrites an entry's stamp, keeping its text. A rewrite that
// fails leaves the old stamp, which names the old times: the next pass
// hashes the source again and tries once more.
func restampEntry(file, stamp string) {
	// Read and written under the lock: what ReadRest adds is not lost.
	withEntries(context.Background(), file, false, func() error {
		b, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		text := pytext.Newlines(pytext.Decode(b))
		pages, _ := pagesread.FromHead(text)
		prov, body := entryParts(text)
		return writeHeld(file, composeEntry(prov, body, stamp, pages))
	})
}

// EntryPages is the record an entry keeps of a PDF's pages not read, ok
// false where it keeps none (a document read whole, or an entry written
// before the record).
func EntryPages(file string) (pagesread.Record, bool) {
	return pagesread.FromHead(readHead(file, pagesread.HeadLimit))
}

// stampLen is the longest a stamp's comment is: the prefix, a size of 20
// digits, two times of 19, the hash and the end.
const stampLen = len("<!-- studio source ") + 20 + 1 + 19 + 1 + 19 + 1 + 64 + len(" -->")

// provStampLen is the longest the stamp of an entry downmark wrote is: its
// source's size is at most MaxInputBytes, which downmark is handed, and a
// source that grows past it is read again by the fallback reader, whose
// entry has no provenance line.
var provStampLen = stampLen - 20 + len(strconv.Itoa(MaxInputBytes))

// entryParts splits an entry the Studio wrote into downmark's provenance
// line, without the stamp and the record ("" for another reader's entry),
// and what follows its first line. An entry from before the stamp whose
// first line is neither is body whole.
func entryParts(entry string) (prov, body string) {
	first, rest, found := strings.Cut(entry, "\n")
	first = strings.TrimSuffix(first, "\r")
	switch {
	case strings.HasPrefix(first, ProvenancePrefix):
		if i := strings.Index(first, " "+kb.StampPrefix); i >= 0 {
			first = first[:i]
		}
		prov = pagesread.Strip(first)
	case strings.HasPrefix(first, kb.StampPrefix):
	default:
		return "", entry
	}
	if !found {
		return prov, ""
	}
	return prov, rest
}

// composeEntry is an entry from its parts: a first line of the provenance
// line where there is one, the record, and the stamp, and body after it.
// The record goes before the stamp after a provenance line and after it
// on a stamp line (see pagesread), within the first pagesread.HeadLimit
// bytes, room counted for the longest stamp, or not at all. With no stamp
// and no provenance line there is no first line, and body is the entry.
func composeEntry(prov, body, stamp string, pages pagesread.Record) string {
	line := ""
	if stamp != "" {
		line = kb.StampPrefix + stamp + kb.StampEnd
	}
	switch {
	case prov != "":
		room := pagesread.HeadLimit - 1 - len(prov) - 1 - (1 + provStampLen)
		if c := pages.Comment(room); c != "" {
			prov += " " + c
		}
		if line != "" {
			prov += " " + line
		}
		return prov + "\n" + body
	case line != "":
		room := pagesread.HeadLimit - 1 - 1 - stampLen
		if c := pages.Comment(room); c != "" {
			line += " " + c
		}
		return line + "\n" + body
	}
	return body
}

// closeDir closes a cache folder an earlier version made 0755: its listing
// names the files whose text the cache holds.
func closeDir(dir string) {
	if d, err := os.Stat(dir); err == nil && d.Mode().Perm()&0o077 != 0 {
		os.Chmod(dir, d.Mode().Perm()&0o700)
	}
}

// UnstampedFresh reports whether an entry written before stamps has no stamp
// and is not older than its source's stat src. It is for a file nothing here
// reads again, such as an image with OCR and vision off: the entry cannot be
// current by a stamp it never had, and its age is all there is to judge it by.
func UnstampedFresh(file string, src os.FileInfo) bool {
	st, err := os.Stat(file)
	if err != nil || EntryStamp(file) != "" {
		return false
	}
	return !st.ModTime().Before(src.ModTime())
}

// stale reports whether an entry holds the text of an earlier version of
// its source, by its stat src alone (the source may not be readable): its
// stamp records another size or mtime, or it has none and is older than
// the source. A stamp's ctime does not count here: a chmod that makes the
// source unreadable moves it and leaves the text as it was. An entry from
// before stamps that is not older is the one an upgrade reads again, whose
// text is still good.
func stale(file string, src os.FileInfo) bool {
	st, err := os.Stat(file)
	if err != nil {
		return false
	}
	s := EntryStamp(file)
	if s == "" {
		return st.ModTime().Before(src.ModTime())
	}
	f := strings.Fields(s)
	if len(f) < 2 {
		return true
	}
	sz, err1 := strconv.ParseInt(f[0], 10, 64)
	mt, err2 := strconv.ParseInt(f[1], 10, 64)
	return err1 != nil || err2 != nil || sz != src.Size() || mt != src.ModTime().UnixNano()
}
