package index

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/extract"
)

// The text the cache holds for a path is used for the file listed there
// only while that file is still at the path: once another file is put in
// its place, the entry may be of either, so neither's row gets it until a
// pass lists the new one.
func TestCachedTextOfAFileReplacedOnceListed(t *testing.T) {
	for _, replaced := range []bool{false, true} {
		dir := t.TempDir()
		src := filepath.Join(dir, "kb")
		os.MkdirAll(src, 0o755)
		p := filepath.Join(src, "paper.pdf")
		write(t, p, "%PDF-1.4 first\n")
		o := WordsOptions{KBRoot: src, Index: filepath.Join(dir, "index"), Cache: filepath.Join(dir, "cache"), Jobs: 1}
		// The text read from it, newer than it.
		time.Sleep(10 * time.Millisecond)
		entry := extract.CacheFile(o.Cache, "paper.pdf")
		os.MkdirAll(filepath.Dir(entry), 0o700)
		write(t, entry, "qzjvokapi\n")
		srcSt, _ := os.Stat(src)
		files, _, ok := listWordFiles(src, srcSt, "", map[string]bool{".pdf": true}, o, func(string) {})
		if !ok || len(files) != 1 {
			t.Fatalf("listed %v", files)
		}
		if replaced {
			other := filepath.Join(src, "other.pdf")
			write(t, other, "%PDF-1.4 second\n")
			if err := os.Rename(other, p); err != nil {
				t.Fatal(err)
			}
		}
		text, read := readWordText(files[0], "", o)
		if read == replaced {
			t.Errorf("replaced %v: read %v (%q)", replaced, read, text)
		}
	}
}
