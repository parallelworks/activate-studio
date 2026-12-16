package embed

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func TestOpenCacheMovesWithoutRowidCache(t *testing.T) {
	file := filepath.Join(t.TempDir(), "embed-cache.db")
	old, err := sql.Open("sqlite", file)
	if err != nil {
		t.Fatal(err)
	}
	vec := func(i int) []byte { return bytes.Repeat([]byte{byte(i)}, 1536) }
	if _, err := old.Exec("CREATE TABLE emb (h TEXT PRIMARY KEY, v BLOB) WITHOUT ROWID"); err != nil {
		t.Fatal(err)
	}
	for i := range 200 {
		if _, err := old.Exec("INSERT INTO emb VALUES (?, ?)", ChunkHash("m", OfflineWindow(), strings.Repeat("x", i+1)), vec(i)); err != nil {
			t.Fatal(err)
		}
	}
	old.Close()
	before, _ := os.Stat(file)

	db, err := OpenCache(file)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var ddl string
	var pageSize, n int
	db.QueryRow("SELECT sql FROM sqlite_master WHERE name = 'emb'").Scan(&ddl)
	db.QueryRow("PRAGMA page_size").Scan(&pageSize)
	db.QueryRow("SELECT count(*) FROM emb").Scan(&n)
	if strings.Contains(strings.ToUpper(ddl), "WITHOUT ROWID") || pageSize != 8192 || n != 200 {
		t.Fatalf("after open: %q, page size %d, %d rows", ddl, pageSize, n)
	}
	var v []byte
	if err := db.QueryRow("SELECT v FROM emb WHERE h = ?", ChunkHash("m", OfflineWindow(), strings.Repeat("x", 8))).Scan(&v); err != nil || !bytes.Equal(v, vec(7)) {
		t.Fatalf("vector 7 not kept: %v", err)
	}
	after, _ := os.Stat(file)
	if after.Size() >= before.Size()/2 {
		t.Fatalf("cache %d bytes, was %d", after.Size(), before.Size())
	}

	db.Close()
	again, err := OpenCache(file)
	if err != nil {
		t.Fatal(err)
	}
	again.Close()
}

// A sync looks its hashes up; a pass that needs much of the cache reads it
// through. Both must find the same ones.
func TestCachedHashes(t *testing.T) {
	db, err := OpenCache(filepath.Join(t.TempDir(), "embed-cache.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var rows [][2]any
	for i := range 3000 {
		rows = append(rows, [2]any{ChunkHash("m", OfflineWindow(), strings.Repeat("y", i+1)), bytes.Repeat([]byte{1}, 16)})
	}
	if err := insertRows(db, rows); err != nil {
		t.Fatal(err)
	}
	need, want := map[string]bool{}, map[string]bool{}
	for i := 0; i < 3000; i += 2 {
		h := ChunkHash("m", OfflineWindow(), strings.Repeat("y", i+1))
		need[h], want[h] = true, true
	}
	for i := range 300 {
		need[ChunkHash("other", OfflineWindow(), strings.Repeat("y", i+1))] = true
	}
	for _, size := range []int64{0, 1 << 40} {
		got, err := cachedHashes(db, need, size)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != len(want) {
			t.Fatalf("cache of %d bytes: %d found, want %d", size, len(got), len(want))
		}
		for h := range want {
			if !got[h] {
				t.Fatalf("cache of %d bytes: %s not found", size, h)
			}
		}
	}
	if got, err := cachedHashes(db, map[string]bool{}, 1<<40); err != nil || len(got) != 0 {
		t.Fatalf("nothing needed: %v, %v", got, err)
	}
}
