package index

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/extract"
)

// An image captioned before entries carried stamps stays searchable by its
// text while OCR and vision are off: nothing here reads the image again, and
// without a stamp its age is all there is to judge it by. Once the image is
// newer than its entry, the old text goes, as it does for a stamped entry.
func TestAnImageCaptionedBeforeStampsStaysSearchable(t *testing.T) {
	kbRoot, index := t.TempDir(), t.TempDir()
	cache := filepath.Join(t.TempDir(), "extract")
	image := filepath.Join(kbRoot, "pics", "cat.png")
	if err := os.MkdirAll(filepath.Dir(image), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(image, []byte("\x89PNG\r\n\x1a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(index, "pics"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(index, "pics", "db.db"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	entry := extract.CacheFile(cache, "pics/cat.png")
	if err := os.MkdirAll(filepath.Dir(entry), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entry, []byte("a ginger cat on a mat\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	when := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(image, when, when); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(entry, when, when); err != nil {
		t.Fatal(err)
	}
	write := func() {
		t.Helper()
		if _, err := WriteWords(t.Context(), WordsOptions{KBRoot: kbRoot, Index: index, Cache: cache, Jobs: 1}); err != nil {
			t.Fatal(err)
		}
	}
	found := func(word string) int {
		h, err := sql.Open("sqlite", filepath.Join(index, "pics", "db.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer h.Close()
		var n int
		if err := h.QueryRow("SELECT count(*) FROM words WHERE words MATCH ?", word).Scan(&n); err != nil {
			t.Fatalf("%s: %v", word, err)
		}
		return n
	}
	write()
	if got := found("ginger"); got != 1 {
		t.Fatalf("the captioned image is not searchable by its text: %d hits", got)
	}
	later := when.Add(time.Minute)
	if err := os.Chtimes(image, later, later); err != nil {
		t.Fatal(err)
	}
	write()
	if got := found("ginger"); got != 0 {
		t.Fatalf("the image's text outlived the image: %d hits", got)
	}
}
