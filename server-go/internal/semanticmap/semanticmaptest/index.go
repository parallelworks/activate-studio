// Package semanticmaptest writes indexes with vectors for other packages'
// tests, laid out as the Studio's index keeps them.
package semanticmaptest

import (
	"database/sql"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/semanticmap"
	_ "modernc.org/sqlite"
)

const vectorBytes = semanticmap.Dims * 4

// WriteIndex writes, under root, one folder per topic whose files'
// passages point along that topic's axis, with files files of two
// passages each named <folder>-<n>.md, the way sqlite-vec stores vectors.
func WriteIndex(t testing.TB, root string, topics map[string]int, files int) {
	t.Helper()
	rng := rand.New(rand.NewPCG(1, 2))
	open := func(dir string) *sql.DB {
		os.MkdirAll(dir, 0o755)
		db, err := sql.Open("sqlite", filepath.Join(dir, "db.db"))
		if err != nil {
			t.Fatal(err)
		}
		return db
	}
	if _, err := os.Stat(filepath.Join(root, "db.db")); err != nil {
		db := open(root)
		db.Exec("CREATE TABLE entries (name TEXT)")
		db.Close()
	}
	for folder, axis := range topics {
		db := open(filepath.Join(root, folder))
		for _, q := range []string{
			"CREATE TABLE gchunks (cid INTEGER PRIMARY KEY, tinode TEXT, fname TEXT, seq INTEGER, ctext TEXT, h TEXT)",
			"CREATE TABLE gvec_rowids (rowid INTEGER PRIMARY KEY AUTOINCREMENT, id, chunk_id INTEGER, chunk_offset INTEGER)",
			"CREATE TABLE gvec_chunks (chunk_id INTEGER PRIMARY KEY AUTOINCREMENT, size INTEGER NOT NULL, validity BLOB NOT NULL, rowids BLOB NOT NULL)",
			"CREATE TABLE gvec_vector_chunks00 (rowid PRIMARY KEY, vectors BLOB NOT NULL)",
			"CREATE TABLE gvecmodel (model TEXT)",
			"INSERT INTO gvecmodel VALUES ('minilm-l6-mean-int8')",
		} {
			if _, err := db.Exec(q); err != nil {
				t.Fatal(err)
			}
		}
		blob := make([]byte, 1024*vectorBytes)
		valid := make([]byte, 128)
		cid := 0
		for f := 0; f < files; f++ {
			for seq := 0; seq < 2; seq++ {
				cid++
				text := fmt.Sprintf("%s notes about %s", folder, folder)
				db.Exec("INSERT INTO gchunks VALUES (?, '1', ?, ?, ?, ?)", cid, fmt.Sprintf("%s-%d.md", folder, f), seq, text, fmt.Sprint("h", cid))
				db.Exec("INSERT INTO gvec_rowids (rowid, chunk_id, chunk_offset) VALUES (?, 1, ?)", cid, cid-1)
				for d := 0; d < semanticmap.Dims; d++ {
					v := float32(rng.NormFloat64() * 0.05)
					if d == axis {
						v++
					}
					binary.LittleEndian.PutUint32(blob[(cid-1)*vectorBytes+d*4:], math.Float32bits(v))
				}
				valid[(cid-1)>>3] |= 1 << ((cid - 1) & 7)
			}
		}
		db.Exec("INSERT INTO gvec_chunks VALUES (1, 1024, ?, x'')", valid)
		db.Exec("INSERT INTO gvec_vector_chunks00 VALUES (1, ?)", blob)
		db.Close()
	}
}
