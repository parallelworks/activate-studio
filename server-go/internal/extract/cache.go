package extract

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/cacheentry"
	"github.com/parallelworks/activate-studio/server-go/internal/extract/pytext"
)

// The extract cache holds one entry per document, <cache>/<rel>.txt, the
// text of <kb>/<rel>, kept compressed beside that name (cacheentry). An entry
// is current when it is at least as new as its source. An entry downmark
// wrote names it on its first line,
//
//	<!-- extracted by downmark 0.10.0 -->
//
// followed by a blank line and the Markdown; a PDF converted without OCR
// says "0.10.0 (no OCR)". Entries from the other readers are plain text
// with no such line. This is the text preextract.ts and enrich.py
// write and read, so a plain cache either of them wrote stays valid.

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
	head, err := cacheentry.Head(file, 200)
	if err != nil {
		return ""
	}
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
	b, err := cacheentry.Read(file)
	if err != nil {
		return "", err
	}
	return pytext.Newlines(pytext.Decode(b)), nil
}

// IndexText is a cache entry's text as it is indexed: without the
// provenance line, so it is neither searched nor shown in a snippet
// (enrich.py's index_text). "\r\n" counts as "\n".
func IndexText(text string) string {
	text = pytext.Newlines(text)
	if strings.HasPrefix(text, ProvenancePrefix) {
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
	return filepath.Join(cacheRoot, filepath.FromSlash(rel)+".txt")
}

// writeEntry writes an entry whole or not at all (cacheentry.Write).
func writeEntry(file, text string) error { return cacheentry.Write(file, text) }

// fresh reports whether an entry is at least as new as its source, with
// the size of its text (counted up to atMost: cacheentry.Stat) and whether
// it is in the form cacheentry writes.
func fresh(file string, src time.Time, atMost int64) (ok bool, size int64, current bool) {
	mtime, size, current, err := cacheentry.Stat(file, atMost)
	if err != nil {
		return false, 0, false
	}
	// An entry an earlier version left open to others is closed as it is
	// met, and so is its folder (made 0755 then), whose listing names the
	// files read.
	if st, err := os.Stat(file); err == nil && st.Mode().Perm()&0o077 != 0 {
		os.Chmod(file, st.Mode().Perm()&0o700)
	}
	closeDir(filepath.Dir(file))
	return !mtime.Before(src), size, current
}

// closeDir closes a cache folder an earlier version made 0755: its listing
// names the files whose text the cache holds.
func closeDir(dir string) {
	if d, err := os.Stat(dir); err == nil && d.Mode().Perm()&0o077 != 0 {
		os.Chmod(dir, d.Mode().Perm()&0o700)
	}
}
