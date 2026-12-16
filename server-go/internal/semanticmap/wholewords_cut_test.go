package semanticmap

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/embed"
)

// cutText is a text whose 681st character begins a word that appears
// nowhere else, after a 680-character run that ends at a word boundary:
// the window's first cut falls right where "crosslinkers" begins.
func cutText() string {
	text := strings.Repeat("reef ", 136) + "crosslinkers "
	for len([]rune(text)) < 2600 {
		text += "sonar plankton estuary current coral kelp ocean tide salinity anemometer turbine nacelle gearbox rotor blade sourdough starter flour oven proofing gluten "
	}
	return text
}

func wordsOf(text string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(text) {
		m[w] = true
	}
	return m
}

// TestPassagesCutAtTheStoredWindowKeepTheWordAtTheCut: under the cut the
// pass writes now (passages of embed.PassageChars characters stepping by
// the model's window, w800.680), a word that begins exactly where a
// passage begins is whole. The old cut assumed 880 steps of the 1000
// characters, so the word was taken for the tail of a split one and
// dropped.
func TestPassagesCutAtTheStoredWindowKeepTheWordAtTheCut(t *testing.T) {
	text := cutText()
	parts := embed.ChunkStep(text, embed.OfflineWindow().Step, 12)
	if len(parts) < 3 {
		t.Fatalf("%d passages, want at least 3", len(parts))
	}
	if !strings.HasPrefix(parts[1], "crosslinkers ") {
		t.Fatalf("the second passage starts %q, want the word at the cut", parts[1][:20])
	}
	cut := embed.Window{Cap: embed.OfflineWindow().Cap, Step: embed.OfflineWindow().Step}
	got := wholeWords(parts, cut)
	// The word stands in both passages that hold it: the one that starts
	// where it does and the one before, which overlaps it. The old 880
	// cut's start test found no overlap there and took it for the tail of a
	// split word, keeping one.
	if n := strings.Count(" "+got+" ", " crosslinkers "); n != 2 {
		t.Fatalf("%d crosslinkers, want 2:\n%s", n, got)
	}
	// No pieces of words: every word the passages give back is one of the
	// text's words.
	whole := wordsOf(text)
	for _, w := range strings.Fields(got) {
		if !whole[w] {
			t.Fatalf("%q is not a word of the text", w)
		}
	}
}

// TestPassagesWithoutACutVersionUseTheLegacyWindow: a hash written before
// the cut version names no window, and its passages were cut by the old
// pass, embed.LegacyWindow (step 880); wholeWords must join them with it,
// not with the window the pass cuts with now.
func TestPassagesWithoutACutVersionUseTheLegacyWindow(t *testing.T) {
	text := cutText()
	parts := embed.ChunkStep(text, embed.LegacyWindow().Step, 12)
	if len(parts) < 3 {
		t.Fatalf("%d passages, want at least 3", len(parts))
	}
	got := wholeWords(parts, embed.Window{})
	if want := wholeWords(parts, embed.LegacyWindow()); got != want {
		t.Fatalf("zero window joined %q, want the legacy window's %q", got[:60], want[:60])
	}
	whole := wordsOf(text)
	for _, w := range strings.Fields(got) {
		if !whole[w] {
			t.Fatalf("%q is not a word of the text", w)
		}
	}
}

// termsFolder writes one folder's db.db with a file's passages (h names
// each row's hash) and their vectors, and reads its terms back.
func termsFolder(t *testing.T, parts []string, h func(i int) string) []File {
	t.Helper()
	path := filepath.Join(t.TempDir(), "db.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"CREATE TABLE gchunks (cid INTEGER PRIMARY KEY, tinode TEXT, fname TEXT, seq INTEGER, ctext TEXT, h TEXT)",
		"CREATE TABLE gvec_rowids (rowid INTEGER PRIMARY KEY AUTOINCREMENT, id, chunk_id INTEGER, chunk_offset INTEGER)",
		"CREATE TABLE gvec_chunks (chunk_id INTEGER PRIMARY KEY AUTOINCREMENT, size INTEGER NOT NULL, validity BLOB NOT NULL, rowids BLOB NOT NULL)",
		"CREATE TABLE gvec_vector_chunks00 (rowid PRIMARY KEY, vectors BLOB NOT NULL)",
		"CREATE TABLE gvecmodel (model TEXT)",
		"INSERT INTO gvecmodel VALUES ('minilm-l6-mean-int8')",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	for i, p := range parts {
		if _, err := db.Exec("INSERT INTO gchunks VALUES (?, '1', 'a.md', ?, ?, ?)", i+1, i, p, h(i)); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("INSERT INTO gvec_rowids (rowid, chunk_id, chunk_offset) VALUES (?, 1, ?)", i+1, i); err != nil {
			t.Fatal(err)
		}
	}
	blob := make([]byte, len(parts)*vectorBytes)
	if _, err := db.Exec("INSERT INTO gvec_chunks VALUES (1, ?, ?, x'')", len(parts), []byte{0b11}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO gvec_vector_chunks00 VALUES (1, ?)", blob); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	return folderVectors(path)
}

// TestReadFolderJoinsByTheStoredCut: the join's step must come from the
// hash the pass stored, not from a size the reader keeps. The same
// passages, cut at the window's step with "crosslinkers" where the second
// begins, name the word twice when their hashes carry the cut and once when
// they are bare (the legacy step finds no overlap at the cut and keeps the
// word once, below the terms' cut-off, so it does not name the file at
// all).
func TestReadFolderJoinsByTheStoredCut(t *testing.T) {
	var b strings.Builder
	b.WriteString("crosslinkers ")
	for i := 0; b.Len() < 500; i++ {
		fmt.Fprintf(&b, "z%c%c ", 'a'+i/26, 'a'+i%26)
	}
	text := strings.Repeat("reef ", 136) + b.String()
	parts := embed.ChunkStep(text, embed.OfflineWindow().Step, 12)
	if len(parts) < 2 {
		t.Fatalf("%d passages of %d characters", len(parts), len(text))
	}
	if !strings.HasPrefix(parts[1], "crosslinkers ") {
		t.Fatalf("the second passage starts %q", parts[1][:20])
	}
	for _, c := range []struct {
		name string
		h    func(i int) string
		want int
	}{
		{"the window's cut", func(i int) string { return fmt.Sprintf("w800.680:h%d", i) }, 2},
		{"a hash from before it", func(i int) string { return fmt.Sprintf("h%d", i) }, 0},
	} {
		files := termsFolder(t, parts, c.h)
		if len(files) != 1 {
			t.Fatalf("%s: %d files", c.name, len(files))
		}
		count := 0
		for _, tc := range files[0].Terms {
			if tc.Term == "crosslinkers" {
				count = tc.Count
			}
		}
		if count != c.want {
			t.Errorf("%s: crosslinkers counted %d, want %d", c.name, count, c.want)
		}
	}
}
