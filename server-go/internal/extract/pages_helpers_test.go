package extract

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/extract/pagesread"
)

// writeEntryText is writeEntry for a document read whole, of an entry's
// text as a test writes it: downmark's, where it opens with a provenance
// line, else a reader's.
func writeEntryText(file, text, src string, st os.FileInfo) error {
	prov, body := readerEntry(text)
	if strings.HasPrefix(text, ProvenancePrefix) {
		prov, body = entryParts(text)
	}
	return writeEntry(file, prov, body, src, st, pagesread.Record{})
}

// first is the first of two results.
func first[A, B any](a A, _ B) A { return a }

// tsvTesseract is a stand-in tesseract that reads one word, "ink", from
// each image it is given, in the TSV downmark's engine reads.
func tsvTesseract(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("a shell stand-in")
	}
	p := filepath.Join(t.TempDir(), "tesseract")
	script := "#!/bin/sh\n[ \"$1\" = --version ] && { echo tesseract 5.3.0; exit 0; }\ncat >/dev/null\n" +
		"printf 'level\\tpage_num\\tblock_num\\tpar_num\\tline_num\\tword_num\\tleft\\ttop\\twidth\\theight\\tconf\\ttext\\n5\\t1\\t1\\t1\\t1\\t1\\t1\\t1\\t20\\t10\\t96\\tink\\n'\n"
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}
