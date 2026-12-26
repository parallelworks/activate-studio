package index

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/cacheentry"
)

// The first tidy of the whole extract cache compresses the entries written
// before compression, once: it leaves a marker, and a later tidy reads no
// entry. A tidy of one folder compresses nothing.
func TestTheFirstWholeTidyCompressesEarlierEntries(t *testing.T) {
	kb, base := t.TempDir(), t.TempDir()
	ext := filepath.Join(base, "extract")
	ix := &Indexer{P: Paths{KBRoot: kb, IndexBase: base, ExtractCache: ext}}
	stamp := cacheentry.StampPrefix + "12 1700000000000000000 1700000000000000000 abc" + cacheentry.StampEnd
	text := stamp + "\n" + strings.Repeat("The tapir enclosure report, page after page.\n", 40)
	entry := func(name string) string {
		write(t, filepath.Join(kb, "docs", name), "a document")
		p := filepath.Join(ext, "docs", name+".txt")
		write(t, p, text)
		return p
	}
	compressed := func(p string) bool {
		b, _ := os.ReadFile(p)
		enc, _ := cacheentry.Encoding(b)
		return enc == cacheentry.Br
	}

	first := entry("a.pdf")
	ix.pruneCaches(context.Background(), "docs", false)
	if compressed(first) {
		t.Fatal("a tidy of one folder compressed an entry")
	}
	ix.pruneCaches(context.Background(), "", true)
	if !compressed(first) {
		t.Fatal("the whole tidy left an earlier entry plain")
	}
	if b, err := cacheentry.Read(first); err != nil || string(b) != text {
		t.Fatalf("the compressed entry reads as other text (%v)", err)
	}
	if _, err := os.Stat(filepath.Join(ext, compressedMarker)); err != nil {
		t.Fatalf("no marker: %v", err)
	}
	second := entry("b.pdf")
	ix.pruneCaches(context.Background(), "", true)
	if compressed(second) {
		t.Error("a tidy after the marker compressed an entry")
	}
	if _, err := os.Stat(filepath.Join(ext, compressedMarker)); err != nil {
		t.Errorf("the tidy removed its marker: %v", err)
	}
}
