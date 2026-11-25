package embed

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func TestPendingTextsReadsBackWhatChunkDBWrote(t *testing.T) {
	dir := t.TempDir()
	files := [][]string{
		{strings.Repeat("überlange Wörter and plain words ", 300), "a short file"},
		{"another folder's only file"},
	}
	var dbs, want []string
	var part []pend
	for i, texts := range files {
		f := filepath.Join(dir, fmt.Sprintf("d%d.db", i))
		db, err := sql.Open("sqlite", f)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("CREATE TABLE words (tinode TEXT, fname TEXT, wordf TEXT)"); err != nil {
			t.Fatal(err)
		}
		for k, x := range texts {
			if _, err := db.Exec("INSERT INTO words VALUES (?, ?, ?)", fmt.Sprint(k), fmt.Sprintf("f%d.txt", k), x); err != nil {
				t.Fatal(err)
			}
			for _, c := range Chunk(indexText(x), 12) {
				want = append(want, headRunes(c, embedCap))
			}
		}
		db.Close()
		dbs = append(dbs, f)
		_, hs, err := chunkDB(f, "m", PassOptions{MaxChunks: 12})
		if err != nil {
			t.Fatal(err)
		}
		for j, h := range hs {
			part = append(part, pend{h, i, int64(j + 1)})
		}
	}
	if len(part) != len(want) || len(want) < 4 {
		t.Fatalf("chunkDB wrote %d passages, want %d (at least 4)", len(part), len(want))
	}

	texts, got, errs := pendingTexts(dbs, "m", part)
	if len(errs) > 0 || !slices.Equal(texts, want) || !slices.Equal(got, part) {
		t.Fatalf("pendingTexts = %d texts, %d entries, errors %v; want the %d passages chunkDB wrote", len(texts), len(got), errs, len(want))
	}

	db, err := sql.Open("sqlite", dbs[0])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE gchunks SET ctext = 'indexed again' WHERE cid = 2"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	texts, got, errs = pendingTexts(dbs, "m", part)
	n0 := len(part) - 1
	if len(errs) != 1 || !strings.Contains(errs[0], dbs[0]) || !slices.Equal(texts, want[n0:]) || !slices.Equal(got, part[n0:]) {
		t.Fatalf("after a passage changed: %d texts, %d entries, errors %v; want only the other folder's passage", len(texts), len(got), errs)
	}
}
