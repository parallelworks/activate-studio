package embed

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// A duplicate of a pending passage in another folder is not queued again;
// when the first location's passage changes while the pass runs, the
// duplicate's location is read instead, so the unchanged passage keeps its
// vector.
func TestAPendingPassageReadsAnUnchangedDuplicate(t *testing.T) {
	dir := t.TempDir()
	text := strings.Repeat("überlange Wörter and plain words ", 300)
	want := []string{}
	for _, c := range Chunk(indexText(text), 12) {
		want = append(want, headRunes(c, embedCap))
	}
	var dbs []string
	var part []pend
	for i := range 2 {
		f := filepath.Join(dir, fmt.Sprintf("d%d.db", i))
		db, err := sql.Open("sqlite", f)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("CREATE TABLE words (tinode TEXT, fname TEXT, wordf TEXT)"); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("INSERT INTO words VALUES (?, ?, ?)", "0", "f.txt", text); err != nil {
			t.Fatal(err)
		}
		db.Close()
		dbs = append(dbs, f)
		_, hs, err := chunkDB(f, "m", PassOptions{MaxChunks: 12})
		if err != nil {
			t.Fatal(err)
		}
		for j, h := range hs {
			if i == 0 {
				part = append(part, pend{h: h, db: 0, cid: int64(j + 1)})
			} else {
				part[j].alt = append(part[j].alt, alt{1, int64(j + 1)})
			}
		}
	}
	// The first folder's copies all change; the second folder's stand.
	db, err := sql.Open("sqlite", dbs[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE gchunks SET ctext = 'indexed again'"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	texts, got, errs := pendingTexts(dbs, "m", OfflineWindow(), part)
	if len(errs) > 0 || len(texts) != len(part) || len(got) != len(part) {
		t.Fatalf("pendingTexts = %d texts, %d entries, errors %v; want the %d passages from their other folder", len(texts), len(got), errs, len(part))
	}
	for i := range part {
		if got[i].h != part[i].h || texts[i] != want[i] {
			t.Fatalf("passage %d: %+v %q, want %q", i, got[i], texts[i], want[i])
		}
	}
}
