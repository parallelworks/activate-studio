package extdb

import (
	"context"
	"database/sql"
	"encoding/binary"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/embed"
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
		k := Key{Inode: uint64(len(name)), Mtime: 1, ExtraInfo: "fs1"}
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

// An endpoint that refuses every passage of a batch leaves the batch with
// nothing embedded; it must be counted and named like any other refusal,
// not end the run with a dimension error from a vector that does not exist.
func TestEmbedEndpointAllRefusedDoesNotAbort(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "refused", http.StatusBadRequest)
	}))
	defer srv.Close()
	art := filepath.Join(t.TempDir(), "a.db")
	a, err := Create(art)
	if err != nil {
		t.Fatal(err)
	}
	text := "a passage the endpoint refuses"
	k := Key{Inode: 42, Mtime: 1, ExtraInfo: "fs1"}
	f := File{Key: k, Size: int64(len(text)), State: StateText, Reader: "text", Mimetype: "text/plain",
		Provenance: `{"schema_version":1,"bm25":{"engine":"sqlite_fts5","tokenize":"unicode61","chunk_chars":2000}}`,
		Metadata:   `{"chunks":1}`,
		Chunks:     Split(text, ChunkChars)}
	if err := a.Put(f); err != nil {
		t.Fatal(err)
	}
	if err := a.Commit(); err != nil {
		t.Fatal(err)
	}
	a.Close()

	e := Embedder{ModelName: "m", Endpoint: &embed.OpenAI{BaseURL: srv.URL, Model: "m", Client: srv.Client()}}
	st, err := e.EmbedArtifact(context.Background(), art)
	if err != nil {
		t.Fatalf("an all-refused batch ended the run: %v", err)
	}
	if st.Failed != 1 || st.Chunks != 0 || st.FirstError == "" {
		t.Fatalf("stats %+v, want 1 failed, 0 chunks, an error naming the refusal", st)
	}
}

// A chunk whose new passages are all refused still loses the rows a larger
// previous window left past its new cut.
func TestARefusedChunkDropsRowsPastItsCut(t *testing.T) {
	art := filepath.Join(t.TempDir(), "v.db")
	a, err := Create(art)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	one := make([]byte, 16)
	binary.LittleEndian.PutUint32(one[0:], math.Float32bits(1))
	var done []embedPart
	var vecs [][]byte
	for i := 0; i < 5; i++ {
		done = append(done, embedPart{asset: "a1", uuid: "u", chunk: 7, passage: i, total: 5, text: "x"})
		vecs = append(vecs, one)
	}
	if err := writeEmbedded(a.db, "m", "", done, nil, vecs, 4); err != nil {
		t.Fatal(err)
	}
	var refused []embedPart
	for i := 0; i < 3; i++ {
		refused = append(refused, embedPart{asset: "a1", uuid: "u", chunk: 7, passage: i, total: 3, text: "x"})
	}
	if err := writeEmbedded(a.db, "m", "", nil, refused, nil, 0); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := a.db.QueryRow("SELECT count(*) FROM studio_vectors WHERE asset_id = 'a1' AND chunk_id = 7 AND vector_model_name = 'm'").Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Errorf("%d rows left for a wholly refused chunk, want 0", left)
	}
}
