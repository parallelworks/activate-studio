package extdb

import (
	"context"
	"database/sql"
	"encoding/binary"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"testing"
)

// A passage the embedder cannot embed is counted and named, and the
// passages around it are embedded still: one of them does not cost the
// whole library its search by meaning.
func TestEmbedArtifactWithSkipsUnembeddablePassages(t *testing.T) {
	art := filepath.Join(t.TempDir(), "a.db")
	a, err := Create(art)
	if err != nil {
		t.Fatal(err)
	}
	texts := map[string]string{
		"good.txt":   "the heron colony beside the spillway",
		"poison.txt": "POISON this passage the model cannot embed",
		"other.txt":  "the kestrel survey of the northern ridge",
	}
	var chunks int
	for name, text := range texts {
		k := Key{Inode: int64(len(name)), Mtime: 1, ExtraInfo: "fs1"}
		f := File{Key: k, Size: int64(len(text)), State: StateText, Reader: "text", Mimetype: "text/plain",
			Provenance: `{"schema_version":1,"bm25":{"engine":"sqlite_fts5","tokenize":"unicode61","chunk_chars":2000}}`,
			Metadata:   `{"chunks":1}`,
			Chunks:     Split(text, ChunkChars)}
		if err := a.Put(f); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		chunks += len(f.Chunks)
	}
	if err := a.Commit(); err != nil {
		t.Fatal(err)
	}
	a.Close()
	if chunks != 3 {
		t.Fatalf("%d chunks, want 3", chunks)
	}

	fn := func(ts []string) ([][]byte, error) {
		for _, s := range ts {
			if strings.Contains(s, "POISON") {
				return nil, fmt.Errorf("refused a passage: %s", s)
			}
		}
		out := make([][]byte, len(ts))
		for i := range out {
			v := make([]byte, 384*4)
			binary.LittleEndian.PutUint32(v[0:], math.Float32bits(1))
			out[i] = v
		}
		return out, nil
	}
	st, err := EmbedArtifactWith(context.Background(), art, DefaultModelName, 384, 0, fn)
	if err != nil {
		t.Fatalf("one unembeddable passage ended the run: %v", err)
	}
	if st.Chunks != 2 || st.Failed != 1 || !strings.Contains(st.FirstError, "POISON") {
		t.Fatalf("stats %+v, want 2 embedded, 1 failed naming the passage", st)
	}
	db, err := sql.Open("sqlite", "file:"+art+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var vectors int
	if err := db.QueryRow("SELECT count(*) FROM studio_vectors WHERE vector_model_name = ?", DefaultModelName).Scan(&vectors); err != nil {
		t.Fatal(err)
	}
	if vectors != 2 {
		t.Errorf("%d vectors, want 2", vectors)
	}
	// The failed passage has no vector, so a later run offers it again.
	var pending int
	if err := db.QueryRow("SELECT count(*) FROM ext_bm25 b WHERE NOT EXISTS (SELECT 1 FROM studio_vectors v WHERE v.asset_id = b.asset_id AND v.chunk_id = b.chunk_sequence AND v.vector_model_name = ?)", DefaultModelName).Scan(&pending); err != nil {
		t.Fatal(err)
	}
	if pending != 1 {
		t.Errorf("%d passages still without a vector, want 1", pending)
	}
}
