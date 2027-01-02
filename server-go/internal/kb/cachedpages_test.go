package kb

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The viewer says which pages of a scanned document are not in its
// text, from its entry's first line; a document read whole has exactly
// the keys it had, and a record written into the file's own text, below
// the first line, is text.
func TestTheViewerSaysThePagesNotRead(t *testing.T) {
	root, cache := t.TempDir(), t.TempDir()
	stamp := StampPrefix + "10 1 1 " + strings.Repeat("b", 64) + " -->"
	put := func(name, entry string) {
		os.WriteFile(filepath.Join(root, name), []byte("%PDF-1.4\n"), 0o644)
		p := filepath.Join(cache, ExtractRel(name))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(entry), 0o644)
	}
	put("long.pdf", stamp+" <!-- studio pages 40, not read: 31-40 (page limit) -->\nwords\n")
	put("whole.pdf", stamp+"\nwords\n<!-- studio pages 40, not read: 31-40 (page limit) -->\n")
	o, err := ReadFileContent("long.pdf", root, cache)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := o.MarshalJSON()
	if !strings.Contains(string(b), `"pagesNotRead":{"pages":40,"unread":10,"said":"Pages 31 to 40 of 40 were not read: the Studio reads at most 30 scanned pages of a file when it builds a library."}`) {
		t.Errorf("long.pdf: %s", b)
	}
	o, _ = ReadFileContent("whole.pdf", root, cache)
	b, _ = o.MarshalJSON()
	if strings.Contains(string(b), "pagesNotRead") || !strings.HasSuffix(string(b), `"format":"text","source":"extracted","textFrom":"read"}`) {
		t.Errorf("whole.pdf: %s", b)
	}
}
