package extdb

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/parallelworks/activate-studio/server-go/internal/embed"
)

func TestEmbedEndpointWritesWholeChunks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		data := make([]map[string]any, len(req.Input))
		for i := range req.Input {
			// 4 dimensions, not unit length; the client normalizes.
			data[i] = map[string]any{"index": i, "embedding": []float64{1, 2, 3, 4}}
		}
		json.NewEncoder(w).Encode(map[string]any{
			"data":  data,
			"usage": map[string]int{"prompt_tokens": 10 * len(req.Input), "total_tokens": 10 * len(req.Input)},
		})
	}))
	defer srv.Close()

	path := filepath.Join(t.TempDir(), "artifact.db")
	a, err := Create(path)
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("a passage of real text. ", 100) // > 800 characters
	stmts := []string{
		`INSERT INTO ext_assets(inode, mtime, extra_info, outer_file_uuid, asset_id, component_type, member_path_json)
		 VALUES (42, 100, '', 'u1', 'a1', 'file', '{}')`,
		`INSERT INTO ext_bm25(inode, mtime, extra_info, outer_file_uuid, asset_id, chunk_sequence, content)
		 VALUES (42, 100, '', 'u1', 'a1', 0, ?)`,
	}
	if _, err := a.db.Exec(stmts[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Exec(stmts[1], long); err != nil {
		t.Fatal(err)
	}
	a.Close()

	e := Embedder{ModelName: "BAAI/bge-small-en-v1.5", Endpoint: &embed.OpenAI{BaseURL: srv.URL, Model: "BAAI/bge-small-en-v1.5", Client: srv.Client()}}
	got, err := e.EmbedArtifact(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	// The chunk is longer than the model's window, so it is embedded as
	// several passages and every character gets a vector.
	want := len(embed.Passages(long, embed.WindowForChars(0)))
	if got.Chunks != want {
		t.Fatalf("chunks = %d, want %d", got.Chunks, want)
	}
	db, err := Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var dims int
	var blob []byte
	var content string
	if err := db.db.QueryRow(`SELECT vector_native_dimensions, embedding, chunk_content FROM studio_vectors WHERE vector_model_name = ? AND passage = 0`, e.ModelName).Scan(&dims, &blob, &content); err != nil {
		t.Fatal(err)
	}
	if dims != 4 {
		t.Errorf("native dimensions = %d, want 4", dims)
	}
	if len(blob) != 4*4 {
		t.Errorf("embedding is %d bytes, want 16", len(blob))
	}
	if content != embed.Passages(long, embed.WindowForChars(0))[0] {
		t.Errorf("chunk_content = %q, want the first passage", content)
	}
	var prov string
	if err := db.db.QueryRow(`SELECT indexing_provenance FROM ext_assets WHERE asset_id = 'a1'`).Scan(&prov); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prov, e.ModelName) {
		t.Errorf("provenance %s does not name the model", prov)
	}
}

func TestDropModelVectorsRemovesOnlyThatModel(t *testing.T) {
	dir := t.TempDir()
	artifact := filepath.Join(dir, "a.db")
	a, err := Create(artifact)
	if err != nil {
		t.Fatal(err)
	}
	ins := "INSERT INTO studio_vectors (" + vecRowCols + ") VALUES (?, ?, ?, ?, ?, ?, ?, ?, NULL)"
	for _, m := range []string{"m1", "m2"} {
		if _, err := a.db.Exec(ins, "a", "u", 0, 0, Mechanism, m, 2, []byte{0, 0, 0, 0, 0, 0, 128, 63}); err != nil {
			t.Fatal(err)
		}
	}
	a.Close()
	s := Spread{Top: filepath.Join(dir, "spread"), Prefix: Prefix, Fsid: "f"}
	db, err := openShard(s.Path(1), true, false)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := begin(db, s.Path(1), Prefix, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{"m1", "m2"} {
		if _, err := tx.Exec(ins, "a", "u", 0, 0, Mechanism, m, 2, []byte{0, 0, 0, 0, 0, 0, 128, 63}); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	db.Close()
	n, err := DropModelVectors(context.Background(), artifact, s, "m1")
	if err != nil || n != 2 {
		t.Fatalf("dropped %d %v, want 2", n, err)
	}
	a, err = Create(artifact)
	if err != nil {
		t.Fatal(err)
	}
	var models []string
	rows, err := a.db.Query("SELECT vector_model_name FROM studio_vectors ORDER BY vector_model_name")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var m string
		rows.Scan(&m)
		models = append(models, m)
	}
	rows.Close()
	a.Close()
	if len(models) != 1 || models[0] != "m2" {
		t.Errorf("artifact models after: %v", models)
	}
	db, err = openShard(s.Path(1), false, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var left int
	if err := db.QueryRow("SELECT count(*) FROM studio_vectors WHERE vector_model_name = 'm1'").Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Errorf("the spread tree keeps %d rows of m1", left)
	}
}

// EmbedChars 0 is the documented 800, the same cut the Studio's own model
// reads; every caller leaves it at 0.
func TestEmbedEndpointCutsAtTheDocumentedDefault(t *testing.T) {
	var saw, runes int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		data := make([]any, len(req.Input))
		for i, in := range req.Input {
			if len(in) > saw {
				saw = len(in)
			}
			if n := utf8.RuneCountInString(in); n > runes {
				runes = n
			}
			data[i] = map[string]any{"index": i, "embedding": []float64{1, 0}}
		}
		json.NewEncoder(w).Encode(map[string]any{
			"data":  data,
			"usage": map[string]int{"prompt_tokens": 1, "total_tokens": 1},
		})
	}))
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "a.db")
	a, err := Create(path)
	if err != nil {
		t.Fatal(err)
	}
	// 900 characters, 1,800 bytes: the cut counts characters.
	long := strings.Repeat("é", 900)
	if _, err := a.db.Exec(`INSERT INTO ext_assets(inode, mtime, extra_info, outer_file_uuid, asset_id, component_type, member_path_json) VALUES (1, 2, '', 'u', 'a', 'file', '{}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Exec(`INSERT INTO ext_bm25(inode, mtime, extra_info, outer_file_uuid, asset_id, chunk_sequence, content) VALUES (1, 2, '', 'u', 'a', 0, ?)`, long); err != nil {
		t.Fatal(err)
	}
	a.Close()
	e := Embedder{ModelName: "m", Endpoint: &embed.OpenAI{BaseURL: srv.URL, Model: "m", Client: srv.Client()}}
	if _, err := e.EmbedArtifact(context.Background(), path); err != nil {
		t.Fatal(err)
	}
	if saw != 1600 || runes != 800 {
		t.Errorf("the endpoint saw %d bytes, %d characters, want 1,600 bytes of the documented 800 characters", saw, runes)
	}
}
