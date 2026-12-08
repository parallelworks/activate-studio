package index

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/extract"
)

// A document whose name is as long as a folder takes (255 bytes) is
// indexed with its text, keeps its extract entry through a sync of its
// folder, and loses it once it is deleted.
func TestADocumentWithALongNameIsIndexedByItsText(t *testing.T) {
	f := newFixture(t)
	name := strings.Repeat("n", 251) + ".eml"
	doc := filepath.Join(f.kb, "alpha", name)
	write(t, doc, mailOf("the minutes name the tapir"))
	buildDone(t, f)
	db := filepath.Join(f.ix.P.GufiIndex, "alpha", "db.db")
	if got := textOf(t, db, name); !strings.Contains(got, "tapir") {
		t.Fatalf("the build indexed it as %q", got)
	}
	entry := extract.CacheFile(f.ix.P.ExtractCache, "alpha/"+name)
	cached := []string{entry}
	for _, p := range cached {
		if !exists(p) {
			t.Fatalf("%s is not cached", filepath.Base(p))
		}
	}
	if extract.EntryStamp(entry) == "" {
		t.Fatalf("the entry of a %d-byte name carries no stamp", len(name))
	}

	time.Sleep(20 * time.Millisecond)
	write(t, filepath.Join(f.kb, "alpha", "more.md"), "more notes\n")
	f.ix.Sweep(context.Background(), func(string) {})
	for _, p := range cached {
		if !exists(p) {
			t.Errorf("after a sync of its folder %s is pruned", filepath.Base(p))
		}
	}
	if got := textOf(t, db, name); !strings.Contains(got, "tapir") {
		t.Errorf("after a sync it is indexed as %q", got)
	}

	time.Sleep(20 * time.Millisecond)
	if err := os.Remove(doc); err != nil {
		t.Fatal(err)
	}
	f.ix.Sweep(context.Background(), func(string) {})
	for _, p := range cached {
		if exists(p) {
			t.Errorf("after it is deleted %s is left", filepath.Base(p))
		}
	}
}
