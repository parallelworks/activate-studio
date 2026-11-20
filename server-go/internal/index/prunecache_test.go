package index

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/cacheentry"
)

// The tidy pass drops entries whose document is gone in either form, and
// gzips a plain entry it keeps without changing its time.
func TestPruneCacheBothForms(t *testing.T) {
	kb, cache := t.TempDir(), t.TempDir()
	os.MkdirAll(filepath.Join(kb, "d"), 0o755)
	for _, n := range []string{"d/kept.pdf", "d/old.docx"} {
		os.WriteFile(filepath.Join(kb, n), []byte("x"), 0o644)
	}
	entry := func(rel string) string { return filepath.Join(cache, filepath.FromSlash(rel)+".txt") }
	if err := cacheentry.Write(entry("d/kept.pdf"), "kept"); err != nil {
		t.Fatal(err)
	}
	if err := cacheentry.Write(entry("d/gone.pdf"), "gone"); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(entry("d/old.docx"), []byte("old plain"), 0o644)
	was := time.Now().Add(-time.Hour).Truncate(time.Second)
	os.Chtimes(entry("d/old.docx"), was, was)
	os.WriteFile(entry("d/gone.docx"), []byte("gone plain"), 0o644)

	ix := &Indexer{P: Paths{KBRoot: kb}}
	ix.pruneCache(cache, ".txt")

	for _, rel := range []string{"d/gone.pdf", "d/gone.docx"} {
		if cacheentry.Exists(entry(rel)) {
			t.Errorf("%s: entry of a gone document kept", rel)
		}
	}
	if b, _ := cacheentry.Read(entry("d/kept.pdf")); string(b) != "kept" {
		t.Errorf("kept entry %q", b)
	}
	if _, err := os.Stat(entry("d/old.docx")); err == nil {
		t.Error("a plain entry stayed plain")
	}
	if b, _ := cacheentry.Read(entry("d/old.docx")); string(b) != "old plain" {
		t.Errorf("compressed entry %q", b)
	}
	if m, size, _, _ := cacheentry.Stat(entry("d/old.docx")); !m.Equal(was) || size != 9 {
		t.Errorf("compressed entry's time or size changed: %v %d", m, size)
	}
}
