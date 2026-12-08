package extract

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/extract/pytext"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
)

// The extract cache holds one entry per document, <cache>/<rel>.txt, the
// text of <kb>/<rel> (a name too long for that is cut short with a hash,
// kb.ExtractName). An entry is current while its source has the size
// and mtime it had when the entry was read, which the entry itself
// records (stampOf): a copy that keeps an older mtime (cp -p, rsync -a, a
// restore) is a change too. An entry with no stamp, as Node and Python
// wrote them, is read again. The stamp is the line
//
//	<!-- studio source 12345 1700000000000000000 -->
//
// after downmark's provenance line when the entry has one (so the
// readers that skip that line skip the stamp too), or on a line of its
// own before plain text. An entry downmark wrote names it on its first
// line,
//
//	<!-- extracted by downmark 0.10.0 -->
//
// followed by a blank line and the Markdown; a PDF converted without OCR
// says "0.10.0 (no OCR)". Entries from the other readers are plain text
// with no such line. This is the format preextract.ts and enrich.py
// write and read.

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
// provenance line and the source stamp, so neither is searched nor shown
// in a snippet (enrich.py's index_text). "\r\n" counts as "\n".
func IndexText(text string) string {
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
		return strings.TrimLeft(text[nl+1:], "\n")
	}
	return text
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
// entry has still leaves it room. src, the source's stat from before it
// was read, is stamped into the entry; nil keeps the stamp the text
// already carries (a recheck rewriting a current entry).
//
// An entry is the text of a file that may be private, so it is the
// builder's alone (0600, in folders of 0700) whoever else can reach the
// index: only the account that builds the index reads it back.
func writeEntry(file, text string, src os.FileInfo) error {
	stamp := ""
	if src != nil {
		stamp = stampOf(src)
	}
	text, was := stripStamp(text)
	if stamp == "" {
		stamp = was
	}
	text = withStamp(text, stamp)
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

// rename is os.Rename, which a test makes fail as a full disk would.
var rename = os.Rename

// stampOf is the size and mtime an entry records for its source.
func stampOf(src os.FileInfo) string {
	return strconv.FormatInt(src.Size(), 10) + " " + strconv.FormatInt(src.ModTime().UnixNano(), 10)
}

// stampLine is the line an entry records its stamp on.
func stampLine(stamp string) string { return kb.StampPrefix + stamp + kb.StampEnd }

// stampFromHead is the stamp in an entry's first line, "" when it has none.
// head is the entry's start, at least its first line.
func stampFromHead(head string) string {
	line := head
	if nl := strings.IndexByte(line, '\n'); nl >= 0 {
		line = line[:nl]
	}
	if !strings.HasPrefix(line, ProvenancePrefix) && !strings.HasPrefix(line, kb.StampPrefix) {
		return ""
	}
	i := strings.Index(line, kb.StampPrefix)
	if i < 0 {
		return ""
	}
	rest := line[i+len(kb.StampPrefix):]
	end := strings.Index(rest, kb.StampEnd)
	if end < 0 {
		return ""
	}
	return rest[:end]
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

// EntryStamp is the size and mtime an entry records for its source, as
// stampOf writes them, or "" when it records none.
func EntryStamp(file string) string {
	return stampFromHead(readHead(file, 256))
}

// withStamp puts the stamp in an entry's first line: after downmark's
// provenance line where the text has one, so the readers that skip that
// line skip the stamp too; otherwise on a line of its own before the text.
func withStamp(text, stamp string) string {
	if stamp == "" {
		return text
	}
	line := stampLine(stamp)
	if strings.HasPrefix(text, ProvenancePrefix) {
		nl := strings.IndexByte(text, '\n')
		if nl < 0 {
			return text + " " + line
		}
		first, cr := text[:nl], ""
		if strings.HasSuffix(first, "\r") {
			first, cr = first[:len(first)-1], "\r"
		}
		return first + " " + line + cr + text[nl:]
	}
	return line + "\n" + text
}

// stripStamp takes the stamp out of an entry's text and returns it, so a
// rewritten entry carries exactly one.
func stripStamp(text string) (string, string) {
	stamp := stampFromHead(text)
	if stamp == "" {
		return text, ""
	}
	nl := strings.IndexByte(text, '\n')
	if strings.HasPrefix(text, ProvenancePrefix) {
		if nl < 0 {
			return "", stamp
		}
		first := text[:nl]
		if i := strings.Index(first, kb.StampPrefix); i >= 0 {
			first = strings.TrimRight(first[:i], " ")
		}
		return first + text[nl:], stamp
	}
	if nl < 0 {
		return "", stamp
	}
	return text[nl+1:], stamp
}

// fresh reports whether an entry is current for its source's stat src,
// with the entry's size. The stamp line a plain entry leads with is not
// text, so it does not count: an empty entry stays empty.
func fresh(file string, src os.FileInfo) (ok bool, size int64) {
	st, err := os.Stat(file)
	if err != nil {
		return false, 0
	}
	// An entry an earlier version left open to others is closed as it is
	// met, and so is its folder (made 0755 then), whose listing names the
	// files read.
	if st.Mode().Perm()&0o077 != 0 {
		os.Chmod(file, st.Mode().Perm()&0o700)
	}
	closeDir(filepath.Dir(file))
	head := readHead(file, 256)
	if stampFromHead(head) != stampOf(src) {
		return false, 0
	}
	size = st.Size()
	if strings.HasPrefix(head, kb.StampPrefix) {
		if nl := strings.IndexByte(head, '\n'); nl >= 0 {
			size -= int64(nl + 1)
		}
	}
	return true, size
}

// Current reports whether an entry is current for its source's stat src.
func Current(file string, src os.FileInfo) bool {
	ok, _ := fresh(file, src)
	return ok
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
// its source: its stamp is another size or mtime, or it has none and is
// older than the source. An entry from before stamps that is not older is
// the one an upgrade reads again, whose text is still good.
func stale(file string, src os.FileInfo) bool {
	st, err := os.Stat(file)
	if err != nil {
		return false
	}
	if stamp := EntryStamp(file); stamp != "" {
		return stamp != stampOf(src)
	}
	return st.ModTime().Before(src.ModTime())
}
